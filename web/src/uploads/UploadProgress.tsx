import type { BrowserPass, PreparingUpload, UploadRow } from './coordinator';

import { bytes, duration, measuredProgress } from './stages';

export function ProgressBar({ value, name, description, timing }: {
  value?: number; name: string; description?: string; timing?: string | undefined;
}) {
  const percent = value === undefined ? undefined : Math.max(0, Math.min(100, Math.floor(value * 100)));
  return <>
    <div className="progress-label">
      <div className="progress-track" role="progressbar" aria-label={`Progress for ${name}`}
        aria-valuenow={percent} aria-valuemin={0} aria-valuemax={100} aria-valuetext={description && timing ? `${description} · ${timing}` : description}>
        <div className={percent === undefined ? 'progress-fill indeterminate' : 'progress-fill'} style={percent !== undefined ? { width: `${percent}%` } : undefined}/>
      </div>
      <span>{percent !== undefined && `${percent}%`}</span>
    </div>
    {description && <small className="upload-status-detail">{description}{timing && <><br/>{timing}</>}</small>}
  </>;
}

function stageTime(elapsed: number, done: number, total: number, label: string) {
  if (!Number.isFinite(elapsed)) return undefined;
  if (elapsed < 2 || done <= 0 || done >= total) return `${duration(elapsed)} elapsed`;
  return `about ${duration(Math.max(1, elapsed * (total - done) / done))} left in ${label}`;
}

function BrowserProgress({ name, done, total, pass, observedAt }: {
  name: string; done: number; total: number; pass?: BrowserPass | undefined; observedAt: number;
}) {
  const sizeText = `${bytes(done)} / ${bytes(total)}`;
  let timing: string | undefined;
  if (pass) {
    const label = pass.partNumber && pass.size < total ? `part ${pass.partNumber}` : 'this stage';
    timing = stageTime((observedAt - pass.startedAt) / 1000, done - pass.offset, pass.size, label);
  }
  return <ProgressBar name={name} value={done / total} description={sizeText} timing={timing}/>;
}

export function PreparationProgress({ row, observedAt }: { row: PreparingUpload; observedAt: number }) {
  if (!row.cancellable) return <ProgressBar name={row.filename}/>;
  if (!row.pass || row.bytes === row.size) return <span aria-label="Waiting">—</span>;
  return <BrowserProgress name={row.filename} done={row.bytes} total={row.size} pass={row.pass} observedAt={observedAt}/>;
}

export function UploadProgress({ row, observedAt }: { row: UploadRow; observedAt: number }) {
  const { session, status } = row;
  const activity = session.activity;
  const name = session.filename;
  if (status === 'failed' || status === 'error' || status === 'cancelling') return <span aria-label="No active stage">—</span>;
  if (status === 'needs-file') return <span>{bytes(row.bytes)} of {bytes(session.size)} received</span>;
  if (status === 'uploading' || status === 'hashing') {
    return <BrowserProgress name={name} done={row.bytes} total={session.size} pass={row.pass} observedAt={observedAt}/>;
  }
  if (!activity) {
    if (status === 'processing' || status === 'completing') return <ProgressBar name={name}/>;
    return <span aria-label="Waiting">—</span>;
  }
  const elapsed = Math.max(0, (observedAt - Date.parse(activity.startedAt)) / 1000);
  const elapsedText = Number.isFinite(elapsed) ? `${duration(elapsed)} elapsed` : undefined;
  if (activity.stage === 'retry_wait') {
    const seconds = activity.retryAt ? Math.ceil((Date.parse(activity.retryAt) - observedAt) / 1000) : NaN;
    return <span>{seconds > 0 ? `Automatic retry in ${duration(seconds)}` : 'Waiting for an automatic retry'}</span>;
  }
  if (activity.stage === 'queued') return <span>{elapsedText}</span>;
  const measured = measuredProgress(activity);
  if (!measured) return <ProgressBar name={name} {...(elapsedText && { description: elapsedText })}/>;
  const timing = stageTime(elapsed, measured.completed, measured.total, 'this stage');
  return <ProgressBar name={name} value={measured.completed / measured.total} description={measured.description} timing={timing}/>;
}
