package podcastworker

// The hand-off between the two halves of the podcast worker. The feeds process
// holds the operator API key, downloads enclosures and posts transcripts; it
// starts no decoder. The decode process runs ffmpeg and tstt over
// untrusted audio; it holds no key and has no network. They share one
// directory, a fixed-size filesystem (nix/podcast-worker.nix), and nothing
// else: files, and an id the feeds side makes up for each job.
//
//	in/<id>.audio        the downloaded enclosure (feeds writes .part, renames)
//	in/<id>.job.json     the request (written last: its presence is the commit)
//	out/<id>.result.json the decode side's answer (decode writes .part, renames)
//	work/<id>/           the decode side's scratch (the WAV, the cuts), and
//	work/<id>.attempts   how many times a decoder started on the job
//
// Who may write where is the filesystem's, set by the unit that mounts the
// spool: in/ belongs to the feeds user (mode 2750: decode reads, cannot create,
// rename or delete there), out/ and work/ to the decode user (2750 and 2700:
// feeds reads out/, cannot write it, never sees work/). So the decode side
// cannot touch what the feeds side wrote, and the feeds side removes only its
// own files; the decode side sweeps the results nobody awaits.
//
// Polling, not a path unit or a socket: the decode side is one long-lived
// process that looks every few seconds; there is nothing to trigger, no
// socket to guard, and a restart of either side loses nothing (the feeds
// side's job context ends and cleans up its own files; the decode side sweeps
// its scratch at start). Up to N jobs at once on each side (ServeConfig.
// Concurrency, SpoolDecoder.Workers), each with its own id, its own files in in/
// and out/, and its own work/<id> directory (mode 0700); the one thing the jobs
// share is the decode user, so the directories keep a job's code path from
// naming another's files, and nothing more is claimed: a decoder with code
// execution could already read all of in/ and write all of out/ before there
// were several.
//
// The decode side is treated as hostile on the way back. The feeds side reads
// a result only for the id it made up and still waits for, opens it only
// after seeing a regular file, reads at most MaxResultBytes, decodes it with
// no unknown fields, bounds every number, count and string, and takes no path,
// address or command from it: the schema has none. A result nobody awaits
// (late, or planted) is deleted unread.

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/yusefmosiah/go-choir/internal/podcastfp"
)

const (
	KindTranscribe = "transcribe"
	KindWindows    = "windows"

	MaxResultBytes = 64 << 20
	MaxJobBytes    = 1 << 20
	MaxWords       = 300_000
	MaxWordBytes   = 64
	MaxErrorBytes  = 2000
	MaxTrackBytes  = 8 << 20
	MaxSpans       = 64
	// MaxSeconds bounds every time and length in a result: a day of audio.
	MaxSeconds = 24 * 3600

	// DefaultSpoolMinFree is the free space of the spool a download needs
	// before it starts: 1 GiB, one worst-case 180-minute job (at most 600 MiB
	// enclosure plus the decode side's WAV and cuts) on the dedicated 4 GiB
	// preallocated loop spool. A full spool is ErrLowDisk (a back-off on the
	// feeds side), never an episode failure or a host ENOSPC.
	DefaultSpoolMinFree = 1 << 30

	defaultPoll = 2 * time.Second
	// decoderStartMaxAge is how old the heartbeat may be when a job starts;
	// decoderRunMaxAge how old while one waits (the decode side rewrites it every
	// few seconds, also while it works).
	decoderStartMaxAge = time.Minute
	decoderRunMaxAge   = 5 * time.Minute
	defaultJobTimeout  = 3 * time.Hour
)

var (
	ErrResultTooBig     = errors.New("the decode result is over the size cap")
	ErrResultMismatch   = errors.New("the decode result is for another job")
	ErrResultNotRegular = errors.New("the decode result is not a regular file")
	// ErrDecoderDown is the feeds side's back-off when the decode side shows no
	// sign of life (its heartbeat is missing or old): nothing is downloaded and
	// the episode is not blamed.
	ErrDecoderDown = errors.New("the decode process is not running")

	idRe = regexp.MustCompile(`^[0-9a-f]{32}$`)
)

// SpoolDirs is the shared directory.
type SpoolDirs struct{ Root string }

func (d SpoolDirs) In() string   { return filepath.Join(d.Root, "in") }
func (d SpoolDirs) Out() string  { return filepath.Join(d.Root, "out") }
func (d SpoolDirs) Work() string { return filepath.Join(d.Root, "work") }

