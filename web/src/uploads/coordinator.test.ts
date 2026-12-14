// @vitest-environment node
import { createHash } from 'node:crypto';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { ApiError } from '../api/client';
import { UploadCoordinator, type UploadAPI, type PartSender } from './coordinator';
import { hashBlob } from './hash';
import { previewFolder } from './intake';
import { pendingUploadCount } from './stages';
import { RECEIPT_KEY, ReceiptStore } from './receipts';
import type { UploadSession, UploadOutcome, UploadsCreated, UploadPart, CompleteUpload, UploadBatch, Operation, NewUploads, NewCollection, CollectionCommand, UploadReceipts } from './types';

const uploadId = '00000000-0000-4000-8000-000000000001';
const batchId = '00000000-0000-4000-8000-000000000002';
const clientId = '00000000-0000-4000-8000-000000000003';
const text = 'abcdefghijkl';
const fingerprint = createHash('sha256').update(text).digest('hex');
const file = () => new File([text], 'same.jpg', { type: 'image/jpeg' });
const partDigest = (data: string) => createHash('sha256').update(data).digest('base64');
const session = (overrides: Partial<UploadSession> = {}): UploadSession => ({ id: uploadId, batchId, clientFileId: clientId, filename: 'same.jpg', size: 12, generation: 1, partSize: 4, partCount: 3, fingerprint, state: 'receiving', parts: [], ...overrides });
const outcome = (value: UploadSession): UploadOutcome => ({ uploadId: value.id, state: value.state === 'failed' ? 'failed' : 'pending', session: value });
class MemoryStorage {
  data = new Map<string, string>();
  getItem(key: string) { return this.data.get(key) ?? null; }
  setItem(key: string, value: string) { this.data.set(key, value); }
}
class Server implements UploadAPI {
  sessions: UploadSession[] = [];
  creates: { key: string; body: NewUploads }[] = [];
  completions: { key: string; body: CompleteUpload }[] = [];
  receipts = new Map<string, Operation>();
  maxParallelTransfers = 2;
  ready = false;
  async list(): Promise<UploadBatch[]> {
    const ids = new Set(this.sessions.map((session) => session.batchId));
    return [...ids].map((id) => ({ id, sessions: structuredClone(this.sessions.filter((session) => session.batchId === id)) }));
  }
  async get(id: string): Promise<UploadOutcome> {
    if (this.ready) return { uploadId: id, state: 'ready', itemId: 42 };
    const found = this.sessions.find((value) => value.id === id);
    if (!found) throw Object.assign(new Error('missing'), { status: 404 });
    return outcome(structuredClone(found));
  }
  async create(body: NewUploads, key: string): Promise<UploadsCreated> {
    this.creates.push({ key, body: structuredClone(body) });
    const saved = this.receipts.get(key);
    if (saved) return structuredClone(saved.result) as UploadsCreated;
    const id = this.sessions.length ? crypto.randomUUID() : batchId;
    const sessions = body.files.map((value, index) => session({
      ...value, id: this.sessions.length || index ? crypto.randomUUID() : uploadId, batchId: id,
      partCount: Math.ceil(value.size / 4),
      ...(body.collectionId === undefined ? {} : { collectionId: body.collectionId }),
    }));
    const result = { operationId: key, batchId: id, maxParallelTransfers: this.maxParallelTransfers, maxFileSize: 21474836480, sessions };
    this.sessions.push(...structuredClone(sessions));
    this.remember(key, result, 201);
    return result;
  }
  async complete(id: string, body: CompleteUpload, key: string): Promise<UploadOutcome> {
    this.completions.push({ key, body: structuredClone(body) });
    const found = this.sessions.find((value) => value.id === id)!;
    found.state = 'queued';
    const result = outcome(structuredClone(found));
    this.remember(key, result, 202);
    return result;
  }
  async cancel(id: string): Promise<void> { this.sessions = this.sessions.filter((value) => value.id !== id); }
  async retry() { return { jobId: '00000000-0000-4000-8000-000000000009' }; }
  async operation(id: string): Promise<Operation> {
    const result = this.receipts.get(id);
    if (!result) throw Object.assign(new Error('missing'), { status: 404 });
    return structuredClone(result);
  }
  remember(key: string, result: object, httpStatus: number) {
    this.receipts.set(key, { operationId: key, state: 'completed', result: result as Record<string, unknown>, httpStatus, createdAt: new Date().toISOString(), expiresAt: new Date(Date.now() + 7 * 86400000).toISOString() });
  }
  put: PartSender = async (binding, blob, signal, progress) => {
    signal.throwIfAborted();
    const bytes = Buffer.from(await blob.arrayBuffer());
    expect(createHash('sha256').update(bytes).digest('base64')).toBe(binding.sha256);
    const found = this.sessions.find((value) => value.id === binding.sessionId)!;
    expect(found.generation).toBe(binding.generation);
    const part: UploadPart = { partNumber: binding.partNumber, size: blob.size, sha256: binding.sha256, state: 'confirmed', etag: `opaque-${binding.partNumber}` };
    found.parts = found.parts.filter((value) => value.partNumber !== part.partNumber).concat(part);
    progress(blob.size);
    return structuredClone(part);
  };
}
function setup(server = new Server(), storage = new MemoryStorage(), sender = server.put) {
  let id = 100;
  const coordinator = new UploadCoordinator({ api: server, storage, sendPart: sender, hash: (blob, signal, progress) => hashBlob(blob, { signal, progress }), uuid: () => `00000000-0000-4000-8000-${String(id++).padStart(12, '0')}`, pollInterval: 1000 });
  return { server, storage, coordinator };
}
async function settle(predicate: () => boolean) {
  for (let i = 0; i < 100 && !predicate(); i++) await new Promise((resolve) => setTimeout(resolve, 2));
  expect(predicate()).toBe(true);
}
afterEach(() => vi.useRealTimers());

