# Architecture

Tag Files is a local media library: a browser SPA, one Go application, and a
private object store, run by Docker Compose on the owner's machine. SQLite holds
metadata and durable work; SeaweedFS holds media bytes. The application serves
the SPA, JSON API, uploads and media from one origin and runs background jobs
and FFmpeg in the same process. Installation and cold backup run as separate
command-line tools.

## Diagrams

[C4 views](c4/README.md): system context, containers, application and storage
components, deployment. They are generated from the LikeC4 model in `c4/`.

## Main parts

| Part | Responsibility | Technology |
|---|---|---|
| Web UI (`web/`) | Library, viewing history, viewer, uploads queue, tags, collections and categories. Resumable uploads with client-side hashing | React, TypeScript, Vite, Mantine, React Router, TanStack Query |
| Application (`app/cmd/tag-files`) | SPA assets, JSON API, part uploads, media delivery, job worker, media processing | Go `net/http`, FFmpeg/FFprobe |
| Metadata (`data/metadata/`) | Catalog, organization, uploads, jobs, receipts, idempotency results | SQLite via `mattn/go-sqlite3` |
| Scratch (`scratch/`) | Disposable media-processing workspace | Host directory |
| Storage (`app/cmd/storage-run`) | Private S3 gateway in front of SeaweedFS; storage profile, identity and fencing | Go, SeaweedFS 4.53 `weed mini`, LevelDB2 |
| Deployment tools (`scripts/` and Compose) | Fresh installation, stable-channel updates, optional pinned updates with a cold backup | Docker Compose, POSIX sh, Python for the pinned updater |
| Cold backup tool (`tools/backup/`) | Backup, verify and restore of the stopped library pair | Go, Python host script |

## Key concepts

**Compose updates.** The release's standalone `compose.yml` selects the app
and storage `:stable` images. Owners update with
`docker compose stop`, `docker compose pull` and `docker compose up -d`.
The installer records the original image IDs in the receipt and `.env`.
Cold backup is a separate operation. Before opening SQLite, a stable app queries
storage over signed control and rejects a different reported stable release.

**Same origin, private storage.** Compose publishes only the application on
`127.0.0.1`. Storage sits on an internal network; storage credentials stay in the
backend. Browsers load media through `/media/{assetId}` application URLs, which
support GET, HEAD, byte ranges and conditional requests.

**Modular monolith.** Domain packages own catalog, organization (tags, categories,
collections), search, navigation, command receipts, ingestion,
posters, cleanup and deletion rules; `mediaserve` and `capacity` own media
delivery and admission. HTTP handlers adapt them to the API; `store` adapts
SQLite and `objectstore`/`objectio` adapt S3. `application` coordinates startup,
request admission, background work, pruning and shutdown in one process.

**SQLite consistency.** WAL, `synchronous=FULL`, foreign keys and a 5 s busy
timeout. A file lock (`.library.lock`) protects each library. One writer
connection uses immediate transactions; four read-only connections serve reads.
Embedded Goose SQL owns the schema; sqlc generates static queries. S3 and FFmpeg
calls run outside SQL transactions; short transactions commit their outcomes.
See the [data model](data-model.md).

**Durable jobs.** One queue consumer claims jobs with a 1 minute lease, renews it
every 10 s, and increments a lease generation on each claim so stale results are
rejected. Before serving, startup verifies the storage pairing, validates the
write-intent journal, requeues interrupted jobs and reclaims abandoned scratch;
the owning jobs later reconcile uncertain object writes.

**Storage identity and fencing.** The `storage-run` supervisor starts
`weed mini` on loopback, enforces global fsync, the private bucket and
public-access block, and checks the storage profile before opening the gateway
on port 8333. The gateway rejects requests whose expected storage, library or
volume identity differs. The storage marker also binds the data directory to its
location. On Docker Desktop file shares this uses the share and backing path.
On native filesystems it uses the filesystem and directory inode. Each gateway
start draws a new boot epoch and refuses requests bound to an earlier epoch.
The application reconciles writes in flight across a storage restart. The gateway hashes multipart parts as
they stream and keeps a durable proof journal for reconciliation. Besides S3
(AWS SDK v2), the application uses signed control endpoints on the gateway for
one-time library pairing and capacity.

**Uploads and media.** Browsers hash files and parts (SHA-256) in a Web Worker
and upload hash-bound parts through the application; durable jobs verify,
normalize and publish them. The uploads queue polls each job's stage, measured
progress and failure details. Upload IDs link the queue to events in the app
container log. See the [media pipeline](media-pipeline.md).

**Resource bounds.** Each processing attempt reserves scratch space for source
and output. Capacity admission checks free bytes and inodes on the metadata,
scratch and storage volumes. Object writes (2 slots), media streams (16),
process output, FFmpeg threads and subprocess lifetimes are bounded. Scratch is
disposable; incoming bytes stay in object storage until publication and cleanup.

**HTTP contract.** `api/openapi.yaml` owns the contract and generates the Go
handlers and TypeScript types. PATCH and DELETE use `If-Match` version checks;
POST commands carry an `Idempotency-Key` with durable replayable results. Part
uploads and media are raw handlers outside JSON binding.

**Cold backup.** The offline tool archives both stopped services and their
deployment configuration. See [backup and restore](../operations/README.md#backups-and-restore).

## Contents

- [Data model](data-model.md)
- [Upload and media pipeline](media-pipeline.md)
- [Decisions](decisions.md)
