import { expect, test, type APIRequestContext, type Page, type Route } from '@playwright/test';
import type { Schema } from '../src/api/client';

async function item(request: APIRequestContext, id: number) {
  const response = await request.get(`/api/v1/items/${id}`);
  expect(response.ok()).toBe(true);
  return await response.json() as Schema<'Item'>;
}

async function openSequence(page: Page, request: APIRequestContext, ids: number[]) {
  const response = await request.post('/api/v1/navigation-contexts', {
    headers: { 'Idempotency-Key': crypto.randomUUID() },
    data: { origin: '/library', orderedIds: ids },
  });
  expect(response.status()).toBe(201);
  const { contextId } = await response.json() as Schema<'NavigationCreated'>;
  await page.goto(`/content/${ids[0]}?context=${contextId}`);
  await expect(page.getByRole('link', { name: 'Next item' })).toBeVisible();
}

async function expectPhoto(page: Page, photo: Schema<'Item'>) {
  const image = page.getByTestId('viewer-image');
  await expect(image).toBeVisible();
  await expect(image).toHaveAttribute('src', photo.contentUrl!);
  await expect.poll(() => image.evaluate(node => (node as HTMLImageElement).naturalWidth)).toBeGreaterThan(0);
}

function views(count: number) { return `${count} ${count === 1 ? 'view' : 'views'}`; }

async function holdPhoto(page: Page, photo: Schema<'Item'>) {
  let capture!: (route: Route) => void;
  const pending = new Promise<Route>(resolve => { capture = resolve; });
  await page.route(photo.contentUrl!, capture, { times: 1 });
  return { pending };
}

async function releasePhoto(route: Route) {
  await route.continue();
  const response = await route.request().response();
  await response?.finished();
}

test('the previous photo and its count stay visible until the next image arrives', async ({ page, request }) => {
  const first = await item(request, 11);
  const next = await item(request, 12);
  await page.clock.install();
  await openSequence(page, request, [first.id, next.id]);
  await expectPhoto(page, first);
  await page.clock.fastForward(3100);
  await expect(page.getByText(views(first.viewCount + 1), { exact: true })).toBeVisible();

  const { pending } = await holdPhoto(page, next);
  await page.getByRole('link', { name: 'Next item' }).click();
  const route = await pending;
  await page.clock.fastForward(3500);
  await expectPhoto(page, first);
  await expect(page.getByText(views(first.viewCount + 1), { exact: true })).toBeVisible();
  expect((await item(request, next.id)).viewCount).toBe(next.viewCount);

  await releasePhoto(route);
  await expectPhoto(page, next);
  await expect(page.getByText(views(next.viewCount), { exact: true })).toBeVisible();
  await page.clock.fastForward(3100);
  await expect(page.getByText(views(next.viewCount + 1), { exact: true })).toBeVisible();
  expect((await item(request, next.id)).viewCount).toBe(next.viewCount + 1);
});

test('superseded photo requests cannot replace the current photo after Next or browser Back', async ({ page, request }) => {
  const first = await item(request, 21);
  const slow = await item(request, 22);
  const last = await item(request, 23);
  const canceledPhoto = await item(request, 24);
  await openSequence(page, request, [first.id, slow.id, last.id, canceledPhoto.id]);
  await expectPhoto(page, first);
  const next = page.getByRole('link', { name: 'Next item' });
  const held = await holdPhoto(page, slow);
  await next.click();
  const skipped = await held.pending;
  await expect(next).toHaveAttribute('href', /\/content\/23\?/);
  await next.click();
  await expectPhoto(page, last);
  await releasePhoto(skipped);
  await expectPhoto(page, last);

  const returning = await holdPhoto(page, canceledPhoto);
  await next.click();
  const canceled = await returning.pending;
  await page.goBack();
  await expect(page).toHaveURL(/\/content\/23\?/);
  await releasePhoto(canceled);
  await expectPhoto(page, last);
  expect((await item(request, slow.id)).viewCount).toBe(slow.viewCount);
  expect((await item(request, canceledPhoto.id)).viewCount).toBe(canceledPhoto.viewCount);
});

