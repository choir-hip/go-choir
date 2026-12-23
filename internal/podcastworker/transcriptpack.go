package podcastworker

// The matcher's transcript cache. A 45-minute transcript is tens of kilobytes
// as segments and the matcher's window holds up to 3,000 of them, inside a
// process capped at 1 GiB, so each is kept compressed and opened one at a time.

import (
	"bytes"
	"compress/flate"
	"encoding/binary"
	"errors"
	"io"
	"math"

	"github.com/yusefmosiah/go-choir/internal/podcastmatch"
)

// packedTranscript is a transcript's segments, compressed: for each, start and
// end as float64 bits, the text's length and the text.
type packedTranscript []byte

// transcriptPacker reuses one compressor, which is large, across transcripts.
type transcriptPacker struct {
	w   *flate.Writer
	out bytes.Buffer
	raw []byte
}

func (p *transcriptPacker) pack(blocks []Segment) (packedTranscript, error) {
	p.raw = p.raw[:0]
	for _, b := range blocks {
		p.raw = binary.LittleEndian.AppendUint64(p.raw, math.Float64bits(b.Start))
		p.raw = binary.LittleEndian.AppendUint64(p.raw, math.Float64bits(b.End))
		p.raw = binary.AppendUvarint(p.raw, uint64(len(b.Text)))
		p.raw = append(p.raw, b.Text...)
	}
	p.out.Reset()
	if p.w == nil {
		w, err := flate.NewWriter(&p.out, flate.DefaultCompression)
		if err != nil {
			return nil, err
		}
		p.w = w
	} else {
		p.w.Reset(&p.out)
	}
	if _, err := p.w.Write(p.raw); err != nil {
		return nil, err
	}
	if err := p.w.Close(); err != nil {
		return nil, err
	}
	return bytes.Clone(p.out.Bytes()), nil
}

func (t packedTranscript) segments() ([]podcastmatch.Segment, error) {
	raw, err := io.ReadAll(flate.NewReader(bytes.NewReader(t)))
	if err != nil {
		return nil, err
	}
	// One string holds every text: a segment's text is a slice of it.
	all := string(raw)
	var segs []podcastmatch.Segment
	for at := 0; at < len(raw); {
		if len(raw)-at < 16 {
			return nil, errors.New("packed transcript cut short")
		}
		start := math.Float64frombits(binary.LittleEndian.Uint64(raw[at:]))
		end := math.Float64frombits(binary.LittleEndian.Uint64(raw[at+8:]))
		n, used := binary.Uvarint(raw[at+16:])
		at += 16 + used
		if used <= 0 || n > uint64(len(raw)-at) {
			return nil, errors.New("packed transcript cut short")
		}
		segs = append(segs, podcastmatch.Segment{Start: start, End: end, Text: all[at : at+int(n)]})
		at += int(n)
	}
	return segs, nil
}
