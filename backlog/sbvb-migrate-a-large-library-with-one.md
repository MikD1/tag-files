---
status: done  # todo | done | dropped
priority: p1  # p1 (high) | p2 | p3 (low)
created: 2026-11-25
---
# Migrate a large library with one library of free space

## Summary

Migrating a legacy library currently keeps four full copies of the media at
once: a rollback copy, a working MinIO copy, a source archive and the new
library. It asks for five times the library size plus 11 GB of free space,
about 511 GB for a 100 GB library, and reads the data 25–30 times.

The migration should read the stopped legacy MinIO in place and copy objects
straight into the new storage. It then needs about the size of the migrated
media plus a reserve, and reads each object from the old library at most twice.
The stopped old installation stays as the rollback point.

## Decisions

- No backup-then-restore path. Restore accepts only a library already in the
  new format, so the conversion would remain and add two more full copies.
- The migration starts the old installation's own MinIO directly on the original
  storage, just as the old installation does on every start. Objects are not
  changed; MinIO updates only its own service files. No copy of the media is
  made.
- The stopped old installation is the rollback point. Only small files are
  copied: the old database, deployment files and credentials.
- Files that no item uses are not copied: originals before transcoding, old
  versions, unused thumbnails, files of rows that are not migrated, orphans.
  They are listed with sizes and stay in the old installation.
- Before the new library is created, the migration checks free space. It needs
  the size of the media to copy, plus about 10 % (at least 10 GB). If space is
  short, it stops without writing anything.
- If the old installation is started during the migration, the temporary MinIO
  is stopped at once and the migration fails. Two MinIO processes on the same
  data would damage the rollback point.
- Old storage files outside MinIO's service directory are compared before and
  after the migration. A change gives a warning; migrated objects are protected
  by their hashes.

## Outcome

The migration now reads the stopped legacy MinIO in place and keeps no copy
of the media. It needs about the size of the files to copy plus a reserve:
about 117 GB for 100 GB of migrated files instead of about 511 GB. Each
migrated file is read twice (hash, copy); final checks read nothing again.

- `migrate.sh` starts the installed legacy MinIO image on the original storage
  with the old container's user, entrypoint, command and `MINIO_*` settings,
  on a temporary internal network. A watchdog stops it if the old installation
  starts.
- The catalog step runs before the target exists. It lists blocking issues,
  writes `not-migrated.jsonl` (files that stay in the old installation, by
  group) and checks free space; a shortage stops the run with required and
  available bytes.
- A checkpointed hash pass reads each migrated file once and freezes the
  manifest. The copy then streams with bounded buffers and a full read-back
  after each write. Interrupted runs resume without `.attempt-NNN`; verified
  objects are not uploaded again.
- Changes to the legacy database or a migrated file refuse; other changes give
  warnings. The quarantine and the manual `scan`/`copy`/`verify`/`probe`
  commands are gone. Old-format migration state is refused.
- Rollback is starting the old installation; only a small copy of the
  database, deployment files and credentials is kept.

Decisions made along the way are in the Log, notably: HEAD plus the ETag
recorded at read-back for final checks; a migrated object that stops being the
latest version refuses; `unknown_thumbnail_status` with `archive_only` now
leaves the row in the old installation; a failed probe is retried on rerun.
`7dzq` (portable `check-migration-large`) was done here. Follow-up: `dcc5`
(progress output and the count report) builds on this.

---

# Agent notes

<!-- Everything below is for agents. The developer doesn't need to read it. -->

## Spec

Current flow, where the copies come from, read counts, code constraints and the
rejected backup/restore path: [research.md](sbvb-migrate-a-large-library-with-one/research.md).
Read it first. The implementation contract between the Go tool and the host
side is in [design.md](sbvb-migrate-a-large-library-with-one/design.md).

### Target flow

1. **Check the source.** Discovery and container checks as today. The legacy
   app and MinIO containers must exist and be stopped.
2. **Small rollback copy.** `prepare` copies only the legacy database directory,
   the deployment files and the credentials into the migration state, with
   hashes. It makes no `rollback/` media copy and no `source-minio/` clone. The
   migration-state disk check covers only these files.
