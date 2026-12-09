import { describe, expect, it } from 'vitest';
import { act, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MantineProvider } from '@mantine/core';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { UploadProgress, PreparationProgress } from './UploadProgress';
import { ApiError } from '../api/client';
import type { UploadSession } from './types';
import { UploadsPage } from './UploadsPage';
import { UploadCoordinator, type UploadAPI } from './coordinator';

const sample: UploadSession = {
  id: '00000000-0000-4000-8000-000000000001', batchId: '00000000-0000-4000-8000-000000000002',
  clientFileId: '00000000-0000-4000-8000-000000000003', filename: 'sample.mp4',
  size: 2_000_000, generation: 1, partSize: 8_388_608, partCount: 1, parts: [], state: 'processing',
};

function renderPage(sessions: UploadSession[] = []) {
  const requests: unknown[] = [];
  const api: UploadAPI = {
    list: async () => [{ id: sample.batchId, sessions }],
    create: async (body, operationId) => {
      requests.push(body);
      return { operationId, batchId: '00000000-0000-4000-8000-000000000002', maxParallelTransfers: 1, maxFileSize: 21474836480, sessions: body.files.map((file) => ({ id: '00000000-0000-4000-8000-000000000001', batchId: '00000000-0000-4000-8000-000000000002', clientFileId: file.clientFileId, filename: file.filename, size: file.size, fingerprint: file.fingerprint!, generation: 1, state: 'queued', partSize: 8388608, partCount: 1, parts: [] })) };
    },
    get: async () => { throw new Error('not expected'); },
    complete: async () => { throw new Error('not expected'); },
    cancel: async () => undefined,
    retry: async () => { throw new Error('not expected'); },
    operation: async () => { throw new Error('not expected'); },
  };
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } });
  client.setQueryData(['collections'], [{ id: 7, name: 'Trips', version: 1, itemCount: 0 }]);
  const coordinator = new UploadCoordinator({ api, storage: { getItem: () => null, setItem: () => undefined }, hash: async () => ({ hex: 'ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad', base64: 'ungWv48Bz+pBQUDeXa4iI7ADYaOWF3qctBD/YfIAFa0=' }), sendPart: async () => { throw new Error('not expected'); }, pollInterval: 60000 });
  render(<MantineProvider env="test" theme={{ components: { Popover: { defaultProps: { hideDetached: false } } } }}><QueryClientProvider client={client}><UploadsPage coordinator={coordinator}/></QueryClientProvider></MantineProvider>);
  return { requests, coordinator, api };
}

