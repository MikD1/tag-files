// Package uploadprogress reports bounded measurements for the current upload attempt.
package uploadprogress

import (
	"context"
	"time"
)

type Activity struct {
	Stage        string     `json:"stage"`
	StartedAt    time.Time  `json:"startedAt"`
	Attempt      int64      `json:"attempt"`
	Completed    *int64     `json:"completed,omitempty"`
	Total        *int64     `json:"total,omitempty"`
	Unit         string     `json:"unit,omitempty"`
	RetryAt      *time.Time `json:"retryAt,omitempty"`
	FailureStage string     `json:"failureStage,omitempty"`
	Detail       string     `json:"detail,omitempty"`
	FailedAt     *time.Time `json:"failedAt,omitempty"`
}

// Measurement returns the unit of a stage and whether the stage is known.
func Measurement(stage string) (string, bool) {
	switch stage {
	case "verifying_upload", "copying_source", "preparing_output", "hashing_output", "saving", "verifying_result":
		return "bytes", true
	case "encoding_video", "decoding", "verifying_media":
		return "microseconds", true
	case "checking_capacity", "assembling", "inspecting", "converting_image", "publishing":
		return "", true
	default:
		return "", false
	}
}

type Observer interface {
	Stage(context.Context, string, int64)
	Advance(context.Context, int64)
}

type observerKey struct{}

func WithObserver(ctx context.Context, observer Observer) context.Context {
	return context.WithValue(ctx, observerKey{}, observer)
}

func Stage(ctx context.Context, stage string, total int64) {
	if observer, ok := ctx.Value(observerKey{}).(Observer); ok {
		observer.Stage(ctx, stage, total)
	}
}

// Advance reports the absolute completed count within the current stage.
func Advance(ctx context.Context, completed int64) {
	if observer, ok := ctx.Value(observerKey{}).(Observer); ok {
		observer.Advance(ctx, completed)
	}
}
