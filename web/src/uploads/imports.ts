import { ApiError, errorMessage } from '../api/client';
import type { UploadAPI } from './coordinator';
import { nextImportCommand, planImport } from './import-plan';
import { previewFolder, type FolderSelection } from './intake';
import type { CollectionCommand, CreateUploads, ImportCommand, ImportReceipt, UploadReceipts, UploadSession, UploadsCreated } from './types';
import type { FileHasher } from './worker-client';

export interface ImportProgress {
  id: string;
  root: string | null;
  totalFiles: number;
  submittedFiles: number;
  totalFolders: number;
  createdFolders: number;
  step: string;
  running: boolean;
  needsFiles: boolean;
  error: string | null;
}

type ReceiptChange = (value: UploadReceipts) => void;
type LiveQueue = Pick<UploadsCreated, 'sessions' | 'maxParallelTransfers'>;
export interface ImportBatch {
  sources: Map<string, File> | undefined;
  replayed: boolean;
  advance: ReceiptChange;
}
interface Options {
  api: UploadAPI;
  uuid: () => string;
  hash: FileHasher;
  publish: () => void;
  save: (change: ReceiptChange) => void;
  assertPending: (command: ImportCommand) => void;
  acceptBatch: (command: CreateUploads, result: unknown, batch: ImportBatch) => void;
  startTransfers: () => void;
  onLibraryChange: () => void;
  refresh: () => Promise<LiveQueue | undefined>;
}
interface ImportState {
  plan: ImportReceipt;
  totalFiles: number;
  sources?: Map<string, File>;
  abort?: AbortController;
  step: string;
  error: string | null;
}

function stateFor(plan: ImportReceipt): ImportState {
  const totalFiles = plan.batches.reduce((count, batch) => count + batch.files.length, plan.submittedFiles);
  return { plan, totalFiles, step: 'Waiting to resume', error: null };
}

function savePlan(plan: ImportReceipt): ReceiptChange {
  return receipts => {
    if (!receipts.imports && !plan.batches.length) return;
    receipts.imports = (receipts.imports ?? []).filter(entry => entry.id !== plan.id);
    if (plan.batches.length) receipts.imports.push(plan);
  };
}

function status(error: unknown) {
  return error && typeof error === 'object' && 'status' in error && typeof error.status === 'number' ? error.status : undefined;
}

const missingTarget = 'The destination collection no longer exists. No other collection was used.';

// Operation receipts expire before unfinished uploads. Only the complete
// original batch can prove the outcome of an expired Create.
function matchingBatch(command: CreateUploads, queue: LiveQueue) {
  const expected = new Map(command.body.files.map(file => [file.clientFileId, file]));
  const sessions = queue.sessions.filter(session => expected.has(session.clientFileId));
  const batchId = sessions[0]?.batchId;
  if (!batchId || sessions.length !== expected.size) return;
  for (const session of sessions) {
    const file = expected.get(session.clientFileId);
    if (!file || session.batchId !== batchId || session.size !== file.size || session.fingerprint !== file.fingerprint
      || (session.collectionId ?? null) !== command.body.collectionId) return;
    expected.delete(session.clientFileId);
  }
  return { operationId: command.operationId, batchId, sessions, maxParallelTransfers: queue.maxParallelTransfers };
}

// Only a confirmed batch advances the cursor. Until then its request is the
// sole command eligible for replay, including after a browser restart.
export class ImportQueue {
  private states = new Map<string, ImportState>();

  constructor(private readonly options: Options, saved: ImportReceipt[] = []) {
    for (const plan of saved) this.states.set(plan.id, stateFor(plan));
  }

  snapshot(sessions: Iterable<UploadSession>): ImportProgress[] {
    let visible: Set<string> | undefined;
    return Array.from(this.states.values(), ({ plan, totalFiles, step, error, abort, sources }) => {
      // A refresh can expose sessions before their lost response has been
      // resolved. Count each file once without advancing the saved cursor.
      let submittedFiles = plan.submittedFiles;
      if (plan.command?.kind === 'create') {
        visible ??= new Set(Array.from(sessions, session => session.clientFileId));
        for (const file of plan.command.body.files) if (visible.has(file.clientFileId)) submittedFiles++;
      }
      return {
        id: plan.id, root: plan.folders[0]?.name ?? null, totalFiles, submittedFiles,
        totalFolders: plan.folders.length, createdFolders: plan.folders.filter(folder => folder.id !== undefined).length,
        step, error, running: !!abort, needsFiles: !sources && !plan.command,
      };
    });
  }

