package podcastworker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

// The long-running mode (docs/design/podcast-clips-2026-11-15.md section 3.1):
// poll the platform for episodes that need a transcript, transcribe up to
// cfg.Concurrency of them at once (one thread each), post each, and sleep with a
// backoff when there is nothing to do.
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

// ClaimBackend is an optional extension of Backend that requests short-TTL
// episode leases for up to claim slots in a single poll so concurrent workers
// across hosts divide the transcription queue without duplicating work.
type ClaimBackend interface {
	Backend
	PendingEpisodesClaim(ctx context.Context, since time.Time, limit, claim int) ([]PendingEpisode, error)
}

// RenewBackend is an optional extension of Backend that periodically renews
// in-flight episode leases while transcriptions are running.
type RenewBackend interface {
	RenewEpisodeClaims(ctx context.Context, episodeIDs []string) error
}

// Engine transcribes one enclosure.
type Engine interface {
	Transcribe(ctx context.Context, enclosureURL string) (Result, error)
	Engine() string
}

// DefaultSince is how far back the transcription queue looks by episode
// publish time. It is not how much of a feed is read (--per-feed). Both
// commands' --since-hours flags default to it: the flag overrides ServeConfig.
const DefaultSince = 336 * time.Hour

// ServeConfig is the loop's tuning. Zero values take the defaults.
type ServeConfig struct {
	Since       time.Duration // how far back episodes are transcribed (default DefaultSince)
	ListLimit   int           // episodes asked for each poll (default 100)
	MinIdle     time.Duration // first idle sleep (default 30 s)
	MaxIdle     time.Duration // longest idle sleep (default 10 min)
	FailBackoff time.Duration // first skip of a failing episode (default 15 min)
	MaxFailSkip time.Duration // longest skip (default 6 h)
	// Concurrency is how many episodes are transcribed at once (0: one). The
	// decode side runs as many (SpoolDecoder.Workers).
	Concurrency int
	Intake      func(ctx context.Context) error
	IntakeEvery time.Duration // how often Intake runs (default 30 min); 0 with Intake nil is never
	ReportEvery time.Duration // the volume line (default 1 h)
	// Match runs the automatic clip matcher (no model call). It runs when the
	// queue of episodes is drained after a transcript was stored, and at least
	// every MatchEvery (default 10 min) so stories new to the front are seen: a
	// loaded worker's queue is seldom drained, and at 30 min the newest front
	// stories, the ones Autoradio tells first, had no clip.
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
	// Liveness runs the clip liveness pass (probing public clip enclosures and
	// pruning only permanent 404/410), starting at the first loop iteration and
	// at most every LivenessEvery (default 30 min).
	Liveness      func(ctx context.Context) error
	LivenessEvery time.Duration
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
	// LeaseRenewEvery is how often active in-flight episode leases are renewed
	// when the backend implements RenewBackend (default 5 min, well under the
	// 20 min server-side TTL).
	LeaseRenewEvery time.Duration
	Now             func() time.Time
	Sleep           func(ctx context.Context, d time.Duration) // a test seam
	Logf            func(format string, args ...any)
}

