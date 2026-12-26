package podcastworker

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/podcastfp"
)

const (
	feedFetchDeadline = 60 * time.Second
	userAgent         = "choir-podcast-worker/1"
	// maxDownload bounds one enclosure; a news episode is tens of MB.
	maxDownload = 600 << 20
	// wavBytesPerSecond is 16 kHz, mono, 16-bit.
	wavBytesPerSecond = 32000.0
)

// FeedFetchCond carries optional HTTP conditional GET validators for a feed.
type FeedFetchCond struct {
	ETag         string
	LastModified string
}

// FeedFetchResult is the answer of FetchFeedConditional.
type FeedFetchResult struct {
	Episodes     []Episode
	Meta         FeedChannelMeta
	SyntheticAI  bool
	AIReason     string
	NotModified  bool
	ETag         string
	LastModified string
}

// FetchFeedConditional downloads and parses one feed using optional HTTP
// conditional GET headers (If-None-Match / If-Modified-Since). On HTTP 304 it
// returns NotModified: true and preserves the prior validators when the server
// omits them from the 304 response.
func FetchFeedConditional(ctx context.Context, client *http.Client, feedURL, show string, cond FeedFetchCond) (FeedFetchResult, error) {
	// One slow feed cannot hold the poll: each fetch has its own deadline.
	ctx, cancel := context.WithTimeout(ctx, feedFetchDeadline)
	defer cancel()
	u, err := url.Parse(feedURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return FeedFetchResult{}, fmt.Errorf("feed %q is not an http(s) URL", feedURL)
	}
	if hit, reason := isBlockedAIFeedURL(feedURL); hit {
		return FeedFetchResult{SyntheticAI: true, AIReason: reason}, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, feedURL, nil)
	if err != nil {
		return FeedFetchResult{}, err
	}
	req.Header.Set("User-Agent", userAgent)
	if v := strings.TrimSpace(cond.ETag); v != "" {
		req.Header.Set("If-None-Match", v)
	}
	if v := strings.TrimSpace(cond.LastModified); v != "" {
		req.Header.Set("If-Modified-Since", v)
	}
	resp, err := refusingBlockedRedirects(client).Do(req)
	if err != nil {
		var aiErr *SyntheticAIPodcastError
		if errors.As(err, &aiErr) {
			return FeedFetchResult{SyntheticAI: true, AIReason: aiErr.Reason}, nil
		}
		return FeedFetchResult{}, fmt.Errorf("fetch feed %s: %w", feedURL, err)
	}
	defer resp.Body.Close()
	etag := strings.TrimSpace(resp.Header.Get("ETag"))
	lastMod := strings.TrimSpace(resp.Header.Get("Last-Modified"))
	if resp.StatusCode == http.StatusNotModified {
		if etag == "" {
			etag = strings.TrimSpace(cond.ETag)
		}
		if lastMod == "" {
			lastMod = strings.TrimSpace(cond.LastModified)
		}
		return FeedFetchResult{NotModified: true, ETag: etag, LastModified: lastMod}, nil
	}
	if resp.StatusCode != http.StatusOK {
		return FeedFetchResult{}, fmt.Errorf("fetch feed %s: status %d", feedURL, resp.StatusCode)
	}
	eps, meta, err := ParseFeedWithMeta(feedURL, resp.Body, show)
	if err != nil {
		return FeedFetchResult{}, err
	}
	if hit, reason := DetectSyntheticAIPodcast(feedURL, meta); hit {
		return FeedFetchResult{Meta: meta, SyntheticAI: true, AIReason: reason, ETag: etag, LastModified: lastMod}, nil
	}
	return FeedFetchResult{Episodes: eps, Meta: meta, ETag: etag, LastModified: lastMod}, nil
}

// refusingBlockedRedirects is a copy of client that stops, before dialing, a
// redirect into a blocked AI network, and otherwise keeps client's own policy.
func refusingBlockedRedirects(client *http.Client) *http.Client {
	out, prev := *client, client.CheckRedirect
	out.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if hit, reason := isBlockedAIFeedURL(req.URL.String()); hit {
			return &SyntheticAIPodcastError{FeedURL: req.URL.String(), Reason: "redirect_" + reason}
		}
		if prev != nil {
			return prev(req, via)
		}
		if len(via) >= 10 {
			return errors.New("stopped after 10 redirects")
		}
		return nil
	}
	return &out
}

