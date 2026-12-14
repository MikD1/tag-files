---
status: done  # todo | done | dropped
priority: p2  # p1 (high) | p2 | p3 (low)
created: 2026-12-14
---
# Organize collections in a hierarchy

## Summary

Let people organize collections like folders. Opening `abc` shows its own
photos and videos alongside links to its immediate children, such as `xyz`.
People can move a whole branch without reassigning its files.

## Decisions

- A collection can have one parent and any number of children. Files still belong to at most one collection.
- Keep containers with no files accessible in Collections so people can reach their children.
- Count only the collection's own files and choose its cover from them. A child has its own count and cover.
- Show the path when choosing a destination. Collections with the same name stay separate.
- Deleting a collection moves its children up one level. Its own files and pending uploads lose their assignment. All media survive.

## Outcome

Collections support nested browsing, moving branches and promoting children on
deletion. Schema 10 preserves existing assignments and makes old collections
roots. Repeated paths use IDs in pickers and ambiguous sibling links. No new
settings or storage changes. No follow-up work identified.

---

# Agent notes

## Spec

No prerequisites. This provides the hierarchy for [5t2h](5t2h-show-one-card-per-collection-in-the.md)
and [qszv](qszv-upload-a-folder-as-nested-collections.md). Leave general Library
grouping and folder import to those tasks.

### Data and commands

```mermaid
erDiagram
    COLLECTIONS |o--o{ COLLECTIONS : contains
    COLLECTIONS |o--o{ ITEMS : groups
    COLLECTIONS |o--o{ UPLOAD_SESSIONS : targets
    COLLECTIONS {
        integer id PK
        integer parent_id FK
        string name
        integer version
    }
```

- Start in `api/openapi.yaml`. Return nullable `parentId` on collection summaries and details. Give collection create and edit their own inputs, leaving tag inputs alone. Accept a parent on create (default root). On edit, distinguish an omitted parent (unchanged) from explicit null (move to root). Keep name-only clients working. Preserve create replay and `If-Match` on edits and deletion.
- Use a new Goose migration to add an indexed nullable self-reference. Advance the schema markers and `store.SchemaVersion` together. Existing collections become roots, preserving IDs, versions, duplicate names, memberships and pending uploads. Treat slashes in stored names literally. Put static queries in `app/internal/store/queries/organization.sql` and regenerate with `scripts/generate`.
- In `app/internal/organization`, validate the destination and walk its ancestry in the same writer transaction as the change. Reject missing parents, self-parenting and cycles. Allow arbitrary nesting without a fixed UI depth limit. Move the branch by changing its root's parent. Preserve descendants' IDs and memberships.
- On deletion, reparent immediate children to the deleted node's parent (possibly root) and increment their versions. Clear only direct item and upload assignments with the existing version bumps. Delete the node atomically. Preserve search generation updates and invalidate affected UI queries after mutations.

### Browsing and editing

- In `web/src/catalog/OrganizationPage.tsx`, show roots in Collections and let name search find collections at any depth. Provide a searchable parent choice on create and edit, including root. Exclude the edited node and its descendants. Explain the effects on children and files before confirming deletion.
- In `LibraryPage.tsx`, keep `collectionId` links stable. Show breadcrumbs and the immediate child cards separately from the paged direct files. Include empty children with a folder placeholder. A parent with children alone is browsable. Search within the collection and viewer sibling previews keep their direct membership scope. Show only matching files while searching.
- Use the existing directory response to derive paths by ID. Share path labels across the parent, metadata and upload pickers. Disambiguate identical paths with the collection ID. Keep the oldest ready direct file as cover and use the folder placeholder if no poster is available.

### Acceptance and docs

- Test a populated schema upgrade, a three-level tree, repeated names and literal slashes. Cover failed and stale moves, cycle rejection, moving to root, deletion at the root and mid-tree, and retries of a create. Verify versions, direct counts, covers and pending upload destinations.
- In browser tests, reach a child through a fileless parent, find it by name, move it, choose it in both pickers and reopen its original link. Run `scripts/check` and `npm --prefix web run test:browser`.
- Update `docs/product/README.md` and `docs/architecture/data-model.md`. Record the parent and deletion rules in `docs/architecture/decisions.md`. No new deployment settings or media storage changes.

## Plan

- [x] Define nullable parents and separate command inputs in OpenAPI.
- [x] Migrate schema 9 and implement atomic moves, deletion and replay with Go coverage.
- [x] Add paths, parent selection, browsing and browser coverage.
- [x] Document hierarchy and deletion, run project and browser checks, review and resolve findings.

## Log

- Keep the existing PATCH operation name and allow a move with just parentId.
  This preserves name-only callers. Generated clients need the new input types.
- Keep the existing component views. The parent relationship belongs to the
  SQLite data model and introduces no runtime component or dependency.
- Backfill parentId on pre-upgrade collection creation receipts to keep their
  original response valid under the new contract. This rewrites matching JSON
  while preserving the original name, version and command identity.
- A disposable API probe built 1,200 levels and rejected a move under the last
  descendant. Two simultaneous opposite moves returned one success and one 422.
- Independent review found indistinguishable sibling links and edit buttons
  for repeated names. Added ID labels where needed and regression tests.
- Browser tests reach a child from an empty parent and by search, assign a file,
  move the branch and verify both pickers, scoped search and the old link.
- Passed scripts/check, all 62 Chromium and WebKit tests, a focused rerun on
  both engines after the review fix and LikeC4 validation and export.