describe('browser upload coordinator', () => {
  it('does not let an older empty listing erase a concurrently accepted upload or abort its bytes', async () => {
    const server = new Server();
    let releaseList: (value: UploadBatch[]) => void = () => { throw new Error('listing did not start'); };
    let aborted = false;
    const sender: PartSender = (_binding, _blob, signal) => new Promise((_resolve, reject) => {
      signal.addEventListener('abort', () => { aborted = true; reject(new DOMException('Aborted', 'AbortError')); });
    });
    const { coordinator } = setup(server, new MemoryStorage(), sender);
    await coordinator.start();
    const original = server.list.bind(server);
    server.list = () => new Promise((resolve) => { releaseList = resolve; });
    const oldList = coordinator.refresh();
    await coordinator.add([file()], null);
    await settle(() => coordinator.getSnapshot().rows[0]?.status === 'uploading');
    releaseList([]);
    await oldList;
    expect(aborted).toBe(false);
    expect(coordinator.getSnapshot().rows).toHaveLength(1);
    expect(coordinator.getSnapshot().rows[0]!.status).toBe('uploading');
    server.list = original;
    await coordinator.refresh();
    expect(coordinator.getSnapshot().rows[0]!.status).toBe('uploading');
    await coordinator.cancel(uploadId);
  });

  it('does not downgrade an accepted Complete when an older receiving listing arrives', async () => {
    const server = new Server();
    server.sessions = [session()];
    const { coordinator } = setup(server);
    await coordinator.start();
    const oldListing = await server.list();
    const original = server.list.bind(server);
    let releaseList: (value: UploadBatch[]) => void = () => { throw new Error('listing did not start'); };
    server.list = () => new Promise((resolve) => { releaseList = resolve; });
    const refreshing = coordinator.refresh();
    await coordinator.reselect(uploadId, file());
    await settle(() => coordinator.getSnapshot().rows[0]?.session.state === 'queued');
    releaseList(oldListing);
    await refreshing;
    expect(coordinator.getSnapshot().rows[0]!.session.state).toBe('queued');
    expect(server.completions).toHaveLength(1);
    server.list = original;
    await coordinator.cancel(uploadId);
  });

  it('cancels fingerprint preparation before creating any remote session', async () => {
    const server = new Server();
    const coordinator = new UploadCoordinator({ api: server, storage: new MemoryStorage(), sendPart: server.put, hash: (_blob, signal) => new Promise((_resolve, reject) => signal.addEventListener('abort', () => reject(new DOMException('Aborted', 'AbortError')))) });
    await coordinator.start();
    const pending = coordinator.add([file()], null);
    const preparing = coordinator.getSnapshot().preparing[0]!;
    coordinator.cancelPreparation(preparing.id);
    await expect(pending).resolves.toBeUndefined();
    expect(server.creates).toHaveLength(0);
    expect(coordinator.getSnapshot().preparing).toHaveLength(0);
  });

  it('resolves a saved Complete after reopening without a File handle or another Complete', async () => {
    const server = new Server();
    const storage = new MemoryStorage();
    const operationId = '00000000-0000-4000-8000-000000000099';
    storage.setItem(RECEIPT_KEY, JSON.stringify({ version: 1, maxParallelTransfers: 2, identities: [{ id: uploadId, clientFileId: clientId, size: 12, fingerprint }], commands: [{ kind: 'complete', operationId, createdAt: Date.now(), uploadId, body: { generation: 1, parts: [{ partNumber: 1, etag: 'old-opaque-etag' }] } }] }));
    server.remember(operationId, { uploadId, state: 'ready', itemId: 42 }, 200);
    const { coordinator } = setup(server, storage);
    await coordinator.start();
    expect(coordinator.getSnapshot().rows).toHaveLength(0);
    expect(coordinator.getSnapshot().uncertainOperations).toBe(0);
    expect(server.completions).toHaveLength(0);
    expect(JSON.parse(storage.getItem(RECEIPT_KEY)!).identities).toHaveLength(0);
  });

  it('keeps the durable job diagnosis when a failed completion receipt is recovered after reload', async () => {
    const server = new Server();
    const storage = new MemoryStorage();
    const operationId = '00000000-0000-4000-8000-000000000099';
    const failedAt = new Date(Date.now() - 90_000).toISOString();
    server.sessions = [session({ state: 'failed', errorCode: 'invalid_media', activity: {
      stage: 'failed', startedAt: failedAt, failedAt, attempt: 2, failureStage: 'verifying_media', detail: 'The video stream contains invalid frame data.',
    } })];
    storage.setItem(RECEIPT_KEY, JSON.stringify({ version: 1, maxParallelTransfers: 2, identities: [], commands: [{ kind: 'complete', operationId, createdAt: Date.now(), uploadId, body: { generation: 1, parts: [{ partNumber: 1, etag: 'etag' }] } }] }));
    server.remember(operationId, { title: 'Upload could not be completed', code: 'invalid_media', traceId: operationId }, 422);
    const { coordinator } = setup(server, storage);
    await coordinator.start();
    expect(coordinator.getSnapshot().uncertainOperations).toBe(0);
    expect(coordinator.getSnapshot().error).toBeNull();
    expect(coordinator.getSnapshot().rows[0]).toMatchObject({ status: 'failed', session: { activity: server.sessions[0]!.activity } });
    expect(coordinator.getSnapshot().rows[0]!.error).toBeUndefined();
  });

  it('retains an expired unknown Create receipt without silently creating another import', async () => {
    const server = new Server();
    const storage = new MemoryStorage();
    storage.setItem(RECEIPT_KEY, JSON.stringify({ version: 1, maxParallelTransfers: 1, identities: [], commands: [{ kind: 'create', operationId: '00000000-0000-4000-8000-000000000099', createdAt: Date.now() - 8 * 86400000, body: { collectionId: null, files: [{ clientFileId: clientId, filename: 'same.jpg', size: 12, fingerprint }] } }] }));
    const { coordinator } = setup(server, storage);
    await coordinator.start();
    expect(coordinator.getSnapshot().error?.message).toMatch(/retention|review/i);
    expect(coordinator.getSnapshot().uncertainOperations).toBe(1);
    expect(server.creates).toHaveLength(0);
  });

  it('refuses any network write when a recovery receipt cannot be stored', async () => {
    const server = new Server();
    const coordinator = new UploadCoordinator({ api: server, storage: { getItem: () => null, setItem: () => { throw new Error('storage full'); } }, sendPart: server.put, hash: (blob, signal) => hashBlob(blob, { signal }) });
    await coordinator.start();
    await expect(coordinator.add([file()], null)).rejects.toThrow(/save|storage/i);
    expect(server.creates).toHaveLength(0);
  });

  it('replays a request lost before commit with the exact same UUID and body', async () => {
    const server = new Server();
    const original = server.create.bind(server);
    const attempts: { key: string; body: unknown }[] = [];
    server.create = async (body, key) => {
      attempts.push({ key, body: structuredClone(body) });
      if (attempts.length === 1) throw new TypeError('lost before commit');
      return original(body, key);
    };
    const { coordinator } = setup(server);
    await coordinator.start(); await coordinator.add([file()], 12);
    await settle(() => server.completions.length === 1);
    expect(attempts).toHaveLength(2);
    expect(attempts[1]).toEqual(attempts[0]);
    await coordinator.cancel(uploadId);
  });

  it('fingerprints before creation, assigns collection, sends bound parts and freezes an ordered Complete manifest', async () => {
    const { coordinator, server, storage } = setup();
    await coordinator.start();
    await coordinator.add([file()], 71);
    await settle(() => server.completions.length === 1);
    expect(server.creates[0]!.body).toMatchObject({ collectionId: 71, files: [{ fingerprint, filename: 'same.jpg', size: 12 }] });
    expect(server.completions[0]!.body).toEqual({ generation: 1, parts: [{ partNumber: 1, etag: 'opaque-1' }, { partNumber: 2, etag: 'opaque-2' }, { partNumber: 3, etag: 'opaque-3' }] });
    const persisted = JSON.stringify([...storage.data.values()]);
    expect(persisted).not.toContain('lastModified');
    expect(persisted).not.toContain('abcdefghijkl');
    await coordinator.cancel(uploadId);
  });

  it('does not reuse parts when reselected bytes differ despite identical name and size', async () => {
    const { coordinator, server } = setup();
    server.sessions = [session({ parts: [{ partNumber: 1, size: 4, sha256: partDigest('abcd'), state: 'confirmed', etag: 'original' }] })];
    await coordinator.start();
    await expect(coordinator.reselect(uploadId, new File(['XXXXXXXXXXXX'], 'same.jpg'))).rejects.toThrow(/match|different/i);
    expect(server.sessions[0]!.parts[0]!.etag).toBe('original');
    expect(server.completions).toHaveLength(0);
    expect(coordinator.getSnapshot().rows[0]!.status).toBe('error');
  });

  it('requires a proven original fingerprint even if an old session has matching filename and size', async () => {
    const { coordinator, server } = setup();
    const missingFingerprint = session();
    delete missingFingerprint.fingerprint;
    server.sessions = [missingFingerprint];
    await coordinator.start();
    await expect(coordinator.reselect(uploadId, file())).rejects.toThrow(/fingerprint|identity/i);
    expect(server.completions).toHaveLength(0);
  });

  it('resumes matching full content and skips only confirmed parts with the same digest and size', async () => {
    const { coordinator, server } = setup();
    server.sessions = [session({ parts: [{ partNumber: 1, size: 4, sha256: partDigest('abcd'), state: 'confirmed', etag: 'previous-etag' }] })];
    await coordinator.start();
    await coordinator.reselect(uploadId, file());
    await settle(() => server.completions.length === 1);
    expect(server.completions[0]!.body.parts[0]).toEqual({ partNumber: 1, etag: 'previous-etag' });
    await coordinator.cancel(uploadId);
  });

  it('resolves a lost Create response by its durable operation UUID without creating a second import', async () => {
    const server = new Server();
    const original = server.create.bind(server);
    server.create = async (body, key) => { await original(body, key); throw new TypeError('connection lost'); };
    const { coordinator } = setup(server);
    await coordinator.start();
    await coordinator.add([file()], null);
    await settle(() => server.completions.length === 1);
    expect(server.creates).toHaveLength(1);
    expect(coordinator.getSnapshot().rows).toHaveLength(1);
    await coordinator.cancel(uploadId);
  });

  it('resolves lost Complete response with the original UUID and immutable manifest', async () => {
    const server = new Server();
    const original = server.complete.bind(server);
    server.complete = async (id, body, key) => { await original(id, body, key); throw new TypeError('connection lost'); };
    const { coordinator } = setup(server);
    await coordinator.start();
    await coordinator.add([file()], null);
    await settle(() => coordinator.getSnapshot().rows[0]?.session.state === 'queued');
    expect(server.completions).toHaveLength(1);
    await coordinator.cancel(uploadId);
  });

  it('reconciles lost part acknowledgement before any resend', async () => {
    const server = new Server();
    let lost = false;
    const sends: number[] = [];
    const sender: PartSender = async (...args) => {
      sends.push(args[0].partNumber);
      const result = await server.put(...args);
      if (!lost) { lost = true; throw new TypeError('connection lost'); }
      return result;
    };
    const { coordinator } = setup(server, new MemoryStorage(), sender);
    await coordinator.start();
    await coordinator.add([file()], null);
    await settle(() => server.completions.length === 1);
    expect(sends).toEqual([1, 2, 3]);
    await coordinator.cancel(uploadId);
  });

  it('waits for Retry-After only when a busy part is still unconfirmed and reuses the same bytes', async () => {
    vi.useFakeTimers();
    const server = new Server();
    const get = vi.spyOn(server, 'get');
    const busy = new ApiError(new Response(null, { status: 503, headers: { 'Retry-After': '7' } }), { code: 'upload_busy' });
    const send = vi.fn(server.put).mockRejectedValueOnce(busy).mockRejectedValueOnce(busy)
      .mockImplementationOnce(async (...args) => { await server.put(...args); throw busy; });
    const { coordinator } = setup(server, new MemoryStorage(), send);
    await coordinator.start();
    await coordinator.add([file()], null);
    await vi.advanceTimersByTimeAsync(0);
    expect(get).toHaveBeenCalledWith(uploadId);
    await vi.advanceTimersByTimeAsync(6999);
    expect(send).toHaveBeenCalledTimes(1);
    await vi.advanceTimersByTimeAsync(7000);
    expect(send).toHaveBeenCalledTimes(2);
    await vi.advanceTimersByTimeAsync(1);
    expect(send.mock.calls.map(([binding]) => binding.partNumber)).toEqual([1, 1, 1, 2, 3]);
    expect(send.mock.calls[2]![0]).toBe(send.mock.calls[0]![0]);
    expect(send.mock.calls[2]![1]).toBe(send.mock.calls[0]![1]);
    expect(get).toHaveBeenCalledTimes(3);
    expect(server.completions).toHaveLength(1);
    await coordinator.cancel(uploadId);
  });

  it('aborts a busy part wait promptly without sending another request', async () => {
    vi.useFakeTimers();
    const server = new Server();
    const send = vi.fn(server.put).mockRejectedValue(new ApiError(new Response(null, { status: 503 }), { code: 'upload_busy' }));
    const { coordinator } = setup(server, new MemoryStorage(), send);
    await coordinator.start();
    await coordinator.add([file()], null);
    await vi.advanceTimersByTimeAsync(1000);
    expect(vi.getTimerCount()).toBe(1);
    await coordinator.cancel(uploadId);
    expect(vi.getTimerCount()).toBe(0);
    await vi.advanceTimersByTimeAsync(10_000);
    expect(send).toHaveBeenCalledOnce();
    expect(server.completions).toHaveLength(0);
    expect(coordinator.getSnapshot().rows).toHaveLength(0);
  });

  it.each([
    ['upload_busy', '5', 4],
    ['upload_busy', '3600', 1],
    ['storage_unavailable', '5', 2],
  ] as const)('bounds retries for %s with Retry-After %s', async (code, delay, attempts) => {
    vi.useFakeTimers();
    const server = new Server();
    const failure = new ApiError(new Response(null, { status: 503, headers: { 'Retry-After': delay } }), { code });
    const send = vi.fn(server.put).mockRejectedValue(failure);
    const { coordinator } = setup(server, new MemoryStorage(), send);
    await coordinator.start();
    await coordinator.add([file()], null);
    await vi.advanceTimersByTimeAsync(15_000);
    expect(send).toHaveBeenCalledTimes(attempts);
    expect(coordinator.getSnapshot().rows[0]).toMatchObject({ status: 'error', error: { code } });
    expect(server.completions).toHaveLength(0);
  });

  it('never sends different bytes over a server part binding', async () => {
    const { coordinator, server } = setup();
    server.sessions = [session({ parts: [{ partNumber: 1, size: 4, sha256: partDigest('WRNG'), state: 'bound' }] })];
    await coordinator.start();
    await coordinator.reselect(uploadId, file());
    await settle(() => coordinator.getSnapshot().rows[0]?.status === 'error');
    expect(server.sessions[0]!.parts).toHaveLength(1);
    expect(server.completions).toHaveLength(0);
  });

  it('cancels in-flight bytes, removes the row and never sends Complete after a late response', async () => {
    let aborted = false;
    const sender: PartSender = (_binding, _blob, signal) => new Promise((_resolve, reject) => signal.addEventListener('abort', () => { aborted = true; reject(new DOMException('Aborted', 'AbortError')); }));
    const { coordinator, server } = setup(new Server(), new MemoryStorage(), sender);
    await coordinator.start();
    await coordinator.add([file()], null);
    await settle(() => coordinator.getSnapshot().rows[0]?.status === 'uploading');
    await coordinator.cancel(uploadId);
    expect(aborted).toBe(true);
    expect(coordinator.getSnapshot().rows).toHaveLength(0);
    expect(server.completions).toHaveLength(0);
  });

  it('uses the server concurrency limit across files', async () => {
    const server = new Server();
    server.maxParallelTransfers = 1;
    let active = 0;
    let peak = 0;
    const sender: PartSender = async (...args) => {
      active++; peak = Math.max(peak, active);
      await new Promise((resolve) => setTimeout(resolve, 4));
      try { return await server.put(...args); } finally { active--; }
    };
    const { coordinator } = setup(server, new MemoryStorage(), sender);
    await coordinator.start();
    await coordinator.add([file(), file(), file()], null);
    await settle(() => server.completions.length === 3);
    expect(peak).toBe(1);
    for (const value of [...server.sessions]) await coordinator.cancel(value.id);
  });

  it('keeps polling unrelated processing work after a rejected new batch', async () => {
    vi.useFakeTimers();
    const { coordinator, server } = setup();
    server.sessions = [session({ state: 'processing' })];
    let reads = 0;
    const original = server.list.bind(server);
    server.list = async () => { reads++; return original(); };
    server.create = async () => { throw Object.assign(new Error('unsupported input'), { status: 422 }); };
    await coordinator.start();
    await expect(coordinator.add([file()], null)).rejects.toThrow('unsupported input');
    await vi.advanceTimersByTimeAsync(1000);
    expect(reads).toBe(2);
  });

  it('invalidates the library when publication removes a session from the current queue', async () => {
    const server = new Server();
    server.sessions = [session({ state: 'processing' })];
    let changes = 0;
    const coordinator = new UploadCoordinator({ api: server, storage: new MemoryStorage(), hash: (blob, signal) => hashBlob(blob, { signal }), sendPart: server.put, onLibraryChange: () => { changes++; } });
    await coordinator.start();
    server.sessions = [];
    await coordinator.refresh();
    expect(changes).toBe(1);
    expect(coordinator.getSnapshot().rows).toHaveLength(0);
  });

  it('stops polling for idle receiving and failed-only queues, restarts for processing, and drops ready rows', async () => {
    vi.useFakeTimers();
    const { coordinator, server } = setup();
    server.sessions = [session(), session({ id: '00000000-0000-4000-8000-000000000004', state: 'failed' })];
    let reads = 0;
    const original = server.list.bind(server);
    server.list = async () => { reads++; return original(); };
    await coordinator.start();
    await vi.advanceTimersByTimeAsync(10000);
    expect(reads).toBe(1);
    server.sessions[0]!.state = 'processing';
    await coordinator.refresh();
    await vi.advanceTimersByTimeAsync(1000);
    expect(reads).toBe(3);
    server.sessions = [];
    await vi.advanceTimersByTimeAsync(1000);
    expect(coordinator.getSnapshot().rows).toHaveLength(0);
    const finished = reads;
    await vi.advanceTimersByTimeAsync(10000);
    expect(reads).toBe(finished);
  });
});

