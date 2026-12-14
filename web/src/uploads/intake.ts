export interface FolderSelection {
  root: string;
  folders: { name: string; parent: number | null }[];
  files: { file: File; folder: number }[];
  skipped: number;
}

// Browser hints only. The server probes the uploaded bytes and verifies the codecs.
const imageType = /^image\/(?:jpeg|png|apng|webp|gif|bmp|tiff|avif|heic|heif)$/i;
const videoType = /^video\/(?:mp4|quicktime|x-m4v|x-matroska|webm|x-msvideo|mp2t)$/i;
const mediaExtension = /\.(?:jpe?g|jpe|jfif|a?png|webp|gif|bmp|tiff?|avif|heic|heif|mp4|m4v|mov|qt|mkv|webm|avi|ts|mts|m2ts)$/i;

function eligible(file: File) {
  return file.size > 0 && file.size <= 20 * 1024 ** 3
    && (imageType.test(file.type) || videoType.test(file.type) || mediaExtension.test(file.name));
}

function folderNames(file: File) {
  const parts = file.webkitRelativePath?.split('/') ?? [];
  if (parts.length < 2 || parts.at(-1) !== file.name) {
    throw new Error('The browser did not provide a matching relative path for every file. Choose the folder again.');
  }
  if (/^[a-z]:/i.test(parts[0]!) || parts.some(name =>
    !name || name === '.' || name === '..' || name.includes('\\') || name.includes('\0') || /\p{Surrogate}/u.test(name))) {
    throw new Error('A folder path contains an empty or unsafe name. Rename it and choose the folder again.');
  }
  parts.pop();
  const tooLong = parts.find(name => name.length > 200);
  if (tooLong) {
    throw new Error(`The folder “${tooLong}” exceeds the collection name limit of 200 UTF-16 code units. Shorten it and try again.`);
  }
  if ([...file.name].length > 1024) throw new Error('A file name exceeds the limit of 1024 characters.');
  return parts;
}

export function previewFolder(files: readonly File[]): FolderSelection {
  if (!files.length) throw new Error('This folder is empty. Choose a folder with photos or videos.');
  const selection: FolderSelection = { root: '', folders: [], files: [], skipped: 0 };
  const paths = new Set<string>();
  const folders = new Map<string, number>();
  for (const file of files) {
    const names = folderNames(file);
    selection.root ||= names[0]!;
    if (names[0] !== selection.root) throw new Error('Choose a single root folder for this upload.');
    if (paths.has(file.webkitRelativePath)) throw new Error('Two files have the same relative path. Choose the folder again.');
    paths.add(file.webkitRelativePath);
    if (!eligible(file)) {
      selection.skipped++;
      continue;
    }

    // Insert only paths to eligible files. The parent index identifies the entire prefix.
    let parent: number | null = null;
    for (const name of names) {
      const key = `${parent}/${name}`;
      let index = folders.get(key);
      if (index === undefined) {
        index = selection.folders.length;
        folders.set(key, index);
        selection.folders.push({ name, parent });
      }
      parent = index;
    }
    selection.files.push({ file, folder: parent! });
  }
  return selection;
}