test('a failed photo can be retried in the same navigation context', async ({ page, request }) => {
  const next = await item(request, 32);
  await openSequence(page, request, [31, next.id]);
  await page.route(next.contentUrl!, route => route.fulfill({
    contentType: 'image/png', headers: { 'Cache-Control': 'no-store' }, body: 'invalid PNG',
  }), { times: 1 });
  await page.getByRole('button', { name: 'Enter fullscreen' }).click();
  const stage = page.getByTestId('viewer-stage');
  await expect(stage).toBeFocused();
  await page.keyboard.press('ArrowRight');
  await expect(page.getByText('Media is unavailable.')).toBeVisible();
  await page.getByRole('button', { name: 'Exit fullscreen' }).click();
  await expect(stage).toBeFocused();
  await page.getByRole('button', { name: 'Try again' }).click();
  await expectPhoto(page, next);
  await expect(page.getByRole('link', { name: 'Previous item' })).toHaveAttribute('href', /\/content\/31\?/);
});

test('returning to the still-visible photo keeps its zoom and single opening', async ({ page, request }) => {
  const first = await item(request, 34);
  const slow = await item(request, 35);
  await page.clock.install();
  await openSequence(page, request, [first.id, slow.id]);
  await expectPhoto(page, first);
  await page.clock.fastForward(3100);
  const count = page.getByText(views(first.viewCount + 1), { exact: true });
  await expect(count).toBeVisible();
  await page.getByRole('button', { name: 'Image tools' }).click();
  await page.getByRole('button', { name: 'Zoom in' }).click();

  const held = await holdPhoto(page, slow);
  await page.getByRole('link', { name: 'Next item' }).click();
  const loading = await held.pending;
  await page.getByRole('link', { name: 'Previous item' }).click();
  await expect(page).toHaveURL(/\/content\/34\?/);
  await releasePhoto(loading);
  await expectPhoto(page, first);
  await expect(page.getByTestId('viewer-image')).toHaveCSS('transform', 'matrix(1.25, 0, 0, 1.25, 0, 0)');
  await page.clock.fastForward(3500);
  await expect(count).toBeVisible();
  expect((await item(request, first.id)).viewCount).toBe(first.viewCount + 1);
  expect((await item(request, slow.id)).viewCount).toBe(slow.viewCount);
});

test('fullscreen follows the current photo through both arrows, Escape and a video', async ({ page, request }) => {
  const first = await item(request, 41);
  const second = await item(request, 42);
  const video = await item(request, 43);
  await openSequence(page, request, [first.id, second.id, video.id]);
  const enter = page.getByRole('button', { name: 'Enter fullscreen' });
  const fullscreen = () => page.evaluate(() => document.fullscreenElement?.contains(
    document.querySelector('[data-testid="viewer-image"]')) ?? false);
  async function enterFullscreen() {
    await enter.click();
    await expect.poll(fullscreen).toBe(true);
    await expect(page.getByTestId('viewer-stage')).toBeFocused();
  }
  await enterFullscreen();
  await page.keyboard.press('ArrowRight');
  await expectPhoto(page, second);
  await expect.poll(fullscreen).toBe(true);
  await page.keyboard.press('Escape');
  await expect.poll(fullscreen).toBe(false);
  await expectPhoto(page, second);
  await expect(enter).toBeFocused();
  await enterFullscreen();
  await page.keyboard.press('ArrowLeft');
  await expectPhoto(page, first);
  await expect.poll(fullscreen).toBe(true);
  await page.getByRole('button', { name: 'Exit fullscreen' }).click();
  await expect.poll(fullscreen).toBe(false);

  await enterFullscreen();
  await page.keyboard.press('ArrowRight');
  await expectPhoto(page, second);
  await expect(page.getByRole('link', { name: 'Next item', includeHidden: true })).toHaveAttribute('href', /\/content\/43\?/);
  await page.keyboard.press('ArrowRight');
  const player = page.getByTestId('viewer-video');
  await expect(player).toBeVisible();
  await expect(player).toHaveJSProperty('controls', true);
  await expect.poll(() => page.evaluate(() => document.fullscreenElement === null)).toBe(true);
  await expect(player).toBeFocused();
  await expect(page.getByText(views(video.viewCount), { exact: true })).toBeVisible();
});

