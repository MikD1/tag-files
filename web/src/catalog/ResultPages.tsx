import type { Schema } from '../api/client';
import { Button } from '../components/Button';

export function ResultPages({ result, onPage }: { result: Schema<'ItemPage' | 'LibraryPage'>; onPage: (page: number) => void }) {
  const { page, totalPages } = result;
  const grouped = 'totalResults' in result;
  const total = grouped ? result.totalResults : result.totalItems;
  const unit = grouped ? 'result' : 'item';
  if (total === 0) return null;
  const nearby = Array.from({ length: 5 }, (_, i) => page + i - 2);
  const pages = [...new Set([1, ...nearby, totalPages])]
    .filter(p => p > 0 && p <= totalPages).sort((a, b) => a - b);
  return <footer className="library-footer">
    <strong>{total.toLocaleString('en-US')} {unit}{total === 1 ? '' : 's'}</strong>
    <nav className="pagination" aria-label="Result pages">
      <span>Page {page} of {totalPages}</span>
      <Button className="ghost small" disabled={page <= 1} onClick={() => onPage(page - 1)}>Previous</Button>
      {pages.map(p => <Button key={p} className={p === page ? 'small primary' : 'small ghost'}
        aria-current={p === page ? 'page' : undefined} onClick={() => onPage(p)}>{p}</Button>)}
      <Button className="ghost small" disabled={page >= totalPages} onClick={() => onPage(page + 1)}>Next</Button>
    </nav>
  </footer>;
}
