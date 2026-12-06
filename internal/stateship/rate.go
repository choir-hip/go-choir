package stateship

import (
	"context"
	"io"
	"time"
)

// rateWriter limits the bytes per second written to w. It never refuses; it
// waits, and it stops waiting when ctx ends.
type rateWriter struct {
	ctx   context.Context
	w     io.Writer
	rate  int64
	start time.Time
	n     int64
}

func newRateWriter(ctx context.Context, w io.Writer, bytesPerSec int64) io.Writer {
	return &rateWriter{ctx: ctx, w: w, rate: bytesPerSec, start: time.Now()}
}

func (r *rateWriter) Write(p []byte) (int, error) {
	written := 0
	for len(p) > 0 {
		chunk := p
		if int64(len(chunk)) > r.rate/10+1 {
			chunk = p[:r.rate/10+1]
		}
		// when this chunk may go out
		due := r.start.Add(time.Duration(float64(r.n) / float64(r.rate) * float64(time.Second)))
		if d := time.Until(due); d > 0 {
			t := time.NewTimer(d)
			select {
			case <-t.C:
			case <-r.ctx.Done():
				t.Stop()
				return written, r.ctx.Err()
			}
		}
		n, err := r.w.Write(chunk)
		r.n += int64(n)
		written += n
		if err != nil {
			return written, err
		}
		p = p[len(chunk):]
	}
	return written, nil
}