3. **Temporary MinIO on the original data.** Start the exact installed legacy
   MinIO image (`SOURCE_STORAGE_IMAGE`; never another version) with the
   original storage mount, bind or named volume, read-write. Use the same
   container destination the legacy container used. Copy from the legacy
   container:
   - `Config.User`, which may be empty;
   - entrypoint and command;
   - every `MINIO_*` variable (KMS, region, compression and others).

   Give it a tmpfs for that user's `~/.minio`, a read-only root, the operation
   label and no published ports. Put it on a network that exists before the
   target is created: a labelled temporary network, or connect it to the target
   network later. Update `checkWriters` (`host/main.go:369`) to exempt this
   labelled writable container. Mount the legacy database read-only, as today.
4. **Watchdog.** While the temporary MinIO runs, `migrate.sh` checks every few
   seconds that the legacy containers are still stopped. If one runs, it stops
   the temporary MinIO and fails with a clear message. Every phase boundary also
   checks that the legacy containers are stopped.
5. **Read the catalog.** No bytes are read in this step:
   - legacy DB snapshot and rows;
   - S3 listing of all buckets: versions, sizes, ETags, last-modified, metadata;
   - classification and source issues;
   - plan, the not-migrated list and the free-space requirement.

   Blocking issues and insufficient space stop the run here, before the target
   is created or written. Take a stat snapshot (path, size, mtime) of the
   storage tree outside `.minio.sys`; it reads no file contents.
6. **Create the target.** Run setup, publish and configure as today, then start
   the target storage.
7. **Hash pass (source read 1).** Read each unique source object to migrate
   once. In that single read, compute the whole-object SHA-256 and the 16 MiB
   part SHA-256s. Image and Video primaries are also written to one temporary
   file at a time for ffprobe, then deleted. Checkpoint the pass so a rerun
   resumes it. Persist the expected sizes and hashes, then freeze the manifest
   and run ID before the first target write. Target keys depend on the run ID
   (`apply.go:238`). After copying starts, refuse a re-scan; a rerun resumes
   from the frozen manifest.
8. **Copy (source read 2).** Stream each plan with bounded buffers, using the
   existing journal, multipart, budget gate and the full read-back right after
   each write. That read-back is the check before publication. A shared source
   object is read once for each item that uses it. On resume, objects the
   journal records as verified are checked with HEAD; only uncertain writes are
   read again.
9. **Final verification:**
   - catalog row-by-row check, as today;
   - HEAD of every target object for size and checksum, without a second full
     read;
   - listing identity of the migrated objects, compared with step 5;
   - legacy DB file hashes, compared with step 2;
   - the stat snapshot, compared with step 5;
   - `integrity_check` and `foreign_key_check`.
10. **Finish.** Stop the temporary MinIO, finalize and start the target, as
    today.

### Change detection

- **Refuse** when any of these changes:
  - the legacy DB files;
  - the listing identity (bucket, key, version, size, ETag, last-modified) of
    a migrated object;
  - a streaming hash that differs from the recorded one.

  Name the object or file in the message.
- **Warn only** when non-migrated objects or bucket configuration change (for
  example lifecycle expiry), or when the stat snapshot differs outside
  `.minio.sys`. List the changes.
- Narrow `inventoryHash`, the fingerprint and the journal run check
  (`archive.go:93-115`, `apply.go:161`) to the migrated objects and the DB.

### Not-migrated objects

- Remove the `quarantine` plan role. Nothing unreferenced goes to the target.
- One function decides, for each source object, whether it is migrated (the
  primary or poster of a valid item) or which not-migrated group it belongs to:
  - `processing_original` (temporary bucket);
  - `noncurrent_version`;
  - `delete_marker` (count only);
  - `unused_thumbnail`;
  - `not_migrated_row` (files of `archive_only` rows);
  - `orphan`.

  `classify` (`model.go:617-629`) and `makePlans` must use it. Fix evidence
  texts that mention the archive (`model.go:604`).
- Write `TARGET_DIR.migration/not-migrated.jsonl`. Each line has bucket, key,
  version ID, size, last-modified, group and the related legacy row, if any.
- `archive_only` keeps its ID in `config.json`. It now means: the row and its
  files are not migrated; they stay in the old installation and are listed in
  `not-migrated.jsonl`.

### Free space

Required free space on the target filesystem is the sum of:
- the bytes to copy;
- the metadata allowance (existing);
- the write peak (2 × largest object + one part + 256 MiB, as the per-object
  gate already uses);