  async recover() {
    for (const state of [...this.states.values()]) {
      if (!state.sources && this.states.has(state.plan.id)) await this.run(state, true);
    }
  }

  async add(selection: FolderSelection | readonly File[], parentId: number | null) {
    const { plan, sources } = planImport(selection, parentId, this.options.uuid);
    const state = { ...stateFor(plan), sources };
    this.states.set(plan.id, state);
    await this.run(state, false);
  }

  async resume(id: string, files?: readonly File[]) {
    const state = this.states.get(id);
    if (state) await this.run(state, true, files);
  }

  async cancel(id: string) {
    const state = this.states.get(id);
    if (!state) return;
    state.abort?.abort();
    this.options.save(savePlan({ ...state.plan, batches: [] }));
    this.states.delete(id);
    this.options.publish();
    if (!state.abort) await this.refreshAfterCancel(state.plan);
  }

  private async refreshAfterCancel(plan: ImportReceipt) {
    // A request interrupted in flight or paused after a lost response may
    // already have committed. Show its results without resending the command.
    if (!plan.command) return;
    this.options.onLibraryChange();
    await this.options.refresh();
  }

  private step(state: ImportState, step: string) {
    state.step = step;
    this.options.publish();
    state.abort?.signal.throwIfAborted();
  }

  private async run(state: ImportState, resume: boolean, files?: readonly File[]) {
    if (state.abort) return;
    const { signal } = state.abort = new AbortController();
    state.error = null;
    try {
      if (resume) await this.checkTargets(state, signal);
      if (files) state.sources = await this.reselect(state, files, signal);
      if (state.sources) await this.fingerprint(state, state.sources, signal);
      while (state.plan.batches.length && (state.sources || state.plan.command)) {
        signal.throwIfAborted();
        const plan = state.plan;
        const command = plan.command ?? nextImportCommand(plan, this.options.uuid(), Date.now());
        const label = command.kind === 'collection'
          ? `Creating collection “${command.body.name}”`
          : `Submitting files ${plan.submittedFiles + 1}–${plan.submittedFiles + command.body.files.length}`;
        this.step(state, label);
        if (!plan.command) {
          const pending = { ...plan, command };
          this.options.save(savePlan(pending));
          state.plan = pending;
        }
        const { result, replayed } = await this.execute(command, !!plan.command, signal);
        signal.throwIfAborted();
        const next = { ...state.plan };
        delete next.command;
        if (command.kind === 'collection') {
          const response = result as CollectionCommand;
          const folder = response?.resource;
          if (response?.operationId !== command.operationId || !folder || !Number.isSafeInteger(folder.id) || folder.id < 1
            || folder.name !== command.body.name || folder.parentId !== command.body.parentId) throw new Error('Invalid collection creation result.');
          const index = plan.folders.findIndex(entry => entry.id === undefined);
          next.folders = plan.folders.with(index, { ...plan.folders[index]!, id: folder.id });
          this.options.save(savePlan(next));
          state.plan = next;
          this.options.onLibraryChange();
          if (replayed) await this.checkTargets(state, signal);
        } else {
          if (replayed) await this.options.refresh();
          signal.throwIfAborted();
          next.batches = plan.batches.slice(1);
          next.submittedFiles += command.body.files.length;
          // Commit new session identities and batch progress in one storage write.
          this.options.acceptBatch(command, result, { sources: state.sources, replayed, advance: savePlan(next) });
          state.plan = next;
          if (!next.batches.length) this.states.delete(next.id);
          this.options.startTransfers();
        }
        this.options.publish();
      }
      state.step = 'Choose the original files to continue';
    } catch (error) {
      if (!signal.aborted) state.error = status(error) === 404 ? missingTarget : errorMessage(error);
    } finally {
      delete state.abort;
      this.options.publish();
      if (signal.aborted) await this.refreshAfterCancel(state.plan);
    }
  }

