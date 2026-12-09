package httpapi

import (
	"context"
	"log/slog"
	"strconv"
	"strings"

	"github.com/mikd1/tag-files/app/internal/domain"
	"github.com/mikd1/tag-files/app/internal/httpapi/api"
	"github.com/mikd1/tag-files/app/internal/resourceerr"
)

func uploadResource(path string) (string, string, bool) {
	path, ok := strings.CutPrefix(path, "/api/v1/")
	resource, rest, _ := strings.Cut(path, "/")
	return resource, rest, ok && (resource == "upload-sessions" || resource == "upload-batches" || resource == "jobs")
}

// Paths, headers, request bodies and upstream error strings can carry private
// filenames. Record only recognized routes, validated IDs and numeric fields.
func logUploadProblem(ctx context.Context, p api.Problem, err error) {
	info, ok := ctx.Value(scopeKey{}).(scope)
	if !ok {
		return
	}
	resource, rest, ok := uploadResource(info.path)
	if !ok {
		return
	}
	id, part, _ := strings.Cut(rest, "/")
	attrs := []slog.Attr{
		slog.String("resource", resource), slog.String("trace_id", p.TraceId.String()),
		slog.Int("status", p.Status), slog.String("code", p.Code),
	}
	if domain.ValidateUUID(id) == nil {
		idField := "upload_id"
		if resource == "jobs" {
			idField = "job_id"
		}
		attrs = append(attrs, slog.String(idField, strings.ToLower(id)))
	}
	if number, ok := strings.CutPrefix(part, "parts/"); ok {
		if n, err := strconv.Atoi(number); err == nil && n > 0 && n <= 10000 {
			attrs = append(attrs, slog.Int("part", n))
		}
	}
	if detail := resourceerr.Diagnostic(err); detail != "" {
		attrs = append(attrs, slog.String("detail", detail))
	}
	slog.LogAttrs(ctx, slog.LevelWarn, "Upload request failed", attrs...)
}
