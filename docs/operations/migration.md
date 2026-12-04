# Migrate an existing installation

Run these steps on the host of the old C#/Angular installation with SQLite and
MinIO. Docker with Compose v2 is required. The migration reads the old storage in
place and copies only the files that migrated items use, so the disk holding
`TARGET_DIR` needs about the size of those files plus a reserve; see
[free space](#free-space).

1. Download [migrate.sh](https://github.com/MikD1/tag-files/releases/latest/download/migrate.sh)
   and [migration.env](https://github.com/MikD1/tag-files/releases/latest/download/migration.env)
   into the same directory.

2. Edit `migration.env`. It accepts only these two keys, as unquoted absolute
   paths without commas or newlines:

   ```sh
   SOURCE_DIR=/srv/tag-files-old
   TARGET_DIR=/srv/tag-files-new
   ```

   `SOURCE_DIR` is the old Compose project's working directory. `TARGET_DIR` must
   be new or empty, its parent must exist, and neither path may be inside the
   other.

3. Stop the old installation. Keep its containers: the script uses them to find
   the database and storage (exactly one legacy app container and one MinIO
   container) and to start the old MinIO, and they are the rollback point.
   **Do not run `docker compose down`.** Do not start the old installation
   again until the migration has finished.

   ```sh
   cd /srv/tag-files-old
   docker compose stop
   ```

4. Return to the directory containing the downloaded files. For a long run
   over SSH, start `tmux` or `screen` first. Run:

   ```sh
   sh migrate.sh
   ```

5. Wait for the success message and open the printed application URL
   (default: `http://localhost:8080`). Each object is read back in full right
   after it is written. Before starting the new installation, the script checks
   every new object's size, content type, metadata and the ETag recorded at that
   read-back, compares the new database row by row with the old catalog, runs
   SQLite `integrity_check` and `foreign_key_check`, and checks that the old
   database and the migrated source objects are unchanged.

Keep the old installation stopped. Keep it and `TARGET_DIR.migration` while you
may need a rollback or the files listed in `not-migrated.jsonl`; nothing in them
is removed automatically. To manage the new installation, run
`docker compose stop` or `docker compose up -d` inside `TARGET_DIR`. Its Compose
project is `tag-files-<first 12 hex digits of SHA-256 of TARGET_DIR>` unless
`--project` was given, so container names differ from a fresh installation.
After the migration finishes, replace the standard `TARGET_DIR/compose.yml`
once with the release's `compose.yml` to enable ordinary Docker Compose
updates. Leave the migration configuration in place through verification
and retries. For customized deployments, see [Updates](README.md#updates).

`sh migrate.sh --help` lists the options: environment file, `--port`,
`--project`, `--version`, `--skip-pull`, image overrides and `--migration-image`.

## Progress and verification report

The script shows seven steps. It checks the old installation, reads the
catalog, creates the new library, hashes the source media, copies the media,
verifies the result and starts the new application.

The catalog step prints a plan before creating the target. It counts old items,
items to migrate (including those without media), excluded items, tags,
item–tag links, collections and categories. It also shows files and bytes to
copy, objects left behind by group, required and available space, source issues
and warnings. See [source issues](#source-issues) for blocking errors and
supported decisions.

While hashing, copying and verifying, the progress line shows files and bytes
done and total, percentage, speed and estimated time left. Hashing counts each
source object once. Copying and verification count one file per item reference.
Verification speed measures the total size of objects checked by HEAD per second.
The estimate appears after about 30 seconds and uses the last minute of the
current run. A terminal refreshes about every two seconds. Redirected output
gets one line per minute and a final line for each step. The script replaces
`progress.json` atomically about every ten seconds and at step boundaries.
To check progress from a second terminal, substitute your target path below.

```sh
cat "/srv/tag-files-new.migration/progress.json"
```

The final table is printed and saved in `TARGET_DIR.migration/report.txt`.
Each row compares **Old**, **Not migrated (reason)** and **New**. An `OK` row
balances after subtracting accepted exclusions (`archive_only`), files missing
in old storage, or broken references cleared by decision (`clear_reference`).
Byte totals cover files whose old size is known. Two items sharing a file count
its size twice. The report also lists legacy processing records, groups of
objects left behind and source-change warnings.

A `MISMATCH` shows an unexplained difference. Verification fails and the script
keeps the new app stopped. Compare the affected row with
`journal/automatic-result.json` and `journal/source-issues.json` in the state
directory. The object-by-object list of files left behind is
`not-migrated.jsonl`.

## Free space

Free space is checked on the filesystem of `TARGET_DIR.migration`, which also
holds the new `TARGET_DIR`. The check runs after the old catalog is read and
before the new installation is created. If space is short, the run stops,
prints the required and available bytes, and creates no target; the figures are
kept in `TARGET_DIR.migration/journal/space.json`. The requirement is the sum of:

- the bytes to copy: the files of migrated items (a file shared by two items
  counts twice);
- the metadata allowance: 64 MiB, four times the size of the legacy database
  snapshot, the catalog and an empty new database, 16 KiB per legacy row and per
  object copy, and 4 KiB per 16 MiB part;
- the write peak: 2 × the largest file + one 16 MiB part + 256 MiB;
- the reserve: 10 GB or 10 % of the bytes to copy, whichever is larger;
- the largest Image or Video primary, for the one temporary file FFprobe reads.

For example, 100 GB to copy, a 2 GB largest file that is also the largest video,
and about 1 GB of metadata allowance need 100 + 1 + 4.3 + 10 + 2 = about 117 GB
free (1 GB = 10⁹ bytes). Before that, the small rollback copy needs the size of the
legacy database directory and deployment files plus 64 MiB. While copying, the
free space of the new storage is checked again before each object.

## What runs on the old data

The script starts the installed legacy MinIO image on the original storage, as
the old installation does on every start: with the old container's user,
entrypoint, command and `MINIO_*` settings, a read-only root filesystem, no
published ports and only internal networks: a temporary one, and the new
installation's library network once its storage runs. MinIO writes only its own
service files under `.minio.sys`. The migration reads listings and object bytes
through it and changes no object. Each migrated file is read once to hash it and
once per item that uses it to copy it.

The legacy database is mounted read-only and opened only through private copies.
At every phase boundary the script checks that the old containers are unchanged
and stopped and that the legacy database directory and deployment files equal
the small rollback copy; a change refuses. Storage files outside `.minio.sys`
are recorded by path, size, modification time and permissions before the first
temporary MinIO start and compared after copying. Changes are printed as
warnings and saved in `TARGET_DIR.migration/storage-changes.json`; migrated
objects are protected by their recorded hashes.

Do not start the old installation during the migration: two MinIO processes on
the same data would damage the rollback point. While the temporary MinIO runs,
the script checks the old containers every 3 seconds. If one runs or cannot be
inspected, the script stops the temporary MinIO and the run fails. Stop the old
installation again with `docker compose stop` in `SOURCE_DIR` and rerun the
same command.

The script stops the temporary MinIO, `<project>-source-minio`, whenever it
exits; if it cannot confirm the stop, it prints a warning with the
`docker stop` command. If the script was killed without a chance to clean up,
check with `docker ps` that no `<project>-source-minio` container runs before
starting the old installation, and stop it first.

## Files that are not migrated

Only the latest primary file and the generated poster of each migrated item are
copied. Everything else stays in the old installation and is listed in
`TARGET_DIR.migration/not-migrated.jsonl`, written when the catalog is read. Each
line is a JSON object with `bucket`, `key`, `versionId`, `size`, `lastModified`,
`group` and the related legacy `row` (such as `item:12` or `processing:21`, or
`null`). Totals per group are in `journal/plan.json`.

| Group | Objects |
|---|---|
| `processing_original` | In the legacy `temporary` bucket, such as originals before transcoding |
| `noncurrent_version` | Older versions in versioned buckets |
| `unused_thumbnail` | Thumbnails no migrated item uses as its poster |
| `not_migrated_row` | Files of item rows that are not migrated (`archive_only`) |
| `orphan` | Any other object no migrated item uses |

Delete markers (`delete_marker`) have no bytes and are only counted in
`plan.json`. Keep the old installation while you may need any listed file.

## Interruption and rerun

`TARGET_DIR.migration` holds no copy of the media, at most one temporary file
for FFprobe. It contains:

- `legacy-files/`: the small rollback copy of the legacy database directory,
  deployment files and inspected container settings, with hashes;
- `storage-stat.json`, `storage-changes.json`: the storage snapshot outside
  `.minio.sys` and its comparison;
- `config.json`: migration settings and source issue exceptions;
- `catalog/`: the legacy database snapshot, raw rows and object listing;
- `journal/`: hash checkpoints, the frozen manifest, the copy journal and
  reports (`source-issues.json`, `plan.json`, `space.json`,
  `source-warnings.json`, `probe.json`, `automatic-result.json`);
- `not-migrated.jsonl`;
- copies of source and target credentials (`source-secrets/`,
  `target-secrets/`, `source-minio.env`).

After an SSH disconnect, reattach to the tmux or screen session if it is still running.
After an interruption, keep the old installation stopped and rerun
`sh migrate.sh` with the same release, files, paths, `--port` and `--project`.
The progress counters include work recovered from the hash and copy checkpoints.
The script rechecks objects already verified in the new storage by HEAD and
resumes uploading the remaining data.

- A changed legacy database refuses.
- A migrated object that changes before copying starts makes the run rebuild the
  catalog. After that, a migrated object that is missing, changed, no longer the
  latest version or has other bytes than recorded refuses, naming the object.
- Changes to objects that are not migrated, to uncommitted uploads or to bucket
  settings give warnings, saved in `journal/source-warnings.json`. Changed
  storage files outside `.minio.sys` give warnings saved in
  `storage-changes.json`.
- Changed operation settings, recreated source containers or unrelated target
  data refuse.

After a successful migration, use `docker compose up -d` in `TARGET_DIR` to
start the library. Read the saved count report in `TARGET_DIR.migration/report.txt`.
A rerun for a deployment still pinned to the migration version checks the
completion receipt and starts its recorded images. Once you enable Compose
updates, use Compose for every start. Older copies of `migrate.sh` can recreate
the migration-version containers on an updated library.

A `TARGET_DIR.migration` from an older release, with `rollback/`,
`source-minio/` or `archive/`, or a `state.json` without the current format
version, is refused: "TARGET_DIR.migration was created by an older migration
release. Finish that migration with the release that created it, or delete
TARGET_DIR and TARGET_DIR.migration and start again."

## Source issues

Blocking issues stop the run when the catalog is read, before the target is
created. `TARGET_DIR.migration/journal/source-issues.json` also lists
informational entries such as `processing_archive`, one per legacy processing
record. The catalog is in `TARGET_DIR.migration/catalog/manifest.json`.

If an earlier migration reports `unknown_schema` for `__EFMigrationsLock`,
leave the legacy database intact. EF Core uses this table to coordinate schema
changes. Keep the old containers stopped and obtain a migration build that
recognizes the standard lock table. In `migration.env`, keep the same
`SOURCE_DIR` and set `TARGET_DIR` to a fresh path with no existing
`.migration` sibling. Run the matching `migrate.sh` again. This starts a new
catalog check and preserves the first report. The first attempt's state is
bound to its exact Docker images.

To accept a supported loss explicitly, add an entry per issue to the `Exceptions` array in
`TARGET_DIR.migration/config.json`, using the issue's `id`, then rerun:

```json
{"issueId":"<issue id>","decision":"missing_media","reason":"<why this loss is accepted>","owner":"<person accepting it>"}
```

| Issue code | Required decision |
|---|---|
| `missing_primary` | `missing_media` |
| `dangling_collection` | `clear_reference` |
| `invalid_row`, `invalid_duration`, `unknown_thumbnail_status`, `invalid_category`, `invalid_processing`, `dangling_join`, `source_multipart` | `archive_only` |
| `unknown_schema` | always refused |

`archive_only` means the row is not migrated: its files stay in the old
installation and are listed in `not-migrated.jsonl`. For `source_multipart`, the
uncommitted uploads stay in the old installation. Entries with an unknown or
duplicate `issueId`, or an empty `reason` or `owner`, are rejected. Decisions are
frozen when copying begins. FFprobe checks the Image and Video primary of each
migrated item during the hash pass; a failure refuses, except a missing primary
accepted as `missing_media`.

## Rollback

The stopped old installation is the rollback point; the migration changes
nothing in it except MinIO's own service files. To return to it, stop the new
services (`docker compose stop` in `TARGET_DIR`), check that no
`<project>-source-minio` container runs, and start the old installation
(`docker compose start` in `SOURCE_DIR`). After new writes, preserve the complete
new metadata/storage pair first: returning to the old installation loses those
changes. See [backups and restore](README.md#backups-and-restore). If the old
installation changed its database before the migration finished, a rerun
refuses; delete `TARGET_DIR` and `TARGET_DIR.migration` to start again.
