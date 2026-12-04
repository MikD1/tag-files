# Operations

How a library is installed, configured, updated, backed up and released. The
deployment diagram is in [../architecture/c4/README.md](../architecture/c4/README.md).
Building from source and running checks: [development](development.md).

## Environments

| Environment | Where | How it is deployed |
|---|---|---|
| Local installation | Owner's machine with Docker (Linux amd64/arm64, or Docker Desktop), loopback at `http://localhost:8080` | Install with `setup.sh` and update with Docker Compose |
| Release channel | GitHub Releases and `ghcr.io/mikd1/tag-files-{app,storage,migrate}` | `Publish` workflow on a `v*` tag |
| Development | Developer machine | Source builds and disposable libraries, see [development](development.md) |

## Deploy

### Fresh installation

Follow [the quick start](../../README.md#install-and-run). By default `setup.sh`
pulls the public `:stable` app and storage images, checks their platform
(linux amd64 or arm64) and matching release labels, and records the exact
local image IDs. It runs `storage-run setup` with `--network none` to generate
the deployment files and credentials, then starts the checked pair and waits
up to 180 seconds for readiness. Supplying `--version`, an image override or
`--skip-pull` keeps the installation pinned. `sh setup.sh --help` lists all options.

The installer refuses a non-empty or symlinked directory, a Compose project that
already has containers or volumes, and the named volumes `<project>_app_data`,
`_storage_data` and `_scratch`. A failed setup leaves `.setup-incomplete` in the
directory; inspect it or choose a new directory before running again. If only the
Compose start failed, the configuration is kept and `docker compose up -d` retries.

The base `compose.yml` and the image-only `compose.override.yml` are bundled in
the storage image and attached to stable releases. The app image contains the
web assets and FFmpeg/FFprobe.

### Layout

Configuration and all library data live in `$HOME/tag-files` by default
(`--directory PATH` selects another root, also on another disk):

- `data/metadata/library.sqlite` and its WAL files: SQLite metadata.
- `data/media/`: complete SeaweedFS native state and media.
- `scratch/`: disposable processing workspace.
- `secrets/`: storage credentials.
- `compose.yml`, `compose.override.yml` (when enabled), `.env`, `installation.json` and optional `updates/`: configuration and receipts.

The installer creates `data`, `data/metadata`, `data/media`, `scratch` and
`secrets` with mode 0700, owned by the directory's owner, and records that owner
as `TAG_FILES_UID`/`TAG_FILES_GID` for both containers. Compose bind-mounts the
directories and never creates them. See
[host storage paths](../../README.md#where-your-data-lives) for disk usage.

The metadata and media directories share persistent library identities. Keep the
pair and the credentials together, and treat the native storage files as
application-managed data.

### Managing a deployment

Use the deployment directory for every Compose command:

```sh
cd "$HOME/tag-files"
docker compose ps
docker compose logs --tail 100 app storage
```

For everyday start and stop, run `docker compose stop` or `docker compose up -d`
there. Compose discovers the override by filename, starts storage first and
waits for its health check. Using `stop` keeps the containers available for backup.

On Docker Desktop, keep the deployment at its original path on the same file
share. `docker compose up -d` reuses the saved library and volume IDs after a VM
restart. For a move to a new directory or disk, use the cold restore procedure.

### Updates

Run this in the deployment directory. This procedure applies to libraries with
the `app` and `storage` services. For a legacy installation using MinIO, follow
the [migration guide](migration.md). For an existing two-service installation
or a completed migration, first save [compose.override.yml from the stable release](https://github.com/MikD1/tag-files/releases/latest/download/compose.override.yml)
beside the installed `compose.yml`. Do this once. The default installer already
writes this file. If you have a custom override, merge the two image settings
into it. Run `docker compose config --images` to check that both GHCR names
end in `:stable`.

```sh
docker compose stop && docker compose pull && docker compose up -d
```

Docker fetches the two images anonymously and starts them on the existing
mounts. The update needs only Docker with Compose. The owner chooses when to
make a [cold backup](#backups-and-restore). On Docker Desktop, the updated
storage also recognizes the existing library at its original shared path and
upgrades a stale format 2 marker in place after checking the native files.

If the pull fails, retry the command. To resume the previous containers before
running `up`, use `docker compose start`. If startup reports different app and
storage release versions, retry `docker compose pull && docker compose up -d`
once publication finishes. After a successful update, restoring an earlier
database or storage format requires its matching pre-update backup.

#### Pinned installations with a verified pre-update backup

`scripts/update` needs a source checkout, Python 3, the target app and storage
images, and a backup tool that supports the installed SQLite schema and storage
format. It operates on deployments with only the base Compose file. Build the
backup tool before starting this update and set `deployment` to the installed directory.

**If Docker Desktop already refuses the old storage marker**, check that the
storage container still mounts the original `data/media` directory. For a paired
schema 7 library with a ready format 2 marker (including v0.31.0), build the
tool from the checkout containing the storage fix. It can back up the stopped pair while the
old image reports `storage marker belongs to a different physical volume root`.

```sh
docker build -f tools/backup/Dockerfile -t tag-files-cold-backup:installed .
```

For other pinned updates, use the tool from the **currently installed** version.

```sh
installed=../tag-files-installed
git worktree add "$installed" INSTALLED_TAG
docker build -f "$installed/tools/backup/Dockerfile" \
  -t tag-files-cold-backup:installed "$installed"
```

Keep both service containers present. If they were removed, run
`docker compose create` in the deployment directory. From the target checkout,
start the update with the backup tool you built.

```sh
scripts/update --directory "$deployment" --version VERSION \
  --app-image APP_IMAGE --storage-image STORAGE_IMAGE --no-pull \
  --backup-tool-image tag-files-cold-backup:installed \
  --backup-destination "$HOME/tag-files-backups"
```

Replace the uppercase values, and keep a checkout of each installed version for
the next update's backup tool. The version must be strictly newer than the
installed one. Without `--no-pull`, images must be stable `:X.Y.Z` tags or
`@sha256:` digests. `--backup-generation` names the backup (default
`<UTC timestamp>-before-<version>`).

The script validates the images, stops both services, creates and verifies a
full cold backup, starts storage and runs its profile check, then starts the app.
It keeps the existing `compose.yml`, mounts and runtime owner; a newer release's
`compose.yml` is not applied. If startup fails it stops both services and does
not roll back to the old images. Receipts live in `updates/<timestamp>-<uuid>/`.
An incomplete operation or a failed installation receipt blocks further
automated updates; inspect the receipt and container logs before recovery.
Configuration files must still match the hashes in `installation.json`, and
`.env` may contain only the keys the installer writes; manually customized
deployments need review before updating.

`scripts/install` prepares a deployment from the checkout's `compose.yml` with the
given image references: configuration and directories, but no containers unless
`--start` is given. Its default port is 4200. It refuses directories inside the
checkout or Docker's data root.

### Releases

Push a version tag to run native verification on amd64 and arm64, publish the
tested images and create a GitHub release. Prepare `v0.21.0` on the desired
commit and push the branch and tag together:

```sh
git tag -a v0.21.0 -m "Tag Files v0.21.0"
git push --atomic origin main v0.21.0
```

`Build` runs the native checks for pull requests and ordinary pushes to `main`.
For a tagged commit, `Build` skips its copy and links to the active or successful
`Publish` run for the same tag and commit. If it cannot find that run, `Build`
runs the checks. Push the branch and tag together as above to avoid starting a
development build before the tag exists.

The `Publish` workflow promotes the tested images to
`ghcr.io/mikd1/tag-files-app:0.21.0`, `ghcr.io/mikd1/tag-files-storage:0.21.0` and
`ghcr.io/mikd1/tag-files-migrate:0.21.0`. Every stable publication also moves the
`0.21` and `latest` tags, even for an older patch line. The separate `:stable`
tag on app and storage advances only to the same or a higher stable release.
Publication of this pair is serialized across releases. Native checks include a
migration rehearsal on disposable SQLite/MinIO libraries, which checks that the
old installation stays unchanged as the rollback point, before the image
identities are sealed. After publication the workflow creates the release and
attaches `setup.sh`, `compose.yml`, `compose.override.yml`, `migrate.sh`,
`migration.env` and `SHA256SUMS`. The override contains the repository's
public app and storage image names.

Publishing a release on GitHub's Releases page also runs the workflow.
Prerelease tags such as `v0.21.0-rc.1` publish only version-specific images and a
prerelease without installer assets.

For the first publication, set the three GHCR packages to **Public** so images
can be pulled anonymously. The publish job uses `GITHUB_TOKEN` with
`contents: write` and `packages: write`. To prepare the installer assets locally
(`--repository` defaults to `$GITHUB_REPOSITORY`; the directory must not exist):

```sh
scripts/release-images installer-assets --version v0.21.0 \
  --repository MikD1/tag-files --directory /path/to/new/release-assets
```

## Configuration and secrets

The installer writes `.env` with `COMPOSE_PROJECT_NAME`, the exact
`TAG_FILES_APP_IMAGE` and `TAG_FILES_STORAGE_IMAGE` IDs, `TAG_FILES_PORT`,
`TAG_FILES_MIN_FREE_BYTES` and `TAG_FILES_UID`/`TAG_FILES_GID`. The override
selects the stable images. After a Compose update, the IDs in `.env` and the
installation receipt still describe the original installation. Compose publishes
the app only on `127.0.0.1:${TAG_FILES_PORT}`; storage is reachable only on the
internal Compose network.

Secrets (values never leave the deployment):

- `secrets/s3_access_key`, `secrets/s3_secret_key`: random storage credentials,
  mounted into both containers as Compose secrets.
- `data/media/config/s3.json`: the storage's copy of the app credential and a
  bootstrap admin credential.
- `TARGET_DIR.migration/` after a migration: copies of source and target
  credentials (`source-secrets/`, `target-secrets/`, `source-minio.env`) and the
  small rollback copy of the legacy database and deployment files
  (`legacy-files/`).

The application reads these environment variables:

| Variable | Default | Purpose |
| --- | --- | --- |
| `TAG_FILES_LISTEN` | `:8080` | HTTP listener inside the container |
| `TAG_FILES_DATA_DIR` | `/data` | Metadata directory |
| `TAG_FILES_SCRATCH_DIR` | `/scratch` | Processing workspace |
| `TAG_FILES_WEB_DIR` | unset: API only | Built SPA directory; the image and Compose set `/usr/share/tag-files/web` |
| `TAG_FILES_S3_ENDPOINT` | `http://storage:8333` | Private storage gateway |
| `TAG_FILES_ACCESS_KEY_FILE` | `/run/secrets/s3_access_key` | Access-key file |
| `TAG_FILES_SECRET_KEY_FILE` | `/run/secrets/s3_secret_key` | Secret-key file |
| `TAG_FILES_MIN_FREE_BYTES` | 1 GiB | Free-space reserve |
| `TAG_FILES_SCRATCH_MAX_BYTES` | 64 GiB | Scratch reservation limit |
| `TAG_FILES_MAX_OUTPUT_BYTES` | 20 GiB | Processed media size limit |

Compose sets `TAG_FILES_S3_ENDPOINT`, `TAG_FILES_WEB_DIR` and
`TAG_FILES_MIN_FREE_BYTES`; data, scratch, secret paths and the listener use the
binary defaults, which match the Compose mounts. Define application variables in
Compose and use `.env` only for values referenced there. Keep enough physical
disk space and inodes on the host filesystem and in Docker.

## Backups and restore

The separate `tools/backup/cold-backup` command archives both stopped services.
Use Python 3, a host script that supports the installed Compose configuration,
and a backup image built from source for the installed schema and storage
format. To identify the running app release, run this in the deployment directory:

```sh
docker inspect --format '{{index .Config.Labels "org.opencontainers.image.version"}}' "$(docker compose ps -aq app)"
```

Use the checkout of that version for the commands below. Set `deployment` to
the installed directory. Keep both service containers present. For a migrated
installation substitute its project's container names for `tag-files-*-1`.

```sh
docker build -f tools/backup/Dockerfile -t tag-files-cold-backup:local .
(cd "$deployment" && docker compose stop)
tools/backup/cold-backup backup --image tag-files-cold-backup:local \
  --app-container tag-files-app-1 --storage-container tag-files-storage-1 \
  --metadata-directory "$deployment/data/metadata" \
  --storage-directory "$deployment/data/media" \
  --deployment "$deployment" --destination "$HOME/tag-files-backups" \
  --generation library-001

tools/backup/cold-backup verify --image tag-files-cold-backup:local \
  --archive "$HOME/tag-files-backups/library-001"
```

Keep the destination outside the deployment directory and Docker's data root.
A complete generation contains native metadata and storage archives, deployment
configuration and secrets, a checked SQLite snapshot, per-file hashes and a
`complete` marker; `backup` verifies it before publishing. A `.part` directory is
incomplete. The generation is private. Keep the exact recorded app, storage and
tool images with it. For installations using the standard image override, the
host script writes the stopped containers' exact image IDs into the archived
override, keeping the live override untouched. Custom overrides require review.

Restore into fresh host directories with both services stopped. The output
directory may contain only the empty data directories created below:

```sh
restored="$HOME/tag-files-restored"
mkdir -m 700 "$restored" "$restored/data" \
  "$restored/data/metadata" "$restored/data/media"
tools/backup/cold-backup restore --image tag-files-cold-backup:local \
  --app-container tag-files-app-1 --storage-container tag-files-storage-1 \
  --metadata-directory "$restored/data/metadata" \
  --storage-directory "$restored/data/media" \
  --archive "$HOME/tag-files-backups/library-001" \
  --deployment-output "$restored"
mkdir -m 700 "$restored/scratch"
```

The tool verifies the archive, assigns a new volume identity to the restored
pair and publishes configuration only after the native restore
succeeds. A failed restore keeps `.cold-restore-incomplete` markers and a
`.<output>.restore-*` staging directory for inspection. The recorded images must
be present locally.

The restored `compose.yml` uses relative paths, so it selects these exact data
directories. Its `.env` keeps the original project name and port: stop the
original deployment before starting the restored one. Start storage first and
check it:

```sh
(cd "$restored" && docker compose up -d --wait storage && docker compose exec -T storage storage-run check)
```

Then validate object hashes, metadata and unfinished parts. Exercise application
recovery and browser workflows on a second restored copy before using the
verified pair. `tools/backup/check-drill` runs the isolated backup/restore
integration suite. The restored override pins the archived image pair for
ordinary Compose startup. To resume stable updates after validating the
restore, replace this pinned override with the release file from [Updates](#updates).

## Monitoring and logs

- `docker compose ps` and `docker compose logs --tail 100 app storage` in the deployment.
- `/health/live`: 200 while the process runs.
- `/health/ready`: 200 only when the app is serving and SQLite and storage answer
  within 3 s; otherwise 503. `tag-files check` uses it as the app health check;
  `storage-run check` is the storage health check.
- `/api/v1/system/status`: app, schema and format versions, library ID, job queue
  counts and disk capacity for metadata, scratch and storage.
- `scripts/update` receipts: `updates/<timestamp>-<uuid>/operation.json`.

## Runbooks

- [Migrate a legacy installation](migration.md), including interruption and
  recovery.
- Failed setup: see [fresh installation](#fresh-installation).
- Failed or blocked update: follow [Updates](#updates) for pull and startup
  retries. Use a verified pre-update backup if a rollback is needed.
