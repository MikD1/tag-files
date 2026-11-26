# Design contract for sbvb

Implementation contract shared by the Go tool (`tools/migrate`, `cmd/tag-files-migrate`)
and the host side (`cmd/tag-files-migration-host`, `scripts/migrate.sh`). Paths
inside containers: `/work` is `TARGET_DIR.migration`, `/source` the legacy
database directory (read-only), `/target` the target `data/metadata`.

## Phases in `migrate.sh`

1. `inspect_all`, `discover` (as today; refuses old-format state first).
2. `prepare`: small rollback copy into `legacy-files/`, storage stat snapshot
   `storage-stat.json` (first run only), `config.json` (created if missing).
3. `verify-source`.
4. Temporary network `"$project-migration"` (`--internal`, label
   `tag-files.migration.operation=$OPERATION_ID`; reuse only if it carries the
   label, refuse an unlabelled one). Start the temporary MinIO
   `"$project-source-minio"` on it with alias `frozen-minio`, built from
   `source-minio.args` and `source-minio.env`, original storage mount
   read-write at `/data`, `--rm`, no restart policy, `--read-only`, tmpfs for
   `/tmp`, `/root/.minio`, `/.minio` and any `TMPFS=` lines, no ports. Start the
   watchdog. `wait-source` on the temporary network. `verify-source`.
5. `catalog`: `docker run --rm --name "$project-migrate-run" --network
   "$project-migration" --user 0:0` with `/source` (ro), `/work`,
   `/source-secrets` (ro): `tag-files-migrate catalog -config
   /work/config.json`. A failure here stops before the target exists.
6. Target setup/publish/configure as today, `verify-source`, start target
   storage, `docker network connect --alias frozen-minio "${project}_library"
   "$project-source-minio"` (tolerate "already connected"), `verify-source`.
7. `auto` on `${project}_library` with the mounts used today (no
   `source-minio` clone). Then `verify-source`, stop the watchdog and the
   temporary MinIO, remove the temporary network, `compare-storage` (warnings
   only), stop storage, `verify-source`, `finalize`, start storage and app.

The watchdog is a background subshell started after the temporary MinIO
starts. Every 3 s it inspects `SOURCE_APP_ID` and `SOURCE_STORAGE_ID`. If
either is running, paused or restarting, or cannot be inspected, it writes
`$work/watchdog-tripped`, stops the labelled temporary MinIO and migrate-run
containers and exits. The main script removes the marker before starting the
watchdog, checks it after each step and in `cleanup`, and then prints: the old
installation was started during migration, the temporary MinIO was stopped,
stop the old installation with `docker compose stop` and rerun. `cleanup`
kills the watchdog, stops owned containers and removes the owned network.

## Host files in `/work`

- `state.json`: `operation.Format == 2`. `discover` refuses before anything
  else when `rollback/`, `source-minio/` or `archive/` exists, or `state.json`
  has a format other than 2 (including none), with: "TARGET_DIR.migration was
  created by an older migration release. Finish that migration with the
  release that created it, or delete TARGET_DIR and TARGET_DIR.migration and
  start again." `loadOperation` refuses any format other than 2.
- `legacy-files/`: `source/` (DB directory, storage subtree excluded as
  today), `deployment/`, `containers.json`, `operation.json`, `manifest.json`,
  `complete`. The disk check covers these files plus 64 MiB.
- `storage-stat.json`: entries `{path, size, mtimeNs, mode, directory}` for the
  storage tree outside the top-level `.minio.sys`; no file contents are read.
  Directory mtimes are not recorded.
- `storage-changes.json`: written by `compare-storage`; added/removed/changed
  entries, also printed to stderr as warnings.
- `source-minio.env`: every `MINIO_*` variable of the legacy MinIO container
  (values without NUL, CR, LF).
- `source-minio.args`, in this order: one `USER=<Config.User, may be empty>`,
  zero or more `TMPFS=<abs path>` (from `HOME` in the legacy env when it is not
  `/` or `/root`: `$HOME/.minio`; paths without `:` or `,`), one
  `ENTRYPOINT=<first entrypoint element or empty>`, then `ARG=` lines for the
  remaining entrypoint elements followed by every `Cmd` element. No value may
  contain NUL, CR or LF.
- `checkWriters`: a labelled `$project-source-minio` container with the source
  storage image is exempt for a read-write mount of exactly the source storage
  mount; all other mounts of known temporary containers must be read-only.

## `config.json`

Written by `prepare` (unknown fields are refused by `tag-files-migrate`):

```json
{"FFprobe":"ffprobe",
 "Source":{"Endpoint":"http://frozen-minio:9000","Region":"us-east-1","Buckets":[],
           "AccessKeyFile":"/source-secrets/source_access","SecretKeyFile":"/source-secrets/source_secret"},
 "Database":"/source/<relative db path>",
 "Catalog":"/work/catalog",
 "NotMigrated":"/work/not-migrated.jsonl",
 "SnapshotID":"<operation id>",
 "RollbackReference":"stopped old installation at <SOURCE_DIR>",
 "Target":{"Endpoint":"http://storage:8333","Region":"us-east-1",
           "AccessKeyFile":"/target-secrets/s3_access_key","SecretKeyFile":"/target-secrets/s3_secret_key"},
 "TargetMetadata":"/target",
 "Journal":"/work/journal/migration.sqlite",
 "Budget":{},"Exceptions":[]}
```

