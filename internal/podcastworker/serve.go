package podcastworker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// The long-running mode (docs/design/podcast-clips-2026-11-15.md section 3.1):
// poll the platform for episodes that need a transcript, transcribe ONE at a
// time, post it, and sleep with a backoff when there is nothing to do.
//
// Restarting is safe by construction: the platform's episode list is the
// queue, and an episode leaves it only when its transcript is stored, so a
// kill mid-episode leaves the episode pending and the next start does it
// again. No claim is held server side (one worker per fleet tonight); a
// second worker would at worst repeat an episode, because the transcript put
// replaces. A failing episode is skipped for a growing time, in memory, so one
// bad enclosure cannot hold the queue.

// Backend is what the loop needs of the platform.
type Backend interface {
	PendingEpisodes(ctx context.Context, since time.Time, limit int) ([]PendingEpisode, error)
	PutTranscript(ctx context.Context, episodeID, engine string, r Result) error
}

// Engine transcribes one enclosure.
type Engine interface {
	Transcribe(ctx context.Context, enclosureURL string) (Result, error)
	Engine() string
}

// ServeConfig is the loop's tuning. Zero values take the defaults.
type ServeConfig struct {
	Since       time.Duration // how far back episodes are transcribed (default 72 h)
	ListLimit   int           // episodes asked for each poll (default 40)
	MinIdle     time.Duration // first idle sleep (default 30 s)
	MaxIdle     time.Duration // longest idle sleep (default 10 min)
	FailBackoff time.Duration // first skip of a failing episode (default 15 min)
	MaxFailSkip time.Duration // longest skip (default 6 h)
	Intake      func(ctx context.Context) error
	IntakeEvery time.Duration // how often Intake runs (default 30 min); 0 with Intake nil is never
	ReportEvery time.Duration // the volume line (default 1 h)
	// Match runs the automatic clip matcher (no model call). It runs when the
	// queue of episodes is drained after a transcript was stored, and at least
	// every MatchEvery (default 30 min) so stories new to the front are seen.
	Match      func(ctx context.Context) error
	MatchEvery time.Duration
	// Stored runs after an episode's transcript is stored (the worker keeps the
	// episode's fingerprint track there).
	Stored func(ep PendingEpisode, res Result)
	// Repair runs the fingerprint repair pass, only when the queue of episodes
	// is drained (it downloads and transcribes, and must not delay transcripts),
	// at most every RepairEvery (default 30 min).
	Repair      func(ctx context.Context) error
	RepairEvery time.Duration
	// KillMarkerPath, when set, is a file written while an episode is being
	// worked on and removed when the attempt ends by any orderly route (a
	// result, an error, a graceful stop). One found at start means the last run
	// died mid-episode (a kill from outside, a power loss): the in-memory skip
	// table died with it, so without this the same episode would be the first
	// tried again at every restart. It is skipped like a failure, for
	// FailBackoff doubled for each death in a row (the count is carried by the
	// marker of the retry). The feeds process no longer decodes, so the kill it
	// guards against is a crash of its own or the host's.
	KillMarkerPath string
	Now            func() time.Time
	Sleep          func(ctx context.Context, d time.Duration) // a test seam
	Logf           func(format string, args ...any)
}

func (c *ServeConfig) defaults() {
	if c.Since == 0 {
		c.Since = 72 * time.Hour
	}
	if c.ListLimit == 0 {
		c.ListLimit = 40
	}
	if c.MinIdle == 0 {
		c.MinIdle = 30 * time.Second
	}
	if c.MaxIdle == 0 {
		c.MaxIdle = 10 * time.Minute
	}
	if c.FailBackoff == 0 {
		c.FailBackoff = 15 * time.Minute
	}
	if c.MaxFailSkip == 0 {
		c.MaxFailSkip = 6 * time.Hour
	}
	if c.Intake != nil && c.IntakeEvery == 0 {
		c.IntakeEvery = 30 * time.Minute
	}
	if c.Match != nil && c.MatchEvery == 0 {
		c.MatchEvery = 30 * time.Minute
	}
	if c.Repair != nil && c.RepairEvery == 0 {
		c.RepairEvery = 30 * time.Minute
	}
	if c.ReportEvery == 0 {
		c.ReportEvery = time.Hour
	}
	if c.Now == nil {
		c.Now = time.Now
	}
	if c.Sleep == nil {
		c.Sleep = sleepCtx
	}
	if c.Logf == nil {
		c.Logf = log.Printf
	}
}

func sleepCtx(ctx context.Context, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}

type failure struct {
	count int
	until time.Time
}

