import { useRef, useState } from 'react';
import { Menu } from '@mantine/core';
import { useClipboard } from '@mantine/hooks';
import { errorMessage } from '../api/client';
import { Button } from '../components/Button';
import { Icon } from '../components/Icon';
import { getUploadCoordinator, useUploads } from './runtime';
import type { ImportProgress, UploadCoordinator, UploadRow } from './coordinator';
import { describeFailure, uploadIssue, type UploadIssue } from './diagnostics';
import { previewFolder } from './intake';
import { PreparationProgress, UploadProgress } from './UploadProgress';
import { pendingUploadCount, preparationStage, rowStage } from './stages';
import { UploadDialog, type UploadSelection } from './UploadDialog';
import { UploadErrorDialog } from './UploadErrorDialog';

const directoryInput = { webkitdirectory: '' };
function supportsFolders() {
  return 'webkitdirectory' in HTMLInputElement.prototype && 'webkitRelativePath' in File.prototype;
}

function readFiles(input: HTMLInputElement) {
  const files = Array.from(input.files ?? []);
  input.value = '';
  return files;
}

function AddMedia({ onChoose }: { onChoose: (selection: UploadSelection) => void }) {
  const input = useRef<HTMLInputElement>(null);
  const directory = useRef<HTMLInputElement>(null);
  const chooseFiles = () => input.current?.click();
  return <>
    <div role="group" aria-label="Upload options" className="upload-split">
      <Button icon="upload" label="Add media" onClick={chooseFiles}><span>Add media</span></Button>
      <Menu position="bottom-end" width={185} withInitialFocusPlaceholder={false}>
        <Menu.Target>
          <Button className="icon-button" icon="chevron-down" label="More upload options"/>
        </Menu.Target>
        <Menu.Dropdown className="production-options">
          <Menu.Item data-autofocus leftSection={<Icon name="image"/>} onClick={chooseFiles}>Choose files</Menu.Item>
          <Menu.Item leftSection={<Icon name="folder"/>} disabled={!supportsFolders()}
            onClick={() => directory.current?.click()}>Choose folder</Menu.Item>
          {!supportsFolders() && <Menu.Label>Folder selection is unavailable in this browser.</Menu.Label>}
        </Menu.Dropdown>
      </Menu>
    </div>
    <input ref={input} type="file" accept="image/*,video/*" multiple hidden aria-label="Choose media files" data-testid="upload-input" onChange={event => {
      const files = readFiles(event.currentTarget);
      if (files.length) onChoose({ files });
    }}/>
    <input ref={directory} type="file" {...directoryInput} multiple hidden aria-label="Choose media folder" data-testid="upload-folder-input" onChange={event => {
      try { onChoose({ folder: previewFolder(readFiles(event.currentTarget)) }); }
      catch (error) { onChoose({ error: errorMessage(error) }); }
    }}/>
  </>;
}

