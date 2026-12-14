# Operations

How to install, configure, update and release Tag Files. The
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
there. Compose waits for storage to pass its health check before starting the app.

On Docker Desktop, keep the deployment at its original path on the same file
share. `docker compose up -d` reuses the saved library and volume IDs after a VM
restart. If storage reports a different physical volume root, check that
Compose still mounts the original `data/media` directory.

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
mounts. The update needs only Docker with Compose. On Docker Desktop, storage
recognizes the existing library at its original shared path and
upgrades a stale format 2 marker in place after checking the native files.

If the pull fails, retry the command. To resume the previous containers before
running `up`, use `docker compose start`. If startup reports different app and
storage release versions, retry `docker compose pull && docker compose up -d`
once publication finishes. Startup can upgrade the database or storage format
in place. Older images may no longer be able to open the library.

#### Pinned installations

Use `scripts/update` for installations where `compose.yml` selects the exact
app and storage image IDs from `.env`. Run it from the target source checkout
with Python 3 and Docker Compose. Set `deployment` to the installed directory.

```sh
deployment="$HOME/tag-files"
scripts/update --directory "$deployment" --version VERSION \
  --app-image APP_IMAGE --storage-image STORAGE_IMAGE --no-pull
```

Replace `VERSION` with a strictly newer stable version and `APP_IMAGE` and
`STORAGE_IMAGE` with the matching local images. To pull the images, omit
`--no-pull` and use stable `:X.Y.Z` tags or `@sha256:` digests.

Before stopping the services, the script validates both images and the Compose
configuration. It requires an existing SQLite database and storage marker in
the configured data mounts, even after `docker compose down`. It updates the
image IDs in `.env`, starts storage, runs its profile check and starts the app.
It keeps the installed `compose.yml`, mounts and runtime owner. If startup
fails, the updater stops both services without
rolling back to the old images. Receipts live in `updates/<timestamp>-<uuid>/`.
An incomplete operation or a failed installation receipt blocks further
automated updates. Inspect the receipt and container logs before retrying.
Configuration files must still match the hashes in `installation.json`, and
`.env` may contain only the keys the installer writes; manually customized
deployments need review before updating.

`scripts/install` prepares a deployment from the checkout's `compose.yml` with the
given image references: configuration and directories, but no containers unless
`--start` is given. Its default port is 4200. It refuses directories inside the
checkout or Docker's data root.

### Releases

Tag Files supports one release line. Ship fixes from `main` in the next stable
version. For example, after `v0.36.0`, a patch goes into `v0.36.1` even if the
bug first appeared in `v0.35.0`. Older release lines receive no patches.

Publish stable releases one at a time in increasing version order. Wait for
`Publish` to finish before pushing the next stable tag. Publishing an older
tag can move Docker's `latest` backwards or make GitHub serve an older installer.

Retry a failed stable release only while its tag is the newest stable tag.
Rerun all jobs in `Publish` so both image archives are built and verified
in the same attempt that publishes them.

Set `version` to the next tag in `vX.Y.Z` format. Tag `main` and push the branch
and tag together to run native checks on amd64 and arm64 and publish the release.

```sh
git tag -a "$version" -m "Tag Files $version" main
git push --atomic origin main "$version"
```

`Build` runs the native checks for pull requests and ordinary pushes to `main`.
For a tagged commit, `Build` skips its copy and links to the active or successful
`Publish` run for the same tag and commit. If it cannot find that run, `Build`
runs the checks. Push the branch and tag together as above to avoid starting a
development build before the tag exists.

For each stable release, `Publish` tags both tested images
(`ghcr.io/mikd1/tag-files-app` and `ghcr.io/mikd1/tag-files-storage`) with
`X.Y.Z`, `X.Y` and `latest`. Publication jobs run one at a time. Only the
`:stable` tag has an automatic check against downgrades. The workflow attaches
`setup.sh`, `compose.yml` and `SHA256SUMS` to the stable release. The Compose
file uses `:stable` for both images.

Publishing a release on GitHub's Releases page also runs the workflow.
Prerelease tags such as `v0.36.0-rc.1` publish only version-specific images and a
prerelease without installer assets.

For the first publication, set both GHCR packages to **Public** so images
can be pulled anonymously. The publish job uses `GITHUB_TOKEN` with
`contents: write` and `packages: write`. To prepare the installer assets locally
(`--repository` defaults to `$GITHUB_REPOSITORY`; the directory must not exist):

```sh
scripts/release-images installer-assets --version "$version" \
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
  retries.
