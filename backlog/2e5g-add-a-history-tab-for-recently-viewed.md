---
status: done  # todo | done | dropped
priority: p2  # p1 (high) | p2 | p3 (low)
created: 2026-12-12
---
# Add a History tab for recently viewed media

## Summary

Add a **History** tab to the sidebar so the owner can find a photo or video they remember seeing, even when they have forgotten its tags. Each row shows a small preview and the local date and time of the item's last view.

## Decisions

- Show each item once, newest view first. Revisiting an item moves its existing row to the top.
- Use the viewer's three-second rule. Include earlier views wherever the library already knows the last view time.
- Use a list of rows so the owner can scan previews alongside exact dates and times.
- Open the viewer from a preview. Its arrows follow the order at opening so that recording another view cannot shuffle the items under the arrows. Back returns to History with the latest order.

## Outcome

History is available from the sidebar. It lists each ready photo or video by its last recorded view, shows the local date and time, and opens the viewer with stable arrows and a return to the originating page. Existing libraries use their saved view times immediately. Large histories use the displayed page for navigation, and narrow layouts put the timestamp below its preview.

---

# Agent notes

<!-- Everything below is for agents. The developer doesn't need to read it. -->

## Spec

### Catalog and navigation

- Define a paged `GET /api/v1/history` in `api/openapi.yaml` that returns the existing `ItemPage`. Add a History source for navigation context creation and regenerate the Go and TypeScript bindings with `scripts/generate`.
- In `app/internal/catalog`, share the selection and ordering between the History page and its viewer snapshot. Select ready photos and videos with a non-null `items.last_view_at_utc`, ordered by that timestamp descending and integer item ID ascending for ties. Apply those rules before counting or paginating. A positive view count alone cannot supply a date.
- Read the existing item metadata so previously viewed items appear on first launch after the update. Keep `catalog.RecordView` as the writer. Its event deduplication already makes retries safe.
- Capture viewer order before opening the item. Reuse the existing 24-hour navigation contexts and their handling of removed items. For histories above the 20,000-item snapshot limit, use the displayed page's ordered IDs so every row can still open and its arrows can browse that page.

### Sidebar and viewer

- Add `/history` to the SPA router and sidebar. Reuse the Library thumbnail, fallback and video indicator. Render `lastViewAt` in the browser's local time zone, with a calendar date including the year and a time including minutes. Give the preview link an accessible name.
- Use the Library's 300-item page size and page controls. Preserve the History page in the viewer's return URL, allow it in `safeOrigin`, and keep History selected in the sidebar while browsing from it.
- Refresh cached History results after a recorded view or item deletion so Back immediately shows the new order. Loading previews on History does not count as a view. Show a short empty state when there are no recorded views and a distinct error state if loading fails.

### Acceptance and documentation

- With two previously viewed items, the newer one appears first. Opening the older one briefly leaves the order intact. After a qualifying view it appears first on return, exactly once, with the new time. Replaying the same event preserves that time and count.
- Cover equal timestamps, missing timestamps, deleted items, a page boundary and local time display. Exercise the sidebar → History → viewer → History flow, including a previous/next step after a view changes the live order.
- Update the pages and viewer sections of `docs/product/README.md` and the Web UI description in `docs/architecture/README.md`. This task covers viewing history. Metadata edit history and undo belong to [tcy9](tcy9-undo-and-command-history.md).

## Plan

- [x] Add the History API, catalog selection and navigation snapshots with Go coverage.
- [x] Add the sidebar tab, paginated rows, viewer return and cache updates.
- [x] Cover the viewer round trip in the browser and update the product and architecture guides.
- [x] Run the project and browser checks, address independent review findings and record the outcome.

## Log

- Read the existing last view time from each item so earlier views appear immediately and retries keep their original time.
- On narrow screens with the sidebar expanded, stack the timestamp below its preview so it stays readable.
- A review found that opening a preview in a new tab lost its viewer context and that deleting a neighboring item could block a large page. Cover both ways of opening a History link and skip removed rows when capturing the page order.
- Verified with `scripts/check`, all 20 browser scenarios in both Chromium and WebKit, LikeC4 validation and independent review.
