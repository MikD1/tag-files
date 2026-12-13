import { MantineProvider } from '@mantine/core';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { createMemoryRouter, RouterProvider } from 'react-router';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { Schema } from '../api/client';
import { loadHistory } from '../api/queries';
import { RouteError } from '../App';
import { loadViewerNavigation } from '../viewer/navigation';
import { HistoryPage } from './HistoryPage';

const photo: Schema<'Item'> = {
  id: 8, mediaKind: 'Image', lastViewAt: '2026-03-02T18:10:03Z', uploadedAt: '2026-01-01T10:00:00Z',
  description: null, tags: [], collectionId: null, isFavorite: false, viewCount: 2, durationSeconds: null,
  processingState: 'ready', version: 3, posterUrl: '/media/photo-poster',
};
const video: Schema<'Item'> = { ...photo, id: 6, mediaKind: 'Video', durationSeconds: 30 };
const contextId = '00000000-0000-4000-8000-000000000001';

function renderHistory(path: string, fetcher: (request: Request) => Promise<Response>) {
  vi.stubGlobal('fetch', fetcher);
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const router = createMemoryRouter([
    { path: '/history', Component: HistoryPage, loader: ({ request }) => loadHistory(request, client), HydrateFallback: () => <p>Loading…</p> },
    { path: '/content/:id', loader: loadViewerNavigation, ErrorBoundary: RouteError, HydrateFallback: () => <p>Loading…</p>, element: <h1>Viewer</h1> },
  ], { initialEntries: [path] });
  render(<MantineProvider env="test"><QueryClientProvider client={client}><RouterProvider router={router}/></QueryClientProvider></MantineProvider>);
  return router;
}

afterEach(() => vi.unstubAllGlobals());

