import { expect, it } from 'vitest';
import type { Schema } from '../api/client';
import { collectionNames, collectionOptions, collectionPath, siblingNames } from './collections';

function node(id: number, name: string, parentId: number | null = null): Schema<'Collection'> {
  return { id, name, parentId, version: 1, itemCount: 0 };
}

it('builds unambiguous paths by ID across duplicate branches, literal separators and reserved options', () => {
  const directory = [
    node(5, '旅', 3), node(6, '旅', 4), node(3, 'a/b', 1), node(4, 'a/b', 2),
    node(1, 'root'), node(2, 'root'), node(7, 'root (#1)'), node(8, 'Top level'),
    node(9, 'No collection'), node(10, 'root › a/b › 旅'),
  ];
  expect(collectionOptions(directory).map(option => option.label)).toEqual([
    'root › a/b › 旅 (#5)', 'root › a/b › 旅 (#6)', 'root › a/b (#3)', 'root › a/b (#4)',
    'root (#1) (#1)', 'root (#2)', 'root (#1)', 'Top level (#8)', 'No collection (#9)', 'root › a/b › 旅 (#10)',
  ]);
  expect(collectionPath(directory, 5).map(node => node.id)).toEqual([1, 3, 5]);
  expect(collectionOptions(directory, 1)).toEqual(collectionOptions(directory).filter(option => !['1', '3', '5'].includes(option.value)));
});

it('does not impose a depth limit or depend on the directory order', () => {
  const directory = Array.from({ length: 1_500 }, (_, i) => node(i + 1, 'x', i || null)).reverse();
  expect(collectionPath(directory, 1_500)).toHaveLength(1_500);
  expect(collectionOptions(directory, 2)).toEqual([{ value: '1', label: 'x' }]);
});


it('disambiguates sibling cards and breadcrumbs within each parent, and edit labels across search results', () => {
  const rows = [node(1, 'a'), node(2, 'b'), node(3, 'leaf', 1), node(4, 'leaf', 1), node(5, 'leaf', 2)];
  expect([...siblingNames(rows).values()]).toEqual(['a', 'b', 'leaf (#3)', 'leaf (#4)', 'leaf']);
  expect([...collectionNames(rows).values()]).toEqual(['a', 'b', 'leaf (#3)', 'leaf (#4)', 'leaf (#5)']);
});