func (c *ServeConfig) defaults() {
	if c.Concurrency < 1 {
		c.Concurrency = 1
	}
	if c.Since == 0 {
		c.Since = DefaultSince
	}
	if c.ListLimit == 0 {
		c.ListLimit = 100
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
		c.MatchEvery = 10 * time.Minute
	}
	if c.Repair != nil && c.RepairEvery == 0 {
		c.RepairEvery = 30 * time.Minute
	}
	if c.Liveness != nil && c.LivenessEvery == 0 {
		c.LivenessEvery = 30 * time.Minute
	}
	if c.ReportEvery == 0 {
		c.ReportEvery = time.Hour
	}
	if c.LeaseRenewEvery == 0 {
		c.LeaseRenewEvery = 5 * time.Minute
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
		failed       = map[string]failure{}
		idle         = cfg.MinIdle
		lastIntake   time.Time
		windowFrom   = cfg.Now()
		lastMatch    time.Time
		lastRepair   time.Time
		lastLiveness time.Time
		matchDirty   bool
		stats        struct {
			stored, failed int
			audio          float64
			wall           time.Duration
			lagSum, lagMax time.Duration
			lagCount       int
		}
		mu       sync.Mutex
		inflight = map[string]bool{} // episodes being transcribed or stored now: not handed out again
		decoding = map[string]bool{} // of those, the ones still inside the engine (the kill marker)
		// An episode ends (stored or not) between the loop's listing and its choice:
		// the listing may still name it. endSeq counts the ends and endedAt keeps the
		// count at which each episode ended, so a listing taken before that end is not
		// believed about it.
		endSeq  int
		endedAt = map[string]int{}
		holds   int // refusals for lack of space or a decoder in a row
		// intakeRunning is the single-flight guard for background intake.
		intakeRunning bool
		// matchRunning is the single-flight guard for background matching.
		matchRunning bool
		// livenessRunning is the single-flight guard for the background clip liveness pass.
		livenessRunning bool
	)
	// What the last run left: the episodes it died on and how many times in a row.
	carry := map[string]int{}
	if cfg.KillMarkerPath != "" {
		for _, m := range readKillMarker(cfg.KillMarkerPath) {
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
		lagSummary := "avg_lag_s=n/a"
		if stats.lagCount > 0 {
			avgLag := stats.lagSum.Seconds() / float64(stats.lagCount)
			lagSummary = fmt.Sprintf("avg_lag_s=%.0f max_lag_s=%.0f", avgLag, stats.lagMax.Seconds())
		}
		cfg.Logf("podcast-worker volume: %d transcripts stored, %d failed, %.0f s of audio, %.0f s of work, %s, in the last %.0f minutes",
			stats.stored, stats.failed, stats.audio, stats.wall.Seconds(), lagSummary, now.Sub(windowFrom).Minutes())
		stats.stored, stats.failed, stats.audio, stats.wall = 0, 0, 0, 0
		stats.lagSum, stats.lagMax, stats.lagCount = 0, 0, 0
		windowFrom = now
	}
	// writeMarker records every episode in flight (mu held).
	writeMarker := func() {
		if cfg.KillMarkerPath == "" {
			return
		}
		if len(decoding) == 0 {
			os.Remove(cfg.KillMarkerPath)
			return
		}
		var ms []killMarker
		for id := range decoding {
			ms = append(ms, killMarker{EpisodeID: id, Kills: carry[id]})
		}
		sort.Slice(ms, func(i, j int) bool { return ms[i].EpisodeID < ms[j].EpisodeID })
		writeKillMarker(cfg.KillMarkerPath, ms, cfg.Logf)
	}
	// process transcribes and stores one episode. It runs in its own goroutine,
	// one per episode in flight (at most cfg.Concurrency).
	process := func(next PendingEpisode) {
		started := cfg.Now()
		res, err := e.Transcribe(ctx, next.EnclosureURL)
		mu.Lock()
		delete(decoding, next.EpisodeID)
		delete(carry, next.EpisodeID)
		writeMarker()
		mu.Unlock()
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
			mu.Lock()
			holds++
			d := backoff(cfg.MinIdle, holds, cfg.MaxIdle)
			mu.Unlock()
			cfg.Sleep(ctx, d)
			return
		}
		mu.Lock()
		stats.wall += cfg.Now().Sub(started)
		if err != nil {
			if ctx.Err() != nil {
				mu.Unlock()
				return // killed mid-episode: it stays pending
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
			return
		}
		delete(failed, next.EpisodeID)
		holds = 0
		matchDirty = true
		doneAt := cfg.Now()
		stats.stored++
		stats.audio += res.Seconds
		lagSuffix := ""
		if pub, perr := time.Parse(time.RFC3339, next.Published); perr == nil {
			lag := doneAt.Sub(pub)
			if lag < 0 {
				lag = 0
			}
			stats.lagSum += lag
			if lag > stats.lagMax {
				stats.lagMax = lag
			}
			stats.lagCount++
			lagSuffix = fmt.Sprintf(" (lag %.0fs)", lag.Seconds())
		}
		if cfg.Stored != nil {
			cfg.Stored(next, res) // under mu: the callback is called one at a time, as it always was
		}
		mu.Unlock()
		cfg.Logf("podcast-worker: episode %s (%s): %d segments, %.0f s of audio in %.0f s%s", next.EpisodeID, next.Show, len(res.Segments), res.Seconds, doneAt.Sub(started).Seconds(), lagSuffix)
	}
	done := make(chan struct{}, 1)
	var wg sync.WaitGroup
	// startMatch runs a match pass beside the loop: it takes minutes over
	// thousands of transcripts and must not hold up new transcriptions. A pass
	// still running is not overlapped; what was stored meanwhile stays dirty.
	startMatch := func() {
		mu.Lock()
		defer mu.Unlock()
		if matchRunning {
			return
		}
		matchRunning, lastMatch, matchDirty = true, cfg.Now(), false
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() {
				mu.Lock()
				matchRunning = false
				mu.Unlock()
			}()
			if err := cfg.Match(ctx); err != nil && ctx.Err() == nil {
				cfg.Logf("podcast-worker: match failed: %v", err)
			}
		}()
	}
	// startLiveness runs the clip liveness pass beside the loop so probing
	// enclosures does not hold up transcriptions. A pass still running is not
	// overlapped.
	startLiveness := func() {
		mu.Lock()
		defer mu.Unlock()
		if livenessRunning {
			return
		}
		livenessRunning, lastLiveness = true, cfg.Now()
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() {
				mu.Lock()
				livenessRunning = false
				mu.Unlock()
			}()
			if err := cfg.Liveness(ctx); err != nil && ctx.Err() == nil {
				cfg.Logf("podcast-worker: clip liveness failed: %v", err)
			}
		}()
	}
	renewCtx, stopRenew := context.WithCancel(ctx)
	var renewWG sync.WaitGroup
	if rb, ok := b.(RenewBackend); ok {
		renewWG.Add(1)
		go func() {
			defer renewWG.Done()
			t := time.NewTicker(cfg.LeaseRenewEvery)
			defer t.Stop()
			for {
				select {
				case <-renewCtx.Done():
					return
				case <-t.C:
					mu.Lock()
					ids := make([]string, 0, len(inflight))
					for id := range inflight {
						ids = append(ids, id)
					}
					mu.Unlock()
					if len(ids) == 0 {
						continue
					}
					sort.Strings(ids)
					if err := rb.RenewEpisodeClaims(renewCtx, ids); err != nil && renewCtx.Err() == nil {
						cfg.Logf("podcast-worker: lease renewal failed: %v", err)
					}
				}
			}
		}()
	}
	defer func() {
		wg.Wait()
		stopRenew()
		renewWG.Wait()
		report(true)
	}()
	for ctx.Err() == nil {
		report(false)
		mu.Lock()
		busy := len(inflight)
		mu.Unlock()
		if cfg.Match != nil && cfg.Now().Sub(lastMatch) >= cfg.MatchEvery {
			startMatch()
		}
		if cfg.Liveness != nil && cfg.Now().Sub(lastLiveness) >= cfg.LivenessEvery {
			startLiveness()
		}
		if cfg.Intake != nil && cfg.Now().Sub(lastIntake) >= cfg.IntakeEvery {
			mu.Lock()
			if !intakeRunning {
				intakeRunning = true
				lastIntake = cfg.Now()
				wg.Add(1)
				mu.Unlock()
				go func() {
					defer wg.Done()
					defer func() {
						mu.Lock()
						intakeRunning = false
						mu.Unlock()
					}()
					if err := cfg.Intake(ctx); err != nil && ctx.Err() == nil {
						cfg.Logf("podcast-worker: intake failed: %v", err)
					}
				}()
			} else {
				mu.Unlock()
			}
		}
		nextIntakeSleep := func(d time.Duration) (time.Duration, bool) {
			mu.Lock()
			running := intakeRunning
			last := lastIntake
			mu.Unlock()
			if cfg.Intake == nil || last.IsZero() {
				return d, true
			}
			rem := cfg.IntakeEvery - cfg.Now().Sub(last)
			if rem <= 0 {
				if running {
					return d, true // intake already running; do not busy-spin
				}
				return 0, false
			}
			return min(d, rem), true
		}
		if busy >= cfg.Concurrency {
			// every slot is working: wait for one to end, or for the next intake
			if cfg.Intake != nil {
				sleepDur, doSleep := nextIntakeSleep(cfg.IntakeEvery)
				if !doSleep {
					continue
				}
				mu.Lock()
				hasLast := !lastIntake.IsZero()
				mu.Unlock()
				if hasLast && sleepDur > 0 {
					t := time.NewTimer(sleepDur)
					select {
					case <-ctx.Done():
					case <-done:
					case <-t.C:
					}
					t.Stop()
					continue
				}
			}
			select {
			case <-ctx.Done():
			case <-done:
			}
			continue
		}
		mu.Lock()
		listedAt := endSeq
		for id, n := range endedAt {
			if n <= listedAt {
				delete(endedAt, id) // no listing older than this is still to be read
			}
		}
		mu.Unlock()
		slots := cfg.Concurrency - busy
		var (
			pending []PendingEpisode
			err     error
		)
		if cb, ok := b.(ClaimBackend); ok {
			pending, err = cb.PendingEpisodesClaim(ctx, cfg.Now().Add(-cfg.Since), cfg.ListLimit, slots)
		} else {
			pending, err = b.PendingEpisodes(ctx, cfg.Now().Add(-cfg.Since), cfg.ListLimit)
		}
		if err != nil {
			if ctx.Err() != nil {
				break
			}
			cfg.Logf("podcast-worker: listing failed: %v", err)
			cfg.Sleep(ctx, idle)
			idle = min(idle*2, cfg.MaxIdle)
			continue
		}
		var toLaunch []PendingEpisode
		mu.Lock()
		for i := range pending {
			if len(toLaunch) >= slots {
				break
			}
			ep := pending[i]
			if inflight[ep.EpisodeID] || endedAt[ep.EpisodeID] > listedAt {
				continue // in flight, or ended since this listing was asked for
			}
			if f, bad := failed[ep.EpisodeID]; bad && cfg.Now().Before(f.until) {
				continue
			}
			inflight[ep.EpisodeID] = true
			decoding[ep.EpisodeID] = true
			toLaunch = append(toLaunch, ep)
		}
		if len(toLaunch) > 0 {
			idle = cfg.MinIdle
			writeMarker()
		}
		dirty := matchDirty
		mu.Unlock()
		if len(toLaunch) == 0 {
			if cfg.Match != nil && dirty {
				startMatch()
			}
			if busy == 0 && cfg.Repair != nil && cfg.Now().Sub(lastRepair) >= cfg.RepairEvery {
				lastRepair = cfg.Now()
				if err := cfg.Repair(ctx); err != nil && ctx.Err() == nil {
					cfg.Logf("podcast-worker: fingerprint repair failed: %v", err)
				}
			}
			if busy > 0 {
				// work is in flight: wake when one ends or when the idle time is up
				sleepDur, doSleep := nextIntakeSleep(idle)
				if !doSleep {
					continue
				}
				t := time.NewTimer(sleepDur)
				select {
				case <-ctx.Done():
				case <-done:
				case <-t.C:
				}
				t.Stop()
				continue
			}
			sleepDur, doSleep := nextIntakeSleep(idle)
			if !doSleep {
				continue
			}
			cfg.Sleep(ctx, sleepDur)
			idle = min(idle*2, cfg.MaxIdle)
			continue
		}
		for _, ep := range toLaunch {
			wg.Add(1)
			go func(ep PendingEpisode) {
				defer wg.Done()
				process(ep)
				mu.Lock()
				delete(inflight, ep.EpisodeID) // only now may it be handed out again
				endSeq++
				endedAt[ep.EpisodeID] = endSeq
				mu.Unlock()
				select {
				case done <- struct{}{}:
				default:
				}
			}(ep)
		}
	}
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

// killMarker is what a run leaves behind for each episode it is transcribing.
type killMarker struct {
	EpisodeID string `json:"episode_id"`
	Kills     int    `json:"kills"`
}

type killMarkerFile struct {
	Episodes []killMarker `json:"episodes"`
}

// readKillMarker reads the marker: the list of episodes in flight, or the
// single-episode object an earlier build wrote.
func readKillMarker(path string) []killMarker {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var f killMarkerFile
	if json.Unmarshal(raw, &f) == nil && len(f.Episodes) > 0 {
		var ok []killMarker
		for _, m := range f.Episodes {
			if m.EpisodeID != "" && m.Kills >= 0 {
				ok = append(ok, m)
			}
		}
		return ok
	}
	var m killMarker
	if json.Unmarshal(raw, &m) != nil || m.EpisodeID == "" || m.Kills < 0 {
		return nil
	}
	return []killMarker{m}
}

// writeKillMarker is best effort: a marker that cannot be written costs the
// protection, never the episode.
func writeKillMarker(path string, ms []killMarker, logf func(string, ...any)) {
	raw, _ := json.Marshal(killMarkerFile{Episodes: ms})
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