// AlivePath is the decode side's heartbeat: a file in out/ it rewrites every
// few seconds while it runs (also while it works on a job).
func (d SpoolDirs) AlivePath() string { return filepath.Join(d.Out(), "alive") }

// ReservePath is the decode side's reserve: a file it keeps in work/ and frees
// when the spool is full, so that the result (an error one, at the least) can
// always be written.
func (d SpoolDirs) ReservePath() string { return filepath.Join(d.Work(), ".reserve") }

func (d SpoolDirs) AudioPath(id string) string  { return filepath.Join(d.In(), id+".audio") }
func (d SpoolDirs) JobPath(id string) string    { return filepath.Join(d.In(), id+".job.json") }
func (d SpoolDirs) ResultPath(id string) string { return filepath.Join(d.Out(), id+".result.json") }

// Ensure makes the three directories where they are missing (the spool unit has
// already made them with their owners and modes; this is for a test or a spool
// made by hand).
func (d SpoolDirs) Ensure() error {
	for _, p := range []string{d.In(), d.Out(), d.Work()} {
		if err := os.MkdirAll(p, 0o770); err != nil {
			return err
		}
	}
	return nil
}

// Job is the request the feeds side writes.
type Job struct {
	ID         string `json:"id"`
	Kind       string `json:"kind"`
	MaxMinutes int    `json:"max_minutes,omitempty"`
	Spans      []Span `json:"spans,omitempty"`
}

// ResultSpan is one transcribed span of a windows job.
type ResultSpan struct {
	T0    float64 `json:"t0"`
	Words []Word  `json:"words"`
	Track []byte  `json:"track,omitempty"`
}

// JobResult is the decode side's answer, and everything that crosses back.
type JobResult struct {
	ID    string `json:"id"`
	Error string `json:"error,omitempty"`
	// LowDisk says the error is a full spool: the feeds side backs off instead of
	// counting a failure of the episode.
	LowDisk     bool                `json:"low_disk,omitempty"`
	Seconds     float64             `json:"seconds,omitempty"`
	FileSeconds float64             `json:"file_seconds,omitempty"`
	File        *podcastfp.FileInfo `json:"file,omitempty"`
	Track       []byte              `json:"track,omitempty"`
	Words       []Word              `json:"words,omitempty"`
	Spans       []ResultSpan        `json:"spans,omitempty"`
}

func goodTime(x float64) bool {
	return !math.IsNaN(x) && !math.IsInf(x, 0) && x >= 0 && x <= MaxSeconds
}

