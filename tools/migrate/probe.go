package migrate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"time"

	"github.com/mikd1/tag-files/app/internal/process"
)

type ProbeResult struct {
	ItemID   int64           `json:"itemId"`
	SourceID string          `json:"sourceId"`
	SHA256   string          `json:"sha256"`
	Openable bool            `json:"openable"`
	Error    string          `json:"error,omitempty"`
	Streams  json.RawMessage `json:"streams,omitempty"`
}
type ProbeReport struct {
	Version   int           `json:"version"`
	RunID     string        `json:"runId"`
	Tool      string        `json:"tool"`
	Complete  bool          `json:"complete"`
	Results   []ProbeResult `json:"results"`
	CheckedAt string        `json:"checkedAt"`
}

// ValidateExceptions requires named owner decisions for every blocking source
// issue. Unknown schemas cannot be accepted as an automatic data-loss decision.
func ValidateExceptions(m *Manifest, exceptions []Exception) error {
	if err := refuseUnknownSchema(m); err != nil {
		return err
	}
	_, err := resolve(m, exceptions)
	return err
}

func refuseUnknownSchema(m *Manifest) error {
	for _, issue := range m.Issues {
		if issue.Code == "unknown_schema" {
			return fmt.Errorf("unsupported legacy schema requires a matching reviewed migration release; nothing was migrated and the old installation is unchanged")
		}
	}
	return nil
}

// ValidateProbe expects one result for every valid Image or Video item. It
// permits an absent primary only when the matching source issue has an
// explicit missing_media decision; every other failure refuses.
func ValidateProbe(m *Manifest, report ProbeReport, exceptions []Exception) error {
	if err := ValidateExceptions(m, exceptions); err != nil {
		return err
	}
	if report.RunID != m.RunID {
		return fmt.Errorf("media inspection run identity differs")
	}
	expected := map[int64]bool{}
	for _, item := range m.Model.Items {
		if item.Valid && (item.Kind == "Image" || item.Kind == "Video") {
			expected[item.ID] = true
		}
	}
	seen := map[int64]bool{}
	for _, result := range report.Results {
		if !expected[result.ItemID] || seen[result.ItemID] {
			return fmt.Errorf("unexpected or duplicate media inspection result")
		}
		seen[result.ItemID] = true
	}
	if len(seen) != len(expected) {
		return fmt.Errorf("media inspection incomplete: checked %d of %d items", len(seen), len(expected))
	}
	decisions, _ := resolve(m, exceptions)
	var failures []error
	for _, result := range report.Results {
		if result.Openable {
			continue
		}
		entity := fmt.Sprintf("item:%d", result.ItemID)
		if result.Error == "missing primary" && decisions["missing_primary\x00"+entity] == "missing_media" {
			continue
		}
		failures = append(failures, fmt.Errorf("media inspection failed for item %d: %s", result.ItemID, result.Error))
	}
	return errors.Join(failures...)
}

type ffprobe struct{ path, version string }

func newFFprobe(ctx context.Context, name string) (*ffprobe, error) {
	if name == "" {
		name = "ffprobe"
	}
	path, e := exec.LookPath(name)
	if e != nil {
		return nil, e
	}
	version, e := process.Run(ctx, process.Command{Path: path, Args: []string{"-version"}}, process.DefaultLimits())
	if e != nil {
		return nil, fmt.Errorf("ffprobe -version: %w", e)
	}
	return &ffprobe{path: path, version: string(version.Stdout)}, nil
}

// inspect checks that ffprobe opens the bytes as an image or video. It never
// transcodes or changes the file.
func (f *ffprobe) inspect(ctx context.Context, path string) probeOutcome {
	var outcome probeOutcome
	bounded, cancel := context.WithTimeout(ctx, 2*time.Minute)
	r, runErr := process.Run(bounded, process.Command{Path: f.path, Args: []string{"-v", "error", "-protocol_whitelist", "file,pipe", "-show_entries", "stream=index,codec_name,codec_type,width,height", "-of", "json", path}}, process.DefaultLimits())
	cancel()
	var doc struct {
		Streams []struct {
			CodecType string `json:"codec_type"`
		}
	}
	switch {
	case runErr != nil:
		outcome.Error = fmt.Sprintf("ffprobe: %v; %s", runErr, r.Stderr)
	case json.Unmarshal(r.Stdout, &doc) != nil:
		outcome.Error = "invalid ffprobe output"
	default:
		for _, s := range doc.Streams {
			if s.CodecType == "video" {
				outcome.Openable = true
			}
		}
		if !outcome.Openable {
			outcome.Error = "no image/video stream"
		} else {
			outcome.Streams = json.RawMessage(r.Stdout)
		}
	}
	return outcome
}
