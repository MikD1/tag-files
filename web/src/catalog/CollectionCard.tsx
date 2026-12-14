import { useState } from 'react';
import { Link, useLocation } from 'react-router';
import type { Schema } from '../api/client';
import { Icon } from '../components/Icon';

export function CollectionCard({ collection, to, label = collection.name }: {
  collection: Schema<'LibraryCollection'>;
  to: string;
  label?: string;
}) {
  const { key } = useLocation();
  const [failedCover, setFailedCover] = useState<string>();
  const { coverUrl, itemCount } = collection;
  const count = `${itemCount.toLocaleString('en-US')} ${itemCount === 1 ? 'item' : 'items'}`;
  return <Link className="collection-card" to={to} state={{ resultsKey: key }} data-collection-id={collection.id}
    aria-label={label} aria-description={count} title={label}>
    {coverUrl && failedCover !== coverUrl
      ? <img className="collection-cover" src={coverUrl} alt="" loading="lazy" onError={() => setFailedCover(coverUrl)}/>
      : <div className="collection-cover collection-cover-empty"><Icon name="folder"/></div>}
    <div className="collection-description">
      <h2 className="collection-title">{label}</h2>
      <small>{count}</small>
    </div>
  </Link>;
}
