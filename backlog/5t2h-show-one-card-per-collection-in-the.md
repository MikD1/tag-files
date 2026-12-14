---
status: done  # todo | done | dropped
priority: p2  # p1 (high) | p2 | p3 (low)
created: 2026-12-14
---
# Show one card per collection in the library

## Summary

Keep hundreds of similar shots from filling the general Library. Show each
collection with files as one card beside individual photos and videos that
have no collection. Open a card to browse that collection.

## Decisions

- Give every collection its own card regardless of depth, even with just one file. Parents with only child collections stay out of the general Library.
- Show the name, cover and count of direct matches. A photo in a child appears only through the child's card.
- Keep grouping when filtering by Photos or Videos. Use a cover of the selected type.
- Show every matching file separately in tag searches and categories. People can go straight to a particular shot.
- Use the same grouping in grid and list views. Only individual files can be selected for bulk editing.
- Opening a collection enters it. Viewer arrows browse individual files in the current results and skip collection cards.

## Outcome

The Library now pages one result per matching direct collection and one per
standalone item. Type filters, ordering and viewer navigation follow that
selection. Searches, categories and open collections retain file results.
Distinct signed keys keep seeded order independent of collection size.
No new schema, settings or follow-up tasks.

---

# Agent notes

## Spec

Depends on [gxug](gxug-organize-collections-in-a-hierarchy.md). Independent
of [qszv](qszv-upload-a-folder-as-nested-collections.md).

### Results and order

```mermaid
flowchart LR
    U[Library] --> D{General browsing?}
    D -->|Yes, including type filters| F[Filter ready files by kind]
    F --> G[One row per direct collection or standalone file]
    G --> P[Sort and page cards]
    D -->|Tag query, category or open collection| I[Existing file results]
    P --> V[Viewer order for standalone files]
    I --> W[Existing file navigation]
```

- Start with `api/openapi.yaml`. Add a grouped read such as `GET /api/v1/library` with kind, sort, seed and pagination. Return typed file or collection entries, card totals, page metadata and seed. Include the collection ID, name, matching direct count and cover. Keep `/items` and its file counts intact. Regenerate with `scripts/generate`.
- Show grouped results when the tag query is blank and neither a category nor a collection is selected. Even a category with an empty expression returns individual matches. Keep History, Similar, tag statistics, previews and the child section from gxug independent of grouping.
- In `app/internal/catalog`, filter ready items first. Group by direct collection ID at all depths and keep each unassigned item separate. Distinguish item and collection IDs even when the integers coincide. Count, order and paginate the resulting rows in one read snapshot. Never group a page of files in the browser. Load details only for the requested page.
- For upload date, duration and views, position a collection at its first matching member under the existing sort, including ties and null handling. Use the oldest matching direct member's poster as a stable cover, with a folder fallback. For Random, shuffle the finished cards with the URL seed and distinct identities for items and collections. Collection size must give no extra chances to appear first.

### UI and navigation

- In `web/src/catalog/LibraryPage.tsx` and `web/src/api/queries.ts`, separate grouped and file cache keys and refresh both after edits or upload publication. Share paging controls with an accurate results label. Show up to 300 cards per page. A collection row has a link and no item actions, checkbox or implicit selection of its cover.
- The link enters `/library?collectionId=…` on page one with the active type, sort and seed. Preserve Back, scroll and focus on return. Clearing the general tag search restores grouping. When a last page disappears after regrouping, return to a valid remaining page.
- Add a grouped Library source to `NewNavigation` and `app/internal/navigation`. Snapshot only visible standalone item IDs across pages in the same relative order as the cards, including seeded Random. Reuse the catalog ordering. Keep the 20,000-item limit, expiry and deletion behavior. Inside a collection, arrows follow its direct items. Collection cards never generate item views.

### Acceptance and docs

- With `abc/img1`, `abc/img2`, `abc/xyz/img3`, `abc/empty/other/img4` and loose `img5`, expect cards for `abc` (2), `xyz` (1), `other` (1) and `img5`. Omit `empty`. Moving the last direct file out of a collection removes its card.
- Test 600 direct members plus 300 loose files giving 301 results over two pages, including equal sort values, repeated names, absent posters and mixed media. Check every sort, stable seeded order, type-specific count and cover, zero matches and a category and tag search each returning 41 individual matches across two collections.
- Cover grid, list selection, viewer arrows, page-two Back and uploads in browser tests. Retain the first-use performance assertions for the applicable result shape. Run `scripts/check` and `npm --prefix web run test:browser`.
- Update `docs/product/README.md`, `docs/product/search.md` and the navigation description in `docs/architecture/data-model.md`. No schema or deployment changes. Exclude series, per-collection switches, similarity detection and manual covers or ordering ([59hu](59hu-manual-collection-cover-and-order.md)).

## Plan

- [x] Define a typed Library page and navigation source and regenerate clients.
- [x] Group, sort and page direct matches in a read snapshot and reuse the order in viewer snapshots.
- [x] Integrate both views, Back, selection and cache updates with browser coverage.
- [x] Adapt first-use checks and document results and navigation.
- [x] Run project and browser checks, review against the Spec and resolve findings.

## Log

- Branch from completed gxug (97e89f5) so the hierarchy travels with this
  change and the folder import stays independent.
- Return a tagged union and totalResults on a dedicated read to keep item
  counts and existing clients stable. This requires separate cache keys.
- Keep the first-use file checks and compute the expected card IDs and oldest
  posters independently in the growth fixture. Both shapes use the original
  rendering deadline.
- Use negative internal keys for collections, safe because every stored ID is
  positive. Random scores each key once. Viewer snapshots can filter out
  collection keys before sorting because removing them preserves relative order.
- Compared API results for all seven orders with four media filters, including
  an empty result, against the independently grouped file order.
- Independent review found a stale view-count order and stale editor versions
  after recording a view. Refresh both result types. If publication overtakes
  a route's first read, retry that read so it cannot hide new media.
- The first browser run overlapped a Vite rebuild. Its trace shows a 404 for
  the SPA document during replacement. Run scripts/check before Playwright.
- Passed scripts/check and the sequential rerun of all 72 browser tests.
  The Docker upload and restart suite passed. Both browsers passed the
  10,000-file first-use check with five samples per warm scenario.
