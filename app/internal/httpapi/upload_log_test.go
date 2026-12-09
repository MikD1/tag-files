package httpapi

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/mikd1/tag-files/app/internal/httpapi/api"
	"github.com/mikd1/tag-files/app/internal/objectstore"
)

func TestUploadDiagnosticsCorrelateWithRequestsWithoutLoggingNames(t *testing.T) {
	var logs bytes.Buffer
	logger := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(logger) })
	const name = "Sensitive-Name.mov"
	h, _, capacity, _ := uploadHarness(t, []byte("example"))
	body := strings.Replace(newUploadBody(7), "photo.png", name, 1)
	reply := decode[api.UploadsCreated](t, h.request("POST", "/api/v1/upload-sessions", body, "Idempotency-Key", firstKey), 201)
	id := reply.Sessions[0].Id.String()
	capacity.full.Store(true)
	full := decode[api.Problem](t, h.request("POST", "/api/v1/upload-sessions", body, "Idempotency-Key", secondKey), 507)
	if full.Detail == nil || !strings.Contains(*full.Detail, "bytes") {
		t.Fatal("capacity response should explain the measured limit", full.Detail)
	}
	path := "/api/v1/upload-sessions/" + id + "/parts/" + name
	malformed := decode[api.Problem](t, h.request("PUT", path, name), 400)
	logContext := context.WithValue(ctx, scopeKey{}, scope{path: path})
	upstream := &objectstore.Error{Status: 503, Code: name, Cause: errors.New(name)}
	logUploadProblem(logContext, problem(logContext, uploadStorageError(upstream)), upstream)
	for _, field := range []string{id, full.TraceId.String(), malformed.TraceId.String(), *full.Detail, "storage service returned HTTP 503"} {
		if !strings.Contains(logs.String(), field) {
			t.Errorf("missing diagnostic %q", field)
		}
	}
	if strings.Contains(logs.String(), name) {
		t.Fatal("upload log exposed a filename from the client or upstream service")
	}
}
