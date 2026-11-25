# Research: migration disk use and the backup/restore alternative

Notes from brainstorming on 2026-11-25. They describe the code before this task.
N is the size of the legacy library. Paths: `host/` is
`tools/migrate/cmd/tag-files-migration-host/`, `cmd/` is
`tools/migrate/cmd/tag-files-migrate/`, and other `.go` files are in `tools/migrate/`.

## Flow today (`scripts/migrate.sh`)

1. `inspect_all`: inspects the containers and mount identities.
2. `discover`: finds the stopped legacy app and MinIO, the database path and the
   credentials (`host/main.go:400-521`).
3. `prepare` (`host/main.go:776-901`):
   - checks free space: `5·N + 10 GB + 1 GiB`, measured once (`:804-822`);
   - copies the DB directory, MinIO `/data` and the deployment files into
     `work/rollback/`, with hashes;
   - clones the MinIO storage into `work/source-minio/` (`:881-900`).
4. `verify-source` (`host/main.go:902-943`) re-hashes the source tree and
   `rollback/`. It runs 5 times.
5. Target setup: `storage-run setup` in a stage directory, then
   `publish-target`, `configure-target`.
6. Starts target storage, then a temporary MinIO serving the clone
   (`migrate.sh:313-321`, `--user 0:0`, read-only root, only the credentials in
   the env).
7. `auto` (`cmd/automatic.go:287-430`):
   - Scan into the archive (`archive.go:167-363`): every object goes to
     `objects/`, plus `native/`, `snapshot.sqlite` and `rows.jsonl`;
   - `LoadArchive`/`CheckFrozen`, then source issues and exceptions;
   - Probe (ffprobe on archive files, `probe.go:93-163`);
   - Budget (`automatic_budget.go:85-147`);
   - Apply (`apply.go`), then Verify (`verify.go`), writing
     `automatic-result.json`.
8. `verify-source` ×2, stop the services, `finalize` (`host/main.go:1009-1052`)
   writes `verified.json`, then start storage and the app.

## Media copies at peak

| Copy | Location | Why it exists |
|---|---|---|
| Original | SOURCE_DIR mounts | the source |
| Rollback | `work/rollback/` | safety only; also the clone source and the `verify-source` reference |
| MinIO clone | `work/source-minio/` | MinIO needs a writable `/data` |
| Archive | `work/archive/run-001/objects` | Apply and ffprobe read from it |
| Target | `TARGET_DIR/data/media` | the result; it also gets every unreferenced object under `quarantine/` (`apply.go:239,271-275`) |

For 100 GB the tool asks for about 511 GB free and uses about 410–420 GB.

## Reads

Altogether about 25–30·N, roughly 3 TB for 100 GB:
- `verify-source` hashes about 2N each time and runs 5 times;
- `CheckFrozen` reads every object through S3 6 times;
- `LoadArchive` re-hashes the archive about 4 times;
- each target object is read in full right after its write (`apply.go:462`,
  `multipart.go:186`) and again in the final verify (`verify.go:212`).

## Constraints found during review

- `Put` and `UploadPart` send `x-amz-checksum-sha256` before the body
  (`app/internal/objectstore/client.go:159,217`), so the hashes must be known
  before upload.
- The journal inserts every plan upfront with `sha256 NOT NULL` and an
  immutability trigger (`apply.go:121,128,153`). The fingerprint includes the
  hashes (`archive.go:115`).
- `inventoryHash` covers the whole inventory, including bucket configuration and
  multipart uploads (`archive.go:93-114`), and feeds the journal run check
  (`apply.go:161`).
- Target keys contain the run ID (`apply.go:238`).
- `checkWriters` exempts only temporary containers with read-only mounts
  (`host/main.go:369`).
- The two places that decide which files are used disagree:
  - `classify` counts files of invalid items as used (`model.go:617-629`);
  - `makePlans` sends them to quarantine (`apply.go:258-275`);
  - the evidence text "same-name temporary object is archived"
    (`model.go:604`) assumes an archive.
- The manual subcommands `scan`, `copy`, `verify` and `probe` use the archive
  (`cmd/main.go:159-238`).

## Backup → restore as a migration path: rejected

Restore (`tools/backup/backup.go:1463-1552`) accepts only a generation that is
already in the current format:
- SQLite at schema 7 with `library_meta` pairing;
- real SeaweedFS 4.53 native state: `master/`, `filerldb2/`, `.dat`/`.idx`,
  `config/s3.json` with the `storage-bootstrap` and `app` identities;
- a matching storage marker;
- a SQLite snapshot byte-identical to the one the tool rebuilds.

To produce such a generation you would have to:
1. convert the database;
2. start the new storage and upload every object, which is what the migration
   already does;
3. tar the result (+1 copy, uncompressed);
4. restore it (+1 copy).

Backup and restore print no progress and read the storage tar about 7 times.
The approach keeps the conversion and adds disk and time, so it was rejected.
