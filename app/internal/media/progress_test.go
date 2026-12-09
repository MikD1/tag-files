package media

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/mikd1/tag-files/app/internal/process"
	"github.com/mikd1/tag-files/app/internal/uploadprogress"
)

func TestProgressStreamIsNumericAndBoundedAcrossSplitWrites(t *testing.T) {
	var values []int64
	p := ffmpegProgress{advance: func(v int64) { values = append(values, v) }}
	for _, chunk := range [][]byte{
		[]byte("out_t"), []byte("ime_us=100\r\nprogress=continue\nout_time_us=-7\nout_time_us=N/A\n"),
		bytes.Repeat([]byte("X"), 200000), []byte("out_time_us=42\n"),
		[]byte("out_time_us=200\nout_time_us=300\nprogress=end\n"),
	} {
		n, err := p.Write(chunk)
		if n != len(chunk) || err != nil || len(p.line) > 64 {
			t.Fatalf("progress chunk was not consumed within its bound: %d bytes, %v", n, err)
		}
	}
	if !slices.Equal(values, []int64{100, 200, 300}) {
		t.Fatalf("progress timestamps %v", values)
	}
}

func TestToolFailureKeepsHelpfulCauseWithoutMediaStderr(t *testing.T) {
	const sensitive = "private-family-video.mp4"
	result := process.Result{ExitCode: 1, Stderr: []byte(sensitive + ": Invalid data found when processing input")}
	err := ffmpegFailure(result, errors.New(sensitive), ErrInvalidMedia, "decode_exit")
	if detail := uploadprogress.Detail(err); strings.Contains(detail, sensitive) || !strings.Contains(detail, "invalid stream data") || !errors.Is(err, ErrInvalidMedia) {
		t.Fatalf("unexpected display detail %q, class %v", detail, err)
	}
}

// process.Run waits for its stdout consumer before this observer changes stage.
type mediaMeasurements struct {
	stages           []string
	total, completed map[string]int64
}

func (m *mediaMeasurements) Stage(_ context.Context, stage string, total int64) {
	m.stages = append(m.stages, stage)
	m.total[stage] = total
}
func (m *mediaMeasurements) Advance(_ context.Context, completed int64) {
	m.completed[m.stages[len(m.stages)-1]] = completed
}

func TestSelectedStreamDurationsForProcessingClock(t *testing.T) {
	stream := func(start, duration string) *probeStream {
		return &probeStream{StartTime: start, Duration: duration}
	}
	for _, tc := range []struct {
		name, origin string
		video, audio *probeStream
		want         int64
	}{
		{"no selected video", "0", nil, stream("0", "2"), 0},
		{"video only", "0", stream("0", "2"), nil, 2000000},
		{"packet rounding", "2", stream("2", "2"), stream("2.001", "2.004"), 2005000},
		{"long audio", "0", stream("0", "2"), stream("0", "10"), 0},
		{"short audio", "0", stream("0", "10"), stream("0", "2"), 0},
		{"delayed audio", "0", stream("0", "2"), stream("1", "1"), 0},
		{"unknown video duration", "0", stream("0", "N/A"), stream("0", "10"), 0},
		{"unknown audio duration", "0", stream("0", "2"), stream("0", ""), 0},
		{"unknown start", "0", stream("", "2"), nil, 0},
		{"unknown origin", "", stream("0", "2"), nil, 0},
		{"negative origin", "-1", stream("0", "2"), nil, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := selectedDurationMicros(tc.origin, tc.video, tc.audio); got != tc.want {
				t.Fatalf("got %d µs, want %d", got, tc.want)
			}
		})
	}
}