// plainText is valid UTF-8 with no control character (a newline included).
func plainText(s string) bool {
	if !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

func checkWords(ws []Word) error {
	if len(ws) > MaxWords {
		return fmt.Errorf("%d words, the cap is %d", len(ws), MaxWords)
	}
	for i, w := range ws {
		if len(w.W) > MaxWordBytes || !plainText(w.W) {
			return fmt.Errorf("word %d is too long or not plain text", i)
		}
		if !goodTime(w.Start) || !goodTime(w.End) || w.End < w.Start {
			return fmt.Errorf("word %d has times out of range", i)
		}
	}
	return nil
}

func checkFile(f *podcastfp.FileInfo) error {
	if f == nil {
		return nil
	}
	if f.Bytes < 0 || f.FirstFrameOffset < 0 || f.BitrateKbps < 0 || f.BitrateKbps > 100000 || !goodTime(f.Seconds) {
		return errors.New("file facts out of range")
	}
	return nil
}

// validate bounds a decoded result against the job it answers.
func (r JobResult) validate(job Job) error {
	if r.ID != job.ID {
		return fmt.Errorf("%w (got %q)", ErrResultMismatch, r.ID)
	}
	if len(r.Error) > MaxErrorBytes || !plainText(r.Error) {
		return errors.New("error text too long or not plain text")
	}
	if r.LowDisk && r.Error == "" {
		return errors.New("low_disk without an error")
	}
	if r.Error != "" {
		if len(r.Words) > 0 || len(r.Spans) > 0 || len(r.Track) > 0 {
			return errors.New("an error result carries a transcript")
		}
		return nil
	}
	if !goodTime(r.Seconds) || !goodTime(r.FileSeconds) {
		return errors.New("seconds out of range")
	}
	if len(r.Track) > MaxTrackBytes {
		return errors.New("track over the cap")
	}
	if err := checkFile(r.File); err != nil {
		return err
	}
	switch job.Kind {
	case KindTranscribe:
		if len(r.Spans) > 0 {
			return errors.New("a transcript result with spans")
		}
		return checkWords(r.Words)
	case KindWindows:
		if len(r.Words) > 0 || len(r.Track) > 0 {
			return errors.New("a windows result with a whole-file transcript")
		}
		if len(r.Spans) != len(job.Spans) {
			return fmt.Errorf("%d spans answered, %d asked", len(r.Spans), len(job.Spans))
		}
		total := 0
		for i, sp := range r.Spans {
			if sp.T0 != job.Spans[i].T0 || len(sp.Track) > MaxTrackBytes {
				return fmt.Errorf("span %d is not the span asked", i)
			}
			if err := checkWords(sp.Words); err != nil {
				return fmt.Errorf("span %d: %w", i, err)
			}
			if total += len(sp.Words); total > MaxWords {
				return errors.New("too many words over all spans")
			}
		}
		return nil
	}
	return fmt.Errorf("unknown job kind %q", job.Kind)
}

// ReadResult reads the answer to job. It returns an error satisfying
// os.ErrNotExist while there is none; any other error means the file there
// must not be trusted (and is the caller's to delete).
func ReadResult(d SpoolDirs, job Job) (JobResult, error) {
	if !idRe.MatchString(job.ID) {
		return JobResult{}, fmt.Errorf("job id %q is not an id", job.ID)
	}
	f, err := openRegular(d.ResultPath(job.ID), MaxResultBytes)
	if err != nil {
		return JobResult{}, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, MaxResultBytes+1))
	if err != nil {
		return JobResult{}, err
	}
	if len(raw) > MaxResultBytes {
		return JobResult{}, ErrResultTooBig
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var res JobResult
	if err := dec.Decode(&res); err != nil {
		return JobResult{}, fmt.Errorf("decode result: %w", err)
	}
	if dec.More() {
		return JobResult{}, errors.New("decode result: trailing data")
	}
	if _, err := dec.Token(); err != io.EOF {
		return JobResult{}, errors.New("decode result: trailing data")
	}
	if err := res.validate(job); err != nil {
		return JobResult{}, err
	}
	return res, nil
}

// SweepIn removes everything in in/: the feeds side owns that directory (the
// decode side cannot create, rename or delete there), and it runs one job at a
// time, so whatever is there when a job begins is the leftover of one that ended.
func (d SpoolDirs) SweepIn() int {
	entries, err := os.ReadDir(d.In())
	if err != nil {
		return 0
	}
	n := 0
	for _, e := range entries {
		if os.RemoveAll(filepath.Join(d.In(), e.Name())) == nil {
			n++
		}
	}
	return n
}

// SweepInExcept is SweepIn for a feeds side with several jobs in flight: it
// removes what in/ holds that does not belong to a job keep names.
func (d SpoolDirs) SweepInExcept(keep func(id string) bool) int {
	entries, err := os.ReadDir(d.In())
	if err != nil {
		return 0
	}
	n := 0
	for _, e := range entries {
		name := e.Name()
		if id, _, ok := strings.Cut(name, "."); ok && idRe.MatchString(id) && keep(id) {
			continue
		}
		if os.RemoveAll(filepath.Join(d.In(), name)) == nil {
			n++
		}
	}
	return n
}

// SweepOrphanResults is the decode side's: it owns out/ (the feeds side can
// only read it), so it deletes what nobody awaits, unread: a result, or the
// part of one, whose job file is gone (the feeds side finished or gave up on
// it), and anything that is not a result.
func (d SpoolDirs) SweepOrphanResults() int {
	entries, err := os.ReadDir(d.Out())
	if err != nil {
		return 0
	}
	n := 0
	for _, e := range entries {
		name := e.Name()
		id, ok := strings.CutSuffix(name, ".result.json")
		if !ok {
			id, ok = strings.CutSuffix(name, ".result.json.part")
		}
		if name == "alive" {
			continue // the decode side's heartbeat
		}
		if ok && idRe.MatchString(id) {
			if _, err := os.Lstat(d.JobPath(id)); err == nil {
				continue // its job is still there: the feeds side may be waiting
			}
		}
		if os.RemoveAll(filepath.Join(d.Out(), name)) == nil {
			n++
		}
	}
	return n
}

// AttemptPath is the count of times a decoder started on a job, kept by the
// decode side beside its scratch so that a death (the kernel's out-of-memory
// kill) is counted across restarts.
func (d SpoolDirs) AttemptPath(id string) string { return filepath.Join(d.Work(), id+".attempts") }

func newID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// spoolWriteErr turns "the spool is full or failing" into the back-off error: a
// full spool is never the episode's fault and never the root filesystem's. The
// image is preallocated, so a full one says ENOSPC; a loop device whose backing
// store fails says EIO.
func spoolWriteErr(err error) error {
	if err != nil && (errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EIO)) {
		return fmt.Errorf("%w: the spool is full or failing: %v", ErrLowDisk, err)
	}
	return err
}

