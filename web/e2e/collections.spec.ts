import { expect, test } from '@playwright/test';
import type { Schema } from '../src/api/client';

test('a nested collection keeps its link and direct files when its branch moves', async ({ page, request }) => {
  const name = `Trips/家-${crypto.randomUUID().slice(0, 8)}`;
  const from = 'Collection 349';
  const to = 'Collection 348';
  const parent = page.getByRole('combobox', { name: 'Parent collection' });
  const save = page.getByRole('button', { name: 'Save', exact: true });
  const dialog = page.getByRole('dialog');
  const search = page.getByRole('searchbox', { name: 'Search collections' });
  const subcollections = page.getByRole('region', { name: 'Subcollections' });
  const breadcrumbs = page.getByRole('navigation', { name: 'Collection path' });
  const destination = page.getByRole('combobox', { name: 'Collection', exact: true });
  const option = (label: string) => page.getByRole('option', { name: label, exact: true });

  await page.goto('/collections');
  await expect(page.getByRole('link', { name: from, exact: true })).toBeVisible();
  await page.getByRole('button', { name: 'New collection' }).click();
  await page.getByRole('textbox', { name: 'Name', exact: true }).fill(name);
  await parent.fill(from);
  await option(from).click();
  const created = page.waitForResponse(r => r.request().method() === 'POST' && r.url().endsWith('/api/v1/collections'));
  await save.click();
  const response = await created;
  expect(response.status()).toBe(201);
  const { resource: child } = await response.json() as Schema<'CollectionCommand'>;
  const itemURL = '/api/v1/items/7';
  const original = await (await request.get(itemURL)).json() as Schema<'Item'>;
  const ids = [child.id];
  try {
    await expect(dialog).toHaveCount(0);
    expect(child.parentId).toBe(349);
    await expect(page.getByRole('link', { name: new RegExp(name) })).toHaveCount(0);
    const nested = await request.post('/api/v1/collections', {
      headers: { 'Idempotency-Key': crypto.randomUUID() }, data: { name: 'Archive', parentId: child.id },
    });
    expect(nested.status()).toBe(201);
    ids.push((await nested.json() as Schema<'CollectionCommand'>).resource.id);
    await page.reload();
    await page.getByRole('link', { name: from, exact: true }).click();
    await expect(subcollections.getByRole('link')).toHaveCount(1);
    await expect(subcollections.locator('.collection-cover-empty')).toBeVisible();
    await subcollections.getByRole('link', { name, exact: true }).click();
    await expect(breadcrumbs.getByRole('link', { name: from })).toBeVisible();
    await expect(subcollections.getByRole('link', { name: 'Archive' })).toBeVisible();
    const originalLink = page.url();
    expect(new URL(originalLink).searchParams.get('collectionId')).toBe(String(child.id));

    await page.goto('/library?q=cat');
    await page.getByRole('button', { name: 'List view' }).click();
    const row = page.getByRole('row').filter({ has: page.locator('a[data-item-id="7"]') });
    await row.hover();
    await row.getByRole('button', { name: 'Edit media' }).click();
    await destination.fill(name);
    await option(`${from} › ${name}`).click();
    await save.click();
    await expect(dialog).toHaveCount(0);

    await page.goto('/collections');
    await search.fill(name);
    await expect(page.getByRole('link', { name: `${from} › ${name}` })).toBeVisible();
    await page.getByRole('button', { name: `Edit ${name}` }).click();
    await parent.click();
    await parent.fill('349');
    await expect(option(from)).toBeVisible();
    await expect(page.getByRole('option', { name: new RegExp(name) })).toHaveCount(0);
    await parent.fill(to);
    await option(to).click();
    await save.click();
    await expect(dialog).toHaveCount(0);
    await expect(page.getByRole('link', { name: `${to} › ${name}` })).toBeVisible();

    await page.goto('/uploads');
    await page.getByTestId('upload-input').setInputFiles({
      name: 'photo.jpg', mimeType: 'image/jpeg', buffer: Buffer.from('preview'),
    });
    await destination.fill(name);
    await option(`${to} › ${name}`).click();
    await expect(destination).toHaveValue(`${to} › ${name}`);
    await dialog.getByRole('button', { name: 'Cancel' }).click();

    await page.goto(originalLink);
    await expect(breadcrumbs.getByRole('link', { name: to })).toBeVisible();
    await expect(subcollections.getByRole('link', { name: 'Archive' })).toBeVisible();
    await expect(page.locator('a[data-item-id="7"]')).toBeVisible();
    await page.getByRole('textbox', { name: 'Search by tags' }).fill('cat');
    await page.getByRole('button', { name: 'Search', exact: true }).click();
    await expect(page).toHaveURL(url => url.searchParams.get('q') === 'cat' && url.searchParams.get('collectionId') === String(child.id));
    await expect(subcollections).toHaveCount(0);
    await expect(page.locator('a[data-item-id]')).toHaveCount(1);
  } finally {
    const current = await (await request.get(itemURL)).json() as Schema<'Item'>;
    if (current.collectionId === child.id) {
      const restore = await request.patch(itemURL, {
        headers: { 'If-Match': `"${current.version}"` },
        data: { collectionId: original.collectionId, tagIds: original.tags.map(tag => tag.id) },
      });
      expect(restore.ok()).toBe(true);
    }
    const directory = await (await request.get('/api/v1/collections')).json() as Schema<'Collection'>[];
    for (const id of ids.reverse()) {
      const version = directory.find(c => c.id === id)!.version;
      const removed = await request.delete(`/api/v1/collections/${id}`, { headers: { 'If-Match': `"${version}"` } });
      expect(removed.ok()).toBe(true);
    }
  }
});
