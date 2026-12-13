import type { MouseEvent } from 'react';
import { createPath, type Location } from 'react-router';

// The return entry is known only when the app opened this viewer in the same tab.
export function resultsKey(state: unknown): string | undefined {
  const key = (state as { resultsKey?: unknown } | null)?.resultsKey;
  return typeof key === 'string' ? key : undefined;
}

export function fromViewer(location: Location) {
  return { state: { previousViewer: createPath(location) } };
}

export function previousViewer(state: unknown): string | undefined {
  const path = (state as { previousViewer?: unknown } | null)?.previousViewer;
  return typeof path === 'string' && /^\/content\/[1-9]\d*\/?(?:[?#]|$)/.test(path) ? path : undefined;
}

export function isPlainClick(event: MouseEvent<HTMLAnchorElement>) {
  return !event.defaultPrevented && event.button === 0 && !event.metaKey && !event.ctrlKey && !event.shiftKey && !event.altKey;
}
