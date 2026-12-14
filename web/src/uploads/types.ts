import type { components } from '../api/schema';
type Schema<K extends keyof components['schemas']> = components['schemas'][K];
export type UploadSession = Schema<'UploadSession'>;
export type UploadOutcome = Schema<'UploadOutcome'>;
export type UploadsCreated = Schema<'UploadsCreated'>;
export type UploadPart = Schema<'UploadPart'>;
export type CompleteUpload = Schema<'CompleteUpload'>;
export type UploadBatch = Schema<'UploadBatch'>;
export type NewUploads = Schema<'NewUploads'>;
export type JobReceipt = Schema<'JobReceipt'>;
export type Operation = Schema<'Operation'>;
export type NewCollection = Schema<'NewCollection'>;
export type CollectionCommand = Schema<'CollectionCommand'>;
export type CreateUploads = { kind: 'create'; operationId: string; createdAt: number; body: NewUploads };
export type UploadCommand =
  | CreateUploads
  | { kind: 'complete'; operationId: string; createdAt: number; uploadId: string; body: CompleteUpload }
  | { kind: 'retry'; operationId: string; createdAt: number; uploadId: string; jobId: string }
  | { kind: 'cancel'; operationId: string; createdAt: number; uploadId: string };
export interface UploadIdentity { id: string; clientFileId: string; size: number; fingerprint: string }
export type ImportCommand = CreateUploads | { kind: 'collection'; operationId: string; createdAt: number; body: NewCollection };
export interface ImportReceipt {
  id: string;
  parentId: number | null;
  folders: { name: string; parent: number | null; id?: number; operationId?: string }[];
  batches: { folder: number | null; files: NewUploads['files']; operationId?: string }[];
  submittedFiles: number;
  command?: ImportCommand;
}
export interface UploadReceipts { version: 1; commands: UploadCommand[]; identities: UploadIdentity[]; maxParallelTransfers: number; imports?: ImportReceipt[] }