// FetchFeed downloads and parses one feed.
func FetchFeed(ctx context.Context, client *http.Client, feedURL, show string) ([]Episode, error) {
	res, err := FetchFeedConditional(ctx, client, feedURL, show, FeedFetchCond{})
	if err != nil {
		return nil, err
	}
	if res.SyntheticAI {
		return nil, &SyntheticAIPodcastError{FeedURL: feedURL, Reason: res.AIReason}
	}
	return res.Episodes, nil
}

// DefaultMinFreeBytes is the free space the worker insists on before it starts
// a download: 15 GiB. The worker runs on a shared host; a manner, not a limit
// on model calls. The downloaded audio is deleted as soon as the episode's
// transcription ends, whatever its outcome.
const DefaultMinFreeBytes = 15 << 30

// DefaultWorkDirMaxBytes bounds what the worker's own episode directories may
// hold: one episode's download and WAV are tens to hundreds of MB, so 2 GiB is
// several episodes' worth, and only a crash can leave more than one behind.
const DefaultWorkDirMaxBytes = 2 << 30

// ErrLowDisk is the refusal to start a download for lack of free space.
var ErrLowDisk = errors.New("not enough free disk space to start a download")

// Transcriber turns an enclosure URL into timed segments with ffmpeg and
// tstt's CLI (docs/reference/tstt.md). Every tstt call runs on ONE thread: the
// decode process runs several episodes at once instead (SpoolDecoder.Workers).
type Transcriber struct {
	FFmpeg, TSTT, Model string
	WorkDir             string
	// MaxMinutes limits the audio transcribed from the start of an episode;
	// 0 means all of it. tstt's one-hour limit is not a reason for it: longer
	// audio is cut into pieces (split.go). What bounds it is the spool.
	MaxMinutes int
	HTTP       *http.Client
	// MinFreeBytes is the free space the filesystem of WorkDir must have before
	// a download starts (0 means DefaultMinFreeBytes; a negative value turns the
	// check off for a test). FreeBytes reads it; a test replaces it.
	MinFreeBytes int64
	FreeBytes    func(dir string) (uint64, error)
	// WorkDirMaxBytes is the most the worker's own episode directories in
	// WorkDir may hold before a download is refused (0 means
	// DefaultWorkDirMaxBytes; negative turns the check off).
	WorkDirMaxBytes int64
}

func (t *Transcriber) workDir() string {
	if t.WorkDir != "" {
		return t.WorkDir
	}
	return os.TempDir()
}

// SweepWorkDir removes the episode directories a crashed or killed run left
// in the work directory. They are the worker's own scratch and nothing else.
func (t *Transcriber) SweepWorkDir() (removed int, err error) {
	entries, err := os.ReadDir(t.workDir())
	if err != nil {
		return 0, err
	}
	for _, e := range entries {
		if e.IsDir() && strings.HasPrefix(e.Name(), "episode-") {
			if rerr := os.RemoveAll(filepath.Join(t.workDir(), e.Name())); rerr == nil {
				removed++
			} else if err == nil {
				err = rerr
			}
		}
	}
	return removed, err
}

// ownedBytes is the size of the worker's own episode directories.
func (t *Transcriber) ownedBytes() int64 {
	entries, err := os.ReadDir(t.workDir())
	if err != nil {
		return 0
	}
	var total int64
	for _, e := range entries {
		if !e.IsDir() || !strings.HasPrefix(e.Name(), "episode-") {
			continue
		}
		_ = filepath.Walk(filepath.Join(t.workDir(), e.Name()), func(_ string, info os.FileInfo, err error) error {
			if err == nil && info.Mode().IsRegular() {
				total += info.Size()
			}
			return nil
		})
	}
	return total
}