class ImportServer extends Server {
  directory = new Map<number, NewCollection>([[42, { name: 'Parent', parentId: null }], [43, { name: 'abc', parentId: 42 }]]);
  nodes: { key: string; body: NewCollection }[] = [];
  async collections() { return [...this.directory.keys()].map((id) => ({ id })); }
  async createCollection(body: NewCollection, key: string): Promise<CollectionCommand> {
    this.nodes.push({ key, body: structuredClone(body) });
    const saved = this.receipts.get(key);
    if (saved) return structuredClone(saved.result) as CollectionCommand;
    const id = 100 + this.nodes.length;
    this.directory.set(id, body);
    const result = { operationId: key, resource: { id, name: body.name, parentId: body.parentId ?? null, itemCount: 0, version: 1 } };
    this.remember(key, result, 201);
    return result;
  }
}

function relativeFile(path: string, contents = text) {
  const file = new File([contents], path.split('/').at(-1)!, { type: 'image/jpeg' });
  return Object.defineProperties(file, { webkitRelativePath: { value: path }, path: { value: '/private/photos/' + path } });
}

function setupImport(server = new ImportServer(), storage = new MemoryStorage()) {
  const onLibraryChange = vi.fn();
  const coordinator = new UploadCoordinator({
    api: server, storage, onLibraryChange, hash: (blob, signal) => hashBlob(blob, { signal }),
    // Keep sessions receiving while the import submits the following batches.
    sendPart: () => new Promise(() => {}),
  });
  return { coordinator, server, storage, onLibraryChange };
}