describe('History navigation', () => {
  it('waits for the new History order if recording a view interrupts the return request', async () => {
    const client = new QueryClient();
    const fetcher = vi.fn(async () => Response.json({ items: [photo, video], page: 1, totalPages: 1, totalItems: 2, pageSize: 300 }));
    fetcher.mockImplementationOnce(() => new Promise<Response>(() => {}));
    vi.stubGlobal('fetch', fetcher);

    const loading = loadHistory(new Request('http://localhost/history'), client);
    expect(fetcher).toHaveBeenCalledTimes(1);
    await client.resetQueries({ queryKey: ['history'] });
    await loading;
    expect(fetcher).toHaveBeenCalledTimes(2);
    expect(client.getQueryData(['history', 1])).toMatchObject({ items: [photo, video] });
  });

  it('renders the loaded rows if a view clears the cache just before History mounts', async () => {
    const client = new QueryClient();
    const fetcher = vi.fn(() => new Promise<Response>(() => {}));
    fetcher.mockResolvedValueOnce(Response.json({ items: [photo], page: 1, totalPages: 1, totalItems: 1, pageSize: 300 }));
    vi.stubGlobal('fetch', fetcher);
    const router = createMemoryRouter([{
      path: '/history', Component: HistoryPage, HydrateFallback: () => null,
      loader: async ({ request }) => {
        const result = await loadHistory(request, client);
        await client.resetQueries({ queryKey: ['history'], type: 'inactive' });
        return result;
      },
    }], { initialEntries: ['/history'] });
    render(<MantineProvider env="test"><QueryClientProvider client={client}><RouterProvider router={router}/></QueryClientProvider></MantineProvider>);
    expect(await screen.findByRole('link', { name: 'Photo without tags' })).toBeVisible();
    expect(fetcher).toHaveBeenCalledTimes(2);
  });

  it.each([
    { count: 20_001, source: { orderedIds: [6, 8] } },
    { count: 20_000, source: { anchorId: 8 } },
  ])('opens the viewer using the History source for $count items', async ({ count, source }) => {
    const origin = '/history?page=67';
    const calls: Schema<'NewNavigation'>[] = [];
    const router = renderHistory(origin, async request => {
      const url = new URL(request.url);
      if (url.pathname === '/api/v1/history') {
        expect(Object.fromEntries(url.searchParams)).toEqual({ page: '67', pageSize: '300' });
        return Response.json({ items: [video, photo], totalItems: count, totalPages: 67, pageSize: 300, page: 67 });
      }
      expect(url.pathname).toBe('/api/v1/navigation-contexts');
      calls.push(await request.json() as Schema<'NewNavigation'>);
      return Response.json({ contextId }, { status: 201 });
    });
    const preview = await screen.findByRole('link', { name: 'Photo without tags' });
    const copied = preview.getAttribute('href')!;
    const expected = { origin, source: 'history', ...source };
    await userEvent.click(preview);
    expect(await screen.findByRole('heading', { name: 'Viewer' })).toBeVisible();
    expect(calls).toEqual([expected]);

    await act(() => router.navigate(copied));
    expect(calls).toEqual([expected, expected]);
    expect(new URLSearchParams(router.state.location.search).has('historyIds')).toBe(false);
    expect(router.state.location.pathname).toBe('/content/8');
    expect(new URLSearchParams(router.state.location.search).get('origin')).toBe(origin);
  });

  it('opens a copied History preview link with its own snapshot and replaces the plain URL', async () => {
    const origin = '/history?page=2';
    const fetcher = vi.fn(async (request: Request) => {
      expect(new URL(request.url).pathname).toBe('/api/v1/navigation-contexts');
      expect(await request.json()).toEqual({ source: 'history', origin, anchorId: 8 });
      return Response.json({ contextId }, { status: 201 });
    });
    const router = renderHistory(`/content/8?${new URLSearchParams({ origin })}`, fetcher);
    expect(await screen.findByRole('heading', { name: 'Viewer' })).toBeVisible();
    expect(new URLSearchParams(router.state.location.search).get('context')).toBe(contextId);
    expect(new URLSearchParams(router.state.location.search).get('origin')).toBe(origin);
    expect(router.state.historyAction).toBe('REPLACE');
    expect(fetcher).toHaveBeenCalledTimes(1);
  });

  it.each([
    ['duplicates', '6.8.8'],
    ['missing anchor', '6.7'],
    ['unsafe integer', '8.9007199254740992'],
    ['invalid ID', '7.8.0'],
    ['too many IDs', Array.from({ length: 301 }, (_, i) => i + 1).join('.')],
    ['overlong hint', '8.' + '1'.repeat(5100)],
  ])('uses the clicked item when a copied page order has %s', async (_label, hint) => {
    const search = new URLSearchParams({ origin: '/history', historyIds: hint });
    const fetcher = vi.fn(async (request: Request) => {
      expect(await request.json()).toEqual({ origin: '/history', source: 'history', anchorId: 8 });
      return Response.json({ contextId }, { status: 201 });
    });
    const router = renderHistory(`/content/8?${search}`, fetcher);
    expect(await screen.findByRole('heading', { name: 'Viewer' })).toBeVisible();
    expect(new URLSearchParams(router.state.location.search).has('historyIds')).toBe(false);
    expect(fetcher).toHaveBeenCalledTimes(1);
  });

  it.each(['/content/8', '/content/8?origin=%2Flibrary', '/content/invalid?origin=%2Fhistory',
    `/content/8?origin=%2Fhistory&context=${contextId}`])('keeps the existing viewer entry %s', async path => {
    const fetcher = vi.fn(async () => { throw new Error('Unexpected snapshot request'); });
    renderHistory(path, fetcher);
    expect(await screen.findByRole('heading', { name: 'Viewer' })).toBeVisible();
    expect(fetcher).not.toHaveBeenCalled();
  });

  it('preserves the History return page if opening a copied link fails', async () => {
    renderHistory('/content/8?origin=%2Fhistory%3Fpage%3D2', async () =>
      Response.json({ detail: 'Could not open snapshot' }, { status: 503 }));
    expect(await screen.findByRole('alert')).toHaveTextContent('Could not open snapshot');
    expect(screen.getByRole('link', { name: 'Back to History' })).toHaveAttribute('href', '/history?page=2');
  });

  it('returns to the last available page after its only row was deleted', async () => {
    const requested: number[] = [];
    const router = renderHistory('/history?page=2', async request => {
      const page = Number(new URL(request.url).searchParams.get('page'));
      requested.push(page);
      return Response.json({ page, items: page === 2 ? [] : [photo], totalItems: 300, pageSize: 300, totalPages: 1 });
    });
    expect(await screen.findByRole('link', { name: 'Photo without tags' })).toBeVisible();
    expect(router.state.location.search).toBe('');
    expect(requested).toEqual([2, 1]);
  });

  it('offers a retry on failure and shows the empty state after a successful read', async () => {
    let count = 0;
    renderHistory('/history', async () => {
      if (++count === 1) return Response.json({ detail: 'Could not load history' }, { status: 503 });
      return Response.json({ items: [], totalItems: 0, page: 1, totalPages: 0, pageSize: 300 });
    });
    expect(await screen.findByRole('alert')).toHaveTextContent('Could not load history');
    expect(count).toBe(1);
    expect(screen.queryByText('No viewed media yet')).not.toBeInTheDocument();
    await userEvent.click(screen.getByRole('button', { name: 'Try again' }));
    expect(await screen.findByRole('heading', { name: 'No viewed media yet' })).toBeVisible();
  });
});