// DescribeFreeSpace is a log line about the filesystem holding dir.
func DescribeFreeSpace(dir string) string {
	if dir == "" {
		dir = os.TempDir()
	}
	free, err := freeBytes(dir)
	if err != nil {
		return fmt.Sprintf("free space of %s unknown: %v", dir, err)
	}
	return fmt.Sprintf("free space of %s: %.1f GiB", dir, float64(free)/(1<<30))
}

// httpClient is the guarded client every outside fetch goes through, unless a
// test supplies one.
func (t *Transcriber) httpClient() *http.Client {
	if t.HTTP != nil {
		return t.HTTP
	}
	t.HTTP = SafeClient(30 * time.Minute)
	return t.HTTP
}

// checkDisk refuses when the work directory's filesystem is short of space.
func (t *Transcriber) checkDisk() error {
	dir := t.workDir()
	if limit := t.WorkDirMaxBytes; limit >= 0 {
		if limit == 0 {
			limit = DefaultWorkDirMaxBytes
		}
		if held := t.ownedBytes(); held >= limit {
			return fmt.Errorf("%w: the work directory %s holds %.1f GiB of its own episodes, the bound is %.1f GiB", ErrLowDisk, dir, float64(held)/(1<<30), float64(limit)/(1<<30))
		}
	}
	min := t.MinFreeBytes
	if min < 0 {
		return nil
	}
	if min == 0 {
		min = DefaultMinFreeBytes
	}
	free := t.FreeBytes
	if free == nil {
		free = freeBytes
	}
	got, err := free(dir)
	if err != nil {
		return fmt.Errorf("read the free space of %s: %w", dir, err)
	}
	if got < uint64(min) {
		return fmt.Errorf("%w: %.1f GiB free in %s, %.1f GiB needed", ErrLowDisk, float64(got)/(1<<30), dir, float64(min)/(1<<30))
	}
	return nil
}

// Engine names the engine and model for the transcript's record.
func (t *Transcriber) Engine() string {
	base := strings.TrimSuffix(filepath.Base(t.Model), filepath.Ext(t.Model))
	return "tstt " + base
}

// Result is a transcription: the segments, the seconds of audio transcribed
// and the length in seconds of the whole file as downloaded (0 when unknown).
type Result struct {
	Segments    []Segment
	Seconds     float64
	FileSeconds float64
	// StableFile is whether the publisher served the same file (the same
	// byte length) when the download began and again when the transcription
	// ended, minutes later: nil when either probe failed. A publisher that
	// stitches ads in answers differently each time, and a clip of such a
	// file may not line up on the listener's copy.
	StableFile *bool
	// Words are the recognised words the Segments were made of (the decode
	// process hands them to the feeds process, which makes the segments itself).
	Words []Word `json:"-"`
	// Track is the clip fingerprint frame track of the audio transcribed (frame
	// 0 at 0 s; docs/reference/PODCAST-CLIP-FINGERPRINT.md), and File what is
	// known of the downloaded file. A clip cut from this transcript is
	// fingerprinted from them, with no second download, so the fingerprint is
	// of the very file the clip's seconds are in. Nil when the WAV could not be read.
	Track []byte
	File  podcastfp.FileInfo
}

// Transcribe downloads the enclosure, converts it to 16 kHz mono and runs
// the model.
func (t *Transcriber) Transcribe(ctx context.Context, enclosureURL string) (Result, error) {
	if err := t.checkDisk(); err != nil {
		return Result{}, err
	}
	dir, err := os.MkdirTemp(t.WorkDir, "episode-")
	if err != nil {
		return Result{}, err
	}
	defer os.RemoveAll(dir)
	src := filepath.Join(dir, "in.audio")
	client := t.httpClient()
	before := ProbeLength(ctx, client, enclosureURL)
	if err := t.download(ctx, enclosureURL, src); err != nil {
		return Result{}, err
	}
	if head, err := readHead(src, 512); err == nil && looksLikePlaylist(head) {
		return Result{}, errors.New("the download is a playlist, not audio: refused")
	}
	res, err := t.DecodeFile(ctx, src, dir)
	if err != nil {
		return Result{}, err
	}
	if after := ProbeLength(ctx, client, enclosureURL); before > 0 && after > 0 {
		stable := before == after
		res.StableFile = &stable
	}
	return res, nil
}

