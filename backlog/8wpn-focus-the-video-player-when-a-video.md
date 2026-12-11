---
status: done
priority: p2  # p1 (high) | p2 | p3 (low)
created: 2026-12-12
---
# Focus the video player when a video opens

## Summary

Opening a video currently takes an extra click before the keyboard can control it.
Give the player keyboard focus as soon as it appears so the first arrow key or
Space press controls the video.

## Decisions

- Focus the player on each video opening, whether from the library, a direct link, or another item in the viewer.
- Use the familiar controls immediately. Right seeks forward five seconds, Left seeks back three seconds, Up and Down adjust volume, and Space toggles playback.
- Hand off keyboard control when the user tabs or clicks elsewhere. A button or text field keeps focus while the viewer updates.

## Outcome

Videos open ready for keyboard playback, seeking and volume control. Moving
focus to the tag editor hands the keyboard to the field, including when the
view count updates. A load error keeps the retry action within keyboard reach.

---

# Agent notes

<!-- Everything below is for agents. The developer doesn't need to read it. -->

## Spec

In `web/src/viewer/ViewerPage.tsx`, the opening effect focuses the hidden
viewer heading. Make the rendered `<video>` the initial focus target for a
playable video opening, using `preventScroll`. Coordinate that assignment with
`MediaStage.tsx` so the heading cannot take focus back. Keep the existing
focused-video key handling in `keys.ts`. Preserve the existing focus paths for
photos, fullscreen navigation and unavailable media.

Acceptance criteria:

- The player receives focus when mounted, including after a photo-to-video
  or video-to-video transition. Focus works when the browser blocks autoplay,
  so Space can start playback. Counts, playback events and metadata refreshes
  do not refocus the player after the user moves away.
- Cover the regression in the browser suite. Open a video directly and send
  arrow keys through the page keyboard without clicking or focusing the player
  in the test. Use a seekable clip long enough to verify both time changes.
  Exercise initial focus again after navigating to a video within the viewer.
- Verify that moving focus to the tag editor allows arrow keys and spaces
  there without seeking or toggling the video.
- Update the Viewer section of `docs/product/README.md` to describe immediate
  keyboard control. The change is confined to the web viewer.

## Plan

- [x] Assign initial focus for each video opening and cover the viewer's focus lifecycle.
- [x] Exercise first-key controls and focus handoff in the browser suite.
- [x] Update the viewer guide, run the project checks, and review the change.

## Log

- Set focus during player setup so a retry also makes the recovered video keyboard-accessible. Keep the shortcuts local to the player so editing and navigation controls retain their own keys.
- Review caught a lost focus target when a video fails to load. Move focus to the media stage before removing the focused player, so Tab reaches Try again. Preserve any focus outside the player.
- Use a generated 12-second video in the disposable browser library. It allows both seek directions to be checked against real media time, including after the server records the view.
- `scripts/check` passed, including 105 frontend tests. The browser suite passed all 34 Chromium and WebKit cases. Independent review confirmed the load-error fix.
