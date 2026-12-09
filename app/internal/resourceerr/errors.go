// Package resourceerr classifies real exhaustion at runtime adapter boundaries.
package resourceerr

import (
	"context"
	"errors"
	"fmt"
	"syscall"

	"github.com/mattn/go-sqlite3"
	"github.com/mikd1/tag-files/app/internal/diskspace"
	"github.com/mikd1/tag-files/app/internal/objectio"
	"github.com/mikd1/tag-files/app/internal/objectstore"
	"github.com/mikd1/tag-files/app/internal/scratch"
	"github.com/mikd1/tag-files/app/internal/storageprotocol"
	"github.com/mikd1/tag-files/app/internal/uploadprogress"
)

func Insufficient(err error) bool {
	if errors.Is(err, scratch.ErrInsufficientStorage) || errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EDQUOT) {
		return true
	}
	var db sqlite3.Error
	if errors.As(err, &db) && db.Code == sqlite3.ErrFull {
		return true
	}
	var s3 *objectstore.Error
	return errors.As(err, &s3) && (s3.Status == 507 || s3.Code == "InsufficientStorage")
}

// Diagnostic may be exposed to the UI and container logs. Never include a
// filename, a subprocess message or an arbitrary upstream error string.
func Diagnostic(err error) string {
	if detail := uploadprogress.Detail(err); detail != "" {
		return detail
	}
	var remote *objectstore.Error
	var db sqlite3.Error
	var errno syscall.Errno
	var message string
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		message = "The operation exceeded its time limit."
	case errors.As(err, &remote) && remote.Status >= 100 && remote.Status <= 599:
		message = fmt.Sprintf("The storage service returned HTTP %d.", remote.Status)
	case errors.Is(err, objectio.ErrUnsettled):
		message = "An earlier storage write has an uncertain outcome. Storage must restart before the application can reconcile it."
	case errors.Is(err, storageprotocol.ErrBindingMismatch):
		message = "Storage reported a different library or volume identity. Check the paired library directories."
	case errors.Is(err, objectstore.ErrNoStorageEpoch):
		message = "Storage could not confirm the identity of its running service."
	case errors.As(err, &db):
		message = fmt.Sprintf("SQLite returned error %d (extended code %d).", db.Code, db.ExtendedCode)
	case errors.As(err, &errno):
		message = fmt.Sprintf("The operating system returned %s (errno %d).", errno.Error(), errno)
	case errors.Is(err, diskspace.ErrUnavailable):
		message = "The application could not measure available disk capacity."
	}
	if Insufficient(err) {
		if message == "" {
			message = "There is insufficient space to complete this work."
		}
		return message + " Check the available disk space and the processing workspace quota before retrying."
	}
	return message
}
