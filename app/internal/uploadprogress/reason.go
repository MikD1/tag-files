package uploadprogress

import (
	"errors"
	"fmt"
	"strings"
)

// A reason carries a description safe for both the upload dialog and logs.
// Media metadata, filenames, subprocess output and upstream messages are untrusted.
type reason struct {
	cause  error
	detail string
}

func (r *reason) Error() string { return r.detail }
func (r *reason) Unwrap() error { return r.cause }

var reasons = map[string]string{
	"tool_launch":      "The media tool could not be started. Check the application container.",
	"tool_terminated":  "The media tool was terminated before it finished. Check the container memory limit and runtime logs.",
	"tool_space":       "The media tool ran out of disk space while preparing the file. Free space on the processing volume and retry.",
	"truncated_media":  "The media tool reported incomplete or truncated media data (exit code %d). Check the original or export a new copy.",
	"invalid_stream":   "The media tool rejected invalid stream data (exit code %d). Check the original or export a new copy.",
	"odd_dimensions":   "The video is %d × %d pixels. Export a copy with even width and height.",
	"dimensions_limit": "The image or video is %d × %d pixels. Each side must be between 1 and 32768 pixels and the frame may contain at most %d pixels.",
	"hdr_video":        "The video uses HDR. Export a standard dynamic range copy.",
	"heic_auxiliary":   "This HEIC contains an auxiliary image. Export a PNG or JPEG copy.",
	"heic_hdr":         "This HEIC uses HDR. Export a standard dynamic range copy.",
	"heic_icc":         "This HEIC uses an embedded ICC profile. Export a PNG or JPEG copy.",
	"heic_profile":     "This HEIC uses an unsupported color profile. Export a PNG or JPEG copy.",
	"heic_pixels":      "This HEIC uses non-square pixels. Export a PNG or JPEG copy.",
	"heic_crop":        "This image uses unsupported crop or scaling metadata. Export a PNG or JPEG copy.",
	"rotation":         "The media has an unsupported display rotation. Export a copy with the rotation applied.",
	"no_visual_stream": "The file has no supported primary photo or video stream.",
	"probe_exit":       "FFprobe could not identify a supported media container (exit code %d).",
	"probe_codec":      "FFprobe rejected a codec outside the supported media profile (exit code %d).",
	"probe_limit":      "FFprobe exceeded a size, stream count or output limit (exit code %d).",
	"orientation_exit": "FFprobe could not read the JPEG orientation (exit code %d).",
	"decode_exit":      "FFmpeg could not fully decode the media (exit code %d). Check that the source plays to the end or export another copy.",
	"convert_exit":     "FFmpeg could not convert the media (exit code %d). Check that the source plays to the end or export another copy.",
	"output_limit":     "The prepared file exceeds the configured output limit of %d bytes.",
	"output_size":      "The prepared file has %d bytes. The allowed size is 1 to %d bytes.",
	"short_output":     "The converted video ended more than half a second before the source. The configured output limit is %d bytes.",
	"output_profile":   "The converted media did not match the required dimensions, orientation or codec.",
	"source_size":      "The stored object contains %d bytes. Expected %d bytes.",
	"part_hash":        "The stored data for upload part %d failed its SHA-256 check.",
	"object_hash":      "The stored object failed its SHA-256 check against the expected bytes.",
	"part_read":        "The bytes of upload part %d could not be fully read for verification.",
	"object_read":      "The complete object could not be read for verification.",
	"probe_timeout":    "FFprobe exceeded its time limit of %d seconds.",
	"convert_timeout":  "Media preparation exceeded its time limit of %d seconds.",
}

var capacityAreas = map[string]string{
	"disk_space": "shared library volume", "disk_inodes": "shared library volume",
	"metadata_space": "metadata volume", "metadata_inodes": "metadata volume",
	"storage_space": "media storage volume", "storage_inodes": "media storage volume",
	"scratch_space": "processing workspace", "scratch_inodes": "processing workspace",
}

// Reason wraps a classified error using an allowlisted format and numeric observations.
func Reason(cause error, kind string, values ...int64) error {
	if cause == nil {
		return nil
	}
	if len(values) == 2 {
		if kind == "scratch_quota" {
			return &reason{cause: cause, detail: fmt.Sprintf("The processing workspace requires %d bytes. Its configured quota is %d bytes. Increase TAG_FILES_SCRATCH_MAX_BYTES or reduce the size of the processing job, then retry.", values[0], values[1])}
		}
		if area, ok := capacityAreas[kind]; ok {
			format := "The %s requires %d free bytes including its reserve. %d bytes are available. Free space on that volume and retry."
			if strings.HasSuffix(kind, "_inodes") {
				format = "The %s requires %d free file entries. %d are available. Free file entries on that volume and retry."
			}
			return &reason{cause: cause, detail: fmt.Sprintf(format, area, values[0], values[1])}
		}
	}
	format, ok := reasons[kind]
	if !ok || len(values) != strings.Count(format, "%d") {
		return cause
	}
	args := make([]any, len(values))
	for i, value := range values {
		args[i] = value
	}
	return &reason{cause: cause, detail: fmt.Sprintf(format, args...)}
}

// Detail returns only descriptions created by Reason. Do not use err.Error() as a fallback.
func Detail(err error) string {
	var r *reason
	if errors.As(err, &r) {
		return r.detail
	}
	return ""
}
