package uploadprogress

import (
	"context"
	"io"
)

// Reader reports the cumulative number of bytes consumed by this stage.
func Reader(ctx context.Context, source io.Reader) io.Reader {
	observer, ok := ctx.Value(observerKey{}).(Observer)
	if !ok {
		return source
	}
	return &countingReader{ctx: ctx, observer: observer, source: source}
}

type countingReader struct {
	ctx      context.Context
	observer Observer
	source   io.Reader
	read     int64
}

func (r *countingReader) Read(p []byte) (int, error) {
	n, err := r.source.Read(p)
	if n > 0 {
		r.read += int64(n)
		r.observer.Advance(r.ctx, r.read)
	}
	return n, err
}
