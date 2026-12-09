package podcastworker

// Long audio for tstt (docs/reference/tstt.md).
//
// tstt refuses more than TSTT_MAX_SAMPLES (16000 * 3600, one hour) in one call,
// chunked or not: src/model.c checks it in tstt_transcribe_words, in
// tstt_transcribe_chunked_words (`chunked`) and in the state-based entry
// (`n_samples > TSTT_MAX_SAMPLES` at 1372, 1379 and 1616 of the pinned commit).
// `--chunk` splits INSIDE a call, at 20 s, after that check, so it does not
// lift the limit: a 90 minute WAV fails at once with "invalid samples or out of
// memory". So the decode side never gives tstt more than MaxPieceSeconds: a
// longer episode is cut into pieces at quiet places, each piece is transcribed
// by its own call (one thread; a call costs a few milliseconds to start, the
// model is mapped, not parsed), and the words are put back on the episode's
// clock. A piece of 30 minutes keeps a call near 0.25 GB (the audio as float32
// is 3.8 MB a minute on top of the model's 0.12 GB).
//
// The cut. The 16 kHz PCM is read once, in blocks, into 20 ms frame energies
// (mean square). For each cut the quietest 300 ms window between 25 and 29.8
// minutes after the start of the piece is chosen (the lowest sum over a sliding
// window, the first on a tie), and the cut is the window's middle, on the frame
// grid. Every piece is given one second of audio past each cut so that a word at
// the cut is heard whole by the piece that keeps it.
//
// The stitch. A piece keeps the words whose midpoint lies between its own cuts
// and drops the rest, so every word of the episode comes from exactly one piece
// and nothing needs matching by text. A word the two pieces both heard at the
// cut, a frame apart, and put on different sides, is dropped from the second
// when it is the same word overlapping the last one kept.

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"strings"
)

const (
	// wavSampleRate is the rate the decode side converts to (ffmpeg -ar 16000).
	wavSampleRate = 16000
	// tsttMaxSeconds is tstt's real limit: n_samples > TSTT_MAX_SAMPLES fails.
	tsttMaxSeconds = 3600
	// MaxPieceSeconds is the longest audio one tstt call is given, overlap
	// included: half of tstt's limit, for memory (see above), not for the limit.
	MaxPieceSeconds = 1800.0
	// pieceOverlap is the audio given to a piece past each of its cuts.
	pieceOverlap = 1.0
	// cutFrom and cutTo bound where a cut is looked for, from the piece's own start.
	cutFrom = 1500.0
	cutTo   = 1790.0
	// frameSamples is one energy frame: 20 ms.
	frameSamples = 320
	frameSeconds = float64(frameSamples) / wavSampleRate
	// quietFrames is the width of the window that is searched for quiet: 300 ms.
	quietFrames = 15
	// wavHeaderBytes is the header of the WAVs this file writes.
	wavHeaderBytes = 44
)

// wavPCM is a 16 kHz mono 16-bit PCM WAV on disk: where its samples are.
type wavPCM struct {
	path    string
	off     int64 // byte offset of the first sample
	samples int64
}

func (w wavPCM) seconds() float64 { return float64(w.samples) / wavSampleRate }

// openWAV finds the samples of the WAV at path as ffmpeg wrote them (chunks
// walked, so a LIST chunk before `data` is fine; a size of 0 or 0xFFFFFFFF, as a
// streamed file has, means to the end of the file).
func openWAV(path string) (wavPCM, error) {
	f, err := os.Open(path)
	if err != nil {
		return wavPCM{}, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return wavPCM{}, err
	}
	var hdr [12]byte
	if _, err := io.ReadFull(f, hdr[:]); err != nil {
		return wavPCM{}, err
	}
	if string(hdr[:4]) != "RIFF" || string(hdr[8:]) != "WAVE" {
		return wavPCM{}, errors.New("not a WAV file")
	}
	pos, formatOK := int64(12), false
	for {
		var ck [8]byte
		if _, err := f.ReadAt(ck[:], pos); err != nil {
			return wavPCM{}, fmt.Errorf("no data chunk: %w", err)
		}
		size := int64(binary.LittleEndian.Uint32(ck[4:]))
		body := pos + 8
		switch string(ck[:4]) {
		case "fmt ":
			if size < 16 || size > 1024 {
				return wavPCM{}, errors.New("the format chunk is not a plain PCM one")
			}
			b := make([]byte, size)
			if _, err := f.ReadAt(b, body); err != nil {
				return wavPCM{}, err
			}
			if binary.LittleEndian.Uint16(b[0:]) != 1 || binary.LittleEndian.Uint16(b[2:]) != 1 ||
				binary.LittleEndian.Uint32(b[4:]) != wavSampleRate || binary.LittleEndian.Uint16(b[14:]) != 16 {
				return wavPCM{}, errors.New("the WAV is not 16 kHz mono 16-bit PCM")
			}
			formatOK = true
		case "data":
			if !formatOK {
				return wavPCM{}, errors.New("data chunk before the format chunk")
			}
			avail := st.Size() - body
			if size == 0 || size == 0xFFFFFFFF || size > avail {
				size = avail
			}
			return wavPCM{path: path, off: body, samples: size / 2}, nil
		}
		pos = body + size + size&1
	}
}

