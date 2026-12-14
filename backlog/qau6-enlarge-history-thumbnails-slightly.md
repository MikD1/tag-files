---
status: done  # todo | done | dropped
priority: p2  # p1 (high) | p2 | p3 (low)
created: 2026-12-14
---
# Enlarge thumbnails in History and Library lists

## Summary

Make photos and videos easier to recognize while scanning History and the Library list.

## Decisions

Keep the shared list style, including collection covers. Leave grid density controls unchanged.

## Outcome

History and Library list thumbnails, including collection covers, now measure 112 × 80 px. In narrow History rows the time moves below the preview and the preview shrinks as needed.

---

# Agent notes

<!-- Everything below is for agents. The developer doesn't need to read it. -->

## Spec

Increase the shared 90 × 64 px previews to 112 × 80 px. Keep History timestamps readable and let previews shrink to fit narrow rows.

## Plan

- [x] Resize list previews and document the shared layout.
- [x] Check the rendered sizes and narrow layout in both browsers, run frontend checks and review the diff.

## Log

- The developer extended the request to Library list view. A height of 80 px gives a 25% increase at the existing 1.4 aspect ratio and adds 16 px per row.
- Raised the History stacking threshold to 264 px to leave room for the timestamp. Verified both sides of the threshold and widths down to 320 px in Chromium and WebKit.
- `scripts/check-web` passed with 199 unit tests. All 76 browser tests passed. Independent review found no regressions.