- the reserve, max(10 GB, 10 % of the bytes to copy);
- the largest Image/Video primary, for the probe temp file.

Check the migration-state filesystem too if it differs. Print required and
available. Keep the per-object budget gate.

### Other

- **Old-format state.** A `TARGET_DIR.migration` from the previous tool format
  (`rollback/`, `source-minio/`, `archive/`, or no state format version) is
  refused. The message says to finish with the release that created it, or to
  delete `TARGET_DIR` and `TARGET_DIR.migration` and start again. Add a state
  format version to `state.json`.
- **Manual subcommands.** The manual `scan`, `copy`, `verify` and `probe`
  subcommands (`cmd/main.go:159-238`) use the archive. Remove them or adapt
  them; `auto` is the supported path.
- **Remove the `5·N` formula** (`host/main.go:804-822`) and its docs.

### Acceptance criteria

- The rehearsal (`scripts/test_migrate.py` with the pinned MinIO fixture)
  passes, and:
  - every source file outside `.minio.sys`, and the legacy DB directory, is
    byte-identical after migration;
  - the target has no `quarantine/` objects;
  - `not-migrated.jsonl` lists the fixture's unreferenced objects in the right
    groups;
  - the migration state holds no media copy: at most metadata plus one probe
    temp file.
- A Go test with a counting source shows source reads of at most 2 × the bytes
  of the migrated plans, plus listing.
- With insufficient free space, the run stops after the catalog step, prints
  required and available space, and creates no target.
- Interruptions during the hash pass and during copy resume on rerun. Verified
  objects are not uploaded again. Adapt `scripts/check-migration-large` and
  `large_cli_integration_test.go`.
- If a legacy container starts while the temporary MinIO runs, MinIO stops and
  the run fails. A rerun refuses while the container runs.
- The temporary MinIO runs as the legacy container's user. When that user is
  not root, no root-owned files appear in the source.
- A migrated object changed after the hash pass causes a refusal. A changed
  non-migrated object causes only a warning.
- Old-format state is refused with the message above.
- `scripts/check` passes. The migration rehearsal and the large migration check
  from `docs/operations/development.md` pass. Report the actual results.

### Edge cases

- Bind or named-volume source storage. Legacy MinIO `Config.User` empty or
  non-root.
- Versioned and unversioned buckets. Two items sharing one legacy file.
- Target on the same disk as the source, where only free space counts, or on
  another disk.
- Lifecycle rules on legacy buckets. Expiry of migrated objects causes a
  refusal; other expiry gives a warning. Mention them in the plan.
- Docker daemon restart during migration. The temporary MinIO uses `--rm` and
  no restart policy, so it does not come back. The rerun checks run again.

### Docs

- `docs/operations/migration.md`:
  - disk requirement: the formula and a 100 GB example;
  - what runs on the original data and what stays untouched;
  - do not start the old installation during migration;
  - `not-migrated.jsonl`, and keeping the old installation while those files
    are needed;
  - the new `archive_only` meaning;
  - interruption and rerun without `.attempt-NNN`;
  - rollback by starting the old installation;
  - the old-format refusal.
- `docs/operations/README.md`: the secrets list (`TARGET_DIR.migration`
  contents) and the release rehearsal wording.
- `docs/operations/development.md`: the migration rehearsal description, which
  says "native rollback".
- `docs/architecture/decisions.md`: a new entry: the migration reads the legacy
  MinIO in place and keeps no media copy or source archive; it accepts
  MinIO service-file writes in the original storage and a stopped old
  installation as the only rollback point.
- `docs/architecture/c4/model.c4`: the `migrateTool` description, today
  "…with verification and rollback data". Regenerate the views with
  af-architecture.

### Out of scope

- Progress output and the count report: task `dcc5`, which builds on this one.
- Copying unreferenced objects anywhere. Parallel copying.
- Changes to the backup tool or restore.
- Related: `7dzq` (portable `check-migration-large` image) touches the same
  script and can be done alongside.

## Plan

