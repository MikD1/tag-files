# Decisions

Newest first. Only decisions that are costly to reverse or would surprise a newcomer. Replaced decisions are marked "Superseded", not deleted.

## 2026-12-14 Collections have one optional parent

Store a parent ID so a single update moves a branch and preserves every
collection link and file assignment. Names can repeat and contain literal
slashes, so clients derive paths from the directory by ID. Moves require
an ancestry check in the writer transaction. Deleting a node promotes its
children one level and unassigns its own files and pending uploads. This
preserves the rest of the tree but can leave siblings with identical names.

## 2026-12-04 Compose pulls stable images for routine updates

The release ships one complete `compose.yml` that names the public stable app
and storage images directly. Replacing the standard installed file once enables
Docker-only updates even when an older `.env` contains local image IDs. Owners
with custom mounts copy the two image lines into their own configuration.
Pinned installations use the template that reads image IDs from `.env`.

Publishing advances the two stable tags after verifying both architectures.
The registry writes the tags separately, so a pull during publication can span
releases. When both images report stable versions, the application rejects a
mismatch before opening SQLite or starting a schema upgrade.

## 2026-12-04 Storage pairing survives a desktop file-share remount

The volume ID recorded in SQLite also fences S3 requests. Storage format 3
preserves this ID across restarts. On desktop file shares it binds the directory
to the share and backing path. Native filesystems use the physical directory.
Capacity checks use the physical directory observed at startup. A complete raw
copy placed at the same shared path while stopped is indistinguishable from the
original. Format 2 had no record of the shared path, so the first upgrade of a
stale marker relies on the existing profile, journal and native files. Use the
original deployment for that upgrade.

## 2026-11-16: Library data lives in user-owned host directories

Compose bind-mounts `data/metadata`, `data/media` and `scratch` from the
deployment directory. Both services run as the host owner's recorded UID/GID.
The owner can choose a disk and check space usage directly. The installer
creates the directories in advance. Tag Files manages the native storage files.

## 2026-11-14: SeaweedFS `weed mini` behind an owned private gateway

SeaweedFS 4.53 `weed mini` with embedded LevelDB2 and global fsync supports
durable writes, resumable multipart uploads, ranges and checksums in one
container on ARM64 and AMD64. The private gateway checks storage identity,
fences restarts with a boot epoch and records multipart part proofs. The
application reconciles deletes through durable receipts.

## 2026-11-14: Go modular monolith with a React SPA
HTTP and S3 streaming, short SQLite transactions, FFmpeg and durable jobs run in
one Go process. OpenAPI-generated handlers, sqlc and Goose define contracts
between the React/Mantine SPA, the application and SQLite. This keeps the
deployment small and gives the application responsibility for SQL, job recovery
and process lifecycle.

## 2026-11-14: SQLite with one immediate writer holds metadata and durable jobs
In the context of one user and thousands of items, facing the need for crash-safe metadata and jobs without a database server or queue, we decided on SQLite (WAL, `synchronous=FULL`, foreign keys) with one immediate-transaction writer, jobs with leases and generation fences in the same database, and S3/FFmpeg calls kept outside transactions, to achieve durable state in one file paired with the media, accepting serialized writes and one application process per library (file lock).

## 2026-11-14: Only processed working copies are kept
In the context of a minimal library managed only by Tag Files, facing the cost of storing originals next to browser-ready copies, we decided to keep one verified working copy per item at the source resolution (compatible images unchanged, other images as PNG, video as H.264 MP4) plus a poster, and to delete the uploaded input after publication, to keep storage simple and every item playable in the browser, accepting that originals of converted uploads are not recoverable from the library.

## 2026-11-14: Item deletion is permanent

Deleting an item hides it immediately and queues permanent removal of its media.
There is no trash or undo.

## 2026-11-14 Tags are identified by ID

Names are case sensitive and can repeat. Links and categories use integer
tag IDs so renaming a tag preserves an item's tags and a category's meaning.
A query term matches every tag with the exact name.

## 2026-11-14 Durations are nullable integer 100 ns ticks

SQLite stores durations in integer ticks so sorting and timestamp calculations
retain their precision. A null value represents an unknown duration. The API
exposes known values as floating-point `durationSeconds`.
