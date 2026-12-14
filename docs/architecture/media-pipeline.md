# Upload and media pipeline

The server fixes a 20 GiB file limit, 32 MiB parts and at most two parallel file
transfers, and sends them to the browser when uploads are created. A batch holds
1–500 files. The browser uploads at most two files at a time and sends each
file's parts in order; a Web Worker hashes files and parts. FFprobe inspects the
actual bytes, never the browser's MIME type, to choose the processing path. Uploads accept images and video.

```mermaid
flowchart TD
    Parts["Stream SHA-256-bound parts through the application"] --> Incoming["Private multipart incoming object"]
    Incoming --> Complete["Durable completion job: freeze ordered manifest"]
    Complete --> Verify["Complete multipart upload; verify HEAD size, full GET and every part hash; record source hash; queue ingest job"]
    Verify --> Prepare["Copy to scratch and re-verify; probe"]
    Prepare --> Normalize["Keep a compatible image after full decode, or convert and fully decode the output"]
    Normalize --> Candidate["Record immutable candidate; PUT; HEAD and full GET/hash"]
    Candidate --> Ready["Atomic ready commit: create ready item with primary, queue poster and cleanup, delete session and ingest job"]
    Ready --> Poster["Independent poster job: render, verify, publish JPEG"]
    Ready --> Cleanup["Independent cleanup: abort multipart, delete incoming and unused candidates"]
```

## Browser intake

The file picker supplies one optional collection ID. For folders the browser
validates relative path components, drops unsupported files and builds only
branches leading to eligible files. Parent indexes preserve spelling, case
and identical names under different parents. The browser sends the basename
on each upload. Storage keys come from server IDs.

For folders and selections over 500 files, the browser fingerprints the files
before creating anything. Closing the tab during this initial check requires a
fresh selection. The browser saves the import plan with its upload receipts,
creates collections parent first, then submits batches of up to 500 files per
direct destination. The plan assigns each step a stable idempotency key
so that two tabs resuming it use the same commands. The browser saves each
request body before sending and its result before advancing. A tab that
detects conflicting progress asks for a reload. Receipts contain metadata
and hashes. They exclude media bytes, absolute paths and file handles.

After a reload, the coordinator reconciles uncertain commands and requests
local files for unfinished work. Reselection checks size and SHA-256. Submitted
batches use normal session recovery. A missing destination stops the import.
The browser refuses to resend an unknown command after six days, within the
server's seven-day retention window. After expiry, a complete live batch
with matching client file IDs, destination, sizes and hashes can still
confirm that the server accepted the files.

On HTTP 503 `upload_busy`, the browser checks the session before retrying an
unconfirmed part. It honors the server's `Retry-After` delay (five seconds)
for up to three retries. Canceling the upload interrupts the wait.

## Normalization

- JPEG, PNG (including APNG), WebP, GIF and AVIF keep their bytes after a full
  decode; animated GIF and APNG keep every frame. JPEGs with a non-normal EXIF
  orientation are converted instead.
- Other accepted images (HEIC, BMP, TIFF) and oriented JPEGs become PNG with
  orientation applied. Conversion keeps the first frame only. HEIC with ICC
  profiles, HDR (PQ/HLG), non-square pixels, crop/scale properties or auxiliary
  images is rejected.
- Every video is re-encoded to H.264 MP4 (libx264 veryfast, CRF 23, yuv420p) at
  the source resolution with rotation applied, faststart metadata and no other
  metadata. One video stream and the default or first audio stream (AAC 128 kb/s)
  are kept. Odd dimensions and HDR (PQ/HLG) are rejected; an output more than
  0.5 s shorter than the source fails.
- Conversion decodes strictly (any decode error fails it); outputs are probed and
  fully decoded before their descriptor is accepted.

## Limits

| Limit | Value |
|---|---|
| Containers | JPEG, PNG/APNG, WebP, GIF, BMP, TIFF, MP4/MOV/HEIF/AVIF, Matroska/WebM, AVI, MPEG-TS |
| Image codecs | MJPEG, PNG, APNG, WebP, GIF, BMP, TIFF |
| Video codecs | H.264, HEVC, MPEG-4, MPEG-2, VP8, VP9, AV1 |
| Audio codecs | AAC, MP3, Opus, Vorbis, AC-3, E-AC-3, FLAC, ALAC, PCM |
| Pixels | 64 megapixels per frame, each side ≤ 32768 |
| FFmpeg | ≤ 256 streams, 8 MiB probe size, 5 s analysis, 256 MiB allocation, 2 threads |
| Output | Primary ≤ 20 GiB (`TAG_FILES_MAX_OUTPUT_BYTES`); poster ≤ 8 MiB |
| Time | Probe 30 s, conversion 6 h, poster 5 min |
| Scratch | 64 GiB reservation limit by default (`TAG_FILES_SCRATCH_MAX_BYTES`) |

## Errors and retries

The worker records the current stage under its job lease. Storage reads and
writes count bytes. FFmpeg reports processed video time when the selected
tracks have known, comparable timelines. For ambiguous timing the browser shows
elapsed time. The session API includes the stage start time, attempt and available
counts. The browser polls this snapshot and estimates the remaining stage time.
Hashing and transfer in the browser use local counters.

`unsupported_media_type`, `unsupported_codec`, `invalid_media`,
`media_limit_exceeded` and `object_integrity` fail the upload permanently.
Temporary errors are retried up to three times after 5 s, 30 s and 120 s. The
session then becomes `failed` with its error code and stays until the user
retries or cancels it; nothing expires sessions.

The retry or failure transaction retains the failed stage, timestamp and a
diagnostic assembled from known causes and numeric observations. The app log
records stage durations and failure events using the same upload and job IDs.

## Posters

An independent job renders the poster from the published primary: the first
image frame, or the video frame at 10% of its duration (the first frame when the
duration is unknown), with display rotation applied. Posters are JPEGs within a
640-pixel square, never upscaled, with transparency on white; they are probed
and decoded before publication. Poster failure leaves the primary available.

## Sessions and cleanup

Ready publication and cancel delete the session atomically and queue cleanup;
cleanup receipts retry until the incoming object, its multipart upload and
unused candidates are gone. The Uploads view lists every remaining session,
which means pending and failed work only.
