---
status: todo  # todo | done | dropped
priority: p3  # p1 (high) | p2 | p3 (low)
created: 2026-11-24
---
# Roll back images when an update fails to start

## Summary

If the new version fails to start, `scripts/update` stops both services. The owner must inspect the update receipt and recover manually. Determine when it is safe to return to the previous images.

## Decisions

<!-- After brainstorming: 3–7 bullets, what was chosen and why. Plain language, no code. -->

## Outcome

<!-- When finished: what changed, decisions the agent made on its own, follow-up tasks. -->

---

# Agent notes

<!-- Everything below is for agents. The developer doesn't need to read it. -->

## Spec

- Receipts keep the old `.env`, `compose.yml` and `installation.json` in `updates/<ts>-<uuid>/before/`.
- Schema migrations are forward-only. Never start previous images against an incompatible library.
- Decide whether to offer an explicit rollback or automate it only when compatibility can be established.

## Plan

<!-- Checkboxes, ticked as work progresses. `bk` shows progress from this list. -->

## Log

<!-- Decisions made during the work: what — why — cost if wrong. -->
