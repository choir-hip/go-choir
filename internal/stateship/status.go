package stateship

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"
)

const statusName = "status.json"

type ManifestResult struct {
	Result      string    `json:"result"` // "", "ok", "mismatch", "error"
	SnapshotID  string    `json:"snapshot_id,omitempty"`
	At          time.Time `json:"at,omitempty"`
	Differences []string  `json:"differences,omitempty"`
	Error       string    `json:"error,omitempty"`
}

type RehearsalCheck struct {
	Name   string `json:"name"`
	Result string `json:"result"` // "pass", "fail", "timed_out", "skipped"
	Detail string `json:"detail,omitempty"`
}

// Rehearsal is the last proof of the copy; it names the snapshot it ran on.
type Rehearsal struct {
	SnapshotID string           `json:"snapshot_id"`
	Started    time.Time        `json:"started"`
	Finished   time.Time        `json:"finished"`
	Result     string           `json:"result"` // "pass", "fail" or "inconclusive": pass only when every required check passed
	Checks     []RehearsalCheck `json:"checks"`
	References *RefResult       `json:"references,omitempty"`
}

// Status is what the replica reports: the file the readings come from.
type Status struct {
	InProgressSince  time.Time      `json:"in_progress_since,omitempty"`
	LastProgress     time.Time      `json:"last_progress,omitempty"`
	BytesSoFar       int64          `json:"bytes_so_far"`
	LastCompleteID   string         `json:"last_complete_id,omitempty"`
	LastCompleteTime time.Time      `json:"last_complete_time,omitempty"`
	LastError        string         `json:"last_error,omitempty"`
	FirstPass        time.Time      `json:"first_pass,omitempty"`
	ParentFailID     string         `json:"parent_fail_id,omitempty"`
	ParentFailCount  int            `json:"parent_fail_count,omitempty"`
	Note             string         `json:"note,omitempty"`
	Manifest         ManifestResult `json:"manifest"`
	Rehearsal        *Rehearsal     `json:"rehearsal,omitempty"`
}

func LoadStatus(path string) (*Status, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var s Status
	if err := json.Unmarshal(b, &s); err != nil {
		return nil, err
	}
	return &s, nil
}

func SaveStatus(path string, s *Status) error {
	b, err := json.MarshalIndent(s, "", " ")
	if err != nil {
		return err
	}
	return writeFileAtomic(path, b, 0o600)
}

// updateStatus applies fn to the stored status under a lock, so the pass
// and the rehearsal, which are separate processes, never overwrite each
// other's fields.
func updateStatus(cfg *Config, fn func(*Status)) error {
	lk, err := lockFile(filepath.Join(cfg.ReplicaRoot, ".status.lock"), true, 10*time.Second)
	if err != nil {
		return err
	}
	defer lk.Close()
	p := filepath.Join(cfg.ReplicaRoot, statusName)
	s, err := LoadStatus(p)
	if errors.Is(err, os.ErrNotExist) {
		s, err = &Status{}, nil
	}
	if err != nil {
		return err
	}
	fn(s)
	return SaveStatus(p, s)
}
