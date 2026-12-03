---
status: done  # todo | done | dropped
priority: p1  # p1 (high) | p2 | p3 (low)
created: 2026-12-01
---
# Keep the current photo visible until the next photo is ready

## Summary

Open a photo in the content viewer and press the right arrow to advance to the next photo. The viewer briefly shows a black screen with the text “Photo without tags” before the next image appears.

Keep the current photo visible until the next one is ready to display, then switch directly to it. The transition should also work when the next photo takes longer to load.

## Decisions

- When stepping forward or back between photos, keep the current photo visible until the destination is ready. This also applies in fullscreen.
- Switch the photo and its associated information together. If another destination is selected while loading, only the latest request may replace the displayed photo.
- Start the new photo's three-second view timer when it appears. A photo skipped before it appears earns no view.

## Outcome

Forward and backward photo navigation keeps the current photo visible until its replacement has decoded. A skipped photo earns no view. Returning to the still-visible photo preserves its zoom and current opening.

---

# Agent notes

<!-- Everything below is for agents. The developer doesn't need to read it. -->

## Spec

In `web/src/viewer/ViewerPage.tsx`, the keyed viewer session currently removes
the previous media stage on navigation. Retain the displayed photo across
neighbor changes while fetching the destination metadata and decoding its image.
Swap the pixels, alternative text and item information together. Ensure actions
such as Favorite and Delete can only target the item the user sees. Discard
stale completions after another navigation or after leaving the viewer. On a
failed image load, identify the unavailable destination and allow retry.

Bind the photo view event to the displayed opening. Preserve one event ID per
opening across retries and fullscreen changes. Coordinate the displayed count
with [nm3h](nm3h-show-the-view-count-beneath-the-media.md) and the persistent
fullscreen element with [695m](695m-view-images-in-fullscreen.md).

Delay a destination image by more than three seconds in a browser test. Check
that the source photo and its count remain visible, then that the destination
appears directly and earns a view only after three seconds on screen. Exercise
both the arrow keys and navigation controls, rapid navigation, Back during a
load and an image failure followed by retry. Update Viewer in `docs/product/README.md`.

## Plan

- [x] Retain the displayed photo until its replacement is decoded and align the opening timer with the swap.
- [x] Exercise delayed, failed and superseded navigation and document the transition.

## Log

- Promote the decoded image element in place. Keep metadata, actions and the three-second timer with the displayed photo. Resolve navigation arrows against the requested position so another step can supersede a slow load.