// DecodeFile is the decoder half of Transcribe: the downloaded file src (kept
// or removed by the caller) is read for its length, converted to 16 kHz mono
// in dir and run through the model. It starts decoders, so only a process that
// is meant to (cmd/podcast-decode, cmd/podcast-worker) can call it to effect.
func (t *Transcriber) DecodeFile(ctx context.Context, src, dir string) (Result, error) {
	// The length of the file as downloaded: an ad-stitched episode differs
	// from its feed's duration and from the next download, and a clip is valid
	// only for this file, so the phone checks its own length against this one.
	fileSeconds := probeSeconds(ctx, t.FFmpeg, src)
	file, _ := podcastfp.AnalyzeMP3(src)
	file.Seconds = fileSeconds
	wav := filepath.Join(dir, "in.wav")
	args := []string{"-nostdin", "-hide_banner", "-loglevel", "error", "-y", "-protocol_whitelist", "file", "-i", src}
	if t.MaxMinutes > 0 {
		args = append(args, "-t", fmt.Sprint(t.MaxMinutes*60))
	}
	args = append(args, "-ar", "16000", "-ac", "1", "-c:a", "pcm_s16le", wav)
	if so, se, err := runDecoder(ctx, t.FFmpeg, args...); err != nil {
		return Result{}, fmt.Errorf("ffmpeg: %v: %s", err, tail(append(so, se...)))
	}
	_ = os.Remove(src)
	info, err := os.Stat(wav)
	if err != nil {
		return Result{}, err
	}
	seconds := float64(info.Size()-44) / wavBytesPerSecond
	track := wavTrack(wav)
	words, err := t.transcribeWAV(ctx, wav, dir)
	if err != nil {
		return Result{}, err
	}
	return Result{Segments: Segments(words), Words: words, Seconds: seconds, FileSeconds: fileSeconds, Track: track, File: file}, nil
}

// wavTrack is the fingerprint frame track of a 16 kHz mono WAV; nil if it
// cannot be read (the clip is then written without a fingerprint).
func wavTrack(wav string) []byte {
	f, err := os.Open(wav)
	if err != nil {
		return nil
	}
	defer f.Close()
	track, err := podcastfp.TrackFromWAV(bufio.NewReaderSize(f, 1<<20))
	if err != nil {
		return nil
	}
	return track
}

// transcribeWAV runs tstt over the 16 kHz mono WAV and returns the words on
// its clock. Audio that fits one piece is one call; longer audio is cut at
// quiet places, run piece by piece (one at a time, each on one thread) and
// stitched (split.go). A file that is not a WAV this code can walk is given to
// tstt whole, which refuses it when it is over tstt's limit.
func (t *Transcriber) transcribeWAV(ctx context.Context, wav, dir string) ([]Word, error) {
	w, err := openWAV(wav)
	if err != nil || w.seconds() <= MaxPieceSeconds {
		out, err := t.runTSTT(ctx, wav)
		if err != nil {
			return nil, err
		}
		if len(out.Words) == 0 {
			return nil, errors.New("tstt output has no words")
		}
		return out.Words, nil
	}
	energy, err := w.frameEnergies()
	if err != nil {
		return nil, fmt.Errorf("read the audio: %w", err)
	}
	pieces := planPieces(energy, w.seconds())
	energy = nil
	words := make([][]Word, len(pieces))
	pw := filepath.Join(dir, "piece.wav")
	for i, p := range pieces {
		from := int64(math.Round(p.Start * wavSampleRate))
		to := int64(math.Round(p.End * wavSampleRate))
		if to > w.samples {
			to = w.samples
		}
		if err := w.writePiece(pw, from, to-from); err != nil {
			return nil, fmt.Errorf("cut piece %d of %d: %w", i+1, len(pieces), err)
		}
		out, err := t.runTSTT(ctx, pw)
		os.Remove(pw)
		if err != nil {
			return nil, fmt.Errorf("piece %d of %d: %w", i+1, len(pieces), err)
		}
		words[i] = out.Words
	}
	all := stitchWords(pieces, words)
	if len(all) == 0 {
		return nil, errors.New("tstt output has no words")
	}
	return all, nil
}

