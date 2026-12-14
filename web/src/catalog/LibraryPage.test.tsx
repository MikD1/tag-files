import { MantineProvider } from '@mantine/core';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { createMemoryRouter, RouterProvider } from 'react-router';
import { afterEach, expect, it, vi } from 'vitest';
import type { Schema } from '../api/client';
import { invalidateLibrary } from '../api/queries';
import { defaultPreferences, type Preferences } from '../preferences';
import { LibraryPage } from './LibraryPage';

const photo: Schema<'Item'> = {
  id: 8, mediaKind: 'Image', lastViewAt: null, uploadedAt: '2026-01-01T10:00:00Z',
  description: null, tags: [], collectionId: null, isFavorite: false, viewCount: 0, durationSeconds: null,
  processingState: 'ready', version: 3, posterUrl: '/media/photo-poster',
};
const folder: Schema<'LibraryCollection'> = { id: 8, name: 'Trips', itemCount: 5, coverUrl: '/media/cover' };

function renderLibrary(path: string, fetcher: (request: Request) => Promise<Response>, view: Preferences['view'] = 'grid') {
  vi.stubGlobal('fetch', fetcher);
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } });
  const router = createMemoryRouter([
    { path: '/library', element: <LibraryPage preferences={{ ...defaultPreferences, view }} onPreferences={vi.fn()}/> },
    { path: '/content/:id', element: <h1>Viewer</h1> },
  ], { initialEntries: [path] });
  render(<MantineProvider env="test"><QueryClientProvider client={client}><RouterProvider router={router}/></QueryClientProvider></MantineProvider>);
  return { client, router };
}

afterEach(() => vi.unstubAllGlobals());

it('uses the grouped order for a blank search, preserving the type and seed for collections and navigation', async () => {
  const calls: string[] = [];
  const snapshots: Schema<'NewNavigation'>[] = [];
  const origin = '/library?q=+&photos=1&sort=Random&page=2&seed=stable';
  renderLibrary(origin, async request => {
    const url = new URL(request.url);
    calls.push(url.pathname);
    if (url.pathname === '/api/v1/navigation-contexts') {
      snapshots.push(await request.json());
      return Response.json({ contextId: crypto.randomUUID() }, { status: 201 });
    }
    expect(Object.fromEntries(url.searchParams)).toEqual({ kind: 'Image', page: '2', pageSize: '300', sort: 'Random', seed: 'stable' });
    return Response.json({
      entries: [
        { type: 'collection', collection: folder },
        { type: 'item', item: photo },
        { type: 'collection', collection: { id: 9, name: 'Trips', itemCount: 1 } },
      ],
      page: 2, totalPages: 2, totalResults: 303, pageSize: 300, seed: 'stable',
    });
  });
  const link = await screen.findByRole('link', { name: 'Trips (#8)' });
  expect(link).toHaveAttribute('href', '/library?photos=1&sort=Random&seed=stable&collectionId=8');
  expect(link).toHaveAccessibleDescription('5 items');
  const cover = link.querySelector('img')!;
  expect(cover).toHaveAttribute('src', '/media/cover');
  fireEvent.error(cover);
  expect(link.querySelector('.collection-cover-empty')).toBeVisible();
  expect(screen.getByRole('link', { name: 'Trips (#9)' })).toHaveAccessibleDescription('1 item');
  expect(screen.getByText('303 results')).toBeVisible();
  await userEvent.click(screen.getByRole('link', { name: 'Photo without tags' }));
  expect(await screen.findByRole('heading', { name: 'Viewer' })).toBeVisible();
  expect(calls).toEqual(['/api/v1/library', '/api/v1/navigation-contexts']);
  expect(snapshots).toEqual([{ origin, source: 'library', kind: 'Image', sort: 'Random', seed: 'stable' }]);
});

it.each(['q=Trips', 'categoryId=4', 'collectionId=8'])('lists individual files for %s and restores grouping on clear', async filter => {
  const calls: string[] = [];
  const { client } = renderLibrary('/library?' + filter, async request => {
    const url = new URL(request.url);
    if (url.pathname === '/api/v1/categories') return Response.json([{ id: 4, name: 'All', queryText: '', mediaKind: null }]);
    if (url.pathname === '/api/v1/collections') return Response.json([{ ...folder, parentId: null, version: 1 }]);
    calls.push(url.pathname);
    const page = { page: 1, totalPages: 1, pageSize: 300 };
    if (url.pathname === '/api/v1/items') {
      expect(url.searchParams.toString()).toContain(filter);
      return Response.json({ ...page, items: [{ ...photo, collectionId: 8 }], totalItems: 1 });
    }
    return Response.json({ ...page, entries: [{ type: 'collection', collection: folder }], totalResults: 1 });
  });
  expect(await screen.findByText('1 item')).toBeVisible();
  expect(screen.getByRole('link', { name: 'Photo without tags' })).toBeVisible();
  await userEvent.click(screen.getByRole('button', { name: 'Clear search' }));
  expect(await screen.findByText('1 result')).toBeVisible();
  expect(screen.queryByRole('link', { name: 'Photo without tags' })).not.toBeInTheDocument();
  expect(calls).toEqual(['/api/v1/items', '/api/v1/library']);
  await act(() => invalidateLibrary(client, { resetHistory: false }));
  expect(client.getQueryCache().find({ queryKey: ['items'], exact: false })?.state.isInvalidated).toBe(true);
  expect(calls.at(-1)).toBe('/api/v1/library');
  expect(calls).toHaveLength(3);
});

it('drops hidden selections and replaces a vanished last page without losing filters', async () => {
  let last: Schema<'LibraryEntry'> | undefined = { type: 'item', item: photo };
  const { client, router } = renderLibrary('/library?photos=1&sort=Random&page=2&seed=stable', async request => {
    const page = Number(new URL(request.url).searchParams.get('page'));
    const total = last ? 301 : 300;
    const entries = page === 1 ? [{ type: 'collection', collection: folder }] : last ? [last] : [];
    return Response.json({ page, entries, totalResults: total, totalPages: Math.ceil(total / 300), pageSize: 300, seed: 'stable' });
  }, 'list');
  await userEvent.click(await screen.findByRole('checkbox'));
  expect(screen.getByText('1 selected')).toBeVisible();
  // The refreshed page now ends with a collection sharing the selected item's ID.
  last = { type: 'collection', collection: folder };
  await act(() => invalidateLibrary(client));
  expect(await screen.findByRole('link', { name: 'Trips' })).toBeVisible();
  expect(screen.queryByRole('checkbox')).not.toBeInTheDocument();
  expect(screen.queryByRole('button', { name: 'Edit selected' })).not.toBeInTheDocument();
  last = undefined;
  await act(() => invalidateLibrary(client));
  await waitFor(() => expect(router.state.location.search).toBe('?photos=1&sort=Random&seed=stable'));
  expect(router.state.historyAction).toBe('REPLACE');
  expect(await screen.findByText('300 results')).toBeVisible();
});
