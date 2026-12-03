---
status: done  # todo | done | dropped
priority: p1  # p1 (high) | p2 | p3 (low)
created: 2026-12-01
---
# Show 300 search results per page

## Summary

Increase the library search page size from 24 to 300 results so users can browse more matches before moving to the next page.

## Decisions

- Show up to 300 results per page in both grid and list view. Use the same size for the whole library, tag searches, categories and collections.
- Keep numbered pages so a user can return to the same page after opening an item. Filters and sort order apply across the full result set.
- Load thumbnails as they approach the viewport so browsing a larger page does not require fetching every image first.

## Outcome

Library, search, collection and category pages show up to 300 results in grid and list view. The HTTP API accepts sizes through 300 and defaults to 24 for callers that omit the parameter.

---

# Agent notes

<!-- Everything below is for agents. The developer doesn't need to read it. -->

## Spec

Set the library's explicit page size in `web/src/catalog/url.ts` to 300.
First raise the request and response maxima for `PageSize` and
`ItemPage.pageSize` in `api/openapi.yaml`. Align the Go catalog validation in
`app/internal/catalog/search.go` and run `scripts/generate`. Keep the omitted
API default of 24 and honor smaller explicit requests, including viewer previews.

Verify that 301 ready matches produce 300 distinct items followed by the last
item, in order, and that page size 301 is rejected. Cover a partial page, an
empty search, stable seeded order and Back from the viewer on page two. Adapt
the browser fixtures that assume 24 results. In the first-use performance check,
compare the first `min(300, total)` expected IDs and retain its timing threshold.
Update the Library section in `docs/product/README.md`.

## Plan

- [x] Raise the API maximum and request 300 results for each library page.
- [x] Adapt pagination fixtures and validate order, boundaries and first-use expectations.

## Log

- After counting matches, return an empty page for requests beyond the end before computing the offset. This supports the largest documented page number with the new size.
