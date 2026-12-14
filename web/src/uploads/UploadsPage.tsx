import { useRef, useState } from 'react';
import { Modal, Select } from '@mantine/core';
import { useClipboard } from '@mantine/hooks';
import { useQuery } from '@tanstack/react-query';
import { collectionOptions } from '../catalog/collections';
import { collectionsQuery } from '../api/queries';
import { errorMessage } from '../api/client';
import { Button } from '../components/Button';
import { Icon } from '../components/Icon';
import { getUploadCoordinator, useUploads } from './runtime';
import type { UploadCoordinator, UploadRow } from './coordinator';
import { describeFailure, uploadIssue, type UploadIssue } from './diagnostics';
import { PreparationProgress, UploadProgress } from './UploadProgress';
import { preparationStage, rowStage } from './stages';
import { UploadErrorDialog } from './UploadErrorDialog';

function MediaName({ name, video = false }: { name: string; video?: boolean }) {
  return <><span className="upload-file-icon"><Icon name={video ? 'video' : 'image'}/></span><span className="upload-file-name"><strong>{name}</strong></span></>;
}
function hasFailure(row: UploadRow) {
  return row.status === 'failed' || row.status === 'error' || row.session.activity?.stage === 'retry_wait';
}
function CopyUploadID({ id }: { id: string }) {
  const { copy, copied, error } = useClipboard();
  return <>
    <Button className="ghost icon-button" icon={copied ? 'check' : 'copy'} label={copied ? 'Upload ID copied' : 'Copy upload ID'} onClick={() => copy(id)}/>
    {error && <code>{id}</code>}
  </>;
}

