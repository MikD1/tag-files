---
status: todo  # todo | done | dropped
priority: p2  # p1 (high) | p2 | p3 (low)
created: 2026-11-26
---
# Retry migration inspection when a temporary Docker container disappears

## Summary

The migration checks Docker containers for writers at phase boundaries. If
an unrelated temporary container exits between listing and inspection, Docker
reports a missing container and stops the migration. This occurred during the
dcc5 rehearsal while another disposable Docker check was running.

Retry the full discovery against a fresh list when a container disappears.
Keep the existing checks on source identity, stopped services and conflicting
writers. An unverifiable inspection must still stop the run.

## Decisions

<!-- After brainstorming: 3–7 bullets, what was chosen and why. Plain language, no code. -->

## Outcome

<!-- When finished: what changed, decisions the agent made on its own, follow-up tasks. -->

---

# Agent notes

<!-- Everything below is for agents. The developer doesn't need to read it. -->

## Spec

<!-- Design, acceptance criteria, edge cases, docs impact, out of scope, links to mockups. -->

## Plan

<!-- Checkboxes, ticked as work progresses. `bk` shows progress from this list. -->

## Log

<!-- Decisions made during the work: what — why — cost if wrong. -->
