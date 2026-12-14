import { afterEach, describe, expect, it, vi } from 'vitest';
import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MantineProvider } from '@mantine/core';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { MemoryRouter, Routes, Route } from 'react-router';
import { defaultPreferences } from '../preferences';
import { LibraryPage } from './LibraryPage';
import { OrganizationPage } from './OrganizationPage';
import type { Schema } from '../api/client';
function setup(lost = false) {
  const writes: { key: string; body: { name: string } }[] = [];
  const operations = new Map<string, Schema<'Operation'>>();
  let lookupOffline = lost;
  vi.stubGlobal('fetch', async (request: Request) => {
    const path = new URL(request.url).pathname;
    if (request.method === 'POST' && path === '/api/v1/tags') {
      const key = request.headers.get('Idempotency-Key')!;
      const body = await request.json() as { name: string };
      const prior = writes.find((write) => write.key === key);
      writes.push({ key, body });
      if (prior && prior.body.name !== body.name) return Response.json({ title: 'Key conflict', status: 409 }, { status: 409 });
      const status = body.name.includes('_') ? 422 : 201;
      const result = status === 422 ? { title: 'Invalid tag name', status: 422 } : { operationId: key, resource: { id: 7, name: body.name, version: 1 } };
      operations.set(key, { operationId: key, state: status === 422 ? 'failed' : 'completed', httpStatus: status, result, createdAt: new Date().toISOString(), expiresAt: new Date(Date.now() + 604800000).toISOString() });
      if (lost) throw new TypeError('response lost');
      return Response.json(result, { status });
    }
    if (path.startsWith('/api/v1/operations/')) {
      if (lookupOffline) throw new TypeError('operation lookup offline');
      const receipt = operations.get(path.split('/').at(-1)!);
      return receipt ? Response.json(receipt) : Response.json({ title: 'Not found', status: 404 }, { status: 404 });
    }
    return Response.json([]);
  });
  const cache = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity }, mutations: { retry: false } } });
  cache.setQueryData(['tags'], []); cache.setQueryData(['tag-statistics'], []);
  render(<MantineProvider env="test"><QueryClientProvider client={cache}><MemoryRouter><OrganizationPage kind="tags"/></MemoryRouter></QueryClientProvider></MantineProvider>);
  return { writes, enableLookup: () => { lookupOffline = false; } };
}
afterEach(() => vi.unstubAllGlobals());
describe('organization create receipts', () => {
  it('saves a corrected tag after422 with a new body-bound operation key', async () => {
    const { writes } = setup(); const user = userEvent.setup();
    await user.click(screen.getByRole('button', { name: 'New tag' }));
    await user.type(screen.getByRole('textbox', { name: 'Name' }), 'a_b');
    await user.click(screen.getByRole('button', { name: 'Save' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('Invalid tag name');
    await user.clear(screen.getByRole('textbox', { name: 'Name' })); await user.type(screen.getByRole('textbox', { name: 'Name' }), 'a-b');
    await user.click(screen.getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
    expect(writes.map((write) => write.body)).toEqual([{ name: 'a_b' }, { name: 'a-b' }]);
    expect(writes[1]!.key).not.toBe(writes[0]!.key);
  });
  it('resolves a lost original success before accepting edited input and never creates a second entity', async () => {
    const { writes, enableLookup } = setup(true); const user = userEvent.setup();
    await user.click(screen.getByRole('button', { name: 'New tag' }));
    await user.type(screen.getByRole('textbox', { name: 'Name' }), 'original');
    await user.click(screen.getByRole('button', { name: 'Save' }));
    expect(await screen.findByRole('alert')).toBeVisible();
    await user.clear(screen.getByRole('textbox', { name: 'Name' })); await user.type(screen.getByRole('textbox', { name: 'Name' }), 'edited');
    enableLookup(); await user.click(screen.getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
    expect(writes).toHaveLength(1); expect(writes[0]!.body).toEqual({ name: 'original' });
  });
});

it('offers only legal parents and sends an explicit null when moving a branch to top level', async () => {
  const cache = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } });
  cache.setQueryData(['collections'], [
    { id: 2, name: 'child', parentId: 1, itemCount: 0, version: 3 },
    { id: 3, name: 'leaf', parentId: 2, itemCount: 0, version: 1 },
    { id: 1, name: 'root', parentId: null, itemCount: 0, version: 1 },
  ]);
  const writes: Request[] = [];
  vi.stubGlobal('fetch', async (request: Request) => {
    writes.push(request);
    return Response.json({ id: 2, name: 'child', parentId: null, itemCount: 0, version: 4 });
  });
  const user = userEvent.setup();
  render(<MantineProvider env="test"><QueryClientProvider client={cache}><MemoryRouter><OrganizationPage kind="collections"/></MemoryRouter></QueryClientProvider></MantineProvider>);
  expect(screen.getByRole('link', { name: 'root' })).toBeVisible();
  expect(screen.queryByRole('link', { name: /child/ })).not.toBeInTheDocument();
  await user.type(screen.getByRole('searchbox'), 'child');
  expect(screen.getByRole('link', { name: 'root › child' })).toHaveAttribute('href', '/library?collectionId=2');
  await user.click(screen.getByRole('button', { name: 'Edit child' }));
  const parent = screen.getByRole('combobox', { name: 'Parent collection' });
  expect(parent).toHaveValue('root');
  await user.clear(parent);
  expect((await screen.findAllByRole('option')).map(option => option.textContent)).toEqual(['Top level', 'root']);
  await user.click(screen.getByRole('option', { name: 'Top level' }));
  await user.click(screen.getByRole('button', { name: 'Delete' }));
  expect(screen.getByRole('alert')).toHaveTextContent(/subcollections move up one level.*pending uploads/);
  expect(writes).toHaveLength(0);
  await user.click(screen.getByRole('button', { name: 'Save' }));
  await waitFor(() => expect(writes).toHaveLength(1));
  expect(writes[0]!.method).toBe('PATCH');
  expect(writes[0]!.headers.get('If-Match')).toBe('"3"');
  expect(await writes[0]!.json()).toEqual({ name: 'child', parentId: null });
});

it('makes same-named children distinct in search, browsing and breadcrumbs', async () => {
  const cache = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } });
  cache.setQueryData(['collections'], [
    { id: 1, name: 'Root', parentId: null, itemCount: 0, version: 1 },
    { id: 2, name: 'Trips', parentId: 1, itemCount: 0, version: 1 },
    { id: 3, name: 'Trips', parentId: 1, itemCount: 0, version: 1 },
  ]);
  vi.stubGlobal('fetch', async () => Response.json({ items: [], totalItems: 0, totalPages: 0, page: 1, pageSize: 300 }));
  const user = userEvent.setup();
  render(<MantineProvider env="test"><QueryClientProvider client={cache}><MemoryRouter initialEntries={['/collections?search=Trips']}>
    <Routes>
      <Route path="/collections" element={<OrganizationPage kind="collections"/>}/>
      <Route path="/library" element={<LibraryPage preferences={defaultPreferences} onPreferences={vi.fn()}/>}/>
    </Routes>
  </MemoryRouter></QueryClientProvider></MantineProvider>);
  expect(screen.getByRole('button', { name: 'Edit Trips (#3)' })).toBeVisible();
  await user.click(screen.getByRole('link', { name: 'Root › Trips (#2)' }));
  expect(screen.getByRole('heading', { name: 'Trips (#2)', level: 1 })).toBeVisible();
  await user.click(screen.getByRole('link', { name: 'Root' }));
  expect(screen.getByRole('link', { name: 'Trips (#2)' })).toHaveAttribute('href', '/library?collectionId=2');
  await user.click(screen.getByRole('link', { name: 'Trips (#3)' }));
  expect(screen.getByRole('heading', { name: 'Trips (#3)', level: 1 })).toBeVisible();
});
