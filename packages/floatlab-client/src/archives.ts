export type ArchiveCompression = 'gzip' | 'bzip2' | 'zstd';
export type StackImportAccepted = { operation_id: string; stack_id: string; status: string };
export interface StackArchiveApi {
  exportStackArchive(id: string, compression: ArchiveCompression, signal?: AbortSignal): Promise<Response>;
  importStackArchive(file: Blob, name: string, networkPool: string | undefined, key: string, signal?: AbortSignal): Promise<StackImportAccepted>;
}
