import { useQuery } from '@tanstack/react-query';
import { Navigate, useLoaderData, useLocation, useNavigate } from 'react-router';
import { errorMessage, type Schema } from '../api/client';
import { historyQuery, type loadHistory } from '../api/queries';
import { Button } from '../components/Button';
import { Icon } from '../components/Icon';
import { MediaLink } from './MediaLink';
import { ResultPages } from './ResultPages';
import { historyURL } from './url';

const lastViewedFormat = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeStyle: 'short' });
const snapshotLimit = 20_000;

export function HistoryPage() {
  const result = useLoaderData<typeof loadHistory>();
  return <HistoryResults key={result.page} {...result}/>;
}

function HistoryResults({ page, rows }: Awaited<ReturnType<typeof loadHistory>>) {
  const location = useLocation();
  const navigate = useNavigate();
  // A view receipt can clear the cache between the loader and the first render.
  const { data = rows, error, refetch } = useQuery(historyQuery(page));
  const origin = historyURL(page);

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