// spoolWriteFile writes a file of the spool (a variable so a test can make the
// spool "full").
var spoolWriteFile = os.WriteFile

func writeFileAtomic(path string, data []byte) error {
	tmp := path + ".part"
	if err := spoolWriteFile(tmp, data, 0o640); err != nil {
		os.Remove(tmp)
		return spoolWriteErr(err)
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return spoolWriteErr(err)
	}
	return nil
}

// ---------------------------------------------------------------- feeds side

// SpoolEngine is the feeds process's Engine and WindowEngine: it downloads the
// enclosure itself (through the guarded client), hands it to the decode process
// through the spool and waits for the answer. It starts nothing.
type SpoolEngine struct {
	Dir  SpoolDirs
	HTTP *http.Client
	// clientOnce guards the lazy build of HTTP.
	clientOnce sync.Once
	// Label is the engine's name for the transcript's record.
	Label string
	// MaxMinutes limits the audio transcribed from the start of an episode.
	MaxMinutes int
	// MinFreeBytes is the free space the spool must have before a download
	// starts (0: DefaultSpoolMinFree; negative: no check, for a test).
	MinFreeBytes int64
	FreeBytes    func(dir string) (uint64, error)
	Poll         time.Duration
	JobTimeout   time.Duration
	Logf         func(format string, args ...any)

	mu     sync.Mutex
	active map[string]bool // ids of the jobs in flight, which a sweep leaves alone
}

// DefaultEngineLabel names the engine and model in the transcript's record. The
// feeds side states it; nothing the decode side sends can change it.
const DefaultEngineLabel = "tstt accurate.q8"

func (e *SpoolEngine) logf(f string, a ...any) {
	if e.Logf != nil {
		e.Logf(f, a...)
	}
}

// Engine names the engine and model: the feeds side's own label.
func (e *SpoolEngine) Engine() string {
	if e.Label != "" {
		return e.Label
	}
	return DefaultEngineLabel
}

// client builds the guarded client once: Serve calls the engine from several
// goroutines, and cmd/podcast-feeds leaves HTTP nil.
func (e *SpoolEngine) client() *http.Client {
	e.clientOnce.Do(func() {
		if e.HTTP == nil {
			e.HTTP = SafeClient(30 * time.Minute)
		}
	})
	return e.HTTP
}

// decoderAlive reports whether the decode side's heartbeat is newer than maxAge.
func (e *SpoolEngine) decoderAlive(maxAge time.Duration) bool {
	fi, err := os.Lstat(e.Dir.AlivePath())
	return err == nil && fi.Mode().IsRegular() && time.Since(fi.ModTime()) <= maxAge
}

func (e *SpoolEngine) checkSpace() error {
	min := e.MinFreeBytes
	if min < 0 {
		return nil
	}
	if min == 0 {
		min = DefaultSpoolMinFree
	}
	free := e.FreeBytes
	if free == nil {
		free = freeBytes
	}
	got, err := free(e.Dir.Root)
	if err != nil {
		return fmt.Errorf("read the free space of the spool %s: %w", e.Dir.Root, err)
	}
	if got < uint64(min) {
		return fmt.Errorf("%w: %.1f GiB free in the spool %s, %.1f GiB needed", ErrLowDisk, float64(got)/(1<<30), e.Dir.Root, float64(min)/(1<<30))
	}
	return nil
}

