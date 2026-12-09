# Operations

How a library is installed, configured, updated, backed up and released. The
deployment diagram is in [../architecture/c4/README.md](../architecture/c4/README.md).
Building from source and running checks: [development](development.md).

## Environments

| Environment | Where | How it is deployed |
|---|---|---|
| Local installation | Owner's machine with Docker (Linux amd64/arm64, or Docker Desktop), loopback at `http://localhost:8080` | Install with `setup.sh` and update with Docker Compose |
| Release channel | GitHub Releases and `ghcr.io/mikd1/tag-files-{app,storage}` | `Publish` workflow on a `v*` tag |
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

The default installer writes the same `compose.yml` offered by the stable
release. It names both public images directly. The app image contains the web
assets and FFmpeg/FFprobe.

### Layout

Configuration and all library data live in `$HOME/tag-files` by default
(`--directory PATH` selects another root, also on another disk):

- `data/metadata/library.sqlite` and its WAL files: SQLite metadata.
- `data/media/`: complete SeaweedFS native state and media.
- `scratch/`: disposable processing workspace.
- `secrets/`: storage credentials.
- `compose.yml`, `.env`, `installation.json` and optional `updates/`: configuration and receipts.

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
there. Compose starts storage first and
waits for its health check. Using `stop` keeps the containers available for backup.

On Docker Desktop, keep the deployment at its original path on the same file
share. `docker compose up -d` reuses the saved library and volume IDs after a VM
restart. For a move to a new directory or disk, use the cold restore procedure.

### Updates

Run these commands in the deployment directory. The default installer configures
the stable release channel. To switch a pinned installation to that channel:

1. In the directory containing `.env`, replace just `compose.yml` with
   [compose.yml from the stable release](https://github.com/MikD1/tag-files/releases/latest/download/compose.yml).
   This file uses the host directories `./data/metadata`, `./data/media` and
   `./scratch`. If your installation uses named volumes, different paths or
   custom settings, keep its Compose configuration and copy only the two
   service `image:` lines from the release. Preserve `.env`, secrets and data.
2. Run `docker compose config --images`. Both GHCR names should end in
   `:stable`. This check can run while the old containers are still serving.

For each update:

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
format. It operates on deployments whose Compose file selects the exact image IDs from `.env`. Build the
backup tool before starting this update and set `deployment` to the installed directory.

For a routine pinned update, set `BACKUP_TAG` to the installed release tag.
If Docker Desktop reports `storage marker belongs to a different physical volume root`,
first check that storage still mounts the original `data/media` directory. For
a paired schema 7 library with a ready format 2 marker (including v0.31.0),
set `BACKUP_TAG=v0.32.0`. The backup tool at that tag can verify the stopped
pair on the original file share even after its directory inode changes.

```sh
installed=../tag-files-backup-source
git worktree add --detach "$installed" "$BACKUP_TAG"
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

The `Publish` workflow promotes both tested images to
`ghcr.io/mikd1/tag-files-app:0.21.0` and `ghcr.io/mikd1/tag-files-storage:0.21.0`.
Every stable publication also moves the `0.21` and `latest` tags, even for an
older patch line. The separate `:stable` tag on both images advances only to
the same or a higher stable release. Publication of this pair is serialized
across releases. The workflow attaches `setup.sh`, `compose.yml` and `SHA256SUMS`
to the stable release. The Compose file names the two public stable images.

Publishing a release on GitHub's Releases page also runs the workflow.
Prerelease tags such as `v0.21.0-rc.1` publish only version-specific images and a
prerelease without installer assets.

For the first publication, set both GHCR packages to **Public** so images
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
`TAG_FILES_MIN_FREE_BYTES` and `TAG_FILES_UID`/`TAG_FILES_GID`. The release's `compose.yml`
selects the stable images. After a Compose update, the IDs in `.env` and the
installation receipt still describe the original installation. Compose publishes
the app only on `127.0.0.1:${TAG_FILES_PORT}`; storage is reachable only on the
internal Compose network.

Secrets (values never leave the deployment):

- `secrets/s3_access_key`, `secrets/s3_secret_key`: random storage credentials,
  mounted into both containers as Compose secrets.
- `data/media/config/s3.json`: the storage's copy of the app credential and a
  bootstrap admin credential.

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

Run the backup, verify and restore commands from the source checkout that
supplied the release `compose.yml`, or a later compatible checkout. Its host
script pins the stopped containers in the archive. An older host script such
as v0.31.0 would copy `:stable` unchanged. Set `installed_source` to the
checkout for the app version shown above to build its matching backup image.
Set `deployment` to the installed directory. Keep both service containers present.
If you chose a custom Compose project name, substitute the container names from
`docker compose ps -a` in the commands below.

```sh
docker build -f "$installed_source/tools/backup/Dockerfile" -t tag-files-cold-backup:local "$installed_source"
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
tool images with it. For installations using the release's `compose.yml`, the
host script records the stopped containers' exact image IDs in the archived
`compose.yml`. The installed file continues to select the stable images. For
a supported custom configuration, the archive can carry its image pins in
`compose.override.yml` alongside the original Compose file.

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
integration suite. The restored Compose configuration starts the archived
image pair. To resume stable updates after validating the restore, use the
one-time procedure in [Updates](#updates). If the archive provided an
image-only `compose.override.yml` with two `sha256:` pins, remove that generated
file when returning the restored deployment to the stable channel.

## Monitoring and logs

- `docker compose ps` and `docker compose logs --tail 100 app storage` in the deployment.
- `/health/live`: 200 while the process runs.
- `/health/ready`: 200 only when the app is serving and SQLite and storage answer
  within 3 s; otherwise 503. `tag-files check` uses it as the app health check;
  `storage-run check` is the storage health check.
- `/api/v1/system/status`: app, schema and format versions, library ID, job queue
  counts and disk capacity for metadata, scratch and storage.
- `scripts/update` receipts: `updates/<timestamp>-<uuid>/operation.json`.

### Diagnose a slow or failed upload

Open **Uploads** to see the current stage. Use **Copy upload ID** on an active
row, or select a failed row and copy the **Upload ID** from its details.
In the deployment directory, substitute that ID below.

```sh
docker compose logs --since 2h --timestamps app | grep -F 'UPLOAD_ID'
```

Follow the events from part receipt through verification, processing and
publication. The worker logs the stage, attempt, duration in milliseconds
and measured counts where available. A retry event includes the next attempt
time. A failure includes its code and a diagnostic. Use the job ID to narrow
the output to one job. When an HTTP request fails before an upload exists,
search for the **Request ID** from the error dialog instead.

Upload events use IDs, counts, sizes, timestamps and predefined descriptions.
Filenames, file contents, request bodies and raw FFmpeg or storage errors are
excluded.

## Runbooks

- Failed setup: see [fresh installation](#fresh-installation).
- Failed or blocked update: follow [Updates](#updates) for pull and startup
  retries. Use a verified pre-update backup if a rollback is needed.
