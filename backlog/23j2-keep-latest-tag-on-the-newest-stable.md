---
status: done  # todo | done | dropped
priority: p2  # p1 (high) | p2 | p3 (low)
created: 2026-11-24
---
# Keep latest tag on the newest stable release

## Summary

Every stable publication moves the minor and `latest` image tags, even when it is a patch for an older release line. Releasing such a patch would point `latest` back to an older version.

## Decisions

- Support one release line. Ship all fixes from `main` in the next stable version.
- Publish stable versions in increasing order and finish each publication before starting the next.
- Retry a failed stable publication only while it is the newest one. Revisit automated version checks if older lines ever need maintenance.

## Outcome

Recorded the single supported release line in the [release guide](../docs/operations/README.md#releases) and agent instructions. Maintainers control release order. Publishing scripts and CI are unchanged, so only `:stable` has an automatic downgrade check.

---

# Agent notes

<!-- Everything below is for agents. The developer doesn't need to read it. -->

## Spec

Document the single supported release line and the publication order in the release guide. Explain why rerunning an older release can change image tags or the installer selected by GitHub. Keep the existing publication workflow and the version check for `:stable`.

## Plan

- [x] Check how the publisher selects image tags and the latest GitHub release.
- [x] Record the release policy for maintainers and agents.
- [x] Verify the guidance against the workflow and release tests.

## Log

- The project has no maintenance branches. Publication order also matters for two releases from the same branch because verification can finish out of order.
- Review confirmed that image archives are tied to the workflow attempt. Retry all jobs for the newest stable release so verification and publication share that attempt.
