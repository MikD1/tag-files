package worker

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/mikd1/tag-files/app/internal/domain"
	"github.com/mikd1/tag-files/app/internal/resourceerr"
	"github.com/mikd1/tag-files/app/internal/store"
	"github.com/mikd1/tag-files/app/internal/store/dbgen"
	"github.com/mikd1/tag-files/app/internal/uploadprogress"
)

type uploadAttempt struct {
	mu                sync.Mutex
	db                *store.Store
	job               dbgen.Job
	now               func() time.Time
	cancel            context.CancelCauseFunc
	log               *slog.Logger
	started           time.Time
	activity          uploadprogress.Activity
	lastSave, lastLog time.Time
}

func (r *Runner) observeUpload(ctx context.Context, job dbgen.Job, cancel context.CancelCauseFunc) (context.Context, *uploadAttempt) {
	if job.Type != domain.JobComplete && job.Type != domain.JobIngest {
		return ctx, nil
	}
	// Only validated database identifiers cross the logging boundary.
	log := slog.With("job_type", job.Type, "attempt", job.Attempt, "generation", job.LeaseGeneration)
	if domain.ValidateUUID(job.ID) == nil {
		log = log.With("job_id", job.ID)
	}
	if domain.ValidateUUID(job.SubjectID) == nil {
		log = log.With("upload_id", job.SubjectID)
	}
	a := &uploadAttempt{db: r.db, job: job, now: r.config.Now, cancel: cancel, log: log, started: r.config.Now()}
	a.log.Info("Upload attempt started")
	a.Stage(ctx, "checking_capacity", 0)
	return uploadprogress.WithObserver(ctx, a), a
}

func (a *uploadAttempt) Stage(ctx context.Context, stage string, total int64) {
	unit, known := uploadprogress.Measurement(stage)
	if !known || ctx.Err() != nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	now := a.now()
	if a.activity.Stage != stage && a.activity.Stage != "" {
		a.logStage("Upload stage finished", now)
	}
	if a.activity.Stage == stage && (a.activity.Total == nil && total <= 0 || a.activity.Total != nil && *a.activity.Total == total) {
		return
	}
	a.activity = uploadprogress.Activity{Stage: stage, StartedAt: now.UTC(), Attempt: a.job.Attempt}
	if unit != "" && total > 0 {
		zero := int64(0)
		a.activity.Completed, a.activity.Total, a.activity.Unit = &zero, &total, unit
	}
	a.save(ctx)
	a.lastLog = now
	a.logStage("Upload stage started", now)
}

func (a *uploadAttempt) Advance(ctx context.Context, completed int64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	v := &a.activity
	if v.Total == nil || completed <= *v.Completed || ctx.Err() != nil {
		return
	}
	completed = min(completed, *v.Total)
	if completed == *v.Completed {
		return
	}
	*v.Completed = completed
	now := a.now()
	if now.Sub(a.lastSave) >= 2*time.Second || completed == *v.Total {
		a.save(ctx)
	}
	if now.Sub(a.lastLog) >= 30*time.Second {
		a.logStage("Upload progress", now)
		a.lastLog = now
	}
}

func encodeActivity(value uploadprogress.Activity) sql.NullString {
	data, err := json.Marshal(value)
	return sql.NullString{String: string(data), Valid: err == nil}
}

func (a *uploadAttempt) save(ctx context.Context) {
	a.lastSave = a.now()
	err := a.db.Write(ctx, func(tx *sql.Tx) error {
		n, err := dbgen.New(tx).RecordUploadProgress(ctx, dbgen.RecordUploadProgressParams{
			ID: a.job.ID, Generation: a.job.LeaseGeneration, ProgressJson: encodeActivity(a.activity),
			Now: sql.NullString{String: store.Timestamp(a.now()), Valid: true},
		})
		if err == nil && n == 0 {
			return store.ErrLeaseLost
		}
		return err
	})
	if errors.Is(err, store.ErrLeaseLost) {
		a.cancel(err)
	} else if err != nil && ctx.Err() == nil {
		a.log.Warn("Could not save upload progress", "stage", a.activity.Stage, "detail", resourceerr.Diagnostic(err))
	}
}

func (a *uploadAttempt) logStage(message string, now time.Time) {
	v := &a.activity
	log := a.log.With("stage", v.Stage, "duration_ms", now.Sub(v.StartedAt).Milliseconds())
	if v.Total != nil {
		log = log.With("completed", *v.Completed, "total", *v.Total, "unit", v.Unit)
	}
	log.Info(message)
}

// Failure details are built from trusted templates, numeric values and known
// codes. Tool stderr, object store messages and filesystem paths can contain names.
func failureDetail(f *Failure) string {
	if detail := resourceerr.Diagnostic(f.Err); detail != "" {
		return detail
	}
	switch f.Code {
	case "insufficient_storage":
		return "Check the available disk space and the processing workspace quota before retrying."
	case "storage_unavailable":
		return "The application could not reach storage."
	case "unsupported_media_type":
		return "The file format is outside the supported image and video formats."
	case "unsupported_codec":
		return "The media codec or display profile is unsupported."
	case "invalid_media":
		return "The media did not pass format or decoding checks."
	case "media_limit_exceeded":
		return "The media exceeded a processing or output limit."
	case "object_integrity":
		return "The stored bytes did not pass size or checksum verification."
	case "upload_conflict":
		return "The upload state or recorded parts no longer match the requested operation."
	default:
		return "The application could not complete this stage."
	}
}

// failureSnapshot goes into the same fenced transaction as the job outcome.
func (a *uploadAttempt) failureSnapshot(f *Failure, now time.Time, retryAt *time.Time) uploadprogress.Activity {
	a.mu.Lock()
	defer a.mu.Unlock()
	now = now.UTC()
	v := uploadprogress.Activity{Stage: "failed", StartedAt: now, Attempt: a.job.Attempt, FailedAt: &now, FailureStage: a.activity.Stage, Detail: failureDetail(f)}
	if a.activity.Total != nil {
		done, total := *a.activity.Completed, *a.activity.Total
		v.Completed, v.Total, v.Unit = &done, &total, a.activity.Unit
	}
	if retryAt != nil {
		v.Stage, v.RetryAt = "retry_wait", retryAt
	}
	return v
}

func (a *uploadAttempt) finish(message string, now time.Time) {
	a.logStage(message, now)
	a.log.Info("Upload attempt ended", "duration_ms", now.Sub(a.started).Milliseconds())
}

func (a *uploadAttempt) logFailure(failure uploadprogress.Activity, code string, saveErr error) {
	now := failure.StartedAt
	log := a.log.With("stage", failure.FailureStage, "duration_ms", now.Sub(a.activity.StartedAt).Milliseconds(),
		"attempt_duration_ms", now.Sub(a.started).Milliseconds(), "detail", failure.Detail)
	if failure.Total != nil {
		log = log.With("completed", *failure.Completed, "total", *failure.Total, "unit", failure.Unit)
	}
	switch code {
	case "processing_failed", "storage_unavailable", "insufficient_storage", "unsupported_media_type", "unsupported_codec", "invalid_media", "media_limit_exceeded", "object_integrity", "upload_conflict", "unfinished_job":
		log = log.With("code", code)
	}
	if saveErr != nil {
		log.Error("Could not record upload failure", "save_detail", resourceerr.Diagnostic(saveErr))
	} else if failure.RetryAt != nil {
		log.Warn("Upload retry scheduled", "retry_at", failure.RetryAt.UTC())
	} else {
		log.Error("Upload failed")
	}
}
