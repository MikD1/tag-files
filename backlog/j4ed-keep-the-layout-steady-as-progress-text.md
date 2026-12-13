---
status: done  # todo | done | dropped
priority: p2  # p1 (high) | p2 | p3 (low)
created: 2026-12-13
---
# Keep the layout steady as progress text changes

## Summary

Reproduce the reported jumps on History while progress text changes. Keep surrounding labels, controls and rows steady as values update, including on narrow screens.

## Decisions

- Keep History on screen when uploads finish. Adding a file does not record a view.
- Give changing progress text a stable place in the upload queue and keep the full estimate readable.

## Outcome

History now keeps its rows and scroll position when a background upload finishes. Uploads shows progress and timing on separate lines, keeping the bar, buttons and neighboring files in place. Both fixes have browser regression tests. No follow-up tasks.

---

# Agent notes

<!-- Everything below is for agents. The developer doesn't need to read it. -->

## Spec

Reproduce the jumps in a browser with a disposable library. Keep a scrolled History list visible at the same offset when a background upload leaves the queue. Preserve updates after a view or deletion.

On Uploads, keep the stage, progress bar, actions and following row in place as percentages, amounts and timing change. Check wide and narrow layouts, including the switch from elapsed time to a remaining estimate. Preserve the existing text, accessible progress values and controls.

## Plan

- [x] Observe and measure both routes during upload progress and completion.
- [x] Keep background upload updates from clearing History.
- [x] Stabilize the upload queue layout across progress updates.
- [x] Add regression coverage and update the product guide.
- [x] Repeat browser measurements, run project checks and complete independent review.

## Log

- In Chromium, a completed upload replaced 21 History rows with Loading… and reset the scroll position from 735 px to 0. Progress updates alone kept the rows in place.
- The live progress text appears on Uploads. Showing an estimate moved the bar left by 81 px at 1280 px wide and the following row down by 15 px at 390 px wide. Address both observed shifts.
- Skip History resets only for uploads. Keep the existing refresh after a view or deletion so the list stays current.
- Use fixed table columns, a separate timing line and room for wrapping. Narrow queues stack earlier when the sidebar is open. This uses more height but keeps controls visible and steady.
- Chromium and WebKit kept History at 735 px. The queue showed no movement or horizontal overflow in the progress scenario at seven widths from 320 to 1280 px.
- `scripts/check` passed. The browser suite passed 48 checks, then both browsers passed the additional 320 px test suggested in independent review.
