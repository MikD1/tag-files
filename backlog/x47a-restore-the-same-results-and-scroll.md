---
status: done  # todo | done | dropped
priority: p2  # p1 (high) | p2 | p3 (low)
created: 2026-12-13
---
# Restore the same results and scroll position with either Back button

## Summary

After opening a photo or video from a scrolled Library or History page, either
the browser's Back button or the viewer's Back to results link should return
to the same place. Keep that behavior when browsing neighboring items.

## Decisions

- Return to the page and vertical offset where the viewer was opened. Keep
  search, filters, sort order and pagination intact.
- Treat previous and next in a viewer opened from results as one visit. Either
  Back action returns to results in a single step and Forward reopens the viewer.
- History shows the latest order even when the item moved. Keep the original
  scroll position as far as the updated page allows.
- Preserve the return link for direct openings and new tabs with no preceding
  results page.
- If a related preview opens from the viewer, Back returns to the preceding
  item. The link label identifies that destination.

## Outcome

Both Back buttons restore the original Library or History page and scroll
position after browsing with the arrows. They also retrace visits to related
items. A Random link without a seed now gets one to keep its order on return.
No follow-up tasks.

---

# Agent notes

<!-- Everything below is for agents. The developer doesn't need to read it. -->

## Spec

Use the existing browser entry and React Router scroll restoration for same-tab
openings from Library and History. Preserve link targets, modified clicks,
keyboard focus, arrow keys and the direct viewer navigation tests. Keep the
viewer opening at the top. Do not mix scroll positions across visits or add
URL parameters or API fields for scroll. Ensure History has rows when scroll
is restored after a recorded view. Cover both Back actions in Chromium and
WebKit and update docs/product/README.md.

## Plan

- [x] Reuse the results entry for same-tab Back and restore focus.
- [x] Make refreshed History available for scroll restoration.
- [x] Cover both Back actions and update the product guide.
- [x] Run frontend and browser checks and address independent review.

## Log

- Reproduced the jump in both browser engines. Library already restored scroll
  with browser Back. History lost its position with either action after a view.
- Keep the results entry directly behind the viewer by replacing that viewer
  entry on arrow navigation. This gives up one browser history step per arrow
  so that both Back actions return to the list immediately.
- Await fresh History rows in the route loader. A slow response delays the
  transition but lets the router restore the offset against the full list.
  Refresh visible rows in place when a view receipt arrives late.
- Related previews and arrows outside a results visit already push viewer
  entries. Use those entries for both Back actions too. Direct links still
  have a safe results destination when there is no known preceding entry.
- Review found that an arrow could replace the results entry during a slow
  Back transition. Release the viewer while waiting. Keep the loader's rows
  available if a late view receipt clears the cache before History mounts.
- Give a seedless Random link a seed when opened. This updates its address
  and preserves the order even when the cached results expire in the viewer.
- Distinguish Back to previous page from the Previous item arrow in accessible
  names. The full browser suite caught the overlap.
- Independent review confirmed the fixes. `scripts/check` passed, including
  126 frontend unit tests. All 60 Playwright checks passed across Chromium and
  WebKit. Both Back actions restored the measured grid offsets of 6856 and
  6857 pixels respectively and the list offset of 12939 pixels in both engines.
