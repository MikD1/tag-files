import { afterEach, describe, expect, it, vi } from 'vitest';
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MantineProvider } from '@mantine/core';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { createMemoryRouter, RouterProvider } from 'react-router';
import { ViewerPage } from './ViewerPage';
import type { Schema } from '../api/client';
const context = '00000000-0000-4000-8000-000000000001';
const base: Schema<'Item'> = { id: 1, mediaKind: 'Image', description: 'private metadata', uploadedAt: '2026-01-01T00:00:00Z', tags: [{ id: 2, name: 'Cat', version: 1 }, { id: 1, name: 'cat', version: 1 }], collectionId: 7, isFavorite: false, viewCount: 0, lastViewAt: null, durationSeconds: null, processingState: 'ready', version: 5, contentUrl: '/media/primary' };
function page(items: Schema<'Item'>[], size: number) {
  return { items: items.slice(0, size), totalItems: items.length, page: 1, pageSize: size, totalPages: Math.ceil(items.length / size) };
}
async function loadPhoto(src: string) {
  const photo = await waitFor(() => {
    const element = document.querySelector<HTMLImageElement>(`.viewer-image[src="${src}"]`);
    expect(element).not.toBeNull();
    return element!;
  });
  photo.decode = () => Promise.resolve();
  await act(async () => { fireEvent.load(photo); });
}
function setup(options: { related?: number; siblings?: number; untagged?: boolean; expired?: boolean; viewReceipt?: Promise<Schema<'Item'>> } = {}) {
  const calls: { method: string; path: string; body: unknown; headers: Headers }[] = [];
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity }, mutations: { retry: false } } });
  client.setQueryData(['item', 1], options.untagged ? { ...base, tags: [] } : base);
  client.setQueryData(['collections'], [{ id: 7, name: 'Trips', version: 1, itemCount: 1 }]);
  client.setQueryData(['tags'], base.tags);
  vi.stubGlobal('fetch', async (request: Request) => {
    const url = new URL(request.url);
    const body: unknown = request.method === 'GET' || request.method === 'DELETE' ? null : await request.json();
    calls.push({ method: request.method, path: url.pathname, body, headers: request.headers });
    let result: unknown;
    if (url.pathname.endsWith('/neighbors')) result = { expired: options.expired ?? false, origin: { route: '/library?page=3&sort=UploadedAsc', sort: 'UploadedAsc' }, total: 72, position: 25, previousId: 9, nextId: 11 };
    else if (url.pathname.endsWith('/similar')) {
      const matches = Array.from({ length: options.related ?? 0 }, (_, index) => ({ ...base, id: 20 - index, collectionId: null }));
      result = page(matches, Number(url.searchParams.get('pageSize')));
    }
    else if (url.pathname.endsWith('/views')) result = await (options.viewReceipt ?? { ...base, viewCount: 1, version: 6 });
    else if (url.pathname.endsWith('/favorite')) result = { ...base, isFavorite: (body as { isFavorite: boolean }).isFavorite, version: 6 };
    else if (request.method === 'DELETE') return new Response(null, { status: 204 });
    else if (url.pathname === '/api/v1/items') {
      const members = Array.from({ length: options.siblings ?? 0 }, (_, index) => ({ ...base, id: index + 2 }));
      result = page([base, ...members], Number(url.searchParams.get('pageSize')));
    }
    else if (url.pathname.startsWith('/api/v1/items/')) {
      const id = Number(url.pathname.split('/').at(-1));
      result = id === base.id ? base : { ...base, id, viewCount: 4, contentUrl: `/media/photo-${id}` };
    }
    else throw new Error(`Unexpected API route: ${request.method} ${url.pathname}`);
    return new Response(JSON.stringify(result), { status: 200, headers: { 'Content-Type': 'application/json' } });
  });
  const router = createMemoryRouter([
    { path: '/content/:id', Component: ViewerPage },
    { path: '/library', element: <h1>Results</h1> },
  ], { initialEntries: [`/content/1?context=${context}&origin=%2Flibrary%3Fpage%3D2`] });
  render(<MantineProvider env="test" theme={{ components: { Popover: { defaultProps: { hideDetached: false } } } }}><QueryClientProvider client={client}><RouterProvider router={router}/></QueryClientProvider></MantineProvider>);
  return { calls, client };
}
afterEach(() => vi.unstubAllGlobals());
describe('canonical inline viewer', () => {
  it.each([
    { previous: '/library', state: { resultsKey: 'results' }, action: 'POP' },
    { previous: '/uploads', state: null, action: 'PUSH' },
  ])('returns from a missing item with $action when opened from $previous', async ({ previous, state, action }) => {
    vi.stubGlobal('fetch', async () => Response.json({ detail: 'Deleted' }, { status: 404 }));
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const router = createMemoryRouter([
      { path: '/content/:id', Component: ViewerPage },
      { path: '/library', element: <h1>Results</h1> },
      { path: '/uploads', element: <h1>Uploads</h1> },
    ], { initialEntries: [{ pathname: previous, key: 'results' }, { pathname: '/content/1', search: '?origin=%2Flibrary', state }] });
    render(<QueryClientProvider client={client}><RouterProvider router={router}/></QueryClientProvider>);
    await screen.findByRole('heading', { name: 'Media not found' });
    await userEvent.click(screen.getByRole('link', { name: 'Back to results' }));
    expect(await screen.findByRole('heading', { name: 'Results' })).toBeVisible();
    expect(router.state.historyAction).toBe(action);
  });
  it('keeps zoom through rotation, resets both together and preserves browser zoom keys', async () => {
    setup(); const user = userEvent.setup();
    await user.click(screen.getByRole('button', { name: 'Image tools' }));
    await user.click(screen.getByRole('button', { name: 'Zoom in' }));
    await user.click(screen.getByRole('button', { name: 'Rotate 90°' }));
    expect(screen.getByTestId('viewer-image')).toHaveStyle({ transform: 'scale(1.25) rotate(90deg)' });
    const zoom = new KeyboardEvent('keydown', { key: '=', metaKey: true, bubbles: true, cancelable: true });
    document.dispatchEvent(zoom); expect(zoom.defaultPrevented).toBe(false);
    await user.click(screen.getByRole('button', { name: 'Reset zoom and rotation' }));
    expect(screen.getByTestId('viewer-image')).toHaveStyle({ transform: 'scale(1) rotate(0deg)' });
    fireEvent.keyDown(screen.getByRole('button', { name: 'Zoom in' }), { key: 'Escape' });
    expect(screen.getByLabelText('Image tools', { selector: 'summary' })).toHaveFocus();
    expect(screen.getByLabelText('Image tools', { selector: 'summary' })).toHaveAttribute('aria-expanded', 'false');
    expect(screen.queryByText('private metadata')).not.toBeInTheDocument();
  });
  it('uses authoritative context neighbors and Back URL, without rebuilding a new order', async () => {
    const { calls } = setup();
    await waitFor(() => expect(screen.getByRole('link', { name: 'Back to results' })).toHaveAttribute('href', '/library?page=3&sort=UploadedAsc'));
    expect(screen.getByRole('link', { name: 'Next item' }).getAttribute('href')).toContain(`context=${context}`);
    expect(screen.getByRole('link', { name: 'Previous item' }).getAttribute('href')).toContain('/content/9?');
    expect(screen.getByText('25 / 72')).toBeVisible();
    expect(calls.filter((call) => call.method === 'POST')).toHaveLength(0);
  });
  it('keeps a collection heading without siblings and links Similar to an ordinary unrestricted AND gallery', async () => {
    setup({ related: 1 });
    expect(await screen.findByRole('link', { name: 'Trips' })).toHaveAttribute('href', '/library?collectionId=7');
    const heading = await screen.findByRole('link', { name: 'Similar' });
    const url = new URL(heading.getAttribute('href')!, 'http://localhost');
    expect(url.searchParams.get('q')).toBe('Cat && cat');
    expect(url.searchParams.has('collectionId')).toBe(false); expect(url.searchParams.has('kind')).toBe(false);
    expect(screen.getByRole('link', { name: 'Cat' })).toHaveAttribute('href', '/library?q=Cat');
    expect(screen.getByRole('link', { name: 'cat' })).toHaveAttribute('href', '/library?q=cat');
  });
  it('shows eight exact matches in server order and four other collection members', async () => {
    setup({ related: 9, siblings: 6 });
    const similar = (await screen.findByRole('link', { name: 'Similar' })).closest('section')!;
    const cards = within(similar).getAllByRole('link', { name: 'Photo: Cat, cat' });
    expect(cards.map(card => new URL(card.getAttribute('href')!, 'http://localhost').pathname))
      .toEqual(Array.from({ length: 8 }, (_, index) => `/content/${20 - index}`));
    const collection = screen.getByTestId('collection-section');
    expect(within(collection).getAllByRole('link', { name: 'Photo: Cat, cat' })).toHaveLength(4);
  });
  it.each([false, true])('hides empty Similar results (untagged = %s)', async (untagged) => {
    const { calls, client } = setup({ untagged });
    await screen.findByRole('link', { name: 'Trips' });
    await waitFor(() => expect(client.isFetching()).toBe(0));
    expect(calls.some(call => call.path.endsWith('/similar'))).toBe(!untagged);
    expect(screen.queryByRole('link', { name: 'Similar' })).toBeNull();
  });
  it('keeps a late view receipt for the previous photo out of the displayed count', async () => {
    let confirm!: (item: Schema<'Item'>) => void;
    const viewReceipt = new Promise<Schema<'Item'>>(resolve => { confirm = resolve; });
    const { calls, client } = setup({ viewReceipt });
    await loadPhoto('/media/primary');
    expect(await screen.findByText('0 views')).toBeVisible();
    await waitFor(() => expect(calls.some(call => call.path === '/api/v1/items/1/views')).toBe(true), { timeout: 5000 });
    await userEvent.setup().click(screen.getByRole('link', { name: 'Next item' }));
    await loadPhoto('/media/photo-11');
    expect(await screen.findByText('4 views')).toBeVisible();
    confirm({ ...base, viewCount: 1, version: 6 });
    await waitFor(() => expect(client.getQueryData<Schema<'Item'>>(['item', 1])?.viewCount).toBe(1));
    expect(screen.getByText('4 views')).toBeVisible();
  }, 10000);
  it('applies Favorite to the visible photo while the destination image is loading', async () => {
    const { calls } = setup();
    const user = userEvent.setup();
    await loadPhoto('/media/primary');
    await user.click(await screen.findByRole('link', { name: 'Next item' }));
    await waitFor(() => expect(document.querySelector('img[src="/media/photo-11"]')).not.toBeNull());
    await user.click(screen.getByRole('button', { name: 'Add to favorites' }));
    expect(await screen.findByRole('button', { name: 'Remove from favorites' })).toBeVisible();
    expect(calls.filter(call => call.method === 'PUT').map(call => call.path)).toEqual(['/api/v1/items/1/favorite']);
    await loadPhoto('/media/photo-11');
    expect(await screen.findByRole('button', { name: 'Add to favorites' })).toBeVisible();
  });
  it('exposes expired navigation and disables neighbors without rebuilding its order', async () => {
    const { calls } = setup({ expired: true });
    expect(await screen.findByText(/Navigation has expired/)).toBeVisible();
    expect(screen.getByRole('button', { name: 'Next item' })).toBeDisabled();
    expect(screen.getByRole('button', { name: 'Previous item' })).toBeDisabled();
    expect(calls.filter((call) => call.method === 'POST')).toHaveLength(0);
  });
  it('does not navigate from editor input keys and returns focus to Edit after Cancel', async () => {
    const { calls } = setup(); const user = userEvent.setup();
    await waitFor(() => expect(screen.getByRole('link', { name: 'Next item' })).toBeVisible());
    const edit = screen.getByRole('button', { name: 'Edit tags and collection' });
    await user.click(edit);
    const field = await screen.findByRole('combobox', { name: 'Add tags' });
    field.focus(); fireEvent.keyDown(field, { key: 'ArrowRight' });
    expect(screen.getByRole('dialog')).toBeVisible();
    expect(calls.filter((call) => call.path === '/api/v1/items/11')).toHaveLength(0);
    await user.click(screen.getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(edit).toHaveFocus());
  });
  it('sets an explicit favorite and requires confirmation before permanent deletion', async () => {
    const { calls } = setup(); const user = userEvent.setup();
    await user.click(screen.getByRole('button', { name: 'Add to favorites' }));
    expect(await screen.findByRole('button', { name: 'Remove from favorites' })).toHaveAttribute('aria-pressed', 'true');
    expect(calls.find((call) => call.path.endsWith('/favorite'))!.body).toEqual({ isFavorite: true });
    await user.click(screen.getByRole('button', { name: 'More media actions' }));
    await user.click(await screen.findByRole('menuitem', { name: 'Delete media' }));
    expect(calls.filter((call) => call.method === 'DELETE')).toHaveLength(0);
    await user.click(screen.getByRole('button', { name: 'Cancel' }));
    expect(calls.filter((call) => call.method === 'DELETE')).toHaveLength(0);
    await user.click(screen.getByRole('button', { name: 'More media actions' }));
    await user.click(await screen.findByRole('menuitem', { name: 'Delete media' }));
    await user.click(screen.getByRole('button', { name: 'Delete permanently' }));
    expect(await screen.findByRole('heading', { name: 'Results' })).toBeVisible();
    const deleted = calls.find((call) => call.method === 'DELETE')!;
    expect(deleted.path).toBe('/api/v1/items/1'); expect(deleted.headers.get('If-Match')).toBe('"6"');
  });
});
