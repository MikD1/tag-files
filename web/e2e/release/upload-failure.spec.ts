import { expect, test } from '@playwright/test';
import type { Schema } from '../../src/api/client';

test('a failed media check survives reload and identifies the worker attempt', async ({ page, request }) => {
  const filename = 'private-upload-name-canary.mp4';
  await page.goto('/uploads');
  await page.getByTestId('upload-input').setInputFiles({
    name: filename, mimeType: 'video/mp4', buffer: Buffer.from('private-upload-content-canary'),
  });
  await page.getByRole('button', { name: 'Upload', exact: true }).click();
  const row = page.getByTestId('upload-job').filter({ hasText: filename });
  await expect(row).toHaveAttribute('data-status', 'failed', { timeout: 60_000 });
  const batches: Schema<'UploadBatch'>[] = await (await request.get('/api/v1/upload-batches')).json();
  const session = batches.flatMap(batch => batch.sessions).find(entry => entry.filename === filename)!;
  expect(session.activity?.failureStage).toBe('inspecting');
  expect(session.activity?.detail).toBeTruthy();

  await page.reload();
  await row.getByText(filename, { exact: true }).click();
  const dialog = page.getByRole('dialog', { name: 'Upload error details' });
  await expect(dialog.getByText(session.id, { exact: true })).toBeVisible();
  await expect(dialog.getByText(session.jobId!, { exact: true })).toBeVisible();
  await expect(dialog.getByText(session.errorCode!, { exact: true })).toBeVisible();
  await expect(dialog.getByText(session.activity!.detail!, { exact: true })).toBeVisible();
  await page.keyboard.press('Escape');
  await row.getByRole('button', { name: 'Cancel upload' }).click();
  await expect(row).toHaveCount(0);
});