Optional: `PartSize`, `SinglePutLimit` (default 16 MiB). Removed: `Archive`,
`RollbackVerified`, `ArchiveReserveBytes`.

## `tag-files-migrate`

Commands: `catalog` and `auto`, both `-config PATH`. `scan`, `copy`, `verify`
and `probe` are removed.

- `catalog`: needs no target credentials. Ensures the catalog (below),
  writes `source-issues.json`, `plan.json`, `space.json` in the journal
  directory and `not-migrated.jsonl`, validates exceptions, then checks free
  space on the journal filesystem (target and state share a filesystem because
  `publish-target` renames the setup stage out of the state directory). Prints
  a JSON summary. Exits non-zero for blocking issues or insufficient space,
  printing required and available bytes.
- `auto`: ensures the catalog, runs the hash pass, freezes the manifest, then
  budget, copy and verification as today; writes `automatic-result.json`.

## Go library

- `Source`: `Inventory` (listing, HEAD, tagging, bucket configuration, multipart
  uploads; catalog only), `Listing` (listing, bucket configuration, multipart
  uploads; no per-object requests), `Open(ctx, object, offset)` (GET with
  version ID and `If-Match` ETag; `Range: bytes=offset-` when offset > 0).
- Catalog in `Catalog` dir: `snapshot.sqlite`, `rows.jsonl`, `manifest.json`,
  `complete`. Legacy DB native files are copied to a temporary work directory
  for WAL recovery and `VACUUM INTO`, as today, then removed. Before copying
  starts, an incomplete catalog or a catalog whose DB files or migrated listing
  identity changed is rebuilt (new run ID). After copying starts, a change is
  refused.
- One function decides each object's use: migrated (primary or poster of a
  valid item) or a not-migrated group: `processing_original` (bucket
  `temporary`), `noncurrent_version`, `delete_marker` (counted only, not
  listed), `unused_thumbnail`, `not_migrated_row` (files of invalid or
  `archive_only` rows), `orphan`. `classify`, plans, budget and
  `not-migrated.jsonl` use it. No `quarantine` role or keys. Per-object
  `quarantined_object` issues are removed; `not-migrated.jsonl` lists them.
- `not-migrated.jsonl` line: `{"bucket","key","versionId","size",
  "lastModified","group","row"}`; `row` such as `item:12` or `processing:21`
  when related.
- Hash pass: each unique migrated source object is read once; whole SHA-256 and
  part SHA-256s (base64, `PartSize`) come from that read. Image/Video primaries
  of valid items are teed to one temporary file under the journal directory for
  ffprobe, which is deleted before the next object. Each result, including the
  probe result, is appended and fsynced to `journal/hashes.jsonl`, keyed by
  listing identity (bucket, key, version, size, ETag, last-modified) and part
  size. A rerun reuses matching lines. Then `CheckSource`, then the frozen
  manifest `journal/manifest.json` and `journal/manifest.sha256` are written
  before any target write.
- Fingerprint and journal run check cover the snapshot ID, legacy DB native
  files, snapshot/rows hashes and the migrated objects (listing identity,
  SHA-256, part hashes, part size).
- `CheckSource`: native DB files equal, and `Listing` compared with the
  manifest. A changed or missing migrated object refuses (`ErrSourceChanged`,
  naming the object). Changes in non-migrated objects, multipart uploads or
  bucket configuration are warnings, saved to `journal/source-warnings.json`
  and printed to stderr. Runs at catalog reuse, before freezing, at each `auto`
  start, before import, and in final verification. Buckets with lifecycle
  rules are named in `plan.json` and on stderr.
- Copy: journal version 2 (same application ID; `archive_path` removed;
  nullable `etag` set when an object is verified; v1 journals refused
  untouched). Single objects up to `SinglePutLimit` are read into a bounded
  buffer, hash-checked, then `Put`. Multipart reads each part into one
  `PartSize` buffer, checks its recorded part hash, then uploads it; on resume
  the source is opened at the first part without credit, and credit is checked
  against the recorded part hashes without reading the source. A hash mismatch
  refuses, naming the object. Full target read-back after each write, as
  today. On resume, a key the journal records as verified with an ETag is
  checked by HEAD only (size, content type, metadata, ETag); other existing
  keys get a full read-back.
- Final verification: catalog row-by-row check with `integrity_check` and
  `foreign_key_check`, HEAD of every target object (size, content type,
  metadata, recorded ETag), `CheckSource`.
- Space requirement: bytes to copy + metadata allowance (existing formula,
  target metadata measured on a scratch store) + write peak (2 × largest + one
  part + 256 MiB) + reserve max(10 GB, 10 % of bytes to copy) + largest
  Image/Video primary. The per-object budget gate stays.