export function UploadsPage({ coordinator = getUploadCoordinator() }: { coordinator?: UploadCoordinator }) {
  const snapshot = useUploads(coordinator);
  const collections = useQuery({ ...collectionsQuery, select: collectionOptions });
  const input = useRef<HTMLInputElement>(null);
  const reselectInput = useRef<HTMLInputElement>(null);
  const reselectId = useRef<string | null>(null);
  const [chosen, setChosen] = useState<File[]>([]);
  const [collection, setCollection] = useState<string | null>(null);
  const [error, setError] = useState<UploadIssue | null>(null);
  const [dialog, setDialog] = useState<{ row: UploadRow } | { issue: UploadIssue } | null>(null);
  const failures = snapshot.rows.filter((row) => row.status === 'failed' || row.status === 'error').length;
  const total = snapshot.rows.length + snapshot.preparing.length;
  function action(work: Promise<void>, stage: string) {
    setError(null);
    void work.catch((error: unknown) => setError(uploadIssue(error, stage)));
  }
  function upload() {
    const files = chosen;
    const collectionId = collection === null ? null : Number(collection);
    setChosen([]); setCollection(null);
    action(coordinator.add(files, collectionId), 'Preparing uploads');
  }
  function chooseOriginal(id: string) { reselectId.current = id; reselectInput.current?.click(); }
  const displayedError = error || snapshot.error;
  return <>
    <header className="page-header"><div><h1>Uploads</h1></div><div className="header-actions"><Button icon="upload" label="Add media" className="ghost icon-button" onClick={() => input.current?.click()}/></div></header>
    <input ref={input} type="file" accept="image/*,video/*" multiple hidden aria-label="Choose media files" data-testid="upload-input" onChange={(event) => {
      setChosen(Array.from(event.currentTarget.files ?? [])); event.currentTarget.value = ''; setCollection(null); setError(null);
    }}/>
    <input ref={reselectInput} type="file" accept="image/*,video/*" hidden aria-label="Choose original file" onChange={(event) => {
      const file = event.currentTarget.files?.[0]; event.currentTarget.value = '';
      if (file && reselectId.current) action(coordinator.reselect(reselectId.current, file), 'Checking the original file');
    }}/>
    <div className="upload-summary"><div className="summary-tile"><span>Total</span><strong data-testid="upload-total">{total}</strong></div><div className="summary-tile"><span>In progress</span><strong data-testid="upload-in-progress">{total - failures}</strong></div><div className="summary-tile failed"><span>Errors</span><strong data-testid="upload-errors">{failures}</strong></div></div>
    <section className="upload-queue" aria-label="Upload queue">
      {displayedError && <div role="alert" className="form-error"><p>{displayedError.message}</p><Button className="small secondary" onClick={() => setDialog({ issue: displayedError })}>View error details</Button>{' '}{snapshot.uncertainOperations > 0 ? <Button className="small secondary" onClick={() => action(coordinator.recoverRequests(), 'Recovering an upload request')}>Retry request</Button> : <Button className="small secondary" onClick={() => { setError(null); void coordinator.refresh(); }}>Refresh</Button>}</div>}
      {total > 0 ? <div className="table-scroll"><table className="data-table upload-table">
        <thead><tr><th>Media</th><th>Stage</th><th>Stage progress</th><th><span className="sr-only">Action</span></th></tr></thead>
        <tbody>
          {snapshot.preparing.map((preparing) => <tr key={preparing.id} data-testid="upload-job">
            <td><MediaName name={preparing.filename}/></td>
            <td><span className="status-badge">{preparationStage(preparing)}</span></td>
            <td><div className="upload-progress"><PreparationProgress row={preparing} observedAt={snapshot.observedAt}/></div></td>
            <td><div className="upload-actions"><Button icon="close" label="Cancel upload" className="ghost icon-button" disabled={!preparing.cancellable} onClick={() => coordinator.cancelPreparation(preparing.id)}/></div></td>
          </tr>)}
          {snapshot.rows.map((row) => {
            const failed = hasFailure(row);
            const openDetails = () => setDialog({ row });
            return <tr key={row.id} data-testid="upload-job" data-status={row.status} className={failed ? 'upload-error-row' : undefined}
              onClick={failed ? (event) => { if (!(event.target as Element).closest('button')) openDetails(); } : undefined}>
              <td><MediaName name={row.session.filename} video={/\.(mp4|mov|m4v|mkv|avi|webm)$/i.test(row.session.filename)}/></td>
              <td><span className={`status-badge ${row.status}`}>{rowStage(row)}</span>
                {failed && <><small className="upload-status-detail">{describeFailure(row).summary}</small>
                  <button type="button" className="upload-details-link" aria-haspopup="dialog" aria-label={`View error details for ${row.session.filename}`} onClick={openDetails}>View error details</button></>}
                {row.needsFile && <small className="upload-status-detail">Choose the original file to continue.</small>}
              </td>
              <td><div className="upload-progress"><UploadProgress row={row} observedAt={snapshot.observedAt}/></div></td>
              <td><div className="upload-actions">
                {!failed && <CopyUploadID id={row.id}/>}
                {row.needsFile && <Button className="secondary small" icon="upload" onClick={() => chooseOriginal(row.id)}>Choose file</Button>}
                {row.canRetry && <Button className="secondary small" icon="retry" onClick={() => action(coordinator.retry(row.id), 'Retrying upload')}>Retry</Button>}
                <Button icon="close" label="Cancel upload" className="ghost icon-button" disabled={row.status === 'cancelling'} onClick={() => action(coordinator.cancel(row.id), 'Cancelling upload')}/>
              </div></td>
            </tr>;
          })}
        </tbody>
      </table></div> : <div className="upload-empty" data-testid="upload-empty" role="status">{snapshot.loading ? 'Loading…' : 'Queue is empty'}</div>}
    </section>
    <UploadErrorDialog {...dialog} onClose={() => setDialog(null)}/>
    <Modal opened={chosen.length > 0} onClose={() => setChosen([])} title="Upload media" closeButtonProps={{ 'aria-label': 'Close upload dialog' }} centered classNames={{ content: 'production-dialog', header: 'production-dialog-header' }}>
      <p>{chosen.length} {chosen.length === 1 ? 'file' : 'files'} selected</p>
      <Select label="Collection" placeholder="No collection" searchable clearable nothingFoundMessage="No collections found"
        value={collection} onChange={setCollection}
        data={collections.data ?? []}
        rightSection={<Icon name="chevrons-up-down" className="upload-collection-chevron"/>}
        renderOption={({ option, checked }) => <>{checked && <Icon name="check" className="upload-collection-check"/>}<span>{option.label}</span></>}/>
      {collections.error && <p role="alert" className="form-error">{errorMessage(collections.error)}</p>}
      <div className="dialog-actions"><Button className="secondary" onClick={() => setChosen([])}>Cancel</Button><Button className="primary" onClick={upload}>Upload</Button></div>
    </Modal>
  </>;
}
