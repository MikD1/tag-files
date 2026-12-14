---
status: done  # todo | done | dropped
priority: p2  # p1 (high) | p2 | p3 (low)
created: 2026-12-14
---
# Upload a folder as nested collections

## Summary

Upload a folder once and keep its structure as nested collections. A user
with hundreds of photos can bring in a whole tree without creating each
collection or splitting the selection by hand.

## Decisions

- Keep one Add media button with a dropdown arrow. The main action opens the existing file picker in one click. The menu offers Choose files and Choose folder.
- Create a collection for the selected folder and each subfolder needed to reach the media. The user can choose an existing collection as the parent.
- Show the destination and how many files and collections will be added. Warn about matching names and create separate collections on confirmation.
- Send up to 500 files per batch automatically. Each file goes to its immediate folder's collection.
- Keep ordinary file uploads and their optional destination. Drag and drop is out of scope.

## Outcome

Add media now offers a keyboard-accessible folder picker with a preview,
parent choice and duplicate-name warning. Imports preserve nested paths and
split files into batches of up to 500 per destination. Large file selections
use the same batching. The browser fingerprints files before creating the
tree and retains progress for recovery. Canceling keeps submitted work.
No new server configuration or follow-up tasks.

---

# Agent notes

## Spec

Depends on [gxug](gxug-organize-collections-in-a-hierarchy.md). Independent
of [5t2h](5t2h-show-one-card-per-collection-in-the.md).

### Selection and confirmation

- In `web/src/uploads/UploadsPage.tsx`, use one accessible split button with a keyboard-operable menu. Preserve the existing file input and single-file recovery picker. Use a separate hidden [directory input](https://developer.mozilla.org/en-US/docs/Web/API/HTMLInputElement/webkitdirectory) for Choose folder. Keep file selection usable if folder selection is unavailable. No second standalone upload button, drop target or drag handlers.
- Build the preview from each file's [relative path](https://developer.mozilla.org/en-US/docs/Web/API/File/webkitRelativePath), including the selected root. Key nodes by the sequence of path components within this import. Preserve spelling and case. Validate folder names against collection rules, reject unsafe or missing path components and explain invalid selections before creating anything. Send only the file basename as the upload filename. Never use client paths as storage keys.
- Include photos and videos under current media rules. Report skipped files and keep server verification authoritative. Omit empty and unsupported-only branches. Retain intermediate folders with eligible descendants even when they have no direct files. For zero eligible files, explain and disable submission.
- Reuse the confirmation dialog. Show the selected root, optional parent path (default top level), file count, collection count and skipped count. Check for an existing same-named sibling at the chosen destination, including when the parent changes. Warn that confirming creates a separate tree. Cancellation before confirmation has no side effects.

### Creation and recovery

```mermaid
flowchart LR
    P[Folder picker] --> V[Validate and preview tree]
    V -->|Confirm| C[Create collections parent first]
    C --> M[Map relative directory to new ID]
    F[File picker] -->|Confirm| T[One optional destination]
    M --> B[Batch by destination, up to 500 files]
    T --> B
    B --> U[Existing upload coordinator]
```

- Reuse collection creation from gxug. Create each node once by parent ID, including the selected root. Group files by resolved direct destination. For a large ordinary file selection, split it into batches with the same optional destination. Feed batches to `web/src/uploads/coordinator.ts` using the existing hashing, transfer limits, retry, cancellation and progress handling. Keep the 500-file API limit per command.
- Track the confirmed import in the browser alongside existing upload receipts. Save each creation command and its idempotency key before dispatch, returned IDs and batch progress before advancing. Reconcile uncertain outcomes with the same keys and bodies, including across reloads. Preserve old receipts, the six-day replay cutoff and size/SHA-256 checks for reselected files. Store no media bytes or absolute paths in receipts.
- Show partial progress and the failed step. Retry only unfinished work in the same import. After reload, request local files again where needed and avoid resending completed batches. If a target is missing, stop and explain. Never silently reroute, merge by name or remove already-created collections or files. Refresh collection and Library queries as changes become visible.

### Acceptance and docs

- Verify `abc/img1.jpg`, `abc/img2.jpg`, `abc/xyz/img3.jpg` create two collections with direct counts 2 and 1. Repeat under a chosen parent and alongside an existing `abc`. Test identical basenames in separate folders, Unicode, a fileless intermediate node, skipped files, invalid names and cancellation.
- Test 500 and 501 files in one target, multiple destinations, a lost response during creation and a reload between batches. Confirm retries create no duplicate nodes or sessions. A deliberately new import of the same folder warns and creates a separate tree.
- Exercise both button actions, keyboard access, preview and ordinary upload recovery in web and browser tests. Run `scripts/check-web` and `npm --prefix web run test:browser`.
- Update Uploads in `docs/product/README.md` and browser intake in `docs/architecture/media-pipeline.md`. No new mounts, server directory access, watched folders ([jm4q](jm4q-watched-folders.md)), file deduplication or storage changes.

## Plan

- [x] Validate relative folder selections and preview the eligible tree in the existing dialog.
- [x] Persist confirmed imports, create parents first and submit per-destination batches of up to 500.
- [x] Support retry, cancellation and reload with immutable commands and verified local files.
- [x] Cover ordinary uploads, conflicts, skipped files, replays, batch boundaries and keyboard access.
- [x] Update the guides, run web and browser checks, review and resolve findings.

## Log

- Start from gxug (97e89f5). The import uses its directory, parent field and
  normal creation commands. It has no dependency on grouped browsing.
- Hash the whole selection before creating anything for folders and large
  selections. The first upload starts later, but reselecting remaining files
  can check their original SHA-256. Closing the tab during this initial pass
  requires starting the selection again and leaves no remote changes.
- Cancel stops unsubmitted work. Previously submitted batches stay in the
  normal queue, where their individual transfers can be canceled separately.
- The first real Docker run exposed two immediate HTTP 503 upload_busy
  responses for the third file while the worker was finishing the first two.
  Honor Retry-After on transient part contention after checking whether the
  part was accepted. This can delay the next attempt by five seconds.
- Independent review found three recovery issues. Refresh the live queue
  when canceling a paused command. Accept an expired batch receipt only
  when the entire batch can be identified in the live queue. Preassign
  operation keys and reject stale edits from another tab, which can require
  reloading that tab. Count live sessions once while reconciling.
- Browser tests interrupt a tree after its first child, reload, then select
  the original folder. A real storage run drops the first collection reply,
  verifies two direct files in abc and one in xyz and checks restart.
- A second review reproduced replay after cancellation in another tab.
  Recheck the saved command after looking up its outcome and before
  sending it again. Regression tests cover both command types.
- Passed scripts/check-web (191 tests), all 66 browser tests and the Docker
  upload and restart checks. Also tested a temporary combined export with
  5t2h. The real Library returned exactly two cards during the folder test,
  with direct counts 2 and 1. The combined export passed scripts/check,
  then the final web rerun (199 tests) and all 76 browser tests.
