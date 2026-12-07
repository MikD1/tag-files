---
status: done
priority: p2
created: 2026-12-08
---
# Streamline the photo and video service

## Summary

Keep only the application, tooling, release assets and documentation used to operate the current media library. Preserve existing library contents and the ability to update or restore them.

## Decisions

Keep SQLite schema upgrades and cold backup/restore for installed libraries. Preserve media bytes, item IDs, tags and saved searches.

## Outcome

Releases build two images and ship `setup.sh`, `compose.yml` and their checksums. The catalog API and SQLite schema expose the current category query and tag bindings. The operator guides, architecture model, checks and open tasks describe the supported service.

---

# Agent notes

<!-- Everything below is for agents. The developer doesn't need to read it. -->

## Spec

A clean checkout builds and publishes the app and storage. The UI, API, operator guides, architecture and open tasks describe the supported service.

## Plan

- [x] Align build, checks, release assets and operator workflows.
- [x] Align the catalog contract, schema, documentation and open tasks.
- [x] Validate an installed library upgrade, a clean build and a cold restore.

## Log

Schema 8 rebuilds only the saved-search table and preserves its highest allocated ID, including deleted categories. The active query, bound tags, version and media filter survive an upgrade.

Verified startup from a populated v0.32.0 library with a photo, poster, duplicate tag names and a saved search. The IDs and media bytes matched. The native cold-restore drill also verified a partial upload and recovered interrupted work.

The project check, all 30 browser tests, the built-image upload/restart check and both Docker deployment suites passed. LikeC4 validated the updated model. Review confirmed that category filters should continue to accept every catalog media kind.
