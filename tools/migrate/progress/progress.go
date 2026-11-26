// Package progress reports the operator-visible steps of an offline migration.
package progress

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"sync"
	"time"
)

const (
	Check = iota + 1
	Catalog
	Create
	Hash
	Copy
	Verify
	StartApp
	StepTotal = StartApp
)

var names = [...]string{"", "Checking the old installation", "Reading the catalog", "Creating the new library", "Hashing and checking media", "Copying media", "Verifying", "Starting"}

func Name(step int) string { return names[step] }

type Snapshot struct {
	StepIndex          int       `json:"stepIndex"`
	StepTotal          int       `json:"stepTotal"`
	StepName           string    `json:"stepName"`
	FilesDone          int64     `json:"filesDone"`
	FilesTotal         *int64    `json:"filesTotal"`
	BytesDone          int64     `json:"bytesDone"`
	BytesTotal         *int64    `json:"bytesTotal"`
	RateBytesPerSecond float64   `json:"rateBytesPerSecond"`
	ETASeconds         *int64    `json:"etaSeconds"`
	UpdatedAt          time.Time `json:"updatedAt"`
}

// Meter accepts counters from a single step. All I/O runs outside its lock.
type Meter struct {
	mu           sync.Mutex
	state        Snapshot
	sessionBytes int64
}

type meterKey struct{}

// For returns nil outside the requested step. Counter methods accept nil.
func For(ctx context.Context, step int) *Meter {
	m, _ := ctx.Value(meterKey{}).(*Meter)
	if m != nil && m.state.StepIndex == step {
		return m
	}
	return nil
}

func (m *Meter) SetTotal(files, bytes int64) {
	if m != nil {
		m.mu.Lock()
		m.state.FilesTotal, m.state.BytesTotal = &files, &bytes
		m.mu.Unlock()
	}
}

// Restore counts previously checkpointed work without adding it to this session's speed.
func (m *Meter) Restore(files, bytes int64) {
	if m != nil {
		m.mu.Lock()
		m.state.FilesDone += files
		m.state.BytesDone += bytes
		m.mu.Unlock()
	}
}

func (m *Meter) Add(files, bytes int64) {
	if m != nil {
		m.mu.Lock()
		m.state.FilesDone += files
		m.state.BytesDone += bytes
		m.sessionBytes += bytes
		m.mu.Unlock()
	}
}

type countedWriter struct {
	w io.Writer
	m *Meter
}

func (w countedWriter) Write(b []byte) (int, error) {
	n, err := w.w.Write(b)
	w.m.Add(0, int64(n))
	return n, err
}

// TrackBytes counts streamed bytes before a large file completes.
func (m *Meter) TrackBytes(w io.Writer) io.Writer {
	if m == nil {
		return w
	}
	return countedWriter{w, m}
}

type sample struct {
	at    time.Time
	bytes int64
}

type reporter struct {
	meter  *Meter
	out    io.Writer
	tty    bool
	save   func(Snapshot) error
	window []sample
	ticks  int
}

// Start prints a step header and saves its initial state. The caller passes
// the returned context into the work and calls finish once, including on
// errors. A background output failure cancels the work and reaches finish.
func Start(ctx context.Context, step int, output io.Writer, tty bool, save func(Snapshot) error) (context.Context, func() error, error) {
	if step < Check || step > StepTotal {
		return ctx, nil, fmt.Errorf("unknown migration step %d", step)
	}
	at := time.Now()
	m := &Meter{state: Snapshot{StepIndex: step, StepTotal: StepTotal, StepName: Name(step), UpdatedAt: at.UTC()}}
	r := &reporter{meter: m, out: output, tty: tty, save: save, window: []sample{{at: at}}}
	if _, err := fmt.Fprintf(output, "Step %d/%d: %s\n", step, StepTotal, Name(step)); err != nil {
		return ctx, nil, err
	}
	if save != nil {
		if err := save(m.state); err != nil {
			return ctx, nil, err
		}
	}
	ctx, cancel := context.WithCancel(context.WithValue(ctx, meterKey{}, m))
	stop := make(chan struct{})
	done := make(chan error, 1)
	ticker := time.NewTicker(2 * time.Second)
	go func() {
		defer ticker.Stop()
		defer cancel()
		for {
			select {
			case <-stop:
				done <- r.emit(time.Now(), true)
				return
			case at := <-ticker.C:
				if err := r.emit(at, false); err != nil {
					done <- err
					return
				}
			}
		}
	}()
	return ctx, func() error { close(stop); return <-done }, nil
}