describe('confirmed imports', () => {
  it.each([
    { kind: 'ordinary', count: 500, destination: null },
    { kind: 'ordinary', count: 501, destination: 42 },
    { kind: 'folder', count: 500, destination: 101 },
    { kind: 'folder', count: 501, destination: 101 },
  ])('submits $count files from a $kind selection in batches of at most 500', async ({ kind, count, destination }) => {
    const { coordinator, server } = setupImport();
    const files = Array.from({ length: count }, (_, i) =>
      kind === 'folder' ? relativeFile(`abc/${i}.jpg`) : new File([text], `${i}.jpg`));
    await coordinator.start();
    if (kind === 'folder') await coordinator.addFolder(previewFolder(files), null);
    else await coordinator.add(files, destination);
    expect(server.creates.map(({ body }) => body.files.length)).toEqual(count === 500 ? [500] : [500, 1]);
    for (const { body } of server.creates) expect(body.collectionId).toBe(destination);
    expect(server.sessions.map((session) => session.filename)).toEqual(files.map((file) => file.name));
    expect(new Set(server.sessions.map((session) => session.clientFileId)).size).toBe(count);
    expect(coordinator.getSnapshot().imports).toHaveLength(0);
    expect(coordinator.getSnapshot().rows).toHaveLength(count);
  });

  it('creates a new tree each time beside a same-named sibling and groups files by direct parent', async () => {
    const { coordinator, server } = setupImport();
    const files = ['abc/img1.jpg', 'abc/xyz/img3.jpg', 'abc/img2.jpg'].map((path) => relativeFile(path));
    await coordinator.start();
    for (let i = 0; i < 2; i++) await coordinator.addFolder(previewFolder(files), 42);
    expect(server.nodes.map(({ body }) => body)).toEqual([
      { name: 'abc', parentId: 42 }, { name: 'xyz', parentId: 101 },
      { name: 'abc', parentId: 42 }, { name: 'xyz', parentId: 103 },
    ]);
    expect(server.creates.map(({ body }) => [body.collectionId, body.files.map((file) => file.filename)])).toEqual([
      [101, ['img1.jpg', 'img2.jpg']], [102, ['img3.jpg']],
      [103, ['img1.jpg', 'img2.jpg']], [104, ['img3.jpg']],
    ]);
    expect(new Set([...server.nodes, ...server.creates].map(({ key }) => key)).size).toBe(8);
    expect(server.sessions).toHaveLength(6);
  });

  it('resolves lost collection and upload responses by operation ID, preserving parent IDs and content identities', async () => {
    const server = new ImportServer();
    const { coordinator, storage } = setup(server);
    const createNode = server.createCollection.bind(server);
    const createBatch = server.create.bind(server);
    const lookup = vi.spyOn(server, 'operation');
    const beforeDispatch: string[] = [];
    server.createCollection = async (body, key) => {
      beforeDispatch.push(storage.getItem(RECEIPT_KEY)!);
      const result = await createNode(body, key);
      if (body.name === '途中') throw new TypeError('lost collection response');
      return result;
    };
    server.create = async (body, key) => {
      beforeDispatch.push(storage.getItem(RECEIPT_KEY)!);
      const result = await createBatch(body, key);
      if (body.collectionId === 101) throw new TypeError('lost batch response');
      return result;
    };
    const files = [relativeFile('abc/same.jpg'), relativeFile('abc/途中/XYZ/same.jpg', 'different')];
    await coordinator.start();
    await coordinator.addFolder(previewFolder(files), null);
    expect(server.nodes.map(({ body }) => body)).toEqual([
      { name: 'abc', parentId: null }, { name: '途中', parentId: 101 }, { name: 'XYZ', parentId: 102 },
    ]);
    expect(lookup).toHaveBeenCalledWith(server.nodes[1]!.key);
    expect(lookup).toHaveBeenCalledWith(server.creates[0]!.key);
    expect(server.sessions.map(({ collectionId, filename, fingerprint }) => [collectionId, filename, fingerprint])).toEqual([
      [101, 'same.jpg', fingerprint], [103, 'same.jpg', createHash('sha256').update('different').digest('hex')],
    ]);
    expect(server.creates).toHaveLength(2);
    for (const [index, command] of [...server.nodes, ...server.creates].entries()) {
      const bytes = beforeDispatch[index]!;
      const saved = (JSON.parse(bytes) as UploadReceipts).imports?.[0]?.command;
      expect(saved).toMatchObject({ operationId: command.key, body: command.body });
      expect(bytes).not.toContain('/private/photos');
      expect(bytes).not.toContain(text);
    }
    expect(new ReceiptStore(storage).load().imports ?? []).toHaveLength(0);
    await settle(() => server.completions.length === 2);
    for (const session of [...server.sessions]) await coordinator.cancel(session.id);
  });

  it('cancels while creating a parent without submitting children or rolling back the parent', async () => {
    const { coordinator, server, storage } = setupImport();
    const create = server.createCollection.bind(server);
    let release!: () => void;
    const delayed = new Promise<void>((resolve) => { release = resolve; });
    server.createCollection = async (body, key) => {
      const result = await create(body, key);
      await delayed;
      return result;
    };
    await coordinator.start();
    const pending = coordinator.addFolder(previewFolder([relativeFile('abc/xyz/file.jpg')]), 42);
    await settle(() => server.nodes.length === 1);
    const cancel = coordinator.cancelImport(coordinator.getSnapshot().imports[0]!.id);
    release();
    await Promise.all([cancel, pending]);
    expect(server.nodes).toHaveLength(1);
    expect(server.directory.get(101)).toEqual({ name: 'abc', parentId: 42 });
    expect(server.creates).toHaveLength(0);
    expect(coordinator.getSnapshot().imports).toHaveLength(0);
    expect(new ReceiptStore(storage).load().imports ?? []).toHaveLength(0);
  });
});

