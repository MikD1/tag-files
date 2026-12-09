package worker

import (
	"context"
	"errors"
	"net"
	"time"

	"github.com/mikd1/tag-files/app/internal/diskspace"
	"github.com/mikd1/tag-files/app/internal/ingestion"
	"github.com/mikd1/tag-files/app/internal/media"
	"github.com/mikd1/tag-files/app/internal/objectio"
	"github.com/mikd1/tag-files/app/internal/objectstore"
	"github.com/mikd1/tag-files/app/internal/resourceerr"
	"github.com/mikd1/tag-files/app/internal/scratch"
	"github.com/mikd1/tag-files/app/internal/storageprotocol"
	"github.com/mikd1/tag-files/app/internal/store/dbgen"
)

func Ingestion(c *ingestion.Coordinator, p *media.Processor, sandbox *scratch.Manager) Handler {
	return Handler{Execute: func(ctx context.Context, job dbgen.Job, now time.Time) error {
		return mediaFailure(c.ProcessIngest(ctx, job, p, sandbox, now))
	}, Fail: c.FailIngest, Interrupt: c.InterruptIngest}
}

func mediaFailure(err error) error {
	if err == nil || errors.Is(err, context.Canceled) {
		return err
	}
	var remote *objectstore.Error
	var network *net.OpError
	failure := &Failure{Code: "processing_failed", Temporary: true, Err: err}
	switch {
	case resourceerr.Insufficient(err):
		failure.Code = "insufficient_storage"
	case errors.Is(err, media.ErrUnsupportedMedia):
		failure.Code, failure.Temporary = "unsupported_media_type", false
	case errors.Is(err, media.ErrUnsupportedCodec):
		failure.Code, failure.Temporary = "unsupported_codec", false
	case errors.Is(err, media.ErrInvalidMedia):
		failure.Code, failure.Temporary = "invalid_media", false
	case errors.Is(err, media.ErrResourceLimit):
		failure.Code, failure.Temporary = "media_limit_exceeded", false
	case errors.Is(err, objectstore.ErrIntegrity):
		failure.Code, failure.Temporary = "object_integrity", false
	case errors.As(err, &remote), errors.As(err, &network), errors.Is(err, objectio.ErrUnsettled),
		errors.Is(err, objectstore.ErrNoStorageEpoch), errors.Is(err, storageprotocol.ErrBindingMismatch), errors.Is(err, diskspace.ErrUnavailable):
		failure.Code = "storage_unavailable"
	}
	return failure
}