// submit downloads the enclosure into the spool, writes the job and waits for
// its result. The job's files are removed whatever happens.
func (e *SpoolEngine) submit(ctx context.Context, url string, job Job) (JobResult, error) {
	// the feeds side owns in/; what is there and is no job of ours in flight is a leftover
	e.Dir.SweepInExcept(func(id string) bool { e.mu.Lock(); defer e.mu.Unlock(); return e.active[id] })
	if !e.decoderAlive(decoderStartMaxAge) {
		return JobResult{}, fmt.Errorf("%w: no heartbeat in %s", ErrDecoderDown, e.Dir.AlivePath())
	}
	if err := e.checkSpace(); err != nil {
		return JobResult{}, err
	}
	id, err := newID()
	if err != nil {
		return JobResult{}, err
	}
	job.ID = id
	d := e.Dir
	e.mu.Lock()
	if e.active == nil {
		e.active = map[string]bool{}
	}
	e.active[id] = true
	e.mu.Unlock()
	defer func() { e.mu.Lock(); delete(e.active, id); e.mu.Unlock() }()
	// The feeds side removes its own files whatever happens. The result is the
	// decode side's (out/ is not writable from here): removing it is attempted
	// and expected to fail; the decode side's sweep deletes it once the job
	// file is gone.
	defer func() {
		for _, p := range []string{d.AudioPath(id), d.AudioPath(id) + ".part", d.JobPath(id), d.JobPath(id) + ".part"} {
			os.Remove(p)
		}
	}()
	audio := d.AudioPath(id)
	if err := downloadTo(ctx, e.client(), url, audio+".part"); err != nil {
		return JobResult{}, spoolWriteErr(err)
	}
	if head, err := readHead(audio+".part", 512); err == nil && looksLikePlaylist(head) {
		return JobResult{}, errors.New("the download is a playlist, not audio: refused")
	}
	if err := os.Rename(audio+".part", audio); err != nil {
		return JobResult{}, spoolWriteErr(err)
	}
	raw, _ := json.Marshal(job)
	if err := writeFileAtomic(d.JobPath(id), raw); err != nil {
		return JobResult{}, err
	}
	poll, timeout := e.Poll, e.JobTimeout
	if poll <= 0 {
		poll = defaultPoll
	}
	if timeout <= 0 {
		timeout = defaultJobTimeout
	}
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	tick := time.NewTicker(poll)
	defer tick.Stop()
	for {
		res, err := ReadResult(d, job)
		if err == nil {
			if res.LowDisk {
				return JobResult{}, fmt.Errorf("%w: the decoder found the spool full: %s", ErrLowDisk, res.Error)
			}
			return res, nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			// whatever is there is not to be trusted (the feeds side cannot delete it: the decode side owns out/ and sweeps it); the episode fails
			return JobResult{}, fmt.Errorf("the decode result was refused: %w", err)
		}
		if !e.decoderAlive(decoderRunMaxAge) {
			return JobResult{}, fmt.Errorf("%w: the heartbeat stopped while a job waited", ErrDecoderDown)
		}
		select {
		case <-ctx.Done():
			return JobResult{}, ctx.Err()
		case <-deadline.C:
			return JobResult{}, fmt.Errorf("the decoder did not answer within %s", timeout)
		case <-tick.C:
		}
	}
}

// Transcribe is Engine: download, hand over, wait, make segments.
func (e *SpoolEngine) Transcribe(ctx context.Context, enclosureURL string) (Result, error) {
	before := ProbeLength(ctx, e.client(), enclosureURL)
	res, err := e.submit(ctx, enclosureURL, Job{Kind: KindTranscribe, MaxMinutes: e.MaxMinutes})
	if err != nil {
		return Result{}, err
	}
	if res.Error != "" {
		return Result{}, fmt.Errorf("decode: %s", res.Error)
	}
	out := Result{Segments: Segments(res.Words), Words: res.Words, Seconds: res.Seconds, FileSeconds: res.FileSeconds, Track: res.Track}
	if res.File != nil {
		out.File = *res.File
	}
	out.File.Seconds = res.FileSeconds
	if after := ProbeLength(ctx, e.client(), enclosureURL); before > 0 && after > 0 {
		stable := before == after
		out.StableFile = &stable
	}
	return out, nil
}

// Windows is WindowEngine.
func (e *SpoolEngine) Windows(ctx context.Context, enclosureURL string, spans []Span) (podcastfp.FileInfo, []SpanAudio, error) {
	if len(spans) > MaxSpans {
		return podcastfp.FileInfo{}, nil, fmt.Errorf("%d spans asked, the cap is %d", len(spans), MaxSpans)
	}
	res, err := e.submit(ctx, enclosureURL, Job{Kind: KindWindows, Spans: spans})
	if err != nil {
		return podcastfp.FileInfo{}, nil, err
	}
	if res.Error != "" {
		return podcastfp.FileInfo{}, nil, fmt.Errorf("decode: %s", res.Error)
	}
	var file podcastfp.FileInfo
	if res.File != nil {
		file = *res.File
	}
	file.Seconds = res.FileSeconds
	out := make([]SpanAudio, len(res.Spans))
	for i, sp := range res.Spans {
		out[i] = SpanAudio{T0: sp.T0, Words: sp.Words, Track: sp.Track}
	}
	return file, out, nil
}

