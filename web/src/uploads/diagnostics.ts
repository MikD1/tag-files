import { ApiError } from '../api/client';
import type { UploadRow } from './coordinator';

export interface UploadIssue {
  message: string;
  stage: string;
  at: string;
  code?: string;
  traceId?: string;
}

export function uploadIssue(error: unknown, stage: string): UploadIssue {
  const issue: UploadIssue = {
    message: error instanceof Error ? error.message : 'The upload request failed.',
    stage,
    at: new Date().toISOString(),
  };
  const causes = new Set<Error>();
  let cause = error;
  while (cause instanceof Error && !causes.has(cause)) {
    if (cause instanceof ApiError) {
      issue.code = cause.problem.code;
      if (cause.problem.traceId) issue.traceId = cause.problem.traceId;
      break;
    }
    causes.add(cause);
    cause = cause.cause;
  }
  return issue;
}

const failures: Record<string, [string, string]> = {
  unsupported_media_type: ['Unsupported media format.', 'Export the file as a JPEG, PNG or MP4 and add it again.'],
  unsupported_codec: ['Unsupported codec or display format.', 'Add a JPEG or PNG export for a photo, or a standard SDR H.264 MP4 export for a video.'],
  invalid_media: ['The media could not be decoded.', 'Check the original file and add a fresh export.'],
  media_limit_exceeded: ['The media exceeds a processing limit.', 'Check the reported limit and add a smaller export.'],
  object_integrity: ['Stored bytes failed verification.', 'Check storage health and add the original file again.'],
  part_checksum_mismatch: ['The uploaded part failed verification.', 'Choose the original file and retry the upload.'],
  insufficient_storage: ['A storage limit prevented processing.', 'Check free disk space and the processing workspace quota, then retry.'],
  storage_unavailable: ['Upload storage is unavailable.', 'Check that the storage container is running and retry.'],
  upload_conflict: ['The upload changed during processing.', 'Refresh the queue and retry the upload.'],
  uploads_unavailable: ['Upload service is unavailable.', 'Check that the application and storage containers are running, then retry.'],
  capacity_unavailable: ['Disk capacity could not be checked.', 'Check the storage service and available disk space, then retry.'],
  upload_busy: ['The previous upload operation is still being reconciled.', 'Refresh the queue and wait for the pending operation.'],
  file_too_large: ['The file exceeds the upload size limit.', 'Add a smaller export.'],
  processing_failed: ['The server could not finish processing the file.', 'Look up the upload ID in the app logs before retrying.'],
};

export function hasJobFailure(row: UploadRow) {
  return row.session.state === 'failed' || row.session.activity?.stage === 'retry_wait';
}

export function recommendedAction(code: string | undefined, detail?: string) {
  // Keep the server's specific next step (e.g. an even frame size or a
  // workspace quota increase) when present. Otherwise use the code's guidance.
  if (detail && /\. (Check|Export|Increase|Reduce|Free|Retry|Restart)\b/.test(detail)) return '';
  return code ? failures[code]?.[1] : undefined;
}

export function describeFailure(row: UploadRow) {
  const local = !hasJobFailure(row) ? row.error : undefined;
  const code = local ? local.code : row.session.errorCode;
  const known = code ? failures[code] : undefined;
  const summary = local?.message ?? known?.[0] ?? 'The server could not finish this upload.';
  const detail = local ? undefined : row.session.activity?.detail;
  const action = recommendedAction(code, detail ?? local?.message)
    ?? (row.needsFile ? 'Choose the original file to continue.' : 'Use the upload ID to find this attempt in the app logs.');
  return { code, summary, detail, action };
}
