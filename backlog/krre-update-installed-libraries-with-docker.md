---
status: done
priority: p1
created: 2026-12-04
---
# Update installed libraries with Docker Compose pull

## Summary

Update a local library using only Docker Compose. Support default installations and existing deployments, including completed migrations, without host Python, source checkouts or an automatic full library copy.

## Decisions

Use a public stable tag for each service. Compose merges a small image-only override into the existing deployment. Keep version-specific installs, migration runs and cold restores reproducible.

## Outcome

The default installer enables Docker Compose updates. Existing app/storage installations can enable them by putting the release's `compose.override.yml` beside their Compose file. Owners can take a separate cold backup that records the exact running image pair for restore.

The Docker integration test checked the stable-channel pull on an existing library, including an upgrade from v0.31.0 with a stale storage marker. The library ID, pairing, credentials, metadata and photo bytes survived, and the updated app accepted a write. Follow-up `8vbz` covers an unrelated container disappearing during an optional cold backup.

---

# Agent notes

<!-- Everything below is for agents. The developer doesn't need to read it. -->

## Spec

A normal installation accepts `docker compose stop`, `docker compose pull` and `docker compose up -d`. An old installation can opt in by downloading a single file alongside its existing Compose file. Reads, writes, tags, library identity, credentials and mounts survive an image replacement. Running a cold backup remains a separate choice.

## Plan

- [x] Add stable channel promotion and package the Compose override.
- [x] Configure fresh installs, existing deployments and completed migrations.
- [x] Preserve the exact stopped image pair through cold backup and restore.
- [x] Exercise stop/pull/up on a disposable installed library.
- [x] Update docs, run checks and review.

## Log

The original Compose file reads image IDs from `.env`. A separate override lets existing deployments keep all their other settings, their base configuration hashes and migration receipts.

The registry publishes app and storage independently. The application checks compatible release metadata before opening SQLite, so an interrupted tag promotion can be retried. Older images still use the existing signed identity protocol.

Review found that the pinned updater and a completed migration rerun could explicitly select old images after enrollment. Both detect the active Compose configuration before mutating anything. The user guide distinguishes the two-service library from legacy MinIO installations.

`scripts/check`, `scripts/check-storage-image`, LikeC4 validation and both host-data Docker runs passed. Real mixed stable builds refused startup before creating a SQLite file, and the matched builds recovered the same deployment. Release packaging and local registry pulls were exercised without publishing.
