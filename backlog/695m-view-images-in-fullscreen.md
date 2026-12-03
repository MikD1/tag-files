---
status: done  # todo | done | dropped
priority: p1  # p1 (high) | p2 | p3 (low)
created: 2026-12-01
---
# View images in fullscreen

## Summary

Let users open the current image in fullscreen from the viewer, as they can with a video. Exiting fullscreen returns them to the same image in the viewer.

## Decisions

- Offer fullscreen from the photo viewer. Fit the image to the screen at its default zoom and preserve its aspect ratio.
- Left and Right follow the existing viewer order. Moving between photos keeps fullscreen active. In a mixed list, reaching a video opens its regular viewer.
- Escape or the exit control returns to the photo currently on screen. Entering and leaving fullscreen preserves the current photo's zoom, rotation and view timer.

## Outcome

Photos can open in browser fullscreen. Left and Right browse the same sequence, and exiting returns to the displayed photo with its zoom, rotation and view timer. Stepping onto a video opens its regular player.

---

# Agent notes

<!-- Everything below is for agents. The developer doesn't need to read it. -->

## Spec

Use the browser Fullscreen API on a photo stage that survives neighbor changes.
Share the image presentation and transition logic from
[ycaa](ycaa-keep-the-current-photo-visible-until.md). Provide accessible enter
and exit controls. Focus the stage on entry so the viewer's arrow keys work,
restore focus on exit, and synchronize the control with browser-initiated exits.
Keep the inline viewer usable if fullscreen is unavailable or the request fails.

Open photo A, enter fullscreen, navigate to photo B with Right and verify that
B is still fullscreen. Escape must return to B with its navigation context and
without another view event. Also check Left, a direct link with no neighbors,
the exit control, and a transition to a video with its native playback controls.
Document photo fullscreen and its keys in the Viewer section of `docs/product/README.md`.

## Plan

- [x] Add accessible native fullscreen to the photo stage and preserve it across photo navigation.
- [x] Verify entry, navigation and exit in the browser and document the controls.

## Log

- Fullscreen belongs to the photo stage so its DOM element survives photo changes. Focus moves to the stage on entry and returns to the toggle on exit, or to the stage if the image failed.
