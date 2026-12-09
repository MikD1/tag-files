package media

import (
	"bytes"
	"context"
	"strconv"

	"github.com/mikd1/tag-files/app/internal/domain"
	"github.com/mikd1/tag-files/app/internal/process"
	"github.com/mikd1/tag-files/app/internal/uploadprogress"
)

// The FFmpeg clock can follow either mapped stream. Report percentages only
// when their spans agree within 100 ms and 5%, allowing normal packet rounding.
// Without -copyts, timestamps are relative to the input's start time.
func selectedDurationMicros(startTime string, video, audio *probeStream) int64 {
	origin, err := durationTicks(startTime, "")
	if video == nil || err != nil || origin == nil {
		return 0
	}
	var longest int64
	for _, stream := range []*probeStream{video, audio} {
		if stream == nil {
			continue
		}
		start, err := durationTicks(stream.StartTime, "")
		if err != nil || start == nil || *start < *origin {
			return 0
		}
		duration, err := durationTicks(string(stream.DurationTS), stream.TimeBase)
		if duration == nil && err == nil {
			duration, err = durationTicks(stream.Duration, "")
		}
		if err != nil || duration == nil || *duration <= 0 {
			return 0
		}
		offset := (*start - *origin) / 10
		span := *duration / 10
		tolerance := min(int64(100000), span/20)
		end := offset + span
		if end > domain.MaxSafeInteger || offset > tolerance {
			return 0
		}
		if longest > 0 && max(longest, end)-min(longest, end) > tolerance {
			return 0
		}
		longest = max(longest, end)
	}
	return longest
}

// FFmpeg emits key=value lines on its progress output. Consume only numeric
// out_time_us values and skip overlong lines without retaining their contents.
type ffmpegProgress struct {
	advance func(int64)
	line    []byte
	skip    bool
}

func (p *ffmpegProgress) Write(data []byte) (int, error) {
	size := len(data)
	for len(data) > 0 {
		pos := bytes.IndexByte(data, '\n')
		part := data
		if pos >= 0 {
			part = data[:pos]
		}
		if len(p.line)+len(part) > 64 {
			p.skip = true
		}
		if !p.skip {
			p.line = append(p.line, part...)
		}
		if pos < 0 {
			break
		}
		if value, ok := bytes.CutPrefix(p.line, []byte("out_time_us=")); !p.skip && ok {
			if completed, err := strconv.ParseInt(string(bytes.TrimSuffix(value, []byte("\r"))), 10, 64); err == nil && completed >= 0 {
				p.advance(completed)
			}
		}
		p.line = p.line[:0]
		p.skip = false
		data = data[pos+1:]
	}
	return size, nil
}

func (p *Processor) runFFmpeg(ctx context.Context, args []string, measure bool) (process.Result, error) {
	command := mediaCommand(p.config.FFmpeg, args)
	if measure {
		command.Args = append([]string{"-nostats", "-progress", "pipe:1"}, args...)
		command.Stdout = &ffmpegProgress{advance: func(micros int64) { uploadprogress.Advance(ctx, micros) }}
	}
	return process.Run(ctx, command, process.DefaultLimits())
}