test('a directly opened video receives the first seek keys and hands keyboard control to the editor', async ({ page, request }) => {
  const video = await item(request, 43);
  await page.goto(`/content/${video.id}`);
  const player = page.getByTestId('viewer-video');
  await expect(player).toBeFocused();
  await expect.poll(() => player.evaluate((node: HTMLVideoElement) => node.seekable.length)).toBeGreaterThan(0);

  // Freeze the playback clock regardless of the browser's autoplay setting.
  const start = await player.evaluate((node: HTMLVideoElement) => {
    node.pause();
    return node.currentTime;
  });
  const position = () => player.evaluate((node: HTMLVideoElement) => node.currentTime);
  await page.keyboard.press('ArrowRight');
  await expect.poll(position).toBeCloseTo(start + 5, 1);
  await page.keyboard.press('ArrowLeft');
  await expect.poll(position).toBeCloseTo(start + 2, 1);

  await page.getByRole('button', { name: 'Edit tags and collection' }).click();
  const search = page.getByRole('combobox', { name: 'Add tags' });
  await search.fill('ab');
  await expect(page.getByText(views(video.viewCount + 1), { exact: true })).toBeAttached();
  await expect(search).toBeFocused();
  await page.keyboard.press('ArrowLeft');
  await page.keyboard.press('Space');
  await expect(search).toHaveValue('a b');
  await expect(player).toHaveJSProperty('paused', true);
  expect(await position()).toBeCloseTo(start + 2, 1);
});

test('a direct photo opening keeps one view timer across fullscreen entry and exit', async ({ page, request }) => {
  const opened = await item(request, 48);
  await page.clock.install();
  await page.goto(`/content/${opened.id}`);
  await expectPhoto(page, opened);
  const enter = page.getByRole('button', { name: 'Enter fullscreen' });
  await expect(enter).toBeVisible();
  await expect(page.getByRole('heading', { name: 'Media viewer' })).toBeFocused();
  await page.keyboard.press('Tab');
  await expect(page.getByTestId('viewer-stage')).toBeFocused();
  await page.keyboard.press('Tab');
  await expect(enter).toBeFocused();
  await expect(page.getByRole('button', { name: 'Next item' })).toBeDisabled();
  await page.clock.fastForward(1600);
  await enter.click();
  await page.getByRole('button', { name: 'Exit fullscreen' }).click();
  await page.clock.fastForward(1600);
  const count = page.getByText(views(opened.viewCount + 1), { exact: true });
  await expect(count).toBeVisible({ timeout: 800 });
  await page.clock.fastForward(3500);
  await expect(count).toBeVisible();
  expect((await item(request, opened.id)).viewCount).toBe(opened.viewCount + 1);
});

test('Similar opens an eight-item sequence and can navigate to the eighth match', async ({ page, request }) => {
  const response = await request.get('/api/v1/items/51/similar?pageSize=9');
  const { items } = await response.json() as Schema<'ItemPage'>;
  expect(items).toHaveLength(9);
  await page.goto('/content/51');
  const section = page.locator('section').filter({ has: page.getByRole('heading', { name: 'Similar', exact: true }) });
  const cards = section.locator('.media-card a');
  await expect(cards).toHaveCount(8);
  const ids = await cards.evaluateAll(links => links.map(link => Number((link as HTMLAnchorElement).pathname.split('/').pop())));
  expect(ids).toEqual(items.slice(0, 8).map(match => match.id));
  await cards.nth(6).click();
  await expect(page.getByText('7 / 8', { exact: true })).toBeVisible();
  await page.getByRole('link', { name: 'Next item' }).click();
  await expectPhoto(page, items[7]!);
  await expect(page.getByText('8 / 8', { exact: true })).toBeVisible();
  await expect(page.getByRole('button', { name: 'Next item' })).toBeDisabled();
});
