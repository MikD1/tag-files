// @vitest-environment node
import { describe, expect, it } from 'vitest';
import { nextImportCommand, planImport } from './import-plan';
import { ReceiptStore, RECEIPT_KEY } from './receipts';
import type { ImportReceipt, UploadReceipts } from './types';

describe('durable upload receipts', () => {
  it('keeps independent edits from two tabs when either one saves again', () => {
    let bytes: string | null = null;
    const storage = { getItem: () => bytes, setItem: (_key: string, value: string) => { bytes = value; } };
    const first = new ReceiptStore(storage), second = new ReceiptStore(storage);
    const a = first.load(), b = second.load();
    a.commands.push({ kind: 'cancel', operationId: crypto.randomUUID(), uploadId: crypto.randomUUID(), createdAt: 12344 });
    first.save(a);
    b.identities.push({ id: crypto.randomUUID(), clientFileId: crypto.randomUUID(), size: 12, fingerprint: 'a'.repeat(64) });
    second.save(b);
    expect(new ReceiptStore(storage).load()).toMatchObject({ commands: a.commands, identities: b.identities });
    a.commands = [];
    first.save(a);
    expect(new ReceiptStore(storage).load()).toMatchObject({ commands: [], identities: b.identities });
  });

  it('uses the same saved operation key for every future step in both tabs and rejects replaced or duplicate keys', () => {
    const file = new File(['X'], 'a.jpg');
    const { plan } = planImport({
      root: 'abc', folders: [{ name: 'abc', parent: null }], files: [{ file, folder: 0 }], skipped: 0,
    }, null, () => crypto.randomUUID());
    plan.batches[0]!.files[0]!.fingerprint = 'a'.repeat(64);
    let bytes: string | null = null;
    const storage = { getItem: () => bytes, setItem: (_key: string, value: string) => { bytes = value; } };
    const store = new ReceiptStore(storage);
    const value = { ...store.load(), imports: [plan] };
    for (const kind of ['collection', 'create']) {
      store.save(value);
      const resume = () => nextImportCommand(new ReceiptStore(storage).load().imports![0]!, crypto.randomUUID(), Date.now());
      const command = resume();
      expect(command.kind).toBe(kind);
      expect(resume().operationId).toBe(command.operationId);
      plan.command = { ...command, operationId: crypto.randomUUID() };
      expect(() => store.save(value)).toThrow(/invalid/i);
      plan.command = command;
      store.save(value);
      delete plan.command;
      plan.folders[0]!.id = 21;
    }
    plan.batches[0]!.operationId = plan.folders[0]!.operationId!;
    expect(() => store.save(value)).toThrow(/invalid/i);
  });

  it('refuses a future format without overwriting its bytes', () => {
    const original = JSON.stringify({ version: 2, commands: ['future-input'] });
    let value = original;
    const storage = { getItem: () => value, setItem: (_key: string, next: string) => { value = next; } };
    expect(() => new ReceiptStore(storage).load()).toThrow(/version|format/i);
    expect(value).toBe(original);
  });
  it('preserves an immutable operation body through reopen', () => {
    const memory = new Map<string, string>();
    const storage = { getItem: (key: string) => memory.get(key) ?? null, setItem: (key: string, value: string) => { memory.set(key, value); } };
    const store = new ReceiptStore(storage);
    const receipts = store.load();
    receipts.commands.push({ kind: 'complete', operationId: '00000000-0000-4000-8000-000000000001', createdAt: 12345, uploadId: '00000000-0000-4000-8000-000000000002', body: { generation: 3, parts: [{ partNumber: 1, etag: 'opaque-value' }] } });
    store.save(receipts);
    expect(memory.has(RECEIPT_KEY)).toBe(true);
    expect(new ReceiptStore(storage).load().commands).toEqual(receipts.commands);
  });
  it('refuses corrupt bindings and does not clear them', () => {
    const bytes = JSON.stringify({ version: 1, commands: [], identities: [{ id: 'wrong', clientFileId: 'wrong', size: 100, fingerprint: 'name-only' }], maxParallelTransfers: 2 });
    const storage = { getItem: () => bytes, setItem: () => { throw new Error('must not write'); } };
    expect(() => new ReceiptStore(storage).load()).toThrow(/receipt|invalid/i);
  });

  it('keeps existing commands alongside imports and rejects a changed destination or file binding', () => {
    const file = { clientFileId: crypto.randomUUID(), filename: 'same.jpg', size: 12, fingerprint: 'a'.repeat(64) };
    const plan: ImportReceipt = {
      id: crypto.randomUUID(), parentId: null, submittedFiles: 1,
      folders: [{ name: 'abc', parent: null, id: 21 }, { name: 'xyz', parent: 0, id: 22 }],
      batches: [{ folder: 1, files: [file] }],
      command: { kind: 'create', operationId: crypto.randomUUID(), createdAt: 12345, body: { collectionId: 22, files: [file] } },
    };
    const receipts: UploadReceipts = {
      version: 1, maxParallelTransfers: 2, identities: [],
      commands: [{ kind: 'cancel', operationId: crypto.randomUUID(), uploadId: crypto.randomUUID(), createdAt: 12344 }],
    };
    let bytes = JSON.stringify(receipts);
    const storage = { getItem: () => bytes, setItem: (_key: string, value: string) => { bytes = value; } };
    const store = new ReceiptStore(storage);
    store.save({ ...store.load(), imports: [plan] });
    expect(new ReceiptStore(storage).load()).toEqual({ ...receipts, imports: [plan] });
    for (const change of [
      { body: { collectionId: 21, files: [file] } },
      { body: { collectionId: 22, files: [{ ...file, fingerprint: 'b'.repeat(64) }] } },
      { operationId: receipts.commands[0]!.operationId },
    ]) {
      bytes = JSON.stringify({ ...receipts, imports: [{ ...plan, command: { ...plan.command, ...change } }] });
      const damaged = bytes;
      expect(() => store.load()).toThrow(/invalid/i);
      expect(bytes).toBe(damaged);
    }
  });
});
