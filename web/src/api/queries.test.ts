import { QueryClient } from '@tanstack/react-query';
import { afterEach, expect, it, vi } from 'vitest';
import { readLibrary } from '../catalog/url';
import { invalidateLibrary, libraryQuery } from './queries';

afterEach(() => vi.unstubAllGlobals());

it.each(['/library', '/library?q=travel'])('refreshes %s when publication overtakes a route load', async path => {
  const client = new QueryClient();
  const options = libraryQuery(readLibrary(new URL(path, location.origin)));
  const before = { page: 1, totalPages: 0, pageSize: 300 };
  let release!: () => void;
  const slow = new Promise<void>(resolve => { release = resolve; });
  const fetcher = vi.fn()
    .mockImplementationOnce(async () => { await slow; return Response.json(before); })
    .mockResolvedValueOnce(Response.json({ ...before, totalPages: 1 }));
  vi.stubGlobal('fetch', fetcher);
  const loaded = client.ensureQueryData(options);
  expect(fetcher).toHaveBeenCalledTimes(1);
  await invalidateLibrary(client, { resetHistory: false });
  release();
  expect((await loaded).totalPages).toBe(1);
  expect(fetcher).toHaveBeenCalledTimes(2);
  expect(client.getQueryData(options.queryKey)?.totalPages).toBe(1);
});
