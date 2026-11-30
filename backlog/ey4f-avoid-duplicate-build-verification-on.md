---
status: done
priority: p2  # p1 (high) | p2 | p3 (low)
created: 2026-11-30
---
# Avoid duplicate Build verification on release commits

## Summary

Pushing main and a release tag together starts two copies of the native verification matrix for the same commit. Let Publish run the release checks while Build continues to verify ordinary main pushes and pull requests.

## Decisions

Publish owns verification for release commits, including prereleases. Build defaults to full verification unless it finds an active or successful Publish run for a valid tag on the pushed commit.

## Outcome

Build links to the matching Publish run and skips the duplicate native matrix. Pull requests, ordinary pushes and unsuccessful lookups run the development checks. The lookup found the published v0.30.1 run in GitHub. The project checks, 31 release tool tests and workflow lint passed.

---

# Agent notes

<!-- Everything below is for agents. The developer doesn't need to read it. -->

## Spec

Keep the native matrix for pull requests and ordinary main pushes. Check the pushed SHA, release tags and Publish runs before skipping duplicate work. Cover annotated and lightweight tags, tag lookup and Actions API errors, and multiple tags on the same commit. Keep the existing image verification and promotion path.

## Plan

- [x] Add the Build workflow condition and test exact tag detection.
- [x] Document which workflow owns verification for each push.
- [x] Run the checks and review the workflow.

## Log

- GitHub schedules branch and tag push events independently. Give the tag workflow a short window to appear. Fall back to the full Build if the API is unavailable or no suitable Publish run is visible.
