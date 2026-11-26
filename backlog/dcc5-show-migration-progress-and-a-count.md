---
status: done  # todo | done | dropped
priority: p1  # p1 (high) | p2 | p3 (low)
created: 2026-11-25
---
# Show migration progress and a count report

## Summary

A migration of a large library runs for hours and prints nothing until it
finishes, so the owner cannot tell how much is done or how much is left. At the
end it checks every row and file, but reports only pass or fail. It does not
show how many items, tags or files the old and new libraries have.

The migration should show numbered steps with a progress line: files, bytes,
percent, speed and remaining time. Before copying, it prints a plan. At the end
it prints a table that compares the old library with the new one and saves it
to a file.

## Decisions

- Numbered steps, for example "Step 5/7: Copying media". During long steps, a
  progress line shows files and GB done of the total, percent, speed and time
  left. The latest state is also saved to `progress.json`, so a second terminal
  can check it.
- Before copying, a plan shows what will be migrated, what will not, and the
  free space needed vs available.
- The final table has the columns "old", "not migrated (reason)" and "new". Its
  rows are items, tags, item–tag links, collections, categories, media files and
  bytes. It is printed and saved to `report.txt`.
- A difference with a known reason is not an error. Known reasons are an
  accepted exception, a file missing in the old storage, or a cleared broken
  reference. Any other difference fails the migration, and the new app is not
  started.
- After an interruption, the counters continue from the work already done. The
  docs suggest tmux or screen for runs over SSH.

## Outcome

Migration now prints a pre-copy plan, seven numbered steps and a comparison
of the old and new libraries. `progress.json` can be read during a run.
`report.txt` explains accepted losses and identifies unexplained differences
that prevent startup. Both the first run and a completed rerun render the
table from the verification result. The migration guide describes the output
and how to resume over SSH.

`scripts/check`, all six Docker rehearsal scenarios and the interrupted 2 GiB
migration check passed. Removing an item–tag link from the disposable target
produced a `MISMATCH` and left the application stopped. Independent review
findings were addressed. Follow-up [sxd9](sxd9-retry-migration-inspection-when-a.md)
covers Docker inspection during unrelated container churn.

---

# Agent notes

<!-- Everything below is for agents. The developer doesn't need to read it. -->

## Spec

Depends on `sbvb` (lean migration), which defines the steps, the hash pass and
`not-migrated.jsonl`. Build this task after `sbvb` is merged. Background:
[sbvb research](sbvb-migrate-a-large-library-with-one/research.md).

### Steps

`migrate.sh` and the Go tool share one numbering. `migrate.sh` prints the host
steps. `auto` prints its steps with the same index and total; pass them in, or
derive them from a shared list. Suggested steps:

1. Checking the old installation
2. Reading the catalog (prints the plan)
3. Creating the new library
4. Hashing and checking media
5. Copying media
6. Verifying
7. Starting

A rerun after success prints only the verification and start steps, then the
saved report.

### Progress line

Example:
`[5/7] Copying media: 4 812/12 345 files, 38.2/97.6 GB (39%), 85 MB/s, about 12 min left`

- **Totals** come from the frozen plan. For steps without a known total, such as
  listing, show counts without a percent.
- **Rate and time left** use a moving window of about 60 s. Show the time left
  only after about 30 s of data. After a resume, the rate counts only the
  current session, while the done counters include earlier work: the journal
  and hash checkpoints.
- **Output:** on a terminal, rewrite the line in place about every 2 s. Without
  a terminal, print a new line every 60 s. Always print the final line of each
  step. `migrate.sh` checks `[ -t 1 ]` (or stderr) and passes the mode to the
  container, because `docker run` without `-t` hides the TTY.
- **`progress.json`** in `TARGET_DIR.migration` holds step index and total, step
  name, files and bytes done and total, rate, ETA and `updatedAt`. It is written
  atomically at least every 10 s.
- Don't add progress to the per-object hot path beyond counters, and keep
  writes bounded.

### Plan

The plan is printed after the catalog step, before the target is created:

