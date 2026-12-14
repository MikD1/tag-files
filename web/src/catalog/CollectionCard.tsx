import { Link } from 'react-router';
import type { Schema } from '../api/client';
import { Icon } from '../components/Icon';

type Summary = Pick<Schema<'Collection'>, 'id' | 'name' | 'itemCount' | 'coverUrl'>;

export function CollectionCard({ collection, to, label = collection.name }: {
  collection: Summary;
  to: string;
  label?: string;
}) {
  const { coverUrl, itemCount } = collection;
  const count = `${itemCount.toLocaleString('en-US')} ${itemCount === 1 ? 'item' : 'items'}`;
  return <Link className="collection-card" to={to} aria-label={label} aria-description={count}>
    {coverUrl
      ? <img className="collection-cover" src={coverUrl} alt="" loading="lazy"/>
      : <div className="collection-cover collection-cover-empty"><Icon name="folder"/></div>}
    <h2 className="collection-title">{label}</h2>
    <small>{count}</small>
  </Link>;
}
