package worker

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/mikd1/tag-files/app/internal/domain"
	"github.com/mikd1/tag-files/app/internal/objectstore"
	"github.com/mikd1/tag-files/app/internal/store"
	"github.com/mikd1/tag-files/app/internal/store/dbgen"
	"github.com/mikd1/tag-files/app/internal/uploadprogress"
)

func TestUploadStagesCountersFailuresAndPrivateLogs(t *testing.T) {
	db := library(t)
	now := time.Now().UTC()
	id := enqueue(t, db, domain.JobIngest, now)
	const private = "private-family-video.mov"
	var logs bytes.Buffer
	oldLog := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(oldLog) })
	checkValue := func(ctx context.Context, want int64) {
		t.Helper()
		job, err := dbgen.New(db.Reader()).GetJob(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		var a uploadprogress.Activity
		if err := json.Unmarshal([]byte(job.ProgressJson.String), &a); err != nil {
			t.Fatal(err)
		}
		if a.Stage != "encoding_video" || a.Unit != "microseconds" || a.Completed == nil || *a.Completed != want || a.Total == nil || *a.Total != 100 || a.Attempt != job.Attempt {
			t.Fatalf("unexpected stage %+v", a)
		}
	}
	h := handler(db, func(ctx context.Context, job dbgen.Job, _ time.Time) error {
		uploadprogress.Stage(ctx, "encoding_video", 100)
		uploadprogress.Advance(ctx, 20)
		checkValue(ctx, 0) // Row updates are bounded even for high frame rates.
		now = now.Add(3 * time.Second)
		uploadprogress.Advance(ctx, 40)
		uploadprogress.Stage(ctx, private, 123)
		checkValue(ctx, 40)
		return &Failure{Code: "unsupported_codec", Err: uploadprogress.Reason(errors.New(private), "odd_dimensions", 1919, 1080)}
	})
	var failed uploadprogress.Activity
	h.Fail = func(ctx context.Context, j dbgen.Job, now time.Time, code string, next *time.Time) error {
		if err := json.Unmarshal([]byte(j.ProgressJson.String), &failed); err != nil {
			return err
		}
		return db.FailJob(ctx, j.ID, j.LeaseGeneration, now, code, next)
	}
	r, err := New(db, map[domain.JobKind]Handler{domain.JobIngest: h}, Config{Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	if ran, err := r.RunOne(context.Background()); err != nil || !ran {
		t.Fatal(ran, err)
	}
	if failed.FailureStage != "encoding_video" || failed.FailedAt == nil || !failed.FailedAt.Equal(now) || failed.Stage != "failed" || !strings.Contains(failed.Detail, "1919") || failed.Completed == nil || *failed.Completed != 40 {
		t.Fatal(failed)
	}
	for _, s := range []string{id, "encoding_video", "Upload stage started", "Upload failed", "1919", "duration_ms", "unsupported_codec", `"completed":40`} {
		if !strings.Contains(logs.String(), s) {
			t.Errorf("missing log field %q", s)
		}
	}
	if strings.Contains(logs.String(), private) {
		t.Fatal("untrusted string leaked in job events")
	}
}

func TestUploadProgressFromLostLeaseCannotOverwriteNewAttempt(t *testing.T) {
	db := library(t)
	now := time.Now().UTC()
	ctx := context.Background()
	id := enqueue(t, db, domain.JobIngest, now)
	first, err := db.ClaimJob(ctx, now, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	r := Runner{db: db, config: Config{Now: func() time.Time { return now }}}
	work, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	oldCtx, _ := r.observeUpload(work, first, cancel)
	now = now.Add(2 * time.Minute)
	next, err := db.ClaimJob(ctx, now, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	nextCtx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	active, _ := r.observeUpload(nextCtx, next, stop)
	uploadprogress.Stage(active, "verifying_media", 10)
	uploadprogress.Stage(oldCtx, "inspecting", 0)
	if !errors.Is(context.Cause(oldCtx), store.ErrLeaseLost) {
		t.Fatal(context.Cause(oldCtx))
	}
	current, err := dbgen.New(db.Reader()).GetJob(ctx, id)
	if err != nil || !strings.Contains(current.ProgressJson.String, "verifying_media") || current.Attempt != 2 {
		t.Fatal(current, err)
	}
	if err := db.ReleaseJob(ctx, id, next.LeaseGeneration, now); err != nil {
		t.Fatal(err)
	}
	current, err = dbgen.New(db.Reader()).GetJob(ctx, id)
	if err != nil || current.ProgressJson != (sql.NullString{}) {
		t.Fatal(current, err)
	}
}

func TestUnknownStorageResponseDoesNotExposeErrorText(t *testing.T) {
	const private = "private-family-video.mov"
	f := &Failure{Code: "storage_unavailable", Err: &objectstore.Error{Status: 503, Code: private, Cause: errors.New(private)}}
	if got := failureDetail(f); !strings.Contains(got, "503") || strings.Contains(got, private) {
		t.Fatal(got)
	}
	if got := failureDetail(&Failure{Err: errors.New(private)}); strings.Contains(got, private) {
		t.Fatal(got)
	}
}