- [x] Design contract (`design.md`)
- [x] Go tool: catalog, object-use function, `not-migrated.jsonl`, free-space check
- [x] Go tool: hash pass with checkpoint and probe, frozen manifest
- [x] Go tool: streaming copy, journal v2, HEAD-only verification, change detection
- [x] Go tool: `catalog`/`auto` CLI, manual subcommands removed, unit tests (counting source)
- [x] Large check: `large_cli_integration_test.go` on `auto`, portable image (7dzq)
- [x] Host helper: format 2, old-format refusal, small rollback copy, stat snapshot, MinIO args, `checkWriters`
- [x] `migrate.sh`: temporary network and MinIO on original data, watchdog, catalog before target
- [x] `scripts/test_migrate_host.py` and host Go tests
- [x] Rehearsal `scripts/test_migrate.py` adapted and passing
- [x] `scripts/check` passes; large migration check passes
- [x] Docs: migration, operations, development, decisions, C4
- [x] Independent review, fixes
- [x] Close task

## Log

- Final verification checks each target object by HEAD (size, content type,
  metadata) and the ETag recorded right after the full read-back; the object
  client exposes no stored SHA-256 on HEAD. Cost if wrong: a silent storage
  change that keeps the ETag goes unnoticed until the app reads the object.
- The free-space check measures the migration-state filesystem only: the target
  is created by renaming a setup stage out of that directory, so both always
  share a filesystem. Cost if wrong: none known.
- The storage stat snapshot is taken once in `prepare`, before the first
  temporary MinIO start, so changes made by any later run are reported. Cost if
  wrong: a warning for files MinIO rewrites at startup.
- Delete markers are counted in `plan.json`, not listed in
  `not-migrated.jsonl`; they have no bytes. Per-object `quarantined_object`
  issues are dropped in favour of `not-migrated.jsonl`.
- `7dzq` (portable `check-migration-large` image) is done here, because the
  large check cannot run on this machine otherwise.
- Host side: `checkWriters` requires read-only mounts of temporary containers
  only where they overlap the source; `migrate-run` keeps its writable `/work`
  and `/target`. Cost if wrong: none for source protection.
- Host side: `source-minio.env` also carries the legacy `HOME`, so the
  `TMPFS=$HOME/.minio` line matches the directory MinIO uses. A `HOME` whose
  `.minio` falls inside `/data` is refused.
- Host side: `verify-source` re-hashes the legacy database copy in
  `legacy-files/` on each call: one database-sized read per phase boundary,
  never the media.
- Go tool: a migrated object that is no longer the latest version refuses,
  beyond the listing-identity rule. Cost if wrong: a refusal where a run could
  have continued.
- Go tool: multipart objects rely on `objectstore.Client.Complete`, which
  already reads the whole object back; the whole SHA-256 is checked from its
  result. Single puts are read back with `Verify`.
- Go tool: target credentials are hashed into `automatic.json` at the first
  `auto` and enforced afterwards; `catalog` needs no target secrets.
- Go tool: `SourceObjectCount`/`SourceBytes` in the report count unique
  migrated objects (report version 2). A damaged checkpoint line in the middle
  of `hashes.jsonl`, or a complete catalog that fails verification, refuses and
  is kept.
- `unknown_thumbnail_status` now marks the item invalid, so its accepted
  `archive_only` decision leaves the row and its files in the old installation,
  like every other row that is not migrated. Before, the row was imported
  without a poster. Cost if wrong: such rows need a manual re-upload.
- Review (fresh-context subagent, diff vs Spec): nothing high-severity.
  Fixed: the watchdog and `cleanup` retry stopping the temporary MinIO until
  it is confirmed stopped, and `cleanup` prints a `docker stop` warning if it
  cannot confirm it (daemon restart with live-restore); network removal waits
  for auto-removed endpoints; rollback docs say to check that no
  `<project>-source-minio` runs; `SinglePutLimit` must be within 1 byte and the
  part size, checked before the journal opens; a failed ffprobe result is
  probed again on rerun (only those objects are read again) instead of being
  reused; two doc sentences corrected; the free-space rehearsal is its own test
  so its skip on hosts with a large `/dev/shm` hides nothing else.
- Review, accepted: two concurrent migrations of the same `SOURCE_DIR` into
  different targets could both start a temporary MinIO; each run's next
  `verify-source`, right after MinIO readiness, refuses the other's container.
  Cost if wrong: two MinIO processes for a few seconds during an operator error.
- Review, partly accepted: the free-space line names the container path
  `/work/journal`; the catalog failure message adds the host path.
