import { useMemo, useState } from 'react';
import { Modal, Select } from '@mantine/core';
import { useQuery } from '@tanstack/react-query';
import { errorMessage } from '../api/client';
import { collectionsQuery } from '../api/queries';
import { collectionOptions } from '../catalog/collections';
import { Button } from '../components/Button';
import { Icon } from '../components/Icon';
import type { FolderSelection } from './intake';

export type UploadSelection = { files: File[] } | { folder: FolderSelection } | { error: string };

function count(value: number, noun: string) {
  return `${value} ${noun}${value === 1 ? '' : 's'}`;
}

export function UploadDialog({ selection, onClose, onUpload }: {
  selection: UploadSelection;
  onClose: () => void;
  onUpload: (collectionId: number | null) => void;
}) {
  const [collection, setCollection] = useState<string | null>(null);
  const folder = 'folder' in selection ? selection.folder : null;
  const collectionId = collection === null ? null : Number(collection);
  const valid = !('error' in selection) && folder?.files.length !== 0;
  const collections = useQuery({ ...collectionsQuery, enabled: valid, refetchOnMount: folder ? 'always' : true });
  const options = useMemo(() => collectionOptions(collections.data ?? []), [collections.data]);
  const destination = options.find(option => option.value === collection);
  const missing = collection !== null && !destination;
  const conflict = folder && collections.data?.some(entry =>
    entry.parentId === collectionId && entry.name === folder.root);
  const checking = !!folder && (collections.isPending || collections.isFetching || collections.isError);
  return <Modal opened onClose={onClose} title={'files' in selection ? 'Upload media' : 'Upload folder'}
    closeButtonProps={{ 'aria-label': 'Close upload dialog' }} centered
    classNames={{ content: 'production-dialog', header: 'production-dialog-header' }}>
    {'error' in selection && <p role="alert" className="form-error">{selection.error}</p>}
    {'files' in selection && <p>{count(selection.files.length, 'file')} selected</p>}
    {folder && <>
      <div className="upload-folder-preview">
        <Icon name="folder"/>
        <div>
          <strong><bdi>{folder.root}</bdi></strong>
          <div>{count(folder.files.length, 'file')} · {count(folder.folders.length, 'collection')} · {folder.skipped} skipped</div>
        </div>
      </div>
      {!valid && <p role="alert" className="form-error">No supported photos or videos were found. Choose a folder with nonempty media files up to 20 GiB each.</p>}
    </>}
    {valid && <>
      <Select label={folder ? 'Parent collection' : 'Collection'} placeholder="No collection"
        searchable clearable={!folder} allowDeselect={!folder} nothingFoundMessage="No collections found"
        value={collection ?? (folder ? 'root' : null)} onChange={value => setCollection(value === 'root' ? null : value)}
        data={folder ? [{ value: 'root', label: 'Top level' }, ...options] : options}
        rightSection={<Icon name="chevrons-up-down" className="upload-collection-chevron"/>}
        renderOption={({ option, checked }) => <>{checked && <Icon name="check" className="upload-collection-check"/>}<span>{option.label}</span></>}/>
      {folder && !missing && <p className="upload-destination">Destination<br/>
        <bdi>{destination?.label ?? 'Top level'}</bdi> › <bdi>{folder.root}</bdi>
      </p>}
      {conflict && <p role="alert" className="upload-conflict">A collection with this name already exists here. Uploading creates a separate tree.</p>}
      {missing && <p role="alert" className="form-error">This collection is no longer available. Choose another destination.</p>}
      {collections.error && <div role="alert" className="form-error">
        {errorMessage(collections.error)} <Button className="small secondary" onClick={() => void collections.refetch()}>Retry</Button>
      </div>}
    </>}
    <div className="entity-footer upload-dialog-actions">
      <Button className="secondary" onClick={onClose}>Cancel</Button>
      <Button className="primary" disabled={!valid || checking || missing} onClick={() => onUpload(collectionId)}>Upload</Button>
    </div>
  </Modal>;
}