describe('Uploads page', () => {
  it('shows only the current queue and an accessible Add media control', async () => {
    renderPage();
    expect(screen.getByRole('heading', { name: 'Uploads' })).toBeVisible();
    expect(screen.getByRole('button', { name: 'Add media' })).toBeVisible();
    expect(await screen.findByText('Queue is empty')).toBeVisible();
    expect(screen.queryByText(/history|demo/i)).not.toBeInTheDocument();
  });

  it('allows collection assignment before creating sessions; cancelling the chooser creates nothing', async () => {
    const { requests, coordinator } = renderPage();
    const user = userEvent.setup();
    const input = screen.getByLabelText('Choose media files');
    await user.upload(input, new File(['abc'], 'photo.jpg', { type: 'image/jpeg' }));
    expect(requests).toHaveLength(0);
    await user.click(await screen.findByRole('button', { name: 'Cancel' }));
    expect(requests).toHaveLength(0);
    await user.upload(input, new File(['abc'], 'photo.jpg', { type: 'image/jpeg' }));
    const collection = await screen.findByRole('combobox', { name: 'Collection' });
    await user.click(collection);
    await user.click(await screen.findByRole('option', { name: 'Trips' }));
    await user.click(screen.getByRole('button', { name: 'Upload' }));
    await waitFor(() => expect(requests).toHaveLength(1));
    expect(requests[0]).toMatchObject({ collectionId: 7, files: [{ filename: 'photo.jpg' }] });
    await coordinator.cancel('00000000-0000-4000-8000-000000000001');
    await waitFor(() => expect(screen.getByText('Queue is empty')).toBeVisible());
  });
  it('switches from a queue wait to measured stages and an indeterminate publication stage', async () => {
    const startedAt = new Date(Date.now() - 10_000).toISOString();
    const sessions: UploadSession[] = [{ ...sample, state: 'queued', activity: { stage: 'queued', attempt: 0, startedAt } }];
    const { coordinator } = renderPage(sessions);
    expect(await screen.findByText('Queued')).toBeVisible();
    expect(screen.getByText(/elapsed/)).toBeVisible();
    expect(screen.queryByRole('progressbar')).toBeNull();

    async function stage(activity: NonNullable<UploadSession['activity']>) {
      sessions[0] = { ...sample, activity };
      await act(async () => { await coordinator.refresh(); });
    }
    await stage({ stage: 'verifying_upload', startedAt, attempt: 1, completed: 500_000, total: 2_000_000, unit: 'bytes' });
    const user = userEvent.setup();
    await user.click(screen.getByRole('button', { name: 'Copy upload ID' }));
    expect(await navigator.clipboard.readText()).toBe(sample.id);
    expect(screen.getByText('Verifying upload')).toBeVisible();
    expect(screen.getByRole('progressbar')).toHaveAttribute('aria-valuenow', '25');
    expect(screen.getByText(/500 kB \/ 2 MB.*left in this stage/)).toBeVisible();

    await stage({ stage: 'encoding_video', startedAt, attempt: 1, completed: 60_000_000, total: 120_000_000, unit: 'microseconds' });
    expect(screen.getByRole('progressbar')).toHaveAttribute('aria-valuenow', '50');
    expect(screen.getByText(/1m 0s \/ 2m 0s/)).toBeVisible();

    await stage({ stage: 'publishing', startedAt, attempt: 1 });
    expect(screen.getByText('Adding to library')).toBeVisible();
    expect(screen.getByRole('progressbar')).not.toHaveAttribute('aria-valuenow');
    sessions.length = 0;
    await act(async () => { await coordinator.refresh(); });
    expect(screen.getByText('Queue is empty')).toBeVisible();
  });

  it('shows the automatic retry countdown, cause and job identifiers after a reload', async () => {
    const startedAt = new Date().toISOString();
    const jobId = '00000000-0000-4000-8000-000000000004';
    const sessions: UploadSession[] = [{ ...sample, jobId, state: 'queued', errorCode: 'insufficient_storage',
      activity: { stage: 'retry_wait', startedAt, attempt: 2, retryAt: new Date(Date.now() + 30_000).toISOString(),
        failedAt: startedAt, failureStage: 'copying_source', completed: 28_000, total: 40_000, unit: 'bytes', detail: 'Scratch requires 2000 bytes. Available: 1000 bytes.' },
    }];
    const user = userEvent.setup();
    const { coordinator } = renderPage(sessions);
    expect(await screen.findByText('Waiting to retry')).toBeVisible();
    expect(screen.getByText(/Automatic retry in .*s/)).toBeVisible();
    expect(screen.queryByRole('button', { name: 'Retry' })).toBeNull();
    await user.click(screen.getByText(sample.filename));
    const dialog = within(screen.getByRole('dialog', { name: 'Upload error details' }));
    expect(dialog.getByText('Copying to workspace')).toBeVisible();
    expect(dialog.getByText('28 kB / 40 kB')).toBeVisible();
    expect(dialog.getByText(/Scratch requires 2000/)).toBeVisible();
    expect(dialog.getByText('insufficient_storage')).toBeVisible();
    expect(dialog.getByText(jobId)).toBeVisible();
    await user.click(dialog.getByRole('button', { name: 'Copy upload id' }));
    expect(await navigator.clipboard.readText()).toBe(sample.id);
    await user.keyboard('{Escape}');
    sessions[0] = { ...sample, state: 'failed', errorCode: 'future_code' };
    await act(async () => { await coordinator.refresh(); });
    expect(screen.getByText('The server could not finish this upload.')).toBeVisible();
    expect(screen.queryByText(/Automatic retry/)).toBeNull();
    await user.click(screen.getByRole('button', { name: /view error details for/i }));
    expect(within(screen.getByRole('dialog')).getByText('future_code')).toBeVisible();
    expect(screen.queryByRole('progressbar')).toBeNull();
  });

  it('opens request diagnostics for a failed queue request before a session exists', async () => {
    const traceId = '00000000-0000-4000-8000-000000000009';
    const { api, coordinator } = renderPage();
    await screen.findByText('Queue is empty');
    api.list = async () => { throw new ApiError(new Response(null, { status: 503 }), { detail: 'Upload service unavailable', traceId, code: 'uploads_unavailable' }); };
    await act(async () => { await coordinator.refresh(); });
    await userEvent.click(screen.getByRole('button', { name: 'View error details' }));
    const dialog = within(screen.getByRole('dialog'));
    expect(dialog.getByText('Refreshing the upload queue')).toBeVisible();
    expect(dialog.getByText(traceId)).toBeVisible();
    expect(dialog.getByText('uploads_unavailable')).toBeVisible();
    expect(dialog.getByText(/Check that the application and storage containers are running/)).toBeVisible();
  });

  it('keeps a failed job diagnosis and a later request failure separate', async () => {
    const startedAt = new Date(Date.now() - 60_000).toISOString();
    const detail = 'The processing workspace requires 2000 bytes. Its configured quota is 1000 bytes. Increase the workspace quota, then retry.';
    const sessions: UploadSession[] = [{ ...sample, state: 'failed', errorCode: 'insufficient_storage', jobId: sample.id, activity: {
      startedAt, stage: 'failed', failureStage: 'checking_capacity', failedAt: startedAt, attempt: 4, detail,
    } }];
    const { api } = renderPage(sessions);
    const traceId = '00000000-0000-4000-8000-000000000009';
    api.retry = async () => { throw new ApiError(new Response(null, { status: 409 }), { code: 'upload_conflict', traceId, detail: 'Upload state changed.' }); };
    const user = userEvent.setup();
    await user.click(await screen.findByRole('button', { name: 'Retry' }));
    expect(screen.queryByRole('dialog')).toBeNull();
    await user.click(screen.getByText(sample.filename));
    const dialog = within(screen.getByRole('dialog'));
    expect(dialog.getByText(detail)).toBeVisible();
    expect(dialog.getByText('Checking disk space')).toBeVisible();
    expect(dialog.getByText('insufficient_storage')).toBeVisible();
    expect(dialog.getByText('upload_conflict')).toBeVisible();
    expect(dialog.getByText(traceId)).toBeVisible();
    expect(dialog.queryByText(/Check free disk space and the processing workspace quota/)).toBeNull();
  });

  it('bases browser ETAs on measured bytes in the current pass, including resumed transfers', () => {
    const startedAt = Date.now();
    const name = sample.filename;
    const pass = { startedAt, offset: 100, size: 20, partNumber: 6 };
    const row = { id: sample.id, session: sample, status: 'uploading' as const, bytes: 105, pass, canRetry: false, needsFile: false };
    const { rerender } = render(<UploadProgress row={row} observedAt={startedAt + 2_000}/>);
    expect(screen.getByText(/about 6s left in part 6/)).toBeVisible();
    rerender(<UploadProgress row={{ ...row, bytes: 100, pass: { ...pass, startedAt: startedAt + 2_000 } }} observedAt={startedAt + 2_000}/>);
    expect(screen.queryByText(/left in part/)).toBeNull();
    rerender(<PreparationProgress row={{ id: sample.id, filename: name, size: 100, bytes: 25, pass: { startedAt, size: 100, offset: 0 }, cancellable: true }} observedAt={startedAt + 4_000}/>);
    expect(screen.getByText(/about 12s left in this stage/)).toBeVisible();
  });

  it('gives an actionable format hint when the server could only identify the failing probe', async () => {
    const startedAt = new Date().toISOString();
    renderPage([{ ...sample, state: 'failed', errorCode: 'unsupported_media_type', activity: {
      startedAt, stage: 'failed', attempt: 1, detail: 'FFprobe could not identify a supported media container (exit code 1).',
    } }]);
    await userEvent.click(await screen.findByText(sample.filename));
    const dialog = within(screen.getByRole('dialog'));
    expect(dialog.getByText(/FFprobe could not identify/)).toBeVisible();
    expect(dialog.getByText(/Export the file as a JPEG, PNG or MP4/)).toBeVisible();
  });

  it('gives a log lookup action for an unknown standalone request error', async () => {
    const { api, coordinator } = renderPage();
    await screen.findByText('Queue is empty');
    api.list = async () => { throw new ApiError(new Response(null, { status: 500 }), { code: 'new_error', traceId: sample.id, detail: 'An unexpected event occurred.' }); };
    await act(async () => { await coordinator.refresh(); });
    await userEvent.click(screen.getByRole('button', { name: 'View error details' }));
    expect(within(screen.getByRole('dialog')).getByText(/Use the request ID to find this request/)).toBeVisible();
  });

});
