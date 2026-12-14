import { expect, test, type APIRequestContext } from '@playwright/test';
import type { Schema } from '../src/api/client';

test.use({ locale: 'en-US', timezoneId: 'Asia/Kathmandu' });

async function recordView(request: APIRequestContext, id: number) {
  const response = await request.post(`/api/v1/items/${id}/views`, {
    data: { eventId: crypto.randomUUID() },
  });
  expect(response.ok()).toBe(true);
  return await response.json() as Schema<'Item'>;
}

test('History shows each last view in local time and preserves viewer order across a revisit', async ({ page, request }) => {
  const photo = await recordView(request, 71);
  const video = await recordView(request, 43);
  await page.clock.install();
  await page.goto('/library');
  const history = page.getByRole('link', { name: 'History', exact: true });
  await history.click();
  await expect(page).toHaveURL(/\/history$/);
  const previews = page.locator('main a[data-item-id]');
  const photoPreview = page.locator(`a[data-item-id="${photo.id}"]`);
  await expect(previews.nth(0)).toHaveAttribute('data-item-id', String(video.id));
  await expect(previews.nth(1)).toHaveAttribute('data-item-id', String(photo.id));
  expect(await photoPreview.boundingBox()).toMatchObject({ width: 112, height: 80 });
  const photoTime = page.getByRole('row').filter({ has: photoPreview }).locator('time');
  const localTime = await page.evaluate(utc => new Intl.DateTimeFormat('en-US', {
    timeZone: 'Asia/Kathmandu', dateStyle: 'medium', timeStyle: 'short',
  }).format(new Date(utc)), photo.lastViewAt!);
  await expect(photoTime).toHaveText(localTime);
  await expect(photoTime).toHaveAttribute('datetime', photo.lastViewAt!);

  const back = page.getByRole('link', { name: 'Back to results' });
  await photoPreview.click();
  await expect(page.getByRole('button', { name: 'Enter fullscreen' })).toBeVisible();
  await expect(history).toHaveAttribute('aria-current', 'page');
  await back.click();
  await expect(previews.nth(1)).toHaveAttribute('data-item-id', String(photo.id));

  await photoPreview.click();
  await expect(page.getByRole('button', { name: 'Enter fullscreen' })).toBeVisible();
  const recorded = page.waitForResponse(response =>
    response.request().method() === 'POST' && response.url().endsWith(`/items/${photo.id}/views`));
  await page.clock.fastForward(3100);
  const response = await recorded;
  expect(response.ok()).toBe(true);
  const revisited = await response.json() as Schema<'Item'>;
  expect(revisited.viewCount).toBe(photo.viewCount + 1);
  expect(revisited.lastViewAt).not.toBe(photo.lastViewAt);
  const previous = page.getByRole('link', { name: 'Previous item' });
  await previous.click();
  await expect(page.getByTestId('viewer-video')).toBeVisible();
  await expect(page.getByRole('link', { name: 'Next item' })).toHaveAttribute('href', new RegExp(`/content/${photo.id}\\?`));
  await back.click();
  await expect(page).toHaveURL(/\/history$/);
  await expect(previews.first()).toHaveAttribute('data-item-id', String(photo.id));
  await expect(previews.nth(1)).toHaveAttribute('data-item-id', String(video.id));
  await expect(photoPreview).toHaveCount(1);
  await expect(photoTime).toHaveAttribute('datetime', revisited.lastViewAt!);

  await page.setViewportSize({ width: 390, height: 844 });
  const results = page.getByRole('table', { name: 'Viewing history' });
  await expect.poll(() => results.evaluate(table => {
    const container = table.parentElement!;
    return container.scrollWidth - container.clientWidth;
  })).toBeLessThanOrEqual(1);
});

test('History keeps the visible rows and scroll position when a background upload finishes', async ({ page, request }) => {
  const photo = await recordView(request, 76);
  const items = Array.from({ length: 25 }, (_, i) => ({ ...photo, id: i + 1 }));
  const session: Schema<'UploadSession'> = {
    id: crypto.randomUUID(), batchId: crypto.randomUUID(), clientFileId: crypto.randomUUID(),
    filename: 'sample.mp4', state: 'processing', size: 12, partSize: 32 * 1024 ** 2, partCount: 1,
    parts: [], generation: 1,
  };
  let finished = false;
  await page.route('**/api/v1/upload-batches', route => route.fulfill({
    json: finished ? [] : [{ id: session.batchId, sessions: [session] }],
  }));
  await page.route('**/api/v1/history?*', route => {
    // Keep any background refresh pending so a fast response cannot hide a cleared table.
    if (finished) return;
    return route.fulfill({ json: { items, totalItems: items.length, page: 1, totalPages: 1, pageSize: 300 } });
  });
  await page.goto('/history');
  const pending = page.getByLabel('1 pending uploads');
  await expect(pending).toBeVisible();
  const previews = page.locator('main a[data-item-id]');
  await expect(previews).toHaveCount(items.length);
  await previews.last().scrollIntoViewIfNeeded();
  const position = await page.evaluate(() => window.scrollY);
  expect(position).toBeGreaterThan(0);

  finished = true;
  await expect(pending).toHaveCount(0);
  await expect(previews.last()).toBeInViewport();
  expect(await page.evaluate(() => window.scrollY)).toBe(position);
});

test('opening a History preview URL in a new tab keeps arrows and a return to History', async ({ page, context, request }) => {
  const photo = await recordView(request, 72);
  const newest = await recordView(request, 73);
  await page.goto('/history');
  const preview = page.locator(`a[data-item-id="${newest.id}"]`);
  const url = await preview.evaluate(link => (link as HTMLAnchorElement).href);
  const newTab = await context.newPage();
  await newTab.goto(url);
  await expect(newTab.getByRole('link', { name: 'Next item' })).toHaveAttribute('href', new RegExp(`/content/${photo.id}\\?`));
  await newTab.getByRole('link', { name: 'Back to results' }).click();
  await expect(newTab).toHaveURL(/\/history$/);
  await expect(page).toHaveURL(/\/history$/);
});

test('a new tab keeps the displayed History page when another view has reordered it', async ({ page, context, request }) => {
  const older = await recordView(request, 74);
  const newer = await recordView(request, 75);
  // Exercise the large-page link with the same small shared media fixture.
  await page.route('**/api/v1/history?*', async route => {
    const response = await route.fetch();
    const data = await response.json() as Schema<'ItemPage'>;
    await route.fulfill({ response, json: { ...data, totalItems: 20_001, totalPages: 67 } });
  });
  await page.goto('/history');
  const preview = page.locator(`a[data-item-id="${newer.id}"]`);
  const url = await preview.evaluate(link => (link as HTMLAnchorElement).href);
  await recordView(request, older.id);
  const newTab = await context.newPage();
  await newTab.goto(url);
  await expect(newTab.getByRole('link', { name: 'Next item' })).toHaveAttribute('href', new RegExp(`/content/${older.id}\\?`));
});
