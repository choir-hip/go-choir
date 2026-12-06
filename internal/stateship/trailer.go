package stateship

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strconv"
)

// The end of a send stream is not btrfs's own END command: whether `btrfs
// receive` rejects a stream that stops at a command boundary is not something
// this design rests on. The sender, after `btrfs send` has exited zero, writes a
// fixed-size trailer that carries the number of bytes btrfs send produced; the
// replica withholds the last trailerLen bytes from `btrfs receive`, and accepts
// the snapshot only if they are a valid trailer whose count equals what
// receive was given. A stream that is cut anywhere, or a sender that was
// killed, has no valid trailer.
const trailerLen = 64

const trailerMagic = "stateship-end 1 bytes="

// makeTrailer is exactly trailerLen bytes: magic, 16 hex digits, spaces, newline.
func makeTrailer(n int64) []byte {
	b := []byte(fmt.Sprintf("%s%016x", trailerMagic, n))
	for len(b) < trailerLen-1 {
		b = append(b, ' ')
	}
	return append(b, '\n')
}

func parseTrailer(b []byte) (int64, error) {
	if len(b) != trailerLen || !bytes.HasPrefix(b, []byte(trailerMagic)) || b[trailerLen-1] != '\n' {
		return 0, errors.New("no valid trailer at the end of the stream")
	}
	hex := string(b[len(trailerMagic) : len(trailerMagic)+16])
	n, err := strconv.ParseUint(hex, 16, 63)
	if err != nil {
		return 0, errors.New("trailer: bad count")
	}
	if rest := bytes.TrimRight(b[len(trailerMagic)+16:trailerLen-1], " "); len(rest) != 0 {
		return 0, errors.New("trailer: bad padding")
	}
	return int64(n), nil
}

// countWriter counts what btrfs send writes.
type countWriter struct {
	w io.Writer
	n int64
}

func (c *countWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}

// trailerReader forwards a stream except its last trailerLen bytes.
type trailerReader struct {
	r    io.Reader
	buf  []byte
	tmp  []byte
	n    int64 // bytes forwarded to the reader of this reader
	eof  bool
	rerr error
}

func newTrailerReader(r io.Reader) *trailerReader {
	return &trailerReader{r: r, tmp: make([]byte, 64<<10)}
}

func (t *trailerReader) Read(p []byte) (int, error) {
	for !t.eof && len(t.buf) < trailerLen+1 {
		n, err := t.r.Read(t.tmp)
		t.buf = append(t.buf, t.tmp[:n]...)
		if err != nil {
			t.eof = true
			if err != io.EOF {
				t.rerr = err
			}
		}
	}
	avail := len(t.buf) - trailerLen
	if avail <= 0 {
		if t.rerr != nil {
			return 0, t.rerr
		}
		return 0, io.EOF
	}
	n := copy(p, t.buf[:min(avail, len(p))])
	t.buf = t.buf[n:]
	t.n += int64(n)
	return n, nil
}

// verify, after the receive has finished: the stream was read to its end, what
// is left is a valid trailer, and its count is what was forwarded.
func (t *trailerReader) verify() error {
	if extra, _ := io.Copy(io.Discard, t); extra > 0 {
		return fmt.Errorf("btrfs receive stopped reading %d bytes before the end of the stream; refused", extra)
	}
	if t.rerr != nil {
		return fmt.Errorf("the stream ended with an error: %w", t.rerr)
	}
	want, err := parseTrailer(t.buf)
	if err != nil {
		return fmt.Errorf("%w (the stream was cut or the sender did not finish); refused", err)
	}
	if want != t.n {
		return fmt.Errorf("the sender produced %d bytes and %d reached btrfs receive; refused", want, t.n)
	}
	return nil
}
