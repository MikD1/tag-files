import { expect, test, type Page } from '@playwright/test';
import { mkdir, writeFile } from 'node:fs/promises';
import { join } from 'node:path';
import type { Schema } from '../src/api/client';

async function chooseFromMenu(page: Page, name: 'Choose folder' | 'Choose files') {
  const menu = page.getByRole('button', { name: 'More upload options' });
  await menu.focus();
  await menu.press('Enter');
  await expect(page.getByRole('menuitem', { name: 'Choose files' })).toBeFocused();
  if (name === 'Choose folder') await page.keyboard.press('ArrowDown');
  await expect(page.getByRole('menuitem', { name })).toBeFocused();
  const chooser = page.waitForEvent('filechooser');
  await page.keyboard.press('Enter');
  return chooser;
}

test('folder preview, cancellation, reload and repeated names under a chosen parent', async ({ page, request }, info) => {
  const root = info.outputPath('abc');
  await mkdir(join(root, '夏', 'xyz'), { recursive: true });
  await mkdir(join(root, 'notes'));
  await writeFile(join(root, 'one.jpg'), 'first');
  await writeFile(join(root, '夏', 'xyz', 'one.jpg'), 'second');
  await writeFile(join(root, 'notes', 'memo.txt'), 'skip');
  const dir = '/api/v1/collections';
  const directory = async () => (await (await request.get(dir)).json()) as Schema<'Collection'>[];
  const existing = await request.post(dir, {
    headers: { 'Idempotency-Key': crypto.randomUUID() }, data: { name: 'abc', parentId: 349 },
  });
  expect(existing.status()).toBe(201);
  const original = (await existing.json() as Schema<'CollectionCommand'>).resource;
  const batches: Schema<'NewUploads'>[] = [];
  const created: Schema<'NewCollection'>[] = [];
  page.on('request', req => {
    if (req.method() === 'POST' && req.url().endsWith(dir)) created.push(req.postDataJSON());
  });
  // This fixture has production collection handlers but no object store.
  await page.route('**/api/v1/upload-batches', route => route.fulfill({ json: [] }));
  await page.route('**/api/v1/upload-sessions', route => {
    const body = route.request().postDataJSON() as Schema<'NewUploads'>;
    batches.push(body);
    const batchId = crypto.randomUUID();
    const sessions = body.files.map(file => ({
      ...file, batchId, id: crypto.randomUUID(), generation: 1, parts: [], state: 'queued',
      partSize: 32 * 1024 ** 2, partCount: 1, collectionId: body.collectionId ?? null,
    } satisfies Schema<'UploadSession'>));
    return route.fulfill({ status: 201, json: {
      sessions, batchId, operationId: route.request().headers()['idempotency-key']!,
      maxParallelTransfers: 2, maxFileSize: 20 * 1024 ** 3,
    } satisfies Schema<'UploadsCreated'> });
  });
  try {
    await page.goto('/uploads');
    const dialog = page.getByRole('dialog', { name: 'Upload folder' });
    const warn = dialog.getByText(/a separate tree/i);
    const choose = async () => {
      const picker = await chooseFromMenu(page, 'Choose folder');
      await picker.setFiles(root);
      await expect(dialog).toContainText('abc');
      await expect(dialog).toContainText('2 files · 3 collections · 1 skipped');
      await expect(warn).toHaveCount(0);
      await dialog.getByRole('combobox', { name: 'Parent collection' }).fill('349');
      await page.getByRole('option', { name: 'Collection 349', exact: true }).click();
      await expect(warn).toBeVisible();
    };
    await choose();
    await dialog.getByRole('button', { name: 'Cancel' }).click();
    await expect(dialog).toHaveCount(0);
    expect(created).toHaveLength(0);
    expect(batches).toHaveLength(0);
    await choose();
    // Interrupt a confirmed import after the first child is committed. A
    // fresh coordinator has to recover its ID before accepting local files.
    await page.route('**/api/v1/collections', async route => {
      if (route.request().method() !== 'POST' || route.request().postDataJSON().name !== '夏') return route.continue();
      expect((await route.fetch()).status()).toBe(201);
      await route.abort('connectionfailed');
    });
    await page.route('**/api/v1/operations/*', route => route.abort('failed'), { times: 1 });
    await dialog.getByRole('button', { name: 'Upload', exact: true }).click();
    const progress = page.getByTestId('upload-import');
    await expect(progress.getByRole('button', { name: 'Retry import' })).toBeVisible();
    await expect(progress).toContainText('1 of 3 collections created');
    expect(batches).toHaveLength(0);
    await page.reload();
    await expect(progress).toContainText('2 of 3 collections created');
    const resume = page.waitForEvent('filechooser');
    await progress.getByRole('button', { name: 'Choose original folder' }).click();
    await (await resume).setFiles(root);
    await expect.poll(() => batches.length).toBe(2);
    await expect(progress).toHaveCount(0);
    const rows = await directory();
    const roots = rows.filter(c => c.parentId === 349 && c.name === 'abc');
    expect(roots).toHaveLength(2);
    const added = roots.find(c => c.id !== original.id)!;
    const middle = rows.find(c => c.parentId === added.id && c.name === '夏')!;
    const leaf = rows.find(c => c.parentId === middle.id && c.name === 'xyz')!;
    expect(created).toEqual([
      { name: 'abc', parentId: 349 }, { name: '夏', parentId: added.id }, { name: 'xyz', parentId: middle.id },
    ]);
    for (const [id, size] of [[added.id, 5], [leaf.id, 6]]) {
      const batch = batches.find(b => b.collectionId === id);
      expect(batch?.files).toEqual([expect.objectContaining({ filename: 'one.jpg', size })]);
    }
  } finally {
    const rows = await directory();
    const owned = new Set([original.id]);
    for (const c of rows.sort((a, b) => a.id - b.id)) {
      if ((c.id > original.id && c.parentId === 349 && c.name === 'abc') ||
          (c.parentId !== null && owned.has(c.parentId))) owned.add(c.id);
    }
    for (const c of rows.reverse().filter(c => owned.has(c.id))) {
      expect((await request.delete(`${dir}/${c.id}`, { headers: { 'If-Match': `"${c.version}"` } })).ok()).toBe(true);
    }
  }
});

