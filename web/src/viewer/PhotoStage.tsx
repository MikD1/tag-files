import { useEffect, useLayoutEffect, useRef, useState } from 'react';
import type { Schema } from '../api/client';
import { Button } from '../components/Button';
import { mediaName } from './labels';

export interface PhotoTarget {
  key: string;
  item: Schema<'Item'>;
}

interface Props {
  displayed: PhotoTarget;
  pending?: PhotoTarget | undefined;
  zoom: number;
  rotation: number;
  onSettled?: ((key: string, decoded: boolean) => void) | undefined;
}

export function PhotoStage({ displayed, pending, zoom, rotation, onSettled }: Props) {
  const stage = useRef<HTMLDivElement>(null);
  const toggle = useRef<HTMLButtonElement>(null);
  const wasFullscreen = useRef(false);
  const [fullscreen, setFullscreen] = useState(false);
  const [fullscreenError, setFullscreenError] = useState('');
  const [result, setResult] = useState<{ key: string; decoded: boolean } | null>(null);
  const failedKey = result && !result.decoded ? result.key : null;
  const failed = failedKey === displayed.key;
  const ready = result?.key === displayed.key && result.decoded;
  const fullscreenLabel = fullscreen ? 'Exit fullscreen' : 'Enter fullscreen';

  useEffect(() => {
    const change = () => setFullscreen(document.fullscreenElement === stage.current);
    document.addEventListener('fullscreenchange', change);
    return () => document.removeEventListener('fullscreenchange', change);
  }, []);
  useLayoutEffect(() => {
    if (fullscreen) stage.current?.focus({ preventScroll: true });
    else if (wasFullscreen.current) (toggle.current ?? stage.current)?.focus({ preventScroll: true });
    wasFullscreen.current = fullscreen;
  }, [fullscreen]);

  async function toggleFullscreen() {
    try {
      setFullscreenError('');
      if (document.fullscreenElement === stage.current) await document.exitFullscreen();
      else await stage.current?.requestFullscreen();
    } catch {
      setFullscreenError('Unable to change fullscreen mode.');
    }
  }

  function settled(key: string, decoded: boolean) {
    setResult({ key, decoded });
    onSettled?.(key, decoded);
  }

  // Keep the decoded DOM node when the pending photo becomes the displayed photo.
  const frames = pending ? [displayed, pending] : [displayed];
  return <section className="viewer-main" aria-label="Media">
    <div className="viewer-stage" ref={stage} data-testid="viewer-stage" tabIndex={0}
      onKeyDown={(event) => {
        if (event.key === 'Escape' && document.fullscreenElement === stage.current) {
          event.preventDefault();
          void toggleFullscreen();
        }
      }}>
      {frames.map(({ key, item }) => {
        if (key === failedKey) return null;
        const visible = key === displayed.key;
        return <img key={key} className={visible ? 'viewer-image' : 'viewer-image pending-photo'}
          src={item.contentUrl} alt={visible ? mediaName(item) : ''} aria-hidden={!visible}
          data-testid={visible ? 'viewer-image' : undefined} draggable={false}
          style={visible ? { transform: `scale(${zoom}) rotate(${rotation}deg)` } : undefined}
          onLoad={async (event) => {
            const image = event.currentTarget;
            try {
              await image.decode();
              if (image.isConnected) settled(key, true);
            } catch {
              if (image.isConnected) settled(key, false);
            }
          }}
          onError={() => settled(key, false)}/>;
      })}
      {failed && <div className="viewer-unavailable" role="status"><p>Media is unavailable.</p>
        <Button className="secondary small" onClick={() => setResult(null)}>Try again</Button></div>}
      {document.fullscreenEnabled && (ready || fullscreen) &&
        <Button ref={toggle} label={fullscreenLabel} icon={fullscreen ? 'exitFullscreen' : 'fullscreen'}
          className="viewer-fullscreen secondary icon-button" onClick={() => { void toggleFullscreen(); }}/>}
      {fullscreenError && <p className="viewer-fullscreen-error form-error" role="alert">{fullscreenError}</p>}
    </div>
  </section>;
}
