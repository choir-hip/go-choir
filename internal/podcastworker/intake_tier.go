package podcastworker

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"sort"
	"time"
)

type feedPollTier string

const (
	tierFast    feedPollTier = "fast"
	tierRegular feedPollTier = "regular"
	tierSlow    feedPollTier = "slow"

	tierFastInterval     = 10 * time.Minute
	tierRegularInterval  = 30 * time.Minute
	tierSlowInterval     = 2 * time.Hour
	tierErrorBaseBackoff = 30 * time.Minute
	tierErrorMaxBackoff  = 4 * time.Hour
	tierListFeedsEvery   = time.Hour
	tierPruneAfter       = 7 * 24 * time.Hour
	tierForceRefreshAge  = 24 * time.Hour
	intakeScheduleVer    = 1
)

type feedScheduleEntry struct {
	SyntheticAI       bool         `json:"synthetic_ai,omitempty"`
	Tier              feedPollTier `json:"tier,omitempty"`
	NextDue           time.Time    `json:"next_due,omitempty"`
	LastPolled        time.Time    `json:"last_polled,omitempty"`
	LastFullFetch     time.Time    `json:"last_full_fetch,omitempty"`
	LastSeen          time.Time    `json:"last_seen,omitempty"`
	ETag              string       `json:"etag,omitempty"`
	LastModified      string       `json:"last_modified,omitempty"`
	ConsecutiveErrors int          `json:"consecutive_errors,omitempty"`
	LastEpisodeAt     time.Time    `json:"last_episode_at,omitempty"`
}

type intakeScheduleFile struct {
	Version int                          `json:"version"`
	Entries map[string]feedScheduleEntry `json:"entries"`
}

func tierInterval(t feedPollTier) time.Duration {
	switch t {
	case tierFast:
		return tierFastInterval
	case tierSlow:
		return tierSlowInterval
	default:
		return tierRegularInterval
	}
}

func nextErrorBackoff(consecutiveErrors int) time.Duration {
	if consecutiveErrors < 1 {
		consecutiveErrors = 1
	}
	return backoff(tierErrorBaseBackoff, consecutiveErrors, tierErrorMaxBackoff)
}

func classifyFeedTier(eps []Episode, now time.Time) feedPollTier {
	var times []time.Time
	for _, ep := range eps {
		if t, err := time.Parse(time.RFC3339, ep.Published); err == nil {
			times = append(times, t.UTC())
		}
	}
	if len(times) == 0 {
		return tierRegular
	}
	sort.Slice(times, func(i, j int) bool { return times[i].After(times[j]) })
	newestAge := now.Sub(times[0])
	if newestAge < 0 {
		newestAge = 0
	}
	if newestAge > 7*24*time.Hour {
		return tierSlow
	}
	if len(times) < 2 {
		return tierRegular
	}
	minGap := times[0].Sub(times[1])
	for i := 1; i+1 < len(times); i++ {
		gap := times[i].Sub(times[i+1])
		if gap < minGap {
			minGap = gap
		}
	}
	if minGap <= 26*time.Hour && newestAge <= 72*time.Hour {
		return tierFast
	}
	if minGap > 96*time.Hour {
		return tierSlow
	}
	return tierRegular
}

func newestEpisodeTime(eps []Episode) time.Time {
	var newest time.Time
	for _, ep := range eps {
		if t, err := time.Parse(time.RFC3339, ep.Published); err == nil && t.After(newest) {
			newest = t.UTC()
		}
	}
	return newest
}

func seedListHash(seed []FeedSpec) string {
	h := sha256.New()
	for _, f := range seed {
		_, _ = h.Write([]byte(f.Show))
		_, _ = h.Write([]byte{0})
		_, _ = h.Write([]byte(f.URL))
		_, _ = h.Write([]byte{'\n'})
	}
	return hex.EncodeToString(h.Sum(nil))
}

func loadIntakeSchedule(path string) (map[string]feedScheduleEntry, error) {
	if path == "" {
		return map[string]feedScheduleEntry{}, nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return map[string]feedScheduleEntry{}, nil
		}
		return nil, err
	}
	var f intakeScheduleFile
	if err := json.Unmarshal(raw, &f); err != nil {
		return nil, err
	}
	if f.Entries == nil {
		return map[string]feedScheduleEntry{}, nil
	}
	return f.Entries, nil
}

func saveIntakeSchedule(path string, entries map[string]feedScheduleEntry) error {
	if path == "" {
		return nil
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	raw, err := json.Marshal(intakeScheduleFile{
		Version: intakeScheduleVer,
		Entries: entries,
	})
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".intake-state-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func (r *IntakeRunner) ensureScheduleLoaded() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.loaded {
		return
	}
	r.loaded = true
	if r.schedule == nil {
		r.schedule = map[string]feedScheduleEntry{}
	}
	if r.StatePath == "" {
		return
	}
	loaded, err := loadIntakeSchedule(r.StatePath)
	if err != nil {
		log.Printf("intake schedule %s reset after read error: %v", r.StatePath, err)
		return
	}
	r.schedule = loaded
}

func (r *IntakeRunner) nowTime() time.Time {
	if r.Now != nil {
		return r.Now().UTC()
	}
	return time.Now().UTC()
}