// ---------------------------------------------------------------- decode side

// SpoolDecoder is the decode process's loop: it takes jobs from in/, decodes
// them with T (the only place a decoder is started) and writes results to out/.
type SpoolDecoder struct {
	Dir        SpoolDirs
	T          *Transcriber
	Poll       time.Duration
	JobTimeout time.Duration
	Logf       func(format string, args ...any)
	// ReserveBytes is the size of the reserve file (0: none). Freed when a write
	// fails for lack of space, so the result can always be written.
	ReserveBytes int64
	// Workers is how many jobs are decoded at once (0 or 1: one at a time).
	// Each job runs its decoders on one thread; the jobs are the parallelism.
	Workers int

	mu      sync.Mutex      // guards running and refused
	running map[string]bool // jobs being decoded now
	refused map[string]bool // jobs already logged as refused (one line each)
	slots   chan struct{}
	wake    chan struct{}
	reserve sync.Mutex // one reserve file, however many jobs end together
}

func (b *SpoolDecoder) init() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.slots == nil {
		n := b.Workers
		if n < 1 {
			n = 1
		}
		b.slots = make(chan struct{}, n)
		b.wake = make(chan struct{}, 1)
		b.running = map[string]bool{}
	}
}

// ensureReserve makes the reserve file (best effort).
func (b *SpoolDecoder) ensureReserve() {
	if b.ReserveBytes <= 0 {
		return
	}
	b.reserve.Lock()
	defer b.reserve.Unlock()
	if fi, err := os.Lstat(b.Dir.ReservePath()); err == nil && fi.Size() == b.ReserveBytes {
		return
	}
	_ = spoolWriteFile(b.Dir.ReservePath(), make([]byte, b.ReserveBytes), 0o600)
}

// writeResult writes the result; when the spool is full it frees the reserve
// and tries once more.
func (b *SpoolDecoder) writeResult(id string, raw []byte) error {
	err := writeFileAtomic(b.Dir.ResultPath(id), raw)
	if err != nil && errors.Is(err, ErrLowDisk) {
		b.reserve.Lock()
		os.Remove(b.Dir.ReservePath())
		b.reserve.Unlock()
		err = writeFileAtomic(b.Dir.ResultPath(id), raw)
	}
	return err
}

// lowDisk reports whether a decode failure was the spool filling up.
func (b *SpoolDecoder) lowDisk(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, syscall.ENOSPC) || strings.Contains(err.Error(), "No space left on device") {
		return true
	}
	free, ferr := freeBytes(b.Dir.Root)
	return ferr == nil && free < 8<<20
}

func (b *SpoolDecoder) beat() {
	_ = os.WriteFile(b.Dir.AlivePath()+".part", []byte("1"), 0o640)
	_ = os.Rename(b.Dir.AlivePath()+".part", b.Dir.AlivePath())
}

func (b *SpoolDecoder) logf(f string, a ...any) {
	if b.Logf != nil {
		b.Logf(f, a...)
	}
}

func readJob(d SpoolDirs, id string) (Job, error) {
	f, err := openRegular(d.JobPath(id), MaxJobBytes)
	if err != nil {
		return Job{}, fmt.Errorf("job file: %w", err)
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, MaxJobBytes+1))
	if err != nil || len(raw) > MaxJobBytes {
		return Job{}, errors.New("job file unreadable or too big")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var job Job
	if err := dec.Decode(&job); err != nil {
		return Job{}, err
	}
	if job.ID != id || (job.Kind != KindTranscribe && job.Kind != KindWindows) || job.MaxMinutes < 0 || job.MaxMinutes > 24*60 || len(job.Spans) > MaxSpans {
		return Job{}, errors.New("job fields out of range")
	}
	if job.Kind == KindTranscribe && len(job.Spans) > 0 {
		return Job{}, errors.New("a transcribe job with spans")
	}
	for _, sp := range job.Spans {
		if !goodTime(sp.T0) || !goodTime(sp.T1) || sp.T1 < sp.T0 {
			return Job{}, errors.New("span out of range")
		}
	}
	return job, nil
}

