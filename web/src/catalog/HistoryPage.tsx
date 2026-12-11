import { useEffect, useRef } from 'react';
import { useQuery } from '@tanstack/react-query';
import { Navigate, useLocation, useNavigate } from 'react-router';
import { errorMessage, type Schema } from '../api/client';
import { historyQuery } from '../api/queries';
import { Button } from '../components/Button';
import { Icon } from '../components/Icon';
import { MediaLink } from './MediaLink';
import { ResultPages } from './ResultPages';
import { historyURL, positiveID } from './url';

const lastViewedFormat = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeStyle: 'short' });
const snapshotLimit = 20_000;

export function HistoryPage() {
  const location = useLocation();
  const navigate = useNavigate();
  const page = positiveID(new URLSearchParams(location.search).get('page')) ?? 1;
  const { data, error, refetch } = useQuery(historyQuery(page));
  const origin = historyURL(page);
  const restoreFocus = (location.state as { restoreItemFocus?: number } | null)?.restoreItemFocus;
  const restored = useRef<string | null>(null);
  useEffect(() => {
    if (!data || restoreFocus === undefined || restored.current === location.key) return;
    restored.current = location.key;
    const link = document.querySelector<HTMLAnchorElement>(`a[data-item-id="${restoreFocus}"]`);
    (link ?? document.getElementById('workspace'))?.focus({ preventScroll: true });
  }, [data, restoreFocus, location.key]);

  if (data && page > Math.max(1, data.totalPages)) {
    return <Navigate to={historyURL(Math.max(1, data.totalPages))} replace state={location.state}/>;
  }
  const pageNavigation: Schema<'NewNavigation'> | undefined = data && data.totalItems > snapshotLimit
    ? { origin, source: 'history', orderedIds: data.items.map(item => item.id) }
    : undefined;
  const search = new URLSearchParams({ origin });
  if (pageNavigation?.orderedIds) search.set('historyIds', pageNavigation.orderedIds.join('.'));
  const previewSearch = search.toString();

  return <>
    <header className="page-header"><h1 className="page-title">History</h1></header>
    {error ? <p className="form-error" role="alert">{errorMessage(error)}{' '}
      <Button className="small ghost" onClick={() => { void refetch(); }}>Try again</Button>
    </p> : !data ? <p role="status">Loading…</p> : data.items.length === 0 ?
      <section className="empty-state"><Icon name="history"/><h2>No viewed media yet</h2></section> :
      <>
        <div className="table-scroll history-results"><table className="data-table media-list" aria-label="Viewing history">
          <thead><tr><th scope="col">Media</th><th scope="col">Last viewed</th></tr></thead>
          <tbody>{data.items.map(item => <tr key={item.id}>
            <td><MediaLink item={item} navigation={pageNavigation ?? { origin, source: 'history', anchorId: item.id }} previewSearch={previewSearch} list/></td>
            <td>{item.lastViewAt && <time dateTime={item.lastViewAt}>{lastViewedFormat.format(new Date(item.lastViewAt))}</time>}</td>
          </tr>)}</tbody>
        </table></div>
        <ResultPages result={data} onPage={next => { void navigate(historyURL(next)); }}/>
      </>}
  </>;
}
