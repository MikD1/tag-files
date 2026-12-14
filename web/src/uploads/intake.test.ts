import { describe, expect, it } from 'vitest';
import { previewFolder } from './intake';

function entry(path: string, type = '', contents = 'sample') {
  const file = new File([contents], path.split('/').at(-1)!, { type });
  Object.defineProperty(file, 'webkitRelativePath', { value: path });
  return file;
}

describe('folder preview', () => {
  it('keeps each file in its direct collection, including duplicate basenames across branches', () => {
    const files = ['abc/img1.jpg', 'abc/img2.jpg', 'abc/xyz/img3.jpg', 'abc/XYZ/img3.jpg'].map(path => entry(path));
    const result = previewFolder(files);
    expect(result.root).toBe('abc');
    expect(result.folders).toEqual([
      { name: 'abc', parent: null }, { name: 'xyz', parent: 0 }, { name: 'XYZ', parent: 0 },
    ]);
    expect(result.files.map(({ file, folder }) => [file.name, folder])).toEqual([
      ['img1.jpg', 0], ['img2.jpg', 0], ['img3.jpg', 1], ['img3.jpg', 2],
    ]);
    expect(result.skipped).toBe(0);
  });

  it('preserves intermediate nodes and exact Unicode names only on paths to eligible files', () => {
    const result = previewFolder([
      entry('Фото/ignored/notes.txt', 'text/plain'),
      entry('Фото/é/📸/1.HEIC', 'application/octet-stream'),
      entry('Фото/e\u0301/📸/2', 'video/quicktime'),
      entry('Фото/ignored/empty.jpg', 'image/jpeg', ''),
      entry('Фото/ignored/diagram.svg', 'image/svg+xml'),
      entry('Фото/é/📸/photo', 'image/avif'),
    ]);
    expect(result.folders).toEqual([
      { name: 'Фото', parent: null },
      { name: 'é', parent: 0 }, { name: '📸', parent: 1 },
      { name: 'e\u0301', parent: 0 }, { name: '📸', parent: 3 },
    ]);
    expect(result.files.map(item => item.folder)).toEqual([2, 4, 2]);
    expect(result.skipped).toBe(3);
  });

  it('reports an empty or unsupported-only selection without creating a root', () => {
    expect(() => previewFolder([])).toThrow(/empty/);
    const huge = entry('abc/big.mp4');
    Object.defineProperty(huge, 'size', { value: 20 * 1024 ** 3 + 1 });
    expect(previewFolder([huge, entry('abc/other/song.mp3', 'audio/mpeg')]))
      .toEqual({ root: 'abc', files: [], folders: [], skipped: 2 });
  });

  it.each(['img.jpg', '/abc/img.jpg', 'C:/abc/img.jpg', 'abc//img.jpg', 'abc/./img.jpg', 'abc/../img.jpg',
    'abc/def\\ghi/img.jpg', 'abc/img\0.jpg', 'abc/\uD800/img.jpg', 'abc/'])('rejects unsafe or incomplete paths (%j)', path => {
    expect(() => previewFolder([entry(path)])).toThrow(/path/);
  });

  it('rejects missing path metadata, mismatched basenames, ambiguous paths and multiple roots', () => {
    expect(() => previewFolder([new File(['x'], 'img.jpg')])).toThrow(/relative path/);
    const wrong = new File(['x'], 'wrong.jpg');
    Object.defineProperty(wrong, 'webkitRelativePath', { value: 'abc/img.jpg' });
    expect(() => previewFolder([wrong])).toThrow(/relative path/);
    expect(() => previewFolder([entry('abc/i.jpg'), entry('abc/i.jpg')])).toThrow(/same relative path/);
    expect(() => previewFolder([entry('abc/i.jpg'), entry('xyz/i.jpg')])).toThrow(/single root/);
  });

  it('applies the collection name limit in UTF-16 code units before any upload', () => {
    const name = '📷'.repeat(100);
    expect(previewFolder([entry(`${name}/1.jpg`)]).root).toBe(name);
    expect(() => previewFolder([entry('abc/1.jpg'), entry(`abc/${name}x/2.jpg`)]))
      .toThrow(/200 UTF-16 code units/);
  });
});