  private async checkTargets(state: ImportState, signal: AbortSignal) {
    const { folders, parentId } = state.plan;
    const targets = folders.flatMap(folder => folder.id === undefined ? [] : [folder.id]);
    if (parentId !== null) targets.push(parentId);
    if (!targets.length) return;
    this.step(state, 'Checking destination collections');
    if (!this.options.api.collections) throw new Error('Cannot verify destination collections.');
    const ids = new Set((await this.options.api.collections()).map(entry => entry.id));
    signal.throwIfAborted();
    if (targets.some(id => !ids.has(id))) throw new Error(missingTarget);
  }

  private async fingerprint(state: ImportState, sources: Map<string, File>, signal: AbortSignal) {
    let count = state.plan.submittedFiles;
    for (const batch of state.plan.batches) for (const entry of batch.files) {
      count++;
      if (entry.fingerprint) continue;
      this.step(state, `Checking file ${count} of ${state.totalFiles}`);
      const digest = await this.options.hash(sources.get(entry.clientFileId)!, signal);
      signal.throwIfAborted();
      entry.fingerprint = digest.hex;
    }
  }

  private async reselect(state: ImportState, files: readonly File[], signal: AbortSignal) {
    const { folders, batches } = state.plan;
    const paths: string[] = [];
    for (const { parent, name } of folders) paths.push(parent === null ? name : `${paths[parent]}/${name}`);
    const expected = new Map<string, Map<string, string[]>>();
    for (const batch of batches) for (const entry of batch.files) {
      const path = batch.folder === null ? entry.filename : `${paths[batch.folder]}/${entry.filename}`;
      const key = `${entry.size}/${path}`;
      const digests = expected.get(key) ?? new Map<string, string[]>();
      const ids = digests.get(entry.fingerprint!) ?? [];
      ids.push(entry.clientFileId);
      digests.set(entry.fingerprint!, ids);
      expected.set(key, digests);
    }
    const selected = folders.length ? previewFolder(files).files.map(entry => entry.file) : files;
    const sources = new Map<string, File>();
    for (const file of selected) {
      const digests = expected.get(`${file.size}/${folders.length ? file.webkitRelativePath : file.name}`);
      if (!digests) continue;
      this.step(state, `Checking original file “${file.name}”`);
      const digest = await this.options.hash(file, signal);
      signal.throwIfAborted();
      const id = digests.get(digest.hex)?.pop();
      if (id) sources.set(id, file);
    }
    if (sources.size !== state.totalFiles - state.plan.submittedFiles) {
      throw new Error('Files are missing or have different content. Choose the original files with matching names, sizes and SHA-256.');
    }
    return sources;
  }

  private async execute(command: ImportCommand, recover: boolean, signal: AbortSignal) {
    const { api } = this.options;
    const resolve = async () => {
      let operation;
      try { operation = await api.operation(command.operationId); }
      catch (error) {
        if (status(error) !== 404) throw error;
        if (command.kind === 'create' && recover) {
          const queue = await this.options.refresh();
          signal.throwIfAborted();
          const result = queue && matchingBatch(command, queue);
          if (result) return { result, replayed: false };
        }
        if (Date.now() - command.createdAt > 6 * 86400000) {
          throw new Error('The saved request is older than operation retention. Review its outcome before starting another import.', { cause: error });
        }
        return;
      }
      if (operation.state === 'failed' || operation.httpStatus >= 400) {
        throw new ApiError(new Response(null, { status: operation.httpStatus }), operation.result);
      }
      if (operation.state !== 'completed' || !operation.result) throw new Error('The saved request is still pending. Retry to check its outcome.');
      return { result: operation.result, replayed: true };
    };
    if (recover) {
      const result = await resolve();
      if (result) return result;
    }
    for (let attempt = 0; ; attempt++) {
      signal.throwIfAborted();
      // Another tab can cancel this plan while we look up its operation.
      if (recover || attempt) this.options.assertPending(command);
      try {
        if (command.kind === 'collection') {
          if (!api.createCollection) throw new Error('Creating collections is unavailable.');
          return { result: await api.createCollection(structuredClone(command.body), command.operationId), replayed: recover };
        }
        return { result: await api.create(structuredClone(command.body), command.operationId), replayed: recover };
      } catch (error) {
        signal.throwIfAborted();
        const code = status(error);
        if (code !== undefined && code >= 400 && code < 500 && code !== 408) throw error;
        const result = await resolve();
        if (result) return result;
        if (attempt > 0) throw error;
      }
    }
  }
}
