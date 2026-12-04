---
status: done
priority: p1
created: 2026-12-04
---
# Update installed libraries with Docker Compose pull

## Summary

Update a local library using only Docker Compose. Support default installations and existing deployments, including completed migrations, without host Python, source checkouts or an automatic full library copy.

## Decisions

Ship one ready-to-use `compose.yml` with public stable image names. Owners with standard host mounts can replace their installed file once. Custom configurations can adopt the same image lines in place. Keep version-specific installs, migration runs and cold restores reproducible.

## Outcome

The default installer enables Docker Compose updates. Standard app/storage installations can enable them by replacing just their installed `compose.yml` with the release asset. Owners can take a separate cold backup that records the exact stopped image pair for restore.

The Docker integration test checked the stable-channel pull on an existing library, including an upgrade from v0.31.0 with a stale storage marker. The library ID, pairing, credentials, metadata and photo bytes survived, and the updated app accepted a write. Follow-up `8vbz` covers an unrelated container disappearing during an optional cold backup.

---

# Agent notes

<!-- Everything below is for agents. The developer doesn't need to read it. -->

## Spec

A normal installation accepts `docker compose stop`, `docker compose pull` and `docker compose up -d`. An old standard installation can opt in by replacing one Compose file. Reads, writes, tags, library identity, credentials and mounts survive an image replacement. Running a cold backup remains a separate choice.

## Plan

- [x] Add stable channel promotion and package the standalone Compose file.
- [x] Configure fresh installs, existing deployments and completed migrations.
- [x] Preserve the exact stopped image pair through cold backup and restore.
- [x] Exercise stop/pull/up on a disposable installed library.
- [x] Update docs, run checks and review.

## Log

The v0.31.0 standard host layout matches the release template. Rendering the two image lines as literal public names lets a user keep the original `.env`, paths and credentials. Its old image IDs cannot override the release's image names. A fresh rolling setup has its own receipt format so older pinned update tools refuse it.

The registry publishes app and storage independently. The application checks compatible release metadata before opening SQLite, so an interrupted tag promotion can be retried. Older images still use the existing signed identity protocol.

Review found that the pinned updater and a completed migration rerun could explicitly select old images after enrollment. Both detect the active Compose configuration before mutating anything. The user guide distinguishes the two-service library from legacy MinIO installations.

The standalone release asset differs from the v0.31.0 host layout only in the two service image references. The installed default file matched the release asset byte-for-byte in a fresh Docker setup. An update from v0.31.0 preserved the effective Compose configuration apart from the images and repaired a stale marker. Restore tests also cover custom Compose files whose image values require an archive-only override.

`scripts/check`, `scripts/check-storage-image`, LikeC4 validation and both host-data Docker runs passed. Real mixed stable builds refused startup before creating a SQLite file, and the matched builds recovered the same deployment. Release packaging and local registry pulls were exercised without publishing.
