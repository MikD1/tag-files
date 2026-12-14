import type { FolderSelection } from './intake';
import type { ImportCommand, ImportReceipt, NewUploads } from './types';

export function planImport(
  selection: FolderSelection | readonly File[], parentId: number | null, uuid: () => string,
) {
  const sources = new Map<string, File>();
  const groups = new Map<number | null, NewUploads['files']>();
  const entries = 'folders' in selection ? selection.files : selection.map(file => ({ file, folder: null }));
  for (const { file, folder } of entries) {
    const clientFileId = uuid();
    const group = groups.get(folder) ?? [];
    group.push({ clientFileId, filename: file.name, size: file.size });
    groups.set(folder, group);
    sources.set(clientFileId, file);
  }
  // Tabs resuming the same import must issue the same keys even if they both
  // reach a future step before either one has saved its pending command.
  const plan: ImportReceipt = {
    id: uuid(), parentId, submittedFiles: 0, batches: [],
    folders: 'folders' in selection ? selection.folders.map(({ name, parent }) => ({ name, parent, operationId: uuid() })) : [],
  };
  for (const [folder, files] of groups) {
    for (let i = 0; i < files.length; i += 500) plan.batches.push({ folder, files: files.slice(i, i + 500), operationId: uuid() });
  }
  return { plan, sources };
}

export function nextImportCommand(plan: ImportReceipt, operationId: string, createdAt: number): ImportCommand {
  const destination = (index: number | null) => {
    if (index === null) return plan.parentId;
    const id = plan.folders[index]?.id;
    if (id === undefined) throw new Error('The saved import has no destination for this step.');
    return id;
  };
  const folder = plan.folders.find(folder => folder.id === undefined);
  if (folder) {
    const body = { name: folder.name, parentId: destination(folder.parent) };
    return { kind: 'collection', operationId: folder.operationId ?? operationId, createdAt, body };
  }
  const batch = plan.batches[0]!;
  const body = { collectionId: destination(batch.folder), files: batch.files };
  return { kind: 'create', operationId: batch.operationId ?? operationId, createdAt, body };
}