async function reopenBetweenBatches() {
  const { coordinator, storage, server } = setupImport();
  const files = [relativeFile('abc/same.jpg'), relativeFile('abc/xyz/same.jpg', 'XXXXXXXXXXXX')];
  // Fail the write just after the first batch was accepted. The next request
  // must not be sent without its own saved command.
  const receipts = new ReceiptStore(storage);
  const save = vi.spyOn(storage, 'setItem').mockImplementation((key, bytes) => {
    const record = receipts.load().imports?.[0];
    if (record?.submittedFiles === 1 && !record.command) throw new Error('storage full');
    storage.data.set(key, bytes);
  });
  await coordinator.start();
  await coordinator.addFolder(previewFolder(files), null);
  expect(coordinator.getSnapshot().imports[0]?.error).toMatch(/storage full/);
  expect(server.creates).toHaveLength(1);
  save.mockRestore();
  const next = setupImport(server, storage);
  await next.coordinator.start();
  expect(next.coordinator.getSnapshot().imports).toMatchObject([{
    root: 'abc', submittedFiles: 1, totalFiles: 2, createdFolders: 2, totalFolders: 2, needsFiles: true,
  }]);
  expect(server.creates).toHaveLength(1);
  return { ...next, files, id: next.coordinator.getSnapshot().imports[0]!.id };
}

