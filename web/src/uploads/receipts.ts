import { nextImportCommand } from './import-plan';
import type { ImportCommand, ImportReceipt, UploadReceipts } from './types';
export const RECEIPT_KEY = 'tag-files.upload-receipts.v1';
export interface ReceiptStorage { getItem(key: string): string | null; setItem(key: string, value: string): void }
const uuid = (value: unknown): value is string => typeof value === 'string' && /^[0-9a-f]{8}-[0-9a-f]{4}-[1-8][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/i.test(value);
const positive = (value: unknown): value is number => Number.isSafeInteger(value) && (value as number) > 0;
const object = (value: unknown): value is Record<string, unknown> => typeof value === 'object' && value !== null && !Array.isArray(value);
const digest = (value: unknown): value is string => typeof value === 'string' && /^[0-9a-f]{64}$/.test(value);
const validFile = (file: unknown) => object(file) && uuid(file.clientFileId) && typeof file.filename === 'string'
  && file.filename.length > 0 && positive(file.size) && digest(file.fingerprint);
const indexOf = (value: unknown, length: number) => value === 0 ? length > 0 : positive(value) && value < length;
const component = (name: string) => name !== '.' && name !== '..' && !name.includes('/') && !name.includes('\\') && !name.includes('\0');
const staleTab = 'Uploads changed in another tab. Reload this page before continuing.';

function validImport(value: unknown, ids: Set<string>) {
  if (!object(value) || !uuid(value.id) || ids.has(value.id) || (value.parentId !== null && !positive(value.parentId))
    || !Array.isArray(value.folders) || !Array.isArray(value.batches) || !value.batches.length
    || (value.submittedFiles !== 0 && !positive(value.submittedFiles))) return false;
  ids.add(value.id);
  // Older receipts carry a key only on the pending command. New plans must
  // have a distinct key for every step, including steps still to come.
  const keyed = object(value.batches[0]) && value.batches[0].operationId !== undefined;
  const validStep = (id: unknown) => {
    if (!keyed) return id === undefined;
    if (!uuid(id) || ids.has(id)) return false;
    ids.add(id);
    return true;
  };
  let created = 0;
  const targets = new Set([value.parentId]);
  const siblings = new Set<string>();
  for (const [index, folder] of value.folders.entries()) {
    if (!object(folder) || !validStep(folder.operationId) || typeof folder.name !== 'string' || !folder.name.length || folder.name.length > 200 || !component(folder.name)
      || (index === 0 ? folder.parent !== null : !indexOf(folder.parent, index))) return false;
    const key = `${folder.parent}/${folder.name}`;
    if (siblings.has(key)) return false;
    siblings.add(key);
    if (folder.id !== undefined) {
      if (created !== index || !positive(folder.id) || targets.has(folder.id)) return false;
      targets.add(folder.id);
      created++;
    }
  }
  if (value.submittedFiles && created !== value.folders.length) return false;
  for (const batch of value.batches) {
    if (!object(batch) || !validStep(batch.operationId) || !Array.isArray(batch.files) || !batch.files.length || batch.files.length > 500
      || (value.folders.length ? !indexOf(batch.folder, value.folders.length) : batch.folder !== null)) return false;
    for (const file of batch.files) {
      if (!validFile(file) || !component(file.filename) || ids.has(file.clientFileId)) return false;
      ids.add(file.clientFileId);
    }
  }
  const command = value.command;
  if (command === undefined) return true;
  if (!object(command) || !uuid(command.operationId) || (!keyed && ids.has(command.operationId)) || typeof command.createdAt !== 'number' || !Number.isFinite(command.createdAt)) return false;
  ids.add(command.operationId);
  // Reject a saved command that no longer agrees with its parent or pending files.
  const expected = nextImportCommand(value as unknown as ImportReceipt, command.operationId, command.createdAt);
  return command.kind === expected.kind && command.operationId === expected.operationId && JSON.stringify(command.body) === JSON.stringify(expected.body);
}

function parse(value: unknown): UploadReceipts {
  if (!object(value) || value.version !== 1) throw new Error('Upload receipt format version is unsupported. Existing receipts were preserved.');
  const invalid = () => { throw new Error('Invalid upload receipt. Existing receipts were preserved.'); };
  if (!positive(value.maxParallelTransfers) || !Array.isArray(value.identities) || !Array.isArray(value.commands)) return invalid();
  for (const identity of value.identities) {
    if (!object(identity) || !uuid(identity.id) || !uuid(identity.clientFileId) || !positive(identity.size) || !digest(identity.fingerprint)) return invalid();
  }
  const ids = new Set<string>();
  for (const command of value.commands) {
    if (!object(command) || !uuid(command.operationId) || !Number.isFinite(command.createdAt) || ids.has(command.operationId)) return invalid();
    ids.add(command.operationId);
    if (command.kind === 'create') {
      if (!object(command.body) || !Array.isArray(command.body.files) || command.body.files.length < 1 || command.body.files.length > 500) return invalid();
      if (command.body.collectionId !== undefined && command.body.collectionId !== null && !positive(command.body.collectionId)) return invalid();
      if (!command.body.files.every(validFile)) return invalid();
    } else if (command.kind === 'complete') {
      if (!uuid(command.uploadId) || !object(command.body) || !positive(command.body.generation) || !Array.isArray(command.body.parts) || !command.body.parts.length || command.body.parts.length > 10000) return invalid();
      for (const [index, part] of command.body.parts.entries()) if (!object(part) || part.partNumber !== index + 1 || typeof part.etag !== 'string' || !part.etag.length) return invalid();
    } else if (command.kind === 'retry') {
      if (!uuid(command.uploadId) || !uuid(command.jobId)) return invalid();
    } else if (command.kind === 'cancel') {
      if (!uuid(command.uploadId)) return invalid();
    } else return invalid();
  }
  if (value.imports !== undefined && (!Array.isArray(value.imports) || !value.imports.every(plan => validImport(plan, ids)))) return invalid();
  return value as unknown as UploadReceipts;
}

function decode(stored: string | null): UploadReceipts {
  if (stored === null) return { version: 1, commands: [], identities: [], maxParallelTransfers: 1 };
  let value: unknown;
  try { value = JSON.parse(stored); } catch { throw new Error('Invalid upload receipts. Existing bytes were preserved.'); }
  return parse(value);
}

// Apply only this tab's edits. A refresh in another tab can add identities,
// advance an import, or remove a finished command while local work is paused.
function mergeRows<T>(before: T[], after: T[], current: T[], key: (row: T) => string, exclusive = false) {
  const index = (rows: T[]) => new Map(rows.map(row => [key(row), row]));
  const original = index(before), local = index(after), latest = index(current);
  for (const id of new Set([...original.keys(), ...local.keys()])) {
    const previous = JSON.stringify(original.get(id));
    const edited = JSON.stringify(local.get(id));
    if (previous === edited) continue;
    const stored = JSON.stringify(latest.get(id));
    if (stored !== previous && (exclusive || stored !== edited)) throw new Error(staleTab);
    if (local.has(id)) latest.set(id, local.get(id)!);
    else latest.delete(id);
  }
  return [...latest.values()];
}

export class ReceiptStore {
  private previous: string | null = null;
  constructor(private readonly storage: ReceiptStorage) {}
  load(): UploadReceipts {
    const stored = this.storage.getItem(RECEIPT_KEY);
    const value = decode(stored);
    this.previous = stored;
    return value;
  }
  assertPending(command: ImportCommand): void {
    const live = decode(this.storage.getItem(RECEIPT_KEY));
    const saved = live.imports?.find(plan => plan.command?.operationId === command.operationId)?.command;
    if (JSON.stringify(saved) !== JSON.stringify(command)) throw new Error(staleTab);
  }
  save(value: UploadReceipts): void {
    const local = JSON.stringify(parse(value));
    const stored = this.storage.getItem(RECEIPT_KEY);
    let updated = local;
    if (stored !== this.previous) {
      const before = decode(this.previous);
      const current = decode(stored);
      updated = JSON.stringify(parse({
        ...current,
        maxParallelTransfers: value.maxParallelTransfers === before.maxParallelTransfers ? current.maxParallelTransfers : value.maxParallelTransfers,
        commands: mergeRows(before.commands, value.commands, current.commands, row => row.operationId),
        identities: mergeRows(before.identities, value.identities, current.identities, row => row.id),
        // Even identical pending commands cannot both claim the next step.
        imports: mergeRows(before.imports ?? [], value.imports ?? [], current.imports ?? [], row => row.id, true),
      }));
    }
    // Receipts hold JSON command/identity metadata only. File/Blob handles stay in memory.
    this.storage.setItem(RECEIPT_KEY, updated);
    // Keep the basis for the coordinator's next edit, including stale entries.
    this.previous = local;
  }
}
