---
status: done
priority: p2
created: 2026-11-24
---
# Show upload progress and readable errors

## Summary

Show what each upload is doing after transfer and how much of a measurable stage is complete. Let the owner open an error row, understand what failed and find the corresponding attempt in the app container log.

## Decisions

- Display progress and estimated time for the current stage. Show elapsed queue time and the next automatic retry.
- Keep failure details available across reloads for server jobs. Offer an action that fits the cause.
- Log the stages of successful and failed uploads with IDs, timing and measured counts. Keep filenames, paths, command output and media metadata private.

## Outcome

The queue reports the current stage, measured progress, stage time estimates and automatic retries. Select an error row for actionable details or copy an active upload ID to follow it in the app log. Transfer and worker events use validated IDs and safe numeric or predefined diagnostics.

The release-image check submits invalid media, reloads the queue, verifies the failure details and checks the container log for the upload ID and private-data canaries.

---

# Agent notes

## Spec

Use the existing session polling API and leased jobs. Preserve processing, publication, retries and recovery. Cover HTTP failures, server attempts, old sessions without progress, local client errors, privacy and keyboard access. Update the product, architecture and operations guides.

## Plan

- [x] Expose durable attempt activity with measured pipeline progress.
- [x] Log upload requests, stage timings and safe failure details.
- [x] Show stage progress and actionable error details on the Uploads page.
- [x] Update documentation, run the project and integration checks and review the diff.

## Log

- Reuse the existing job progress JSON and session polling. Each job owns its stage and attempt.
- Report transfer estimates for the current browser pass. FFmpeg timing is indeterminate when the selected stream durations or start offsets cannot support a reliable percentage.
- Record stage changes immediately and throttle intermediate measurements. A saved failure keeps the last measured count. Existing upload jobs can be displayed without a stored progress sample.
- The HTTP and worker paths share a diagnostic formatter. Numeric capacity measurements and tool exit codes are safe to display, including when a request fails before session creation.
- Independent review covered recovered completion failures, standalone request guidance, browser and FFmpeg timing, and last measured counts on failure. Regression checks passed.
- Validation passed with scripts/check, 32 browser tests, the native and image media checks, the pinned storage check and the built app's 4 browser tests plus container restart. The first image run found insufficient space on the temporary memory filesystem. The disposable library passed on a disk-backed temporary volume.
