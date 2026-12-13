import { expect, test } from '@playwright/test';
import type { UploadSession } from '../src/uploads/types';

for (const width of [1280, 891, 390, 320]) {
  test(`upload rows stay in place when elapsed time becomes an estimate at ${width}px`, async ({ page }) => {
    await page.setViewportSize({ width, height: 844 });
    const startedAt = new Date(Date.now() - 150_000).toISOString();
    const video = {
      id: crypto.randomUUID(), batchId: crypto.randomUUID(), clientFileId: crypto.randomUUID(),
      filename: 'birthday.mp4', state: 'processing', size: 20_000_000, partSize: 32 * 1024 ** 2, partCount: 1,
      parts: [], generation: 1, activity: {
        stage: 'encoding_video', startedAt, attempt: 1, completed: 0, total: 1_199_000_000, unit: 'microseconds',
      },
    } satisfies UploadSession;
    const photo: UploadSession = {
      ...video, id: crypto.randomUUID(), clientFileId: crypto.randomUUID(), filename: 'garden.jpg',
      state: 'queued', activity: { stage: 'queued', startedAt, attempt: 0 },
    };
    await page.route('**/api/v1/upload-batches', route => route.fulfill({ json: [{ id: video.batchId, sessions: [video, photo] }] }));
    await page.goto('/uploads');
    const progress = page.getByRole('progressbar');
    const layout = () => Promise.all([
      page.getByText('Encoding video'), progress, page.getByRole('button', { name: 'Cancel upload' }).first(),
      page.getByText(photo.filename),
    ].map(locator => locator.boundingBox()));
    await expect(progress).toHaveAttribute('aria-valuetext', /elapsed/);
    const before = await layout();

    video.activity.completed = 122_000_000;
    await expect(progress).toHaveAttribute('aria-valuetext', /left in this stage/);
    expect(await layout()).toEqual(before);
    expect(await page.locator('.table-scroll').evaluate(table => table.scrollWidth - table.clientWidth)).toBeLessThanOrEqual(1);
  });
}

test('tracks a server-side stage through failure and opens the retained diagnostic by keyboard', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  const startedAt = new Date(Date.now() - 12_000).toISOString();
  const session: UploadSession = {
    id: '00000000-0000-4000-8000-000000000050', batchId: '00000000-0000-4000-8000-000000000051',
    clientFileId: '00000000-0000-4000-8000-000000000052', jobId: '00000000-0000-4000-8000-000000000053',
    filename: 'sample.mp4', state: 'processing', size: 12, partSize: 32 * 1024 ** 2, partCount: 1,
    parts: [], generation: 1, activity: { stage: 'encoding_video', startedAt, attempt: 1, completed: 15_000_000, total: 60_000_000, unit: 'microseconds' },
  };
  await page.route('**/api/v1/upload-batches', route => route.fulfill({ json: [{ id: session.batchId, sessions: [session] }] }));
  await page.goto('/uploads');
  await expect(page.getByText('Encoding video')).toBeVisible();
  await expect(page.getByRole('progressbar')).toHaveAttribute('aria-valuenow', '25');

  session.state = 'failed';
  session.errorCode = 'invalid_media';
  session.activity = { stage: 'failed', startedAt, attempt: 1, failureStage: 'encoding_video', failedAt: new Date().toISOString(), detail: 'The video stream contains invalid frame data.' };
  const details = page.getByRole('button', { name: 'View error details for sample.mp4' });
  await expect(details).toBeInViewport();
  await details.focus();
  await page.keyboard.press('Enter');
  const dialog = page.getByRole('dialog', { name: 'Upload error details' });
  await expect(dialog.getByText(session.activity.detail!)).toBeVisible();
  await expect(dialog.getByText(session.id)).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(dialog).toHaveCount(0);
  await expect(details).toBeFocused();
  await page.reload();
  await page.getByText(session.filename).click();
  await expect(dialog.getByText(session.jobId!)).toBeVisible();
});