- **Items:** total in the old library; to migrate; of those, without media
  (`missing_media`); not migrated (`archive_only`).
- **Catalog:** tags, item–tag links, collections, categories.
- **Media to copy:** files and GB. Not-migrated objects: count and GB per group.
- **Free space:** required vs available, with the filesystem path.
- **Source issues:** a count. If any block, print the
  `source-issues.json` path and the next step.
- **Warnings:** for example lifecycle rules.

### Final report

`automatic-result.json` gains a `counts` section. The host renders `report.txt`
from it, so `verified.json` keeps covering the only report file
(`host/main.go:1051,1254`). Old counts come from the legacy DB snapshot. New
counts come from the target SQLite, and for files and bytes from the target
HEAD checks.

Columns: old, not migrated, new, status (`OK` or `MISMATCH`).

Rows:
- items, with "items without media" as a sub-row;
- tags;
- item–tag links;
- collections;
- items in collections;
- categories (saved searches);
- primary media files;
- posters;
- media bytes.

"Not migrated" is split by reason:
- accepted `archive_only` exception;
- missing in old storage: posters that are non-blocking `missing_poster`, and
  primaries of `missing_media` items;
- reference cleared by `clear_reference`.

Media files count references per item. Two items sharing one legacy file give
two new assets. So old means "items that reference a file", not unique objects.

A row passes when new = old − not migrated. Otherwise it is `MISMATCH`: the
verify step fails and the app is not started.

Also show:
- a separate line for legacy `ProcessingFiles` records, which the new library
  does not use;
- the not-migrated object summary by group, with the path to
  `not-migrated.jsonl`;
- warnings from `sbvb` change detection.

Stop dumping the whole JSON report to stdout (`cmd/main.go:183`); it stays in
the files. A rerun after success prints `report.txt` again.

### Acceptance criteria

- The rehearsal output (`scripts/test_migrate.py`) contains:
  - step headers;
  - progress lines with totals;
  - the plan before copying;
  - the final table.

  `report.txt` exists and matches `automatic-result.json`.
- Unit tests cover:
  - progress formatting;
  - rate and ETA;
  - resume counters;
  - TTY and non-TTY modes;
  - report computation with fixtures for `archive_only`, `missing_media`,
    missing poster, `clear_reference` and a shared file.
- A forced mismatch, such as a missing target row in a test, makes verification
  fail, and the app is not started.
- `progress.json` is valid JSON at every write. A test interrupts and checks it.
- `scripts/check` and the migration rehearsal pass. Report the actual results.

### Docs

`docs/operations/migration.md`: what the owner sees:
- the steps, progress line and plan;
- the final table and how to read a `MISMATCH`;
- the files `progress.json`, `report.txt` and `not-migrated.jsonl`;
- for SSH, run inside tmux or screen; after a disconnect, rerun the same
  command.

### Out of scope

- Progress in the web UI.
- Progress for backup and restore, which also print nothing until done. That
  would be a separate task.

## Plan

- [x] Show numbered steps, the pre-copy plan and live progress in the host and automatic CLI.
- [x] Reconcile legacy counts with target SQLite and verified media and render the report.
- [x] Cover progress, resume, exceptions, mismatch and the operator output in tests.
- [x] Update the migration guide and run the project checks and disposable rehearsal.
- [x] Review the complete change independently and resolve findings.

## Log

- Hash progress uses unique source objects. Copy and verification use per-item
  references because shared source files create separate target assets.
- Media bytes use the size of each available old object. A missing file has an
  unknown size and contributes to the missing-file count only.
- The completed rerun regenerates the text from the JSON covered by the host
  receipt, so deleting or editing the text cannot change the verified figures.
- Review extended the progress heartbeat through host finalization, corrected
  unsupported-schema guidance and kept source warnings in failed count reports.
- The 2 GiB check ran on native ext4 so it could restore fixture permissions.
  The Docker rehearsal ran separately after a concurrent disposable container
  exited during inspection. Follow-up: [sxd9](sxd9-retry-migration-inspection-when-a.md).
