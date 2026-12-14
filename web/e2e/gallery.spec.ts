import { expect, test } from '@playwright/test';
import type { Schema } from '../src/api/client';

for (const view of ['Grid', 'List']) {
  test(`opening a collection and going Back restores page two of the ${view}`, async ({ page }) => {
    const results = '/library?photos=1&page=2';
    const collection = page.locator('a[data-collection-id="1"]');
    const opened: string[] = [];
    page.on('request', request => {
      if (request.method() === 'POST' && /\/(navigation-contexts|views)$/.test(request.url())) opened.push(request.url());
    });
    await page.goto(results);
    await page.getByRole('button', { name: `${view} view` }).click();
    await expect(page.locator('a[data-collection-id="2"]')).toHaveAccessibleDescription('1 item');
    await expect(collection).toHaveAccessibleDescription('2 items');
    await expect(collection.locator('.collection-cover-empty')).toBeVisible();
    await expect(collection).toHaveAttribute('href', '/library?photos=1&collectionId=1');
    // Item 1 and collection 1 are distinct results on the same page.
    await expect(page.locator('a[data-item-id="1"]')).toHaveCount(1);
    const offset = await collection.evaluate(link => {
      link.scrollIntoView({ block: 'center' });
      return window.scrollY;
    });
    expect(offset).toBeGreaterThan(0);
    await collection.click();
    await expect(page.getByRole('heading', { name: 'Collection 001' })).toBeVisible();
    await expect(page.locator('a[data-item-id]')).toHaveCount(2);
    expect(opened).toEqual([]);

    await page.locator('a[data-item-id="8"]').click();
    await expect(page.locator('.viewer-position')).toHaveText('1 / 2');
    await page.getByRole('link', { name: 'Next item' }).click();
    await expect(page).toHaveURL(/\/content\/7\?/);
    await expect(page.locator('.viewer-position')).toHaveText('2 / 2');
    await page.getByRole('link', { name: 'Back to results' }).click();
    await expect(page.locator('a[data-item-id="7"]')).toBeFocused();
    await page.goBack();
    await expect(page).toHaveURL(results);
    await expect(collection).toBeFocused();
    expect(await page.evaluate(() => window.scrollY)).toBe(offset);
  });
}

test('viewer arrows skip a collection between two standalone files', async ({ page }) => {
  await page.goto('/library?page=2');
  await page.locator('a[data-item-id="9"]').click();
  await expect(page.locator('.viewer-position')).toHaveText('314 / 320');
  await page.getByTestId('viewer-stage').press('ArrowRight');
  await expect(page).toHaveURL(/\/content\/6\?/);
  await expect(page.locator('.viewer-position')).toHaveText('315 / 320');
  await page.getByTestId('viewer-stage').press('ArrowLeft');
  await expect(page).toHaveURL(/\/content\/9\?/);
});

test('the Videos filter keeps a single matching collection and carries its Random seed inside', async ({ page }) => {
  await page.goto('/library?videos=1&sort=Random&seed=movie');
  await expect(page.getByText('1 result', { exact: true })).toBeVisible();
  const link = page.locator('.media-grid a');
  await expect(link).toHaveAccessibleName('Collection 002');
  await expect(link).toHaveAccessibleDescription('1 item');
  await link.click();
  await expect(page).toHaveURL('/library?videos=1&sort=Random&seed=movie&collectionId=2');
  await expect(page.locator('.media-grid a')).toHaveAttribute('data-item-id', '43');
});

test('tag searches and empty-query categories show individual files until cleared', async ({ page, request }) => {
  const created = await request.post('/api/v1/categories', {
    headers: { 'Idempotency-Key': crypto.randomUUID() }, data: { name: 'Every file', queryText: '' },
  });
  expect(created.status()).toBe(201);
  const { resource: category } = await created.json() as Schema<'CategoryCommand'>;
  try {
    await page.goto(`/library?categoryId=${category.id}&page=2`);
    const cards = page.locator('a[data-collection-id]');
    const files = page.locator('a[data-item-id]');
    await expect(page.getByText('324 items', { exact: true })).toBeVisible();
    await expect(files).toHaveCount(24);
    await expect(cards).toHaveCount(0);

    const clear = page.getByRole('button', { name: 'Clear search', exact: true });
    await clear.click();
    await expect(page).toHaveURL('/library');
    await expect(cards).toHaveCount(1);
    await page.getByRole('textbox', { name: 'Search by tags' }).fill('cat');
    await page.getByRole('button', { name: 'Search', exact: true }).click();
    await expect(files).toHaveCount(93);
    await expect(cards).toHaveCount(0);
    for (const id of [7, 8, 14, 43]) await expect(page.locator(`a[data-item-id="${id}"]`)).toHaveCount(1);
    await clear.click();
    await expect(page.getByText('322 results', { exact: true })).toBeVisible();
    await expect(cards).toHaveCount(1);
  } finally {
    const removed = await request.delete(`/api/v1/categories/${category.id}`, { headers: { 'If-Match': `"${category.version}"` } });
    expect(removed.ok()).toBe(true);
  }
});
