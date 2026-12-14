import type { UploadSession } from './types';
import type { PreparingUpload, UploadRow, UploadSnapshot, UploadStatus } from './coordinator';

export function pendingUploadCount({ rows, preparing, imports }: UploadSnapshot) {
  return rows.length + preparing.length + imports.reduce((sum, entry) => sum + entry.totalFiles - entry.submittedFiles, 0);
}

const statusLabels: Record<UploadStatus, string> = {
  creating: 'Creating upload', receiving: 'Waiting to upload', completing: 'Finalizing upload',
  queued: 'Queued', processing: 'Processing media', failed: 'Error', hashing: 'Checking file',
  uploading: 'Uploading', 'needs-file': 'Choose file', error: 'Error', cancelling: 'Cancelling',
};

const stageLabels: Record<string, string> = {
  checking_capacity: 'Checking disk space', assembling: 'Assembling upload',
  verifying_upload: 'Verifying upload', copying_source: 'Copying to workspace',
  inspecting: 'Inspecting media', decoding: 'Decoding media', converting_image: 'Converting image',
  encoding_video: 'Encoding video', verifying_media: 'Verifying media', preparing_output: 'Preparing output',
  hashing_output: 'Checking output bytes', saving: 'Saving to storage', verifying_result: 'Verifying stored file',
  publishing: 'Adding to library', queued: 'Queued', retry_wait: 'Waiting to retry', failed: 'Error',
};

export function stageLabel(stage: string) {
  return stageLabels[stage] ?? 'Processing media';
}

export function rowStage(row: UploadRow) {
  if (row.status === 'error' || row.status === 'cancelling') return statusLabels[row.status];
  return row.session.activity ? stageLabel(row.session.activity.stage) : statusLabels[row.status];
}

export function preparationStage(row: PreparingUpload) {
  if (!row.cancellable) return 'Creating upload';
  if (!row.pass) return 'Waiting to check file';
  return row.bytes === row.size ? 'Waiting for batch' : 'Checking file';
}

export function duration(seconds: number): string {
  const count = Math.max(0, Math.round(seconds));
  if (count < 60) return `${count}s`;
  const minutes = Math.floor(count / 60);
  if (minutes < 60) return `${minutes}m ${count % 60}s`;
  return `${Math.floor(minutes / 60)}h ${minutes % 60}m`;
}

export function bytes(value: number): string {
  if (value < 1000) return `${value} B`;
  const units = ['kB', 'MB', 'GB', 'TB'];
  const exponent = Math.min(Math.floor(Math.log10(value) / 3), units.length);
  return `${Number((value / 1000 ** exponent).toFixed(1))} ${units[exponent - 1]}`;
}

export function measuredProgress(activity: UploadSession['activity']) {
  if (!activity) return undefined;
  const { completed, total, unit } = activity;
  if (completed === undefined || total === undefined || total <= 0 || !unit) return undefined;
  const quantity = unit === 'bytes' ? bytes : (value: number) => duration(value / 1_000_000);
  return { completed, total, description: `${quantity(completed)} / ${quantity(total)}` };
}