function ImportRow({ entry, coordinator, action }: {
  entry: ImportProgress;
  coordinator: UploadCoordinator;
  action: (work: Promise<void>, stage: string) => void;
}) {
  const input = useRef<HTMLInputElement>(null);
  const choose = entry.root === null ? 'Choose original files' : 'Choose original folder';
  const unavailable = entry.root !== null && !supportsFolders();
  return <tr data-testid="upload-import">
    <td>
      <span className="upload-file-icon"><Icon name={entry.root === null ? 'upload' : 'folder'}/></span>
      <span className="upload-file-name"><strong>{entry.root ?? 'File import'}</strong></span>
    </td>
    <td>
      <span className={entry.error ? 'status-badge error' : 'status-badge'}>{entry.step}</span>
      {entry.error && <small role="alert" className="upload-status-detail">{entry.error}</small>}
      {entry.needsFiles && unavailable && <small className="upload-status-detail">This browser cannot select folders.</small>}
    </td>
    <td>
      {entry.totalFolders > 0 && <div>{entry.createdFolders} of {entry.totalFolders} collections created</div>}
      <div>{entry.submittedFiles} of {entry.totalFiles} files submitted</div>
      <small>Canceling keeps existing collections and submitted uploads.</small>
    </td>
    <td><div className="upload-actions">
      {!entry.running && (entry.needsFiles ? <>
        <input ref={input} type="file" multiple hidden aria-label={choose}
          {...(entry.root === null ? { accept: 'image/*,video/*' } : directoryInput)}
          onChange={event => {
            const files = readFiles(event.currentTarget);
            if (files.length) action(coordinator.reselectImport(entry.id, files), 'Checking original files');
          }}/>
        <Button className="secondary small" icon="upload" disabled={unavailable} onClick={() => input.current?.click()}>{choose}</Button>
      </> : <Button className="secondary small" icon="retry" onClick={() => action(coordinator.retryImport(entry.id), 'Retrying import')}>Retry import</Button>)}
      <Button className="secondary small" onClick={() => action(coordinator.cancelImport(entry.id), 'Canceling import')}>Cancel import</Button>
    </div></td>
  </tr>;
}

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
  const reselectInput = useRef<HTMLInputElement>(null);
  const reselectId = useRef<string | null>(null);
  const [chosen, setChosen] = useState<UploadSelection | null>(null);
  const [error, setError] = useState<UploadIssue | null>(null);
  const [dialog, setDialog] = useState<{ row: UploadRow } | { issue: UploadIssue } | null>(null);
  const failures = snapshot.rows.filter(row => row.status === 'failed' || row.status === 'error').length
    + snapshot.imports.reduce((sum, entry) => entry.error ? sum + entry.totalFiles - entry.submittedFiles : sum, 0);
  const total = pendingUploadCount(snapshot);
  function action(work: Promise<void>, stage: string) {
    setError(null);
    void work.catch((error: unknown) => setError(uploadIssue(error, stage)));
  }
  function upload(collectionId: number | null) {
    if (!chosen || 'error' in chosen) return;
    setChosen(null);
    if ('folder' in chosen) action(coordinator.addFolder(chosen.folder, collectionId), 'Preparing folder upload');
    else action(coordinator.add(chosen.files, collectionId), 'Preparing uploads');
  }
  function chooseOriginal(id: string) { reselectId.current = id; reselectInput.current?.click(); }
  const displayedError = error || snapshot.error;
  return <>
    <header className="page-header">
      <h1 className="page-title">Uploads</h1>
      <div className="header-actions"><AddMedia onChoose={selection => { setChosen(selection); setError(null); }}/></div>
    </header>
    <input ref={reselectInput} type="file" accept="image/*,video/*" hidden aria-label="Choose original file" onChange={(event) => {
      const file = event.currentTarget.files?.[0]; event.currentTarget.value = '';
      if (file && reselectId.current) action(coordinator.reselect(reselectId.current, file), 'Checking the original file');
    }}/>
    <div className="upload-summary"><div className="summary-tile"><span>Total</span><strong data-testid="upload-total">{total}</strong></div><div className="summary-tile"><span>In progress</span><strong data-testid="upload-in-progress">{total - failures}</strong></div><div className="summary-tile failed"><span>Errors</span><strong data-testid="upload-errors">{failures}</strong></div></div>
    <section className="upload-queue" aria-label="Upload queue">
      {displayedError && <div role="alert" className="form-error"><p>{displayedError.message}</p><Button className="small secondary" onClick={() => setDialog({ issue: displayedError })}>View error details</Button>{' '}{snapshot.uncertainOperations > 0 ? <Button className="small secondary" onClick={() => action(coordinator.recoverRequests(), 'Recovering an upload request')}>Retry request</Button> : <Button className="small secondary" onClick={() => { setError(null); void coordinator.refresh(); }}>Refresh</Button>}</div>}
      {total > 0 || snapshot.imports.length > 0 ? <div className="table-scroll"><table className="data-table upload-table">
        <thead><tr><th>Media</th><th>Stage</th><th>Stage progress</th><th><span className="sr-only">Action</span></th></tr></thead>
        <tbody>
          {snapshot.imports.map(entry => <ImportRow key={entry.id} entry={entry} coordinator={coordinator} action={action}/>)}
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
    {chosen && <UploadDialog selection={chosen} onClose={() => setChosen(null)} onUpload={upload}/>}
  </>;
}