// Serve runs until ctx is cancelled. It returns ctx.Err().
func Serve(ctx context.Context, b Backend, e Engine, cfg ServeConfig) error {
	cfg.defaults()
	var (
		failed     = map[string]failure{}
		idle       = cfg.MinIdle
		lastIntake time.Time
		windowFrom = cfg.Now()
		lastMatch  time.Time
		lastRepair time.Time
		matchDirty bool
		stats      struct {
			stored, failed int
			audio          float64
			wall           time.Duration
		}
		mu sync.Mutex
	)
	// What the last run left: an episode it died on and how many times in a row.
	carry := map[string]int{}
	if cfg.KillMarkerPath != "" {
		if m, ok := readKillMarker(cfg.KillMarkerPath); ok {
			kills := m.Kills + 1
			skip := backoff(cfg.FailBackoff, kills, cfg.MaxFailSkip)
			failed[m.EpisodeID] = failure{count: kills, until: cfg.Now().Add(skip)}
			carry[m.EpisodeID] = kills
			cfg.Logf("podcast-worker: the last run died while transcribing episode %s (%d in a row); skipped for %s", m.EpisodeID, kills, skip)
		}
		os.Remove(cfg.KillMarkerPath)
	}
	report := func(force bool) {
		mu.Lock()
		defer mu.Unlock()
		now := cfg.Now()
		if !force && now.Sub(windowFrom) < cfg.ReportEvery {
			return
		}
		cfg.Logf("podcast-worker volume: %d transcripts stored, %d failed, %.0f s of audio, %.0f s of work, in the last %.0f minutes",
			stats.stored, stats.failed, stats.audio, stats.wall.Seconds(), now.Sub(windowFrom).Minutes())
		stats.stored, stats.failed, stats.audio, stats.wall = 0, 0, 0, 0
		windowFrom = now
	}
	runMatch := func() {
		lastMatch, matchDirty = cfg.Now(), false
		if err := cfg.Match(ctx); err != nil && ctx.Err() == nil {
			cfg.Logf("podcast-worker: match failed: %v", err)
		}
	}
	for ctx.Err() == nil {
		report(false)
		if cfg.Match != nil && cfg.Now().Sub(lastMatch) >= cfg.MatchEvery {
			runMatch()
		}
		if cfg.Intake != nil && cfg.Now().Sub(lastIntake) >= cfg.IntakeEvery {
			lastIntake = cfg.Now()
			if err := cfg.Intake(ctx); err != nil && ctx.Err() == nil {
				cfg.Logf("podcast-worker: intake failed: %v", err)
			}
		}
		pending, err := b.PendingEpisodes(ctx, cfg.Now().Add(-cfg.Since), cfg.ListLimit)
		if err != nil {
			if ctx.Err() != nil {
				break
			}
			cfg.Logf("podcast-worker: listing failed: %v", err)
			cfg.Sleep(ctx, idle)
			idle = min(idle*2, cfg.MaxIdle)
			continue
		}
		var next *PendingEpisode
		for i := range pending {
			if f, bad := failed[pending[i].EpisodeID]; bad && cfg.Now().Before(f.until) {
				continue
			}
			next = &pending[i]
			break
		}
		if next == nil {
			if cfg.Match != nil && matchDirty {
				runMatch()
			}
			if cfg.Repair != nil && cfg.Now().Sub(lastRepair) >= cfg.RepairEvery {
				lastRepair = cfg.Now()
				if err := cfg.Repair(ctx); err != nil && ctx.Err() == nil {
					cfg.Logf("podcast-worker: fingerprint repair failed: %v", err)
				}
			}
			cfg.Sleep(ctx, idle)
			idle = min(idle*2, cfg.MaxIdle)
			continue
		}
		idle = cfg.MinIdle
		started := cfg.Now()
		if cfg.KillMarkerPath != "" {
			writeKillMarker(cfg.KillMarkerPath, killMarker{EpisodeID: next.EpisodeID, Kills: carry[next.EpisodeID]}, cfg.Logf)
		}
		res, err := e.Transcribe(ctx, next.EnclosureURL)
		if cfg.KillMarkerPath != "" {
			os.Remove(cfg.KillMarkerPath)
			delete(carry, next.EpisodeID)
		}
		if err == nil {
			var rep Repairs
			if res, rep, err = PrepareResult(res); rep.Any() {
				cfg.Logf("podcast-worker: episode %s (%s): segments repaired before storing: %s", next.EpisodeID, next.Show, rep)
			}
		}
		if err == nil {
			err = b.PutTranscript(ctx, next.EpisodeID, e.Engine(), res)
		}
		if err != nil && (errors.Is(err, ErrLowDisk) || errors.Is(err, ErrDecoderDown)) && ctx.Err() == nil {
			// Not the episode's fault (a full spool, no decoder): wait, as when idle, and say so.
			if errors.Is(err, ErrDecoderDown) {
				cfg.Logf("podcast-worker: the decoder is down, the episode stays pending: %v", err)
			} else {
				cfg.Logf("podcast-worker: download refused, the episode stays pending: %v", err)
			}
			cfg.Sleep(ctx, idle)
			idle = min(idle*2, cfg.MaxIdle)
			continue
		}
		mu.Lock()
		stats.wall += cfg.Now().Sub(started)
		if err != nil {
			if ctx.Err() != nil {
				mu.Unlock()
				break // killed mid-episode: it stays pending
			}
			f := failed[next.EpisodeID]
			f.count++
			skip := backoff(cfg.FailBackoff, f.count, cfg.MaxFailSkip)
			// A transcript the platform refused, or one that fails its rules
			// here, is the same on the next try: the download and the
			// transcription would be repeated for nothing.
			refused := IsRefusal(err)
			if refused {
				skip = cfg.MaxFailSkip
			}
			f.until = cfg.Now().Add(skip)
			failed[next.EpisodeID] = f
			stats.failed++
			mu.Unlock()
			if refused {
				cfg.Logf("podcast-worker: episode %s (%s) transcript refused (%d): %v; not retried for %s", next.EpisodeID, next.Show, f.count, err, skip)
			} else {
				cfg.Logf("podcast-worker: episode %s (%s) failed (%d): %v; skipped for %s", next.EpisodeID, next.Show, f.count, err, skip)
			}
			continue
		}
		delete(failed, next.EpisodeID)
		if cfg.Stored != nil {
			cfg.Stored(*next, res)
		}
		matchDirty = true
		stats.stored++
		stats.audio += res.Seconds
		mu.Unlock()
		cfg.Logf("podcast-worker: episode %s (%s): %d segments, %.0f s of audio in %.0f s", next.EpisodeID, next.Show, len(res.Segments), res.Seconds, cfg.Now().Sub(started).Seconds())
	}
	report(true)
	return ctx.Err()
}