describe('import recovery', () => {
  it.each(['collection', 'create'])('does not replay a pending %s canceled in another tab', async kind => {
    const { coordinator, storage, server } = setupImport();
    const send = vi.spyOn(server, kind === 'collection' ? 'createCollection' : 'create').mockRejectedValue(new TypeError('offline'));
    await coordinator.start();
    await coordinator.addFolder(previewFolder([relativeFile('abc/photo.jpg')]), 42);
    const stale = setupImport(server, storage).coordinator;
    await coordinator.cancelImport(coordinator.getSnapshot().imports[0]!.id);
    send.mockRestore();
    await stale.start();
    expect(server.nodes).toHaveLength(kind === 'collection' ? 0 : 1);
    expect(server.creates).toHaveLength(0);
    expect(stale.getSnapshot().imports[0]?.error).toMatch(/reload/i);
    expect(new ReceiptStore(storage).load().imports).toHaveLength(0);
  });

  it('lets only one of two tabs submit the next batch from the same saved plan', async () => {
    const { coordinator, storage, server, files, id } = await reopenBetweenBatches();
    const second = setupImport(server, storage).coordinator;
    await second.start();
    vi.useFakeTimers({ toFake: ['Date'] });
    await Promise.all([coordinator.reselectImport(id, files), second.reselectImport(id, files)]);
    expect(server.creates).toHaveLength(2);
    expect(server.sessions).toHaveLength(2);
    expect(new ReceiptStore(storage).load().imports).toHaveLength(0);
  });

  it('prevents a stale tab from restoring or resubmitting a batch already accepted in another tab', async () => {
    const { coordinator, storage, server, files, id } = await reopenBetweenBatches();
    const stale = setupImport(server, storage).coordinator;
    await stale.start();
    await coordinator.reselectImport(id, files);
    expect(coordinator.getSnapshot().imports).toHaveLength(0);
    await stale.refresh();
    await stale.reselectImport(id, files);
    expect(stale.getSnapshot().imports[0]?.error).toMatch(/reload/i);
    expect(server.creates).toHaveLength(2);
    expect(server.sessions).toHaveLength(2);
    expect(new ReceiptStore(storage).load().imports).toHaveLength(0);
  });

  it.each(['collection', 'create'])('shows committed work when a paused %s command is canceled after a lost response', async (kind) => {
    const { coordinator, server, storage, onLibraryChange } = setupImport();
    const createNode = server.createCollection.bind(server);
    const createBatch = server.create.bind(server);
    server.createCollection = async (body, key) => {
      const result = await createNode(body, key);
      if (kind === 'collection') throw new TypeError('lost collection response');
      return result;
    };
    server.create = async (body, key) => {
      await createBatch(body, key);
      throw new TypeError('lost batch response');
    };
    vi.spyOn(server, 'operation').mockRejectedValueOnce(new TypeError('offline'));
    await coordinator.start();
    await coordinator.addFolder(previewFolder([relativeFile('abc/photo.jpg')]), null);
    const failed = coordinator.getSnapshot().imports[0]!;
    expect(failed).toMatchObject({ running: false, error: 'offline' });
    expect(coordinator.getSnapshot().rows).toHaveLength(0);
    onLibraryChange.mockClear();
    await coordinator.cancelImport(failed.id);
    expect(onLibraryChange).toHaveBeenCalledOnce();
    expect(coordinator.getSnapshot().imports).toHaveLength(0);
    expect(new ReceiptStore(storage).load().imports).toHaveLength(0);
    expect(server.nodes).toHaveLength(1);
    expect(server.creates).toHaveLength(kind === 'collection' ? 0 : 1);
    expect(coordinator.getSnapshot().rows.map(row => row.id)).toEqual(kind === 'collection' ? [] : [uploadId]);
  });

  it('does not restore a removed session when retrying a failed write of an accepted batch', async () => {
    const { coordinator, storage, server } = setupImport();
    const save = vi.spyOn(storage, 'setItem').mockImplementation((key, bytes) => {
      if ((JSON.parse(bytes) as UploadReceipts).identities.length) throw new Error('storage full');
      storage.data.set(key, bytes);
    });
    await coordinator.start();
    await coordinator.addFolder(previewFolder([relativeFile('abc/photo.jpg')]), null);
    const failed = coordinator.getSnapshot().imports[0]!;
    expect(failed.error).toMatch(/storage full/);
    const receipts = new ReceiptStore(storage);
    expect(receipts.load().imports?.[0]?.command?.operationId).toBe(server.creates[0]!.key);
    expect(server.sessions).toHaveLength(1);
    save.mockRestore();
    server.sessions = [];
    await coordinator.retryImport(failed.id);
    expect(server.creates).toHaveLength(1);
    expect(coordinator.getSnapshot().imports).toHaveLength(0);
    expect(coordinator.getSnapshot().rows).toHaveLength(0);
    expect(receipts.load().identities).toHaveLength(0);
  });

  it('checks a recovered collection still exists before creating its children', async () => {
    const { coordinator, server } = setupImport();
    const create = server.createCollection.bind(server);
    server.createCollection = async (body, key) => {
      await create(body, key);
      throw new TypeError('lost collection response');
    };
    vi.spyOn(server, 'operation').mockRejectedValueOnce(new TypeError('offline'));
    await coordinator.start();
    await coordinator.addFolder(previewFolder([relativeFile('abc/xyz/photo.jpg')]), 42);
    const failed = coordinator.getSnapshot().imports[0]!;
    expect(failed).toMatchObject({ error: 'offline', createdFolders: 0 });
    server.directory.delete(101);
    await coordinator.retryImport(failed.id);
    expect(coordinator.getSnapshot().imports[0]?.error).toMatch(/missing|deleted|no longer|unavailable/i);
    expect(server.nodes).toHaveLength(1);
    expect(server.creates).toHaveLength(0);
  });

  it('retries a partial import by resolving the last committed batch without creating more sessions', async () => {
    const { coordinator, server } = setupImport();
    const create = server.create.bind(server);
    server.create = async (body, key) => {
      const result = await create(body, key);
      if (body.collectionId === 102) throw new TypeError('connection lost');
      return result;
    };
    const lookup = vi.spyOn(server, 'operation').mockRejectedValueOnce(new TypeError('offline'));
    await coordinator.start();
    await coordinator.addFolder(previewFolder([relativeFile('abc/a.jpg'), relativeFile('abc/xyz/b.jpg')]), null);
    const failed = coordinator.getSnapshot().imports[0]!;
    expect(failed).toMatchObject({ submittedFiles: 1, totalFiles: 2, error: 'offline', needsFiles: false });
    await coordinator.retryImport(failed.id);
    expect(lookup).toHaveBeenLastCalledWith(server.creates[1]!.key);
    expect(coordinator.getSnapshot().imports).toHaveLength(0);
    expect(coordinator.getSnapshot().rows.map((row) => row.needsFile)).toEqual([false, false]);
    expect(server.nodes).toHaveLength(2);
    expect(server.creates).toHaveLength(2);
    expect(server.sessions).toHaveLength(2);
  });

  it('resumes only the remaining batch after reload and verifies the exact relative file by size and SHA-256', async () => {
    const { coordinator, server, files, id } = await reopenBetweenBatches();
    for (const contents of ['short', text]) {
      await coordinator.reselectImport(id, [files[0]!, relativeFile('abc/xyz/same.jpg', contents)]);
      expect(coordinator.getSnapshot().imports[0]?.error).toMatch(/match|different|original|changed/i);
      expect(server.creates).toHaveLength(1);
    }
    await coordinator.reselectImport(id, [...files].reverse());
    expect(server.nodes).toHaveLength(2);
    expect(server.creates.map(({ body }) => body.collectionId)).toEqual([101, 102]);
    expect(server.sessions.map(({ fingerprint }) => fingerprint)).toEqual([fingerprint, createHash('sha256').update('XXXXXXXXXXXX').digest('hex')]);
    expect(coordinator.getSnapshot().imports).toHaveLength(0);
    expect(coordinator.getSnapshot().rows.find((row) => row.id === uploadId)?.needsFile).toBe(true);
  });

  it('stops at a deleted destination despite a matching name, and keeps submitted sessions when canceled', async () => {
    const { coordinator, server, storage, files, id } = await reopenBetweenBatches();
    server.directory.delete(102);
    server.directory.set(999, { name: 'xyz', parentId: 101 });
    await coordinator.reselectImport(id, files);
    expect(coordinator.getSnapshot().imports[0]?.error).toMatch(/missing|deleted|no longer|unavailable/i);
    await coordinator.cancelImport(id);
    expect(coordinator.getSnapshot().imports).toHaveLength(0);
    expect(new ReceiptStore(storage).load().imports ?? []).toHaveLength(0);
    expect(server.creates).toHaveLength(1);
    expect(server.sessions).toMatchObject([{ collectionId: 101 }]);
    expect(server.nodes).toHaveLength(2);
  });

  it.each(['collection', 'create'])('replays an uncommitted %s request after reload with its original key and body', async (kind) => {
    const { coordinator, server, storage } = setupImport();
    const files = [relativeFile('abc/xyz/photo.jpg')];
    const createNode = server.createCollection.bind(server);
    const createBatch = server.create.bind(server);
    const attempts: { key: string; body: NewCollection | NewUploads }[] = [];
    let offline = true;
    function interrupt(body: NewCollection | NewUploads, key: string): never {
      attempts.push({ key, body: structuredClone(body) });
      throw new TypeError('no connection');
    }
    server.createCollection = async (body, key) => {
      if (offline && kind === 'collection' && body.name === 'xyz') interrupt(body, key);
      return createNode(body, key);
    };
    server.create = async (body, key) => {
      if (offline && kind === 'create') interrupt(body, key);
      return createBatch(body, key);
    };
    await coordinator.start();
    await coordinator.addFolder(previewFolder(files), 42);
    const failed = coordinator.getSnapshot().imports[0]!;
    expect(failed.error).toBeTruthy();
    expect(failed.createdFolders).toBe(kind === 'collection' ? 1 : 2);
    expect(failed.step).toBeTruthy();
    expect(attempts.length).toBeGreaterThan(0);
    offline = false;
    const next = setupImport(server, storage).coordinator;
    await next.start();
    const replay = kind === 'collection' ? server.nodes[1] : server.creates[0];
    for (const attempt of attempts) expect(replay).toEqual(attempt);
    if (kind === 'collection') await next.reselectImport(failed.id, files);
    expect(next.getSnapshot().imports).toHaveLength(0);
    expect(server.nodes).toHaveLength(2);
    expect(server.creates).toHaveLength(1);
    expect(server.sessions).toMatchObject([{ collectionId: 102 }]);
    expect(next.getSnapshot().rows).toMatchObject([{ id: server.sessions[0]!.id, needsFile: kind === 'create' }]);
  });

  it.each(['collection', 'create'])('never resends an uncertain %s past the six-day cutoff, even on manual retry', async (kind) => {
    vi.useFakeTimers({ toFake: ['Date'] });
    const { coordinator, server, storage } = setupImport();
    const create = vi.spyOn(server, kind === 'collection' ? 'createCollection' : 'create').mockRejectedValue(new TypeError('offline'));
    await coordinator.start();
    await coordinator.addFolder(previewFolder([relativeFile('abc/photo.jpg')]), 42);
    const id = coordinator.getSnapshot().imports[0]!.id;
    const pending = new ReceiptStore(storage).load().imports![0]!.command;
    expect(pending?.kind).toBe(kind);
    create.mockRestore();
    vi.setSystemTime(Date.now() + 6 * 86400000 + 1);
    const next = setupImport(server, storage).coordinator;
    await next.start();
    await next.retryImport(id);
    expect(next.getSnapshot().imports[0]?.error).toMatch(/retention|review|older/i);
    expect(new ReceiptStore(storage).load().imports![0]!.command).toEqual(pending);
    expect(server.nodes).toHaveLength(kind === 'collection' ? 0 : 1);
    expect(server.creates).toHaveLength(0);
  });

  it.each(['matching', 'partial', 'different batch', 'different ID', 'different size', 'different hash', 'different destination'])(
    'checks %s live sessions when the server no longer has the import operation', async (scenario) => {
      vi.useFakeTimers({ toFake: ['Date'] });
      const { coordinator, server, storage } = setupImport();
      const create = server.create.bind(server);
      server.create = async (body, key) => {
        await create(body, key);
        throw new TypeError('lost batch response');
      };
      vi.spyOn(server, 'operation').mockRejectedValueOnce(new TypeError('offline'));
      await coordinator.start();
      await coordinator.addFolder(previewFolder([relativeFile('abc/a.jpg'), relativeFile('abc/b.jpg')]), 42);
      const receipt = new ReceiptStore(storage);
      const pending = receipt.load().imports![0]!.command;
      expect(pending?.kind).toBe('create');
      vi.setSystemTime(Date.now() + 8 * 86400000);
      server.receipts.clear();
      const second = server.sessions[1]!;
      if (scenario === 'partial') server.sessions.pop();
      if (scenario === 'different batch') second.batchId = crypto.randomUUID();
      if (scenario === 'different ID') second.clientFileId = server.sessions[0]!.clientFileId;
      if (scenario === 'different size') second.size++;
      if (scenario === 'different hash') second.fingerprint = 'c'.repeat(64);
      if (scenario === 'different destination') second.collectionId = 43;
      const next = setupImport(server, storage).coordinator;
      await next.start();
      expect(server.creates).toHaveLength(1);
      expect(server.nodes).toHaveLength(1);
      if (scenario === 'partial' || scenario === 'matching') expect(pendingUploadCount(next.getSnapshot())).toBe(2);
      if (scenario === 'matching') {
        expect(next.getSnapshot().imports).toHaveLength(0);
        expect(receipt.load().imports).toHaveLength(0);
        expect(next.getSnapshot().rows.map(row => row.needsFile)).toEqual([true, true]);
      } else {
        expect(next.getSnapshot().imports[0]?.error).toMatch(/retention|review|older/i);
        expect(receipt.load().imports![0]!.command).toEqual(pending);
      }
    },
  );
});
