import { Modal } from '@mantine/core';
import { useClipboard } from '@mantine/hooks';
import { Button } from '../components/Button';
import type { UploadRow } from './coordinator';
import { describeFailure, hasJobFailure, recommendedAction, type UploadIssue } from './diagnostics';
import { measuredProgress, stageLabel } from './stages';

function CorrelationID({ label, value }: { label: string; value: string }) {
  const { copy, copied, error } = useClipboard();
  return <><dt>{label}</dt><dd><code>{value}</code>{' '}
    <Button className="small secondary" aria-label={`Copy ${label.toLowerCase()}`} onClick={() => copy(value)}>{copied ? 'Copied' : 'Copy'}</Button>
    {error && <small role="status">Select the ID above to copy it.</small>}
  </dd></>;
}

export function UploadErrorDialog({ row, issue, onClose }: { row?: UploadRow; issue?: UploadIssue; onClose: () => void }) {
  const failure = row ? describeFailure(row) : undefined;
  const session = row?.session;
  const jobFailed = row && hasJobFailure(row);
  const local = jobFailed ? undefined : row?.error ?? issue;
  const requestError = jobFailed ? row.error : undefined;
  const activity = !local ? session?.activity : undefined;
  const stage = local?.stage ?? (activity?.failureStage && stageLabel(activity.failureStage));
  const measured = measuredProgress(activity);
  const time = local?.at ?? activity?.failedAt;
  const code = local?.code ?? failure?.code;
  const action = failure?.action ?? recommendedAction(code, local?.message)
    ?? (local?.traceId ? 'Use the request ID to find this request in the app logs.' : 'Refresh the queue to check the current status before trying again.');
  return <Modal opened={!!(row || issue)} onClose={onClose} title="Upload error details" centered
    closeButtonProps={{ 'aria-label': 'Close error details' }} classNames={{ content: 'production-dialog', header: 'production-dialog-header' }}>
    <p>{failure?.summary ?? issue?.message}</p>
    {failure?.detail && <p>{failure.detail}</p>}
    {action && <p>{action}</p>}
    <dl className="upload-error-details">
      {stage && <><dt>Stage</dt><dd>{stage}</dd></>}
      {measured && <><dt>Progress at failure</dt><dd>{measured.description}</dd></>}
      {code && <><dt>Error code</dt><dd><code>{code}</code></dd></>}
      {activity && activity.attempt > 0 && <><dt>Attempt</dt><dd>{activity.attempt}</dd></>}
      {time && <><dt>Time</dt><dd><time dateTime={time}>{new Date(time).toLocaleString()}</time></dd></>}
      {session && <CorrelationID label="Upload ID" value={session.id}/>}
      {session?.jobId && <CorrelationID label="Job ID" value={session.jobId}/>}
      {local?.traceId && <CorrelationID label="Request ID" value={local.traceId}/>}
    </dl>
    {requestError && <section>
      <h3>Latest request error</h3>
      <p>{requestError.stage} · {requestError.message}</p>
      <dl className="upload-error-details">
        {requestError.code && <><dt>Request error code</dt><dd><code>{requestError.code}</code></dd></>}
        <dt>Request time</dt><dd><time dateTime={requestError.at}>{new Date(requestError.at).toLocaleString()}</time></dd>
        {requestError.traceId && <CorrelationID label="Request ID" value={requestError.traceId}/>}
      </dl>
    </section>}
  </Modal>;
}
