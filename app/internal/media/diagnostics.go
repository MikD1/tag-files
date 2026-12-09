package media

import (
	"bytes"
	"errors"
	"os/exec"
	"syscall"

	"github.com/mikd1/tag-files/app/internal/process"
	"github.com/mikd1/tag-files/app/internal/uploadprogress"
)

// Child stderr may contain embedded paths and media metadata. Classify known
// diagnostics locally and keep the original classification for ordinary failures.
func ffmpegFailure(result process.Result, runErr, class error, fallback string) error {
	if result.ExitCode < 0 {
		var exit *exec.ExitError
		if errors.As(runErr, &exit) {
			return uploadprogress.Reason(runErr, "tool_terminated")
		}
		return uploadprogress.Reason(runErr, "tool_launch")
	}
	switch {
	case bytes.Contains(result.Stderr, []byte("No space left on device")):
		return uploadprogress.Reason(syscall.ENOSPC, "tool_space")
	case bytes.Contains(result.Stderr, []byte("File ended prematurely")), bytes.Contains(result.Stderr, []byte("moov atom not found")):
		fallback = "truncated_media"
	case errors.Is(class, ErrInvalidMedia) && bytes.Contains(result.Stderr, []byte("Invalid data found when processing input")):
		fallback = "invalid_stream"
	}
	return uploadprogress.Reason(class, fallback, int64(result.ExitCode))
}
