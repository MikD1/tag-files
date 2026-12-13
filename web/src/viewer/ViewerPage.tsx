import { useEffect, useMemo, useRef, useState, type MouseEvent } from 'react';
import { Menu, Modal } from '@mantine/core';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Link, useLocation, useNavigate, useNavigation, useParams } from 'react-router';
import { api, ApiError, errorMessage, unwrap, type Schema } from '../api/client';
import { collectionsQuery, invalidateLibrary, itemQuery } from '../api/queries';
import { positiveID, safeOrigin, viewerURL } from '../catalog/url';
import { MetadataEditor } from '../catalog/MetadataEditor';
import { Button } from '../components/Button';
import { Icon } from '../components/Icon';
import { acceptItem } from './cache';
import { ImageTools } from './ImageTools';
import { MediaStage } from './MediaStage';
import { RelatedCard } from './RelatedCard';
import { fromViewer, isPlainClick, previousViewer, resultsKey } from './return';
import { useViewOpening } from './view-event';
import './viewer.css';
const validContext = (value: string | null): value is string => value !== null && /^[0-9a-f]{8}-[0-9a-f]{4}-[1-8][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/i.test(value);
function gallery(parameters: Record<string, string>): string { const query = new URLSearchParams(parameters); return '/library' + (query.size ? '?' + query.toString() : ''); }
export function ViewerPage() {
  const { id: rawID } = useParams();
  const location = useLocation();
  const pending = useNavigation().location;
  // During Back the browser is already on the results entry. Stop playback and
  // release the viewer controls before an arrow can replace that entry.
  if (pending && pending.key === resultsKey(location.state)) return <p role="status">Loading…</p>;
  const id = positiveID(rawID);
  if (id === undefined) return <section className="empty-state"><h1>Media not found</h1><Link to="/library" className="button secondary">Back to library</Link></section>;
  const params = new URLSearchParams(location.search);
  const context = params.get('context');
  return <ViewerSession key={context} requestedId={id} requestKey={`${location.key}:${id}`}
    context={context} fallbackOrigin={safeOrigin(params.get('origin'))}/>;
}

function ViewerBack({ origin, itemId }: { origin: string; itemId?: number }) {
  const { state } = useLocation();
  const navigate = useNavigate();
  const previous = previousViewer(state);
  const label = previous ? 'Back to previous page' : 'Back to results';
  function back(event: MouseEvent<HTMLAnchorElement>) {
    if ((!resultsKey(state) && !previous) || !isPlainClick(event)) return;
    event.preventDefault();
    void navigate(-1);
  }
  if (itemId === undefined) return <Link to={previous ?? origin} onClick={back} className="button secondary">{label}</Link>;
  return <Link to={previous ?? origin} onClick={back} state={{ restoreItemFocus: itemId }} className="button ghost icon-button"
    aria-label={label} title={label} data-testid="back-to-library"><Icon name="back"/></Link>;
}

type Item = Schema<'Item'>;
interface Transform { zoom: number; rotation: number }
interface Opening { key: string; id: number; decoded: boolean; transform: Transform }
const defaultTransform: Transform = { zoom: 1, rotation: 0 };

function ViewerSession({ requestedId, requestKey, context, fallbackOrigin }: {
  requestedId: number; requestKey: string; context: string | null; fallbackOrigin: string;
}) {
  const viewer = useRef<HTMLDivElement>(null);
  const request = useQuery(itemQuery(requestedId));
  const [opening, setOpening] = useState<Opening | null>(null);
  // Continue observing the displayed item's cache while the next item's query loads.
  const displayed = useQuery({ ...itemQuery(opening?.id ?? requestedId), enabled: false });
  const destination = request.data;
  const destinationIsPhoto = destination?.mediaKind === 'Image' && destination.processingState === 'ready' && !!destination.contentUrl;
  const retainingPhoto = opening?.decoded && (destination ? destinationIsPhoto : !request.isError);
  // Returning to a photo that never left the screen keeps its opening and timer,
  // even when a Previous link created a new location key for it.
  const showingDestination = opening?.id === requestedId;
  useEffect(() => {
    const root = viewer.current;
    // The video takes focus on mount, including when a failed load is retried.
    if (root && !document.fullscreenElement && !root.querySelector('video')) {
      root.querySelector('h1')?.focus({ preventScroll: true });
    }
  }, [opening?.key]);
  if (!showingDestination && !retainingPhoto) {
    if (destination) setOpening({ key: requestKey, id: requestedId, decoded: false, transform: defaultTransform });
    else if (opening) setOpening(null);
  }

  const media = showingDestination ? destination : displayed.data;
  if (!opening || !media) {
    const missing = request.error instanceof ApiError && request.error.status === 404;
    return <section className="empty-state"><h1>{request.isPending ? 'Loading…' : missing ? 'Media not found' : 'Unable to open media'}</h1>
      {request.error && <p role="alert" className="form-error">{errorMessage(request.error)} {!missing && <Button onClick={() => { void request.refetch(); }}>Try again</Button>}</p>}
      <ViewerBack origin={fallbackOrigin}/></section>;
  }
  const pendingPhoto = destinationIsPhoto && !showingDestination ? { key: requestKey, item: destination } : undefined;
  return <div className="production-viewer" ref={viewer}>
    <h1 className="sr-only" tabIndex={-1}>Media viewer</h1>
    <MediaStage item={media} openingKey={opening.key} pendingPhoto={pendingPhoto}
      zoom={opening.transform.zoom} rotation={opening.transform.rotation}
      onPhotoSettled={(key, decoded) => {
        if (key === (showingDestination ? opening.key : requestKey)) setOpening(current => ({
          key, id: requestedId, decoded, transform: current?.key === key ? current.transform : defaultTransform,
        }));
      }}/>
    <ViewerDetails key={opening.key} media={media} countView={media.mediaKind !== 'Image' || opening.decoded}
      requestedId={requestedId} context={context} fallbackOrigin={fallbackOrigin} transform={opening.transform}
      onTransform={(transform) => setOpening({ ...opening, transform })}/>
  </div>;
}

function neighborsQuery(context: string | null, id: number) {
  return {
    queryKey: ['neighbors', context, id],
    enabled: validContext(context),
    retry: false,
    queryFn: async ({ signal }: { signal: AbortSignal }) => unwrap(await api.GET('/api/v1/navigation-contexts/{id}/neighbors', {
      params: { path: { id: context! }, query: { itemId: id } }, signal,
    })),
  };
}

function ViewerDetails({ media, countView, requestedId, context, fallbackOrigin, transform, onTransform }: {
  media: Item; countView: boolean; requestedId: number; context: string | null; fallbackOrigin: string;
  transform: Transform; onTransform: (next: Transform) => void;
}) {
  const id = media.id;
  const navigate = useNavigate();
  const client = useQueryClient();
  const actions = useRef<HTMLDivElement>(null);
  const wasDeleting = useRef(false);
  const collections = useQuery(collectionsQuery);
  const neighbors = useQuery(neighborsQuery(context, requestedId));
  const position = useQuery({ ...neighborsQuery(context, id), enabled: false }).data;
  const collectionId = media.collectionId;
  const tags = media.tags;
  const similar = useQuery({ queryKey: ['similar', id, tags.map((tag) => tag.id)], enabled: tags.length > 0, queryFn: async ({ signal }) => unwrap(await api.GET('/api/v1/items/{id}/similar', { params: { path: { id }, query: { page: 1, pageSize: 8 } }, signal })) });
  const members = useQuery({ queryKey: ['items', { viewerCollection: collectionId }], enabled: collectionId !== undefined && collectionId !== null, queryFn: async ({ signal }) => unwrap(await api.GET('/api/v1/items', { params: { query: { collectionId: collectionId!, sort: 'UploadedDesc', page: 1, pageSize: 5 } }, signal })) });
  const view = useViewOpening(id, countView);
  const [editing, setEditing] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const { zoom, rotation } = transform;
  useEffect(() => {
    if (wasDeleting.current && !deleting) actions.current?.querySelector<HTMLButtonElement>('button[aria-label="More media actions"]')?.focus({ preventScroll: true });
    wasDeleting.current = deleting;
  }, [deleting]);
  const origin = safeOrigin(neighbors.data?.origin.route ?? fallbackOrigin);
  const previous = neighbors.data?.expired ? null : neighbors.data?.previousId;
  const next = neighbors.data?.expired ? null : neighbors.data?.nextId;
  // Keep the entire sequence one step away from the original results entry.
  const location = useLocation();
  const step = useMemo(() => resultsKey(location.state)
    ? { replace: true, state: location.state } : fromViewer(location), [location]);
  useEffect(() => {
    if (media.mediaKind !== 'Image' || editing || deleting) return;
    const key = (event: KeyboardEvent) => {
      if (event.defaultPrevented || event.isComposing || event.metaKey || event.ctrlKey || event.altKey || event.shiftKey) return;
      const active = document.activeElement;
      if (active instanceof HTMLElement && (active.isContentEditable || active.closest('input, textarea, select, button, a, summary, video, audio, [role="dialog"]'))) return;
      const target = event.key === 'ArrowLeft' ? previous : event.key === 'ArrowRight' ? next : null;
      if (target !== undefined && target !== null && validContext(context)) {
        event.preventDefault();
        void navigate(viewerURL(target, context, origin), step);
      }
    };
    document.addEventListener('keydown', key);
    return () => document.removeEventListener('keydown', key);
  }, [media.mediaKind, editing, deleting, previous, next, context, navigate, origin, step]);
  const favorite = useMutation({ mutationFn: async (input: { isFavorite: boolean }) => unwrap(await api.PUT('/api/v1/items/{id}/favorite', { params: { path: { id } }, body: input })), onSuccess: (result) => { acceptItem(client, result); void client.invalidateQueries({ queryKey: ['items'] }); void client.invalidateQueries({ queryKey: ['history'] }); } });
  const remove = useMutation({ mutationFn: async (input: { id: number; version: number }) => unwrap(await api.DELETE('/api/v1/items/{id}', { params: { path: { id: input.id }, header: { 'If-Match': `"${input.version}"` } } })),
    retry: (count, error) => count < 1 && (!(error instanceof ApiError) || error.status >= 500 || error.status === 408),
    onSuccess: async () => {
      void invalidateLibrary(client);
      if (actions.current?.isConnected) await navigate(origin, { replace: true, state: { restoreItemFocus: id } });
      client.removeQueries({ queryKey: ['item', id], exact: true });
      void client.invalidateQueries({ queryKey: ['neighbors'] });
    },
    onError: () => { void client.invalidateQueries({ queryKey: ['item', id], exact: true }); },
  });
  const collection = collectionId !== null && collectionId !== undefined ? collections.data?.find((entry) => entry.id === collectionId) : undefined;
  const collectionURL = collectionId !== null && collectionId !== undefined ? gallery({ collectionId: String(collectionId) }) : '/library';
  const similarURL = gallery({ q: tags.map((tag) => tag.name).join(' && ') });
  const related = similar.data?.items ?? [];
  const siblings = (members.data?.items ?? []).filter((entry) => entry.id !== id).slice(0, 4);
  const relatedSource: Schema<'NewNavigation'> = { origin: similarURL, orderedIds: related.map((entry) => entry.id), sort: 'UploadedDesc' };
  return <>
    <section className="viewer-info" data-testid="viewer-secondary" aria-label="Media controls, tags and collection"><div className="viewer-navigation" data-testid="viewer-navigation">
      <div ref={actions} className="viewer-primary-actions"><ViewerBack origin={origin} itemId={id}/><div className="viewer-info-actions" role="group" aria-label="Organize media">
        <Button icon="edit" label="Edit tags and collection" className="ghost icon-button" onClick={() => setEditing(true)}/>
        <Button icon="star" label={media.isFavorite ? 'Remove from favorites' : 'Add to favorites'} className="ghost icon-button favorite-button" aria-pressed={media.isFavorite} disabled={favorite.isPending} onClick={() => favorite.mutate({ isFavorite: !media.isFavorite })}/>
        <Menu position="bottom-start"><Menu.Target><button type="button" className="button ghost icon-button" aria-label="More media actions" title="More media actions"><Icon name="more"/></button></Menu.Target><Menu.Dropdown className="production-options"><Menu.Item color="red" onClick={() => { remove.reset(); setDeleting(true); }}>Delete media</Menu.Item></Menu.Dropdown></Menu>
      </div></div>
      <nav className="viewer-nav" aria-label="Viewer navigation">
        {previous !== undefined && previous !== null && validContext(context)
          ? <Link className="button ghost icon-button" to={viewerURL(previous, context, origin)} {...step} aria-label="Previous item" title="Previous item" data-testid="viewer-previous"><Icon name="previous"/></Link>
          : <Button icon="previous" label="Previous item" className="ghost icon-button" disabled/>}
        <span className="viewer-position">{position && !position.expired && position.position !== null ? `${position.position} / ${position.total}` : ''}</span>
        {next !== undefined && next !== null && validContext(context)
          ? <Link className="button ghost icon-button" to={viewerURL(next, context, origin)} {...step} aria-label="Next item" title="Next item" data-testid="viewer-next"><Icon name="chevron"/></Link>
          : <Button icon="chevron" label="Next item" className="ghost icon-button" disabled/>}
      </nav>
      <div className="viewer-trailing">
        {media.mediaKind === 'Image' && <ImageTools zoom={zoom} onZoom={(value) => onTransform({ zoom: value, rotation })} onRotate={() => onTransform({ zoom, rotation: (rotation + 90) % 360 })} onReset={() => onTransform(defaultTransform)}/>}
        <span className="viewer-count">{media.viewCount} {media.viewCount === 1 ? 'view' : 'views'}</span>
      </div>
    </div><div className="viewer-organizing"><div className="tag-list">{tags.map((tag) => <Link key={tag.id} className="tag" to={gallery({ q: tag.name })}>{tag.name}</Link>)}</div></div></section>
    {favorite.error && <p role="alert" className="form-error">{errorMessage(favorite.error)}</p>}
    {view.error && <p role="alert" className="form-error">{view.error} <Button className="ghost small" onClick={view.retry}>Retry</Button></p>}
    {neighbors.data?.expired && <p role="status" className="viewer-context-message">Navigation has expired. Return to results to start again.</p>}
    {neighbors.error && <p role="alert" className="form-error">{errorMessage(neighbors.error)} <Button className="ghost small" onClick={() => { void neighbors.refetch(); }}>Retry</Button></p>}
    {collectionId !== null && collectionId !== undefined && <section className="related-section" data-testid="collection-section"><div className="section-heading"><h2><Link className="collection-heading" to={collectionURL}>{collection?.name ?? 'Collection'}</Link></h2></div>{siblings.length > 0 && <div className="media-grid related-grid">{siblings.map((entry) => <RelatedCard key={entry.id} item={entry} source={{ origin: collectionURL, collectionId, sort: 'UploadedDesc' }}/>)}</div>}</section>}
    {related.length > 0 && <section className="related-section" data-testid="similar-section"><div className="section-heading"><h2><Link className="related-heading" to={similarURL}>Similar</Link></h2></div><div className="media-grid related-grid">{related.map((entry) => <RelatedCard key={entry.id} item={entry} source={relatedSource}/>)}</div></section>}
    {(similar.error || members.error) && <p role="alert" className="form-error">{errorMessage(similar.error ?? members.error)}</p>}
    {editing && <MetadataEditor items={[media]} onClose={() => setEditing(false)}/>}
    <Modal opened={deleting} onClose={() => { if (!remove.isPending) setDeleting(false); }} title="Delete media?" closeButtonProps={{ 'aria-label': 'Close delete dialog' }} centered closeOnEscape={!remove.isPending} closeOnClickOutside={!remove.isPending} classNames={{ content: 'production-dialog', header: 'production-dialog-header' }}>
      <p>This permanently deletes this media. This cannot be undone.</p>{remove.error && <p className="form-error" role="alert">{errorMessage(remove.error)}</p>}<div className="dialog-actions"><Button className="secondary" disabled={remove.isPending} onClick={() => setDeleting(false)}>Cancel</Button><Button className="danger" disabled={remove.isPending || (remove.error instanceof ApiError && remove.error.status === 412)} onClick={() => remove.mutate({ id, version: media.version })}>{remove.isPending ? 'Deleting…' : 'Delete permanently'}</Button></div>
    </Modal>
  </>;
}