func clipText(s string) string {
	if len(s) > MaxErrorBytes {
		s = s[:MaxErrorBytes]
	}
	return strings.ToValidUTF8(s, "?")
}

// MaxDecodeAttempts is how many times a decoder may start on one job. The
// count is kept in the spool (a death leaves it), so a job that kills the
// decoder (the kernel's out-of-memory kill at the unit's ceiling) is answered
// with an error after this many, not retried every restart for hours.
const MaxDecodeAttempts = 2

func readAttempts(path string) int {
	f, err := openRegular(path, 16)
	if err != nil {
		return 0
	}
	defer f.Close()
	raw, _ := io.ReadAll(io.LimitReader(f, 16))
	n := 0
	for _, c := range strings.TrimSpace(string(raw)) {
		if c < '0' || c > '9' {
			return MaxDecodeAttempts // not a count: treated as the worst
		}
		n = n*10 + int(c-'0')
		if n > 1000 {
			return MaxDecodeAttempts
		}
	}
	return n
}

// RunOnce answers every job in in/, oldest first, up to Workers at a time, and
// returns how many it answered once they are all done. The decode side cannot
// write in in/ (the feeds side owns it), so it never removes the audio or the
// job: it writes the result, and the feeds side removes its files when it has
// read it.
func (b *SpoolDecoder) RunOnce(ctx context.Context) (int, error) {
	var wg sync.WaitGroup
	n, err := b.launch(ctx, &wg, true)
	wg.Wait()
	return n, err
}

// launch looks at in/ once and starts a goroutine for each job that has no
// answer and is not already running, oldest first. With block it waits for a
// free slot; without it stops at the first job that has none. It returns how
// many it started.
func (b *SpoolDecoder) launch(ctx context.Context, wg *sync.WaitGroup, block bool) (int, error) {
	b.init()
	b.Dir.SweepOrphanResults()
	entries, err := os.ReadDir(b.Dir.In())
	if err != nil {
		return 0, err
	}
	// attempt counts of jobs that are gone
	if ws, err := os.ReadDir(b.Dir.Work()); err == nil {
		for _, w := range ws {
			if id, ok := strings.CutSuffix(w.Name(), ".attempts"); ok && idRe.MatchString(id) {
				if _, err := os.Lstat(b.Dir.JobPath(id)); err != nil {
					os.Remove(filepath.Join(b.Dir.Work(), w.Name()))
				}
			}
		}
	}
	type cand struct {
		id string
		at time.Time
	}
	var cands []cand
	for _, e := range entries {
		name := e.Name()
		id, ok := strings.CutSuffix(name, ".job.json")
		if !ok || !idRe.MatchString(id) {
			continue // not a job: left alone
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		cands = append(cands, cand{id, info.ModTime()})
	}
	sort.Slice(cands, func(i, j int) bool { return cands[i].at.Before(cands[j].at) })
	started := 0
	for _, c := range cands {
		if ctx.Err() != nil {
			break
		}
		b.mu.Lock()
		busy := b.running[c.id]
		b.mu.Unlock()
		if busy {
			continue
		}
		if _, err := os.Lstat(b.Dir.ResultPath(c.id)); err == nil {
			continue // answered; the feeds side collects it
		}
		job, err := readJob(b.Dir, c.id)
		if err != nil {
			// not removable from here; it is answered with an error so the feeds side stops waiting
			b.mu.Lock()
			seen := b.refused[c.id]
			if b.refused == nil {
				b.refused = map[string]bool{}
			}
			b.refused[c.id] = true
			b.mu.Unlock()
			if !seen {
				b.logf("podcast-decode: job %s refused: %v", c.id, err)
				// it cannot be removed from here (in/ is the feeds user's): it is answered,
				// so the feeds side fails the episode now and not at its timeout
				raw, _ := json.Marshal(JobResult{ID: c.id, Error: clipText("the job was refused: " + err.Error())})
				_ = b.writeResult(c.id, raw)
			}
			continue
		}
		if block {
			select {
			case b.slots <- struct{}{}:
			case <-ctx.Done():
				return started, nil
			}
		} else {
			select {
			case b.slots <- struct{}{}:
			default:
				return started, nil
			}
		}
		b.mu.Lock()
		b.running[job.ID] = true
		b.mu.Unlock()
		started++
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() {
				b.mu.Lock()
				delete(b.running, job.ID)
				b.mu.Unlock()
				<-b.slots
				select {
				case b.wake <- struct{}{}:
				default:
				}
			}()
			b.answer(ctx, job)
		}()
	}
	return started, nil
}