test('both file actions work and a resumed transfer verifies the original bytes', async ({ page }) => {
  const file = { name: 'photo.jpg', mimeType: 'image/jpeg', buffer: Buffer.from('abc') };
  let session: Schema<'UploadSession'> | undefined;
  let creates = 0, parts = 0;
  let resume = false;
  await page.route('**/api/v1/upload-batches', route => route.fulfill({
    json: session ? [{ id: session.batchId, sessions: [session] }] : [],
  }));
  await page.route('**/api/v1/upload-sessions', route => {
    creates++;
    const input = (route.request().postDataJSON() as Schema<'NewUploads'>).files[0]!;
    session = {
      ...input, id: crypto.randomUUID(), batchId: crypto.randomUUID(), state: 'receiving', generation: 1,
      partSize: 32 * 1024 ** 2, partCount: 1, parts: [],
    };
    return route.fulfill({ status: 201, json: {
      operationId: route.request().headers()['idempotency-key']!, batchId: session.batchId,
      sessions: [session], maxParallelTransfers: 2, maxFileSize: 20 * 1024 ** 3,
    } satisfies Schema<'UploadsCreated'> });
  });
  await page.route('**/api/v1/upload-sessions/*', route => route.fulfill({ json: { uploadId: session!.id, state: 'pending', session } }));
  await page.route('**/api/v1/upload-sessions/*/parts/1', route => {
    if (!resume) return route.abort('failed');
    parts++;
    return route.fulfill({ json: {
      partNumber: 1, size: 3, sha256: route.request().headers()['x-part-sha256'], state: 'confirmed', etag: 'etag',
    } });
  });
  await page.route('**/api/v1/upload-sessions/*/complete', route => {
    const uploadId = session!.id;
    session = undefined;
    return route.fulfill({ json: { uploadId, state: 'ready', itemId: 1 } });
  });
  await page.goto('/uploads');
  await (await chooseFromMenu(page, 'Choose files')).setFiles(file);
  await page.getByRole('dialog').getByRole('button', { name: 'Cancel' }).click();
  expect(creates).toBe(0);
  const chooser = page.waitForEvent('filechooser');
  await page.getByRole('button', { name: 'Add media', exact: true }).click();
  await (await chooser).setFiles(file);
  await page.getByRole('button', { name: 'Upload', exact: true }).click();
  await expect(page.getByTestId('upload-job')).toHaveAttribute('data-status', 'error');
  await page.reload();
  resume = true;
  const row = page.getByTestId('upload-job');
  const original = page.getByLabel('Choose original file', { exact: true });
  await row.getByRole('button', { name: 'Choose file' }).click();
  await original.setInputFiles({ ...file, buffer: Buffer.from('xyz') });
  await expect(page.getByText(/different content/).first()).toBeVisible();
  expect(parts).toBe(0);
  await row.getByRole('button', { name: 'Choose file' }).click();
  await original.setInputFiles(file);
  await expect(row).toHaveCount(0);
  expect(creates).toBe(1);
  expect(parts).toBe(1);
});
