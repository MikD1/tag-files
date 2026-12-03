---
status: todo  # todo | done | dropped
priority: p1  # p1 (high) | p2 | p3 (low)
created: 2026-12-01
---
# Rename Same tags to Similar and show up to eight items

## Summary

On the content viewer page, rename the “Same tags” section to “Similar” and increase its limit from four to eight items. Show up to eight other items that share the current item's exact non-empty tag set.

## Decisions

- Call the section **Similar**. Show up to eight other ready items with exactly the same non-empty set of tags, newest first. Distinct tags with the same name still count as distinct tags.
- Hide Similar when it has no matches. The separate collection preview shows up to four other members.
- Opening a card lets the user browse the displayed matches in order. The heading opens the usual library search for all the current item's tag names.

## Outcome

<!-- When finished: what changed, decisions the agent made on its own, follow-up tasks. -->

---

# Agent notes

<!-- Everything below is for agents. The developer doesn't need to read it. -->

## Spec

In `web/src/viewer/ViewerPage.tsx`, request eight items from the existing
`/api/v1/items/{id}/similar` endpoint. It already compares tag IDs and excludes
the source item. Build the card navigation context from the displayed IDs.
Preserve the heading's ordinary AND search, which can include additional tags.

With nine eligible matches, verify that the first eight appear in server order
and that navigation can reach the eighth. Check a partial set, an untagged
source and a tagged source with zero matches. Verify the collection limit
independently. Update the section name and both limits in `docs/product/README.md`.

## Plan

<!-- Checkboxes, ticked as work progresses. `bk` shows progress from this list. -->

## Log

<!-- Decisions made during the work: what — why — cost if wrong. -->