// answer decodes one job and writes its result.
func (b *SpoolDecoder) answer(ctx context.Context, job Job) {
	var res JobResult
	attempts := readAttempts(b.Dir.AttemptPath(job.ID))
	if attempts >= MaxDecodeAttempts {
		res = JobResult{ID: job.ID, Error: fmt.Sprintf("the decoder died on this job %d times; not run again", attempts)}
	} else {
		_ = os.WriteFile(b.Dir.AttemptPath(job.ID), []byte(fmt.Sprint(attempts+1)), 0o640)
		res = b.run(ctx, job)
		if ctx.Err() != nil {
			os.Remove(b.Dir.AttemptPath(job.ID)) // a stop is not a death
			os.RemoveAll(filepath.Join(b.Dir.Work(), job.ID))
			return // no answer: the feeds side times out or is restarted
		}
	}
	raw, _ := json.Marshal(res)
	if len(raw) > MaxResultBytes {
		raw, _ = json.Marshal(JobResult{ID: job.ID, Error: "the result is over the size cap"})
	}
	if err := b.writeResult(job.ID, raw); err != nil {
		b.logf("podcast-decode: result of %s not written: %v", job.ID, err)
	}
	os.Remove(b.Dir.AttemptPath(job.ID))
	os.RemoveAll(filepath.Join(b.Dir.Work(), job.ID))
	b.ensureReserve()
}

func (b *SpoolDecoder) run(ctx context.Context, job Job) JobResult {
	fail := func(err error) JobResult {
		return JobResult{ID: job.ID, Error: clipText(err.Error()), LowDisk: b.lowDisk(err)}
	}
	audio := b.Dir.AudioPath(job.ID)
	if fi, err := os.Lstat(audio); err != nil || !fi.Mode().IsRegular() {
		return fail(errors.New("the audio file is missing"))
	}
	timeout := b.JobTimeout
	if timeout <= 0 {
		timeout = 2 * time.Hour
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	work := filepath.Join(b.Dir.Work(), job.ID)
	if err := os.MkdirAll(work, 0o700); err != nil {
		return fail(err)
	}
	t := *b.T
	if job.MaxMinutes > 0 {
		t.MaxMinutes = job.MaxMinutes
	}
	switch job.Kind {
	case KindTranscribe:
		r, err := t.DecodeFile(ctx, audio, work)
		if err != nil {
			return fail(err)
		}
		file := r.File
		return JobResult{ID: job.ID, Seconds: r.Seconds, FileSeconds: r.FileSeconds, File: &file, Track: r.Track, Words: r.Words}
	default:
		file, spans, err := t.CutSpans(ctx, audio, work, job.Spans)
		if err != nil {
			return fail(err)
		}
		out := JobResult{ID: job.ID, FileSeconds: file.Seconds, File: &file}
		for _, sp := range spans {
			out.Spans = append(out.Spans, ResultSpan{T0: sp.T0, Words: sp.Words, Track: sp.Track})
		}
		return out
	}
}

// Serve answers jobs until ctx ends. It sweeps its scratch first (the attempt
// counts stay: they are how a death is remembered).
func (b *SpoolDecoder) Serve(ctx context.Context) error {
	if err := b.Dir.Ensure(); err != nil {
		return err
	}
	if entries, err := os.ReadDir(b.Dir.Work()); err == nil {
		for _, e := range entries {
			if strings.HasSuffix(e.Name(), ".attempts") || e.Name() == ".reserve" {
				continue
			}
			os.RemoveAll(filepath.Join(b.Dir.Work(), e.Name()))
		}
	}
	poll := b.Poll
	if poll <= 0 {
		poll = 5 * time.Second
	}
	b.ensureReserve()
	// the heartbeat ticks on its own, also while a job runs for minutes
	b.beat()
	go func() {
		t := time.NewTicker(poll)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				b.beat()
			}
		}
	}()
	b.init()
	var wg sync.WaitGroup
	defer wg.Wait()
	for ctx.Err() == nil {
		if _, err := b.launch(ctx, &wg, false); err != nil {
			b.logf("podcast-decode: %v", err)
		}
		t := time.NewTimer(poll)
		select {
		case <-ctx.Done():
		case <-b.wake: // a job ended: a waiting one may start now
		case <-t.C:
		}
		t.Stop()
	}
	return ctx.Err()
}
