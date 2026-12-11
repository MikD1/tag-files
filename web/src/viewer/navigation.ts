import { replace, type LoaderFunctionArgs } from 'react-router';
import { api, unwrap, type Schema } from '../api/client';
import { isHistoryOrigin, pageSize, positiveID, safeOrigin, viewerURL } from '../catalog/url';

export function createViewerContext(body: Schema<'NewNavigation'>, signal: AbortSignal | null = null) {
  return api.POST('/api/v1/navigation-contexts', {
    params: { header: { 'Idempotency-Key': crypto.randomUUID() } }, body, signal,
  });
}

function historyPageIds(search: URLSearchParams, anchor: number): number[] | undefined {
  const hints = search.getAll('historyIds');
  const hint = hints[0];
  const maxLength = pageSize * (String(Number.MAX_SAFE_INTEGER).length + 1) - 1;
  if (hints.length !== 1 || !hint || hint.length > maxLength) return;

  const parts = hint.split('.');
  if (parts.length > pageSize) return;
  const ids = new Set<number>();
  for (const part of parts) {
    const id = positiveID(part);
    if (id === undefined || ids.has(id)) return;
    ids.add(id);
  }
  return ids.has(anchor) ? [...ids] : undefined;
}

// Native links (new tab, copied link) reach the viewer without running the thumbnail click handler.
export async function loadViewerNavigation({ request, params }: LoaderFunctionArgs) {
  const search = new URL(request.url).searchParams;
  const id = positiveID(params.id);
  const origin = safeOrigin(search.get('origin'));
  if (!id || search.has('context') || !isHistoryOrigin(origin)) return null;

  const orderedIds = historyPageIds(search, id);
  const selection = orderedIds ? { orderedIds } : { anchorId: id };
  const result = await createViewerContext({ source: 'history', origin, ...selection }, request.signal);
  if (result.response.status === 404) return null; // The viewer handles a since-deleted item.
  return replace(viewerURL(id, unwrap(result).contextId, origin));
}