// runTSTT is one tstt call: one thread, tstt's own 20 s chunking, words as JSON.
func (t *Transcriber) runTSTT(ctx context.Context, wav string) (*DecoderOutput, error) {
	stdout, stderr, err := runDecoder(ctx, t.TSTT, "-m", t.Model, "--chunk", "--json", "-t", "1", wav)
	if err != nil {
		return nil, fmt.Errorf("tstt: %v: %s", err, tail(stderr))
	}
	return ParseDecoderOutput(stdout)
}

func (t *Transcriber) download(ctx context.Context, rawURL, dst string) error {
	return downloadTo(ctx, t.httpClient(), rawURL, dst)
}

// DownloadStatusError is an enclosure download refused with an HTTP status.
// The status code survives wrapping so the repair pass can report a permanent
// 404 or 410 as gone rather than as a generic failure.
type DownloadStatusError struct {
	StatusCode int
}

func (e *DownloadStatusError) Error() string {
	return fmt.Sprintf("download: status %d", e.StatusCode)
}

// downloadStatus extracts the HTTP status from a DownloadStatusError, if any.
func downloadStatus(err error) (int, bool) {
	var de *DownloadStatusError
	if errors.As(err, &de) {
		return de.StatusCode, true
	}
	return 0, false
}

// downloadTo fetches an enclosure through the guarded client, at most
// maxDownload bytes, into dst.
func downloadTo(ctx context.Context, client *http.Client, rawURL, dst string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("download: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return &DownloadStatusError{StatusCode: resp.StatusCode}
	}
	f, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer f.Close()
	n, err := io.Copy(f, io.LimitReader(resp.Body, maxDownload+1))
	if err != nil {
		return fmt.Errorf("download: %w", err)
	}
	if n > maxDownload {
		return fmt.Errorf("download: over %d bytes", maxDownload)
	}
	return nil
}

// ProbeLength asks for one byte of the enclosure, following redirects, and
// returns the file's total length from Content-Range (or Content-Length when
// the server ignored the range). 0 means unknown.
func ProbeLength(ctx context.Context, client *http.Client, rawURL string) int64 {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return 0
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Range", "bytes=0-0")
	resp, err := client.Do(req)
	if err != nil {
		return 0
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<10))
	if resp.StatusCode == http.StatusPartialContent {
		if _, total, ok := strings.Cut(resp.Header.Get("Content-Range"), "/"); ok {
			if n, err := strconv.ParseInt(strings.TrimSpace(total), 10, 64); err == nil && n > 0 {
				return n
			}
		}
		return 0
	}
	if resp.StatusCode == http.StatusOK && resp.ContentLength > 0 {
		return resp.ContentLength
	}
	return 0
}

var durationRe = regexp.MustCompile(`Duration: (\d+):(\d+):(\d+(?:\.\d+)?)`)

// probeSeconds reads a file's duration from `ffmpeg -i`, which prints it on
// stderr and exits with an error for lack of an output. 0 means unknown.
func probeSeconds(ctx context.Context, ffmpeg, path string) float64 {
	so, se, _ := runDecoder(ctx, ffmpeg, "-nostdin", "-hide_banner", "-protocol_whitelist", "file", "-i", path)
	out := append(so, se...)
	m := durationRe.FindSubmatch(out)
	if m == nil {
		return 0
	}
	h, _ := strconv.ParseFloat(string(m[1]), 64)
	mi, _ := strconv.ParseFloat(string(m[2]), 64)
	sec, _ := strconv.ParseFloat(string(m[3]), 64)
	return h*3600 + mi*60 + sec
}

func readHead(path string, n int) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	buf := make([]byte, n)
	m, err := io.ReadFull(f, buf)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return nil, err
	}
	return buf[:m], nil
}

func tail(b []byte) string {
	s := strings.TrimSpace(string(b))
	if len(s) > 400 {
		s = s[len(s)-400:]
	}
	return s
}