// snapshot runs on the reporter goroutine. Keep one sample at the window
// boundary and the following two-second samples, independent of object count.
func (r *reporter) snapshot(at time.Time) Snapshot {
	r.meter.mu.Lock()
	s, sessionBytes := r.meter.state, r.meter.sessionBytes
	r.meter.mu.Unlock()
	s.UpdatedAt = at.UTC()
	r.window = append(r.window, sample{at, sessionBytes})
	cutoff := at.Add(-time.Minute)
	for len(r.window) > 1 && !r.window[1].at.After(cutoff) {
		r.window = r.window[1:]
	}
	base := r.window[0]
	elapsed := at.Sub(base.at)
	if elapsed > 0 {
		s.RateBytesPerSecond = float64(sessionBytes-base.bytes) / elapsed.Seconds()
	}
	if elapsed >= 30*time.Second && s.RateBytesPerSecond > 0 && s.BytesTotal != nil {
		seconds := int64(math.Ceil(float64(*s.BytesTotal-s.BytesDone) / s.RateBytesPerSecond))
		s.ETASeconds = &seconds
	}
	return s
}

func (r *reporter) emit(at time.Time, final bool) error {
	r.ticks++
	s := r.snapshot(at)
	var saveErr, printErr error
	if r.save != nil && (final || r.ticks%5 == 0) {
		saveErr = r.save(s)
	}
	if final || r.tty || r.ticks%30 == 0 {
		line := s.line()
		if r.tty {
			line = "\r\x1b[2K" + line
		}
		if !r.tty || final {
			line += "\n"
		}
		_, printErr = io.WriteString(r.out, line)
	}
	return errors.Join(saveErr, printErr)
}

func byteUnit(bytes int64) (float64, string) {
	switch {
	case bytes >= 1e9:
		return 1e9, "GB"
	case bytes >= 1e6:
		return 1e6, "MB"
	case bytes >= 1e3:
		return 1e3, "kB"
	default:
		return 1, "B"
	}
}

func (s Snapshot) line() string {
	prefix := fmt.Sprintf("[%d/%d] %s", s.StepIndex, s.StepTotal, s.StepName)
	if s.BytesTotal == nil || s.FilesTotal == nil {
		if s.StepIndex != Catalog && s.FilesDone == 0 && s.BytesDone == 0 {
			return prefix
		}
		scale, unit := byteUnit(s.BytesDone)
		return fmt.Sprintf("%s: %d files, %.1f %s", prefix, s.FilesDone, float64(s.BytesDone)/scale, unit)
	}
	files, bytes := *s.FilesTotal, *s.BytesTotal
	scale, unit := byteUnit(bytes)
	precision := 1
	if scale == 1 {
		precision = 0
	}
	percent := 100.0
	if bytes > 0 {
		percent = 100 * float64(s.BytesDone) / float64(bytes)
	} else if files > 0 {
		percent = 100 * float64(s.FilesDone) / float64(files)
	}
	line := fmt.Sprintf("%s: %d/%d files, %.*f/%.*f %s (%.0f%%), %.1f MB/s", prefix, s.FilesDone, files, precision, float64(s.BytesDone)/scale, precision, float64(bytes)/scale, unit, percent, s.RateBytesPerSecond/1e6)
	if s.ETASeconds != nil {
		line += fmt.Sprintf(", about %s left", (time.Duration(*s.ETASeconds) * time.Second).Round(time.Second))
	}
	return line
}
