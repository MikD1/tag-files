import { expect, test } from '@playwright/test';
import { copyFile, mkdir } from 'node:fs/promises';
import { join, resolve } from 'node:path';
import type { Schema } from '../../src/api/client';

test('folder uploads publish to separate direct collections using the normal worker', async ({ page, request }, info) => {
  const root = info.outputPath('abc');
  await mkdir(join(root, 'xyz'), { recursive: true });
  const image = resolve('../app/internal/media/testdata/quadrants.png');
  for (const name of ['img1.png', 'img2.png', 'xyz/img3.png']) await copyFile(image, join(root, name));
  const directory = async () => (await (await request.get('/api/v1/collections')).json()) as Schema<'Collection'>[];
  const before = new Set((await directory()).map(c => c.id));
  // Lose the first response after the real server commits. Recovery must
  // resolve this receipt before creating the first child.
  let lostKey: string | undefined;
  let resolved = false;
  await page.route('**/api/v1/collections', async route => {
    if (lostKey || route.request().method() !== 'POST') return route.continue();
    lostKey = route.request().headers()['idempotency-key'];
    const accepted = await route.fetch();
    expect(accepted.status()).toBe(201);
    await route.abort('connectionfailed');
  });
  const writes: Schema<'NewUploads'>[] = [];
  page.on('request', req => {
    if (lostKey && req.url().endsWith(`/api/v1/operations/${lostKey}`)) resolved = true;
    if (req.method() === 'POST' && req.url().endsWith('/api/v1/upload-sessions')) writes.push(req.postDataJSON());
  });
  await page.goto('/uploads');
  await page.getByTestId('upload-folder-input').setInputFiles(root);
  await page.getByRole('dialog', { name: 'Upload folder' }).getByRole('button', { name: 'Upload', exact: true }).click();
  const added = async () => (await directory()).filter(c => !before.has(c.id));
  await expect.poll(async () => (await added()).map(c => [c.name, c.itemCount]), { timeout: 60_000 })
    .toEqual([['abc', 2], ['xyz', 1]]);
  const collections = await added();
  expect(collections[0]!.parentId).toBeNull();
  expect(collections[1]!.parentId).toBe(collections[0]!.id);
  expect(writes).toHaveLength(2);
  expect(resolved).toBe(true);
  await expect(page.getByTestId('upload-total')).toHaveText('0');
  await page.getByRole('link', { name: 'Collections', exact: true }).click();
  await page.getByRole('link', { name: 'abc', exact: true }).click();
  await expect(page.locator('a[data-item-id]')).toHaveCount(2);
  await page.getByRole('link', { name: 'xyz', exact: true }).click();
  await expect(page.locator('a[data-item-id]')).toHaveCount(1);

  // The restart probe uses the same disposable library. Remove only this test's
  // new items and collections, preserving its independent upload count.
  for (const collection of collections.reverse()) {
    const path = `/api/v1/collections/${collection.id}`;
    const detail = await (await request.get(path)).json() as Schema<'CollectionDetail'>;
    const names = writes.find(w => w.collectionId === collection.id)!.files.map(f => f.filename).sort();
    expect(names).toEqual(collection.name === 'xyz' ? ['img3.png'] : ['img1.png', 'img2.png']);
    for (const item of detail.members.items) {
      expect((await request.delete(`/api/v1/items/${item.id}`, { headers: { 'If-Match': `"${item.version}"` } })).ok()).toBe(true);
    }
    expect((await request.delete(path, { headers: { 'If-Match': `"${collection.version}"` } })).ok()).toBe(true);
  }
});