// ErrInvalidTranscript marks a transcript that fails the platform's rules
// after repair: the same transcript would be refused again.
var ErrInvalidTranscript = errors.New("transcript fails the platform's rules")

// PrepareResult repairs a result's segments (RepairSegments) and checks them
// against the platform's rules (ValidateSegments). An error names the first
// segment that still breaks a rule and wraps ErrInvalidTranscript.
func PrepareResult(r Result) (Result, Repairs, error) {
	segs, rep := RepairSegments(r.Segments)
	r.Segments = segs
	if err := ValidateSegments(segs); err != nil {
		return r, rep, fmt.Errorf("%w: %v", ErrInvalidTranscript, err)
	}
	return r, rep, nil
}

// IsRefusal reports whether err is a refusal of the transcript's content that
// repeating cannot cure: the platform's 4xx or a failed local validation.
func IsRefusal(err error) bool {
	var he *HTTPError
	if errors.As(err, &he) {
		return he.Permanent()
	}
	return errors.Is(err, ErrInvalidTranscript)
}

// killMarker is what a run leaves behind while it transcribes an episode.
type killMarker struct {
	EpisodeID string `json:"episode_id"`
	Kills     int    `json:"kills"`
}

func readKillMarker(path string) (killMarker, bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return killMarker{}, false
	}
	var m killMarker
	if json.Unmarshal(raw, &m) != nil || m.EpisodeID == "" || m.Kills < 0 {
		return killMarker{}, false
	}
	return m, true
}

// writeKillMarker is best effort: a marker that cannot be written costs the
// protection, never the episode.
func writeKillMarker(path string, m killMarker, logf func(string, ...any)) {
	raw, _ := json.Marshal(m)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err == nil {
		err = os.WriteFile(path, raw, 0o600)
		if err == nil {
			return
		}
		logf("podcast-worker: in-flight marker not written: %v", err)
		return
	}
	logf("podcast-worker: in-flight marker directory not made")
}

// backoff is base doubled n-1 times, never more than max. It cannot overflow:
// it stops doubling at max.
func backoff(base time.Duration, n int, max time.Duration) time.Duration {
	d := base
	for i := 1; i < n && d < max; i++ {
		d *= 2
	}
	if d > max || d <= 0 {
		return max
	}
	return d
}
