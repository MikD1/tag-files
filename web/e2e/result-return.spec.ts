import { expect, test, type Locator, type Page, type Route } from '@playwright/test';

async function openPreview(preview: Locator) {
  const { offset, path } = await preview.evaluate((link: HTMLAnchorElement) => {
    link.scrollIntoView({ block: 'center' });
    return { offset: window.scrollY, path: link.pathname };
  });
  expect(offset).toBeGreaterThan(0);
  await preview.click();
  await expect(preview.page()).toHaveURL(url => url.pathname === path);
  await expect(preview.page().getByRole('button', { name: 'Enter fullscreen' })).toBeVisible();
  expect(await preview.page().evaluate(() => window.scrollY)).toBe(0);
  return offset;
}

async function goBack(page: Page, action: 'browser' | 'viewer') {
  if (action === 'browser') await page.goBack();
  else await page.getByRole('link', { name: 'Back to results' }).click();
}

for (const view of ['Grid', 'List']) {
  test(`either Back action restores the ${view} position after browsing several photos`, async ({ page }) => {
    const results = '/library?sort=UploadedAsc&page=2';
    await page.goto(results);
    await page.getByRole('button', { name: `${view} view` }).click();
    const offset = await openPreview(page.locator('a[data-item-id="313"]'));
    await page.getByRole('link', { name: 'Next item' }).click();
    await expect(page.locator('.viewer-position')).toHaveText('310 / 320');
    await page.getByTestId('viewer-stage').press('ArrowRight');
    await expect(page.locator('.viewer-position')).toHaveText('311 / 320');
    const lastPhoto = page.url();

    for (const action of ['viewer', 'browser'] as const) {
      await goBack(page, action);
      await expect(page).toHaveURL(results);
      await expect(page.locator('a[data-item-id="315"]')).toBeFocused();
      expect(await page.evaluate(() => window.scrollY)).toBe(offset);
      await page.goForward();
      await expect(page).toHaveURL(lastPhoto);
      await expect(page.locator('.viewer-position')).toHaveText('311 / 320');
    }
  });
}

test('a Random link keeps its order and offset when Back refreshes the results', async ({ page }) => {
  await page.clock.install();
  await page.goto('/library?photos=1&sort=Random');
  await expect(page).toHaveURL(url => !!url.searchParams.get('seed'));
  const results = page.url();
  const preview = page.locator('a[data-item-id]').nth(149);
  const id = await preview.getAttribute('data-item-id');
  const next = await page.locator('a[data-item-id]').nth(150).getAttribute('data-item-id');
  const offset = await openPreview(preview);
  await expect(page.locator('.viewer-position')).toHaveText('150 / 320');
  await expect(page.getByRole('link', { name: 'Next item' })).toHaveAttribute('href', new RegExp(`/content/${next}\\?`));
  await page.clock.fastForward(16_000);
  const refresh = page.waitForResponse(response => {
    const url = new URL(response.url());
    return url.pathname === '/api/v1/library' && url.searchParams.get('sort') === 'Random';
  });
  await goBack(page, 'viewer');
  expect(new URL((await refresh).url()).searchParams.get('seed')).toBe(new URL(results).searchParams.get('seed'));
  await expect(page).toHaveURL(results);
  await expect(preview).toHaveAttribute('data-item-id', id!);
  expect(await page.evaluate(() => window.scrollY)).toBe(offset);
});

test('Back from a related photo retraces the viewer before returning to the grid', async ({ page }) => {
  const results = '/library?sort=UploadedAsc';
  await page.goto(results);
  const gridOffset = await openPreview(page.locator('a[data-item-id="149"]'));
  const original = page.url();
  const relatedOffset = await openPreview(page.getByTestId('similar-section').locator('.media-card a').first());
  const related = new URL(page.url());
  const back = page.getByRole('link', { name: 'Back to previous page' });
  await page.getByRole('link', { name: 'Next item' }).click();
  await expect(back).toHaveAttribute('href', related.pathname + related.search);
  await back.click();
  await expect(page).toHaveURL(related.href);
  await expect(back).toHaveAttribute('href', original.slice(related.origin.length));
  await back.click();
  await expect(page).toHaveURL(original);
  await expect(page.getByRole('link', { name: 'Back to results' })).toBeVisible();
  await expect(page.getByTestId('similar-section')).toBeVisible();
  expect(await page.evaluate(() => window.scrollY)).toBe(relatedOffset);
  await page.goForward();
  await expect(page).toHaveURL(related.href);
  await expect(back).toBeVisible();
  await page.goBack();
  await expect(page).toHaveURL(original);
  await expect(page.getByRole('link', { name: 'Back to results' })).toBeVisible();
  await expect(page.getByTestId('similar-section')).toBeVisible();
  expect(await page.evaluate(() => window.scrollY)).toBe(relatedOffset);
  await goBack(page, 'viewer');
  await expect(page).toHaveURL(results);
  await expect(page.locator('a[data-item-id="149"]')).toBeFocused();
  expect(await page.evaluate(() => window.scrollY)).toBe(gridOffset);
});

test('either Back action restores History after a recorded view moves the photo to the top', async ({ page, request }) => {
  for (let id = 160; id < 180; id++) {
    const response = await request.post(`/api/v1/items/${id}/views`, { data: { eventId: crypto.randomUUID() } });
    expect(response.ok()).toBe(true);
  }
  await page.clock.install();
  await page.goto('/history');
  const previews = page.locator('a[data-item-id]');
  for (const action of ['browser', 'viewer'] as const) {
    const preview = previews.nth(10);
    const id = await preview.getAttribute('data-item-id');
    const offset = await openPreview(preview);
    const recorded = page.waitForResponse(response => response.url().endsWith(`/items/${id}/views`));
    await page.clock.fastForward(3100);
    const { viewCount } = await (await recorded).json();
    await expect(page.locator('.viewer-count')).toHaveText(`${viewCount} views`);

    // The browser is already on History while its rows are loading. An arrow
    // from the old viewer must not replace that entry.
    let hold!: (route: Route) => void;
    const pending = new Promise<Route>(resolve => { hold = resolve; });
    await page.route('**/api/v1/history?*', hold, { times: 1 });
    await goBack(page, action);
    await expect(page).toHaveURL('/history');
    await expect(page.getByRole('link', { name: 'Back to results' })).toHaveCount(0);
    await page.keyboard.press('ArrowRight');
    await (await pending).continue();
    await expect(previews.first()).toHaveAttribute('data-item-id', id!);
    await expect(previews.first()).toBeFocused();
    expect(await page.evaluate(() => window.scrollY)).toBe(offset);
  }
});
