import { useRef, useState, type MouseEvent } from 'react';
import { Link, useLocation, useNavigate } from 'react-router';
import { Tooltip } from '@mantine/core';
import { errorMessage, unwrap, type Schema } from '../api/client';
import { Icon } from '../components/Icon';
import { mediaName } from '../viewer/labels';
import { createViewerContext } from '../viewer/navigation';
import { isPlainClick } from '../viewer/return';
import { viewerURL } from './url';

interface Props {
  item: Schema<'Item'>;
  navigation: Schema<'NewNavigation'>;
  previewSearch?: string;
  list?: boolean;
}

export function MediaLink({ item, navigation, previewSearch, list = false }: Props) {
  const location = useLocation();
  const navigate = useNavigate();
  const pending = useRef(false);
  const [error, setError] = useState('');
  const [failedSources, setFailedSources] = useState<Set<string>>(() => new Set());
  const source = [item.posterUrl, item.mediaKind === 'Image' ? item.contentUrl : undefined]
    .find(src => src && !failedSources.has(src));

  async function open(event: MouseEvent<HTMLAnchorElement>) {
    if (!isPlainClick(event)) return;
    event.preventDefault();
    if (pending.current) return;
    const link = event.currentTarget;
    pending.current = true;
    setError('');
    try {
      const context = unwrap(await createViewerContext(navigation));
      if (!link.isConnected) return;
      await navigate(viewerURL(item.id, context.contextId, navigation.origin), { state: { resultsKey: location.key } });
    } catch (error) {
      setError(errorMessage(error));
    } finally {
      pending.current = false;
    }
  }

  return <>
    <Tooltip label={item.tags.map(tag => tag.name).join(' · ')} disabled={list || !item.tags.length}
      interactive multiline maw={480} openDelay={250} closeDelay={160} position="bottom-start"
      events={{ hover: true, focus: true, touch: false }}>
      <Link to={`/content/${item.id}?${previewSearch ?? new URLSearchParams({ origin: navigation.origin })}`}
        className={list ? 'list-thumbnail card-media' : 'card-media'} onClick={event => { void open(event); }}
        aria-label={mediaName(item)} data-item-id={item.id}>
        {source
          ? <img src={source} alt="" loading="lazy" onError={() => setFailedSources(previous => new Set([...previous, source]))}/>
          : <span className="media-placeholder"><Icon name={item.mediaKind === 'Video' ? 'video' : 'image'}/></span>}
        {item.mediaKind === 'Video' && <span className="video-badge"><Icon name="play"/>
          {item.durationSeconds !== null && `${Math.floor(item.durationSeconds / 60)}:${String(Math.floor(item.durationSeconds % 60)).padStart(2, '0')}`}
        </span>}
        {item.isFavorite && <span className="favorite-marker"><Icon name="star"/></span>}
      </Link>
    </Tooltip>
    {error && <p role="alert" className="form-error">{error}</p>}
  </>;
}