// frameEnergies reads the samples once and returns the mean square of each 20 ms frame.
func (w wavPCM) frameEnergies() ([]float32, error) {
	f, err := os.Open(w.path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	r := bufio.NewReaderSize(io.NewSectionReader(f, w.off, w.samples*2), 1<<20)
	out := make([]float32, 0, w.samples/frameSamples+1)
	buf := make([]byte, frameSamples*2)
	for {
		n, err := io.ReadFull(r, buf)
		if n >= 2 {
			var sum float64
			cnt := n / 2
			for i := 0; i < cnt; i++ {
				v := float64(int16(binary.LittleEndian.Uint16(buf[2*i:])))
				sum += v * v
			}
			out = append(out, float32(sum/float64(cnt)))
		}
		if err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				return out, nil
			}
			return nil, err
		}
	}
}

// writePiece writes the samples [from, from+n) of w as a WAV of its own.
func (w wavPCM) writePiece(dst string, from, n int64) error {
	src, err := os.Open(w.path)
	if err != nil {
		return err
	}
	defer src.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	bytes := n * 2
	hdr := make([]byte, wavHeaderBytes)
	copy(hdr, "RIFF")
	binary.LittleEndian.PutUint32(hdr[4:], uint32(bytes+wavHeaderBytes-8))
	copy(hdr[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(hdr[16:], 16)
	binary.LittleEndian.PutUint16(hdr[20:], 1)
	binary.LittleEndian.PutUint16(hdr[22:], 1)
	binary.LittleEndian.PutUint32(hdr[24:], wavSampleRate)
	binary.LittleEndian.PutUint32(hdr[28:], wavSampleRate*2)
	binary.LittleEndian.PutUint16(hdr[32:], 2)
	binary.LittleEndian.PutUint16(hdr[34:], 16)
	copy(hdr[36:], "data")
	binary.LittleEndian.PutUint32(hdr[40:], uint32(bytes))
	if _, err := out.Write(hdr); err != nil {
		out.Close()
		return err
	}
	if _, err := io.Copy(out, io.NewSectionReader(src, w.off+from*2, bytes)); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// piece is one tstt call: the audio [Start, End) of the episode, in seconds,
// and the stretch [OwnFrom, OwnTo) whose words it keeps.
type piece struct {
	Start, End     float64
	OwnFrom, OwnTo float64
}

// planPieces cuts an episode of totalSeconds, whose frame energies are energy,
// into pieces of at most MaxPieceSeconds. An episode that fits is one piece.
func planPieces(energy []float32, totalSeconds float64) []piece {
	if totalSeconds <= MaxPieceSeconds {
		return []piece{{Start: 0, End: totalSeconds, OwnFrom: 0, OwnTo: math.Inf(1)}}
	}
	// prefix sums, so a window's sum is two reads
	pre := make([]float64, len(energy)+1)
	for i, e := range energy {
		pre[i+1] = pre[i] + float64(e)
	}
	var out []piece
	ownFrom := 0.0
	for {
		start := math.Max(0, ownFrom-pieceOverlap)
		if totalSeconds-start <= MaxPieceSeconds {
			out = append(out, piece{Start: start, End: totalSeconds, OwnFrom: ownFrom, OwnTo: math.Inf(1)})
			return out
		}
		cut := quietestCut(pre, ownFrom+cutFrom, ownFrom+cutTo)
		out = append(out, piece{Start: start, End: cut + pieceOverlap, OwnFrom: ownFrom, OwnTo: cut})
		ownFrom = cut
	}
}

// quietestCut is the middle, on the frame grid, of the quietest 300 ms window
// that starts between from and to seconds. pre are the prefix sums of the frame
// energies. The search is clamped to the audio there is.
func quietestCut(pre []float64, from, to float64) float64 {
	lo := int(math.Ceil(from / frameSeconds))
	hi := int(math.Floor(to / frameSeconds)) // last window start
	if last := len(pre) - 1 - quietFrames; hi > last {
		hi = last
	}
	if hi < lo {
		hi = lo
	}
	best, bestSum := lo, math.Inf(1)
	for f := lo; f <= hi && f+quietFrames < len(pre); f++ {
		if s := pre[f+quietFrames] - pre[f]; s < bestSum {
			best, bestSum = f, s
		}
	}
	return float64(best+quietFrames/2) * frameSeconds
}

// normWord is a word for comparing: letters and digits, lower case.
func normWord(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' {
			return r + 'a' - 'A'
		}
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r > 127 {
			return r
		}
		return -1
	}, s)
}

// stitchWords puts each piece's words (times from the piece's own start) on the
// episode's clock and keeps those of its own stretch (see the file comment).
func stitchWords(pieces []piece, words [][]Word) []Word {
	var out []Word
	lastPiece := -1
	for i, p := range pieces {
		for _, w := range words[i] {
			w.Start += p.Start
			w.End += p.Start
			if mid := (w.Start + w.End) / 2; mid < p.OwnFrom || mid >= p.OwnTo {
				continue
			}
			// the same word, heard by both pieces at the cut and put on both sides of it
			if n := len(out); n > 0 && lastPiece != i && w.Start < out[n-1].End && normWord(w.W) == normWord(out[n-1].W) && normWord(w.W) != "" {
				continue
			}
			out = append(out, w)
			lastPiece = i
		}
	}
	return out
}
