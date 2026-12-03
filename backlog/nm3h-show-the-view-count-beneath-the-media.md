---
status: done  # todo | done | dropped
priority: p1  # p1 (high) | p2 | p3 (low)
created: 2026-12-01
---
# Show the view count beneath the media

## Summary

On the content viewer page, display the current item's view count directly beneath the media, aligned with its right edge. Use the existing view count, including when it is zero.

## Decisions

- Place the count directly below the viewer's media area, aligned with its right edge.
- Display the stored value on opening, including `0 views`. Use `1 view` for one.
- Refresh the number when the server confirms the view. During photo navigation, the number belongs to the photo still on screen and switches with it.

## Outcome

The viewer shows the stored count on the right below the media, including zero, and refreshes it when the server confirms the view. The count switches with the photo.

---

# Agent notes

<!-- Everything below is for agents. The developer doesn't need to read it. -->

## Spec

Read `viewCount` from the displayed item in the viewer. The existing
`useViewOpening` hook posts the view event and applies the returned item to
the query cache. Use that response for the increment. Coordinate the photo and
counter swap with [ycaa](ycaa-keep-the-current-photo-visible-until.md).

Verify zero, singular and plural labels, including on a video. Check that the
confirmed count appears without reloading and that a late response for the
previous item cannot change the current label. Reuse the browser check for one
view request per opening. Update the Library and Viewer sections of
`docs/product/README.md` to describe where counts appear.

## Plan

- [x] Display the server-confirmed count under the current media.
- [x] Verify pluralization, live updates and count ownership during navigation.

## Log

- Observe the displayed item in the query cache while its replacement loads. A delayed view response updates the item that earned it.
