import type { Schema } from '../api/client';

type Collection = Schema<'Collection'>;

function takePath(remaining: Map<number, Collection>, id: number) {
  const path: Collection[] = [];
  let current = remaining.get(id);
  while (current) {
    path.push(current);
    remaining.delete(current.id);
    current = current.parentId === null ? undefined : remaining.get(current.parentId);
  }
  return path.reverse();
}

export function collectionPath(directory: Collection[], id: number) {
  return takePath(new Map(directory.map(entry => [entry.id, entry])), id);
}

function uniqueLabels(entries: Map<number, string>, reserved: string[] = []) {
  const seen = new Set(reserved);
  const duplicates = new Set<string>();
  for (const label of entries.values()) {
    if (seen.has(label)) duplicates.add(label);
    seen.add(label);
  }
  for (const [id, label] of entries) {
    if (!duplicates.has(label)) continue;
    // A literal name can even contain the disambiguating suffix.
    let distinct = label;
    do { distinct += ` (#${id})`; } while (seen.has(distinct));
    entries.set(id, distinct);
  }
  return entries;
}

export function collectionNames(directory: Pick<Collection, 'id' | 'name'>[]) {
  return uniqueLabels(new Map(directory.map(entry => [entry.id, entry.name])));
}

export function siblingNames(directory: Collection[]) {
  const families = new Map<number | null, Collection[]>();
  for (const entry of directory) {
    const siblings = families.get(entry.parentId);
    if (siblings) siblings.push(entry);
    else families.set(entry.parentId, [entry]);
  }
  const names = new Map<number, string>();
  for (const siblings of families.values()) {
    for (const [id, name] of collectionNames(siblings)) names.set(id, name);
  }
  return names;
}

// Derive display paths from IDs. Names may repeat or contain literal separators.
export function collectionLabels(directory: Collection[], excludedBranch?: number) {
  const remaining = new Map(directory.map(entry => [entry.id, entry]));
  const paths = new Map<number, string>();
  const excluded = new Set<number>();
  for (const entry of directory) {
    // Visit each node once, from the nearest known ancestor down.
    for (const { id, parentId, name } of takePath(remaining, entry.id)) {
      const prefix = parentId === null ? undefined : paths.get(parentId);
      paths.set(id, prefix === undefined ? name : `${prefix} › ${name}`);
      if (id === excludedBranch || (parentId !== null && excluded.has(parentId))) excluded.add(id);
    }
  }
  uniqueLabels(paths, ['Top level', 'No collection']);
  for (const id of excluded) paths.delete(id);
  return paths;
}

export function collectionOptions(directory: Collection[], excludedBranch?: number) {
  const labels = collectionLabels(directory, excludedBranch);
  return directory.filter(entry => labels.has(entry.id)).map(({ id }) => ({
    value: String(id), label: labels.get(id)!,
  }));
}
