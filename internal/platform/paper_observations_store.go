package platform

// Durable per-UTC-day JSONL ledger for fixed-clock Paper observations
// (<artifactsRoot>/paper-observations/YYYY-MM-DD.jsonl).
//
// Append-only, fsynced on every write, immutable first-write deduplication on
// read, and explicit missing-slot reporting against the fixed UTC clock grid.

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const paperObsMaxQuerySpan = 31 * 24 * time.Hour

// PaperObservationCoverage summarizes observed, quiet, unavailable, and
// unrecorded (missing) slots across the requested [from, to) fixed UTC clock
// grid. Edition slots form an exact disjoint partition:
//
//	ExpectedEditionSlots == ObservedEditionSlots + UnavailableEditionSlots + MissingEditionSlotCount
//
// where UnavailableEditionClocks lists slots with a durable edition.status =
// "unavailable" record and MissingEditionSlots lists ONLY slots with no valid
// edition_cutoff record (e.g. downtime or rejected lines). Backlog slots
// partition ExpectedBacklogSlots == ObservedBacklogSlots + len(MissingBacklogSlots),
// with ObservedBacklogSlots (recorded grid slots) broken down into
// BacklogObservedCount + BacklogPartialCount + BacklogMissingCount.
type PaperObservationCoverage struct {
	ExpectedEditionSlots     int      `json:"expected_edition_slots"`
	ObservedEditionSlots     int      `json:"observed_edition_slots"`
	UnavailableEditionSlots  int      `json:"unavailable_edition_slots"`
	MissingEditionSlotCount  int      `json:"missing_edition_slot_count"`
	QuietEditionSlots        int      `json:"quiet_edition_slots"`
	UnavailableEditionClocks []string `json:"unavailable_edition_clocks"`
	MissingEditionSlots      []string `json:"missing_edition_slots"`

	ExpectedBacklogSlots int      `json:"expected_backlog_slots"`
	ObservedBacklogSlots int      `json:"observed_backlog_slots"`
	MissingBacklogSlots  []string `json:"missing_backlog_slots"`
	BacklogObservedCount int      `json:"backlog_observed_count"`
	BacklogPartialCount  int      `json:"backlog_partial_count"`
	BacklogMissingCount  int      `json:"backlog_missing_count"`
}

// PaperEditionCutoffView projects one edition_cutoff record for direct N0
// freeze consumption (newsroomfreeze.EditionCutoff + integrity metadata).
type PaperEditionCutoffView struct {
	EditionID          string `json:"edition_id"`
	Clock              string `json:"clock"`
	SampleClock        string `json:"sample_clock,omitempty"`
	ExactAsOfSlot      bool   `json:"exact_as_of_slot"`
	Status             string `json:"status"`
	UnavailableReason  string `json:"unavailable_reason,omitempty"`
	CanonicalDigest    string `json:"canonical_digest,omitempty"`
	QuietInterval      bool   `json:"quiet_interval"`
	StoryCount         int    `json:"story_count"`
	ScoreOverlayStatus string `json:"score_overlay_status,omitempty"`
	ContentSHA256      string `json:"content_sha256"`
}

// PaperBacklogSampleView projects one backlog observation for direct N0 freeze
// consumption (newsroomfreeze.BacklogSample + explicit missingness fields).
type PaperBacklogSampleView struct {
	At             string `json:"at"`
	SampleClock    string `json:"sample_clock,omitempty"`
	Status         string `json:"status"`
	MissingReason  string `json:"missing_reason,omitempty"`
	QueueDepth     *int   `json:"queue_depth,omitempty"`
	QueueWaitMS    *int64 `json:"queue_wait_ms,omitempty"`
	QueueWaitExact bool   `json:"queue_wait_exact"`
	ContentSHA256  string `json:"content_sha256"`
}

// PaperObservationQueryResult is returned by ReadPaperObservations and
// GET /internal/platform/paper-observations.
type PaperObservationQueryResult struct {
	Schema                 string                   `json:"schema"`
	From                   string                   `json:"from"`
	To                     string                   `json:"to"`
	EditionIntervalSeconds int64                    `json:"edition_interval_seconds"`
	BacklogIntervalSeconds int64                    `json:"backlog_interval_seconds"`
	Truncated              bool                     `json:"truncated,omitempty"`
	Records                []PaperObservationRecord `json:"records"`
	Coverage               PaperObservationCoverage `json:"coverage"`
	EditionCutoffs         []PaperEditionCutoffView `json:"edition_cutoffs"`
	BacklogSamples         []PaperBacklogSampleView `json:"backlog_samples"`
	Anomalies              []string                 `json:"anomalies,omitempty"`
}

func (s *Service) paperObservationsDir() (string, error) {
	if s == nil || strings.TrimSpace(s.artifactsRoot) == "" {
		return "", fmt.Errorf("paper observations: artifacts root unconfigured")
	}
	return filepath.Join(s.artifactsRoot, PaperObservationsDirName), nil
}

// RecordPaperObservation durably appends one fixed-clock observation record to
// its UTC-day JSONL ledger and fsyncs the file.
func (s *Service) RecordPaperObservation(rec PaperObservationRecord) error {
	dir, err := s.paperObservationsDir()
	if err != nil {
		return err
	}
	if rec.Schema != PaperObservationSchema {
		return fmt.Errorf("paper observations: unsupported schema %q", rec.Schema)
	}
	if rec.Kind != PaperObservationKindEditionCutoff && rec.Kind != PaperObservationKindBacklogSample {
		return fmt.Errorf("paper observations: invalid kind %q", rec.Kind)
	}
	slotTime, err := parsePaperTimestamp(rec.SlotClock)
	if err != nil {
		return fmt.Errorf("paper observations: slot_clock: %w", err)
	}
	if slotTime.After(s.paperObsNow()) {
		return fmt.Errorf("%w: slot_clock %s", ErrPaperObservationFutureClock, rec.SlotClock)
	}
	if rec.Kind == PaperObservationKindEditionCutoff {
		if rec.Edition == nil {
			return fmt.Errorf("paper observations: edition_cutoff requires edition payload")
		}
		if rec.Edition.Status != PaperEditionObserved && rec.Edition.Status != PaperEditionUnavailable {
			return fmt.Errorf("paper observations: invalid edition status %q", rec.Edition.Status)
		}
	}
	if rec.Kind == PaperObservationKindBacklogSample && rec.Backlog == nil {
		return fmt.Errorf("paper observations: backlog_sample requires backlog payload")
	}
	if strings.TrimSpace(rec.ObservationID) == "" {
		rec.ObservationID = paperObservationID(rec.Kind, slotTime)
	}
	wantSHA, err := computePaperObservationSHA256(rec)
	if err != nil {
		return err
	}
	if strings.TrimSpace(rec.ContentSHA256) == "" {
		rec.ContentSHA256 = wantSHA
	} else if rec.ContentSHA256 != wantSHA {
		return fmt.Errorf("paper observations: content_sha256 mismatch (got %s, want %s)", rec.ContentSHA256, wantSHA)
	}
	line, err := json.Marshal(rec)
	if err != nil {
		return fmt.Errorf("paper observations: marshal record: %w", err)
	}
	line = append(line, '\n')
	dayFile := filepath.Join(dir, slotTime.UTC().Format("2006-01-02")+".jsonl")

	s.paperObs.fileMu.Lock()
	defer s.paperObs.fileMu.Unlock()
	_, dirStatErr := os.Stat(dir)
	dirCreated := os.IsNotExist(dirStatErr)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("paper observations: create dir: %w", err)
	}
	_, fileStatErr := os.Stat(dayFile)
	fileCreated := os.IsNotExist(fileStatErr)
	f, err := os.OpenFile(dayFile, os.O_RDWR|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return fmt.Errorf("paper observations: open ledger: %w", err)
	}
	fi, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return fmt.Errorf("paper observations: stat ledger: %w", err)
	}
	if fi.Size() > 0 {
		var last [1]byte
		if _, err := f.ReadAt(last[:], fi.Size()-1); err != nil {
			_ = f.Close()
			return fmt.Errorf("paper observations: inspect ledger tail: %w", err)
		}
		if last[0] != '\n' {
			line = append([]byte{'\n'}, line...)
		}
	}
	if _, err := f.Write(line); err != nil {
		_ = f.Close()
		return fmt.Errorf("paper observations: write ledger: %w", err)
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return fmt.Errorf("paper observations: sync ledger: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("paper observations: close ledger: %w", err)
	}
	if fileCreated {
		if err := syncPaperObsDir(dir); err != nil {
			return fmt.Errorf("paper observations: sync ledger dir: %w", err)
		}
	}
	if dirCreated {
		if err := syncPaperObsDir(filepath.Dir(dir)); err != nil {
			return fmt.Errorf("paper observations: sync parent dir: %w", err)
		}
	}
	return nil
}

func syncPaperObsDir(path string) error {
	d, err := os.Open(path)
	if err != nil {
		return err
	}
	syncErr := d.Sync()
	closeErr := d.Close()
	if syncErr != nil {
		return syncErr
	}
	return closeErr
}

// ReadPaperObservations reads durable observations in [from, to) UTC using the
// default fixed UTC clock intervals (1h edition, 5m backlog).
func (s *Service) ReadPaperObservations(from, to time.Time, kind string, limit int) (PaperObservationQueryResult, error) {
	return s.ReadPaperObservationsWithIntervals(from, to, kind, limit, DefaultPaperEditionInterval, DefaultPaperBacklogInterval)
}

// ReadPaperObservationsWithIntervals reads durable observations in [from, to)
// UTC under fileMu.RLock (preventing torn reads during concurrent appends),
// verifies every stored content_sha256, deduplicates append-only entries
// immutably by observation_id, and computes explicit missing-slot coverage.
func (s *Service) ReadPaperObservationsWithIntervals(from, to time.Time, kind string, limit int, editionInterval, backlogInterval time.Duration) (PaperObservationQueryResult, error) {
	if editionInterval <= 0 {
		editionInterval = DefaultPaperEditionInterval
	}
	if backlogInterval <= 0 {
		backlogInterval = DefaultPaperBacklogInterval
	}
	from = from.UTC()
	to = to.UTC()
	if !to.After(from) {
		return PaperObservationQueryResult{}, fmt.Errorf("paper observations: to (%s) must be after from (%s)", to.Format(time.RFC3339Nano), from.Format(time.RFC3339Nano))
	}
	if to.Sub(from) > paperObsMaxQuerySpan {
		return PaperObservationQueryResult{}, fmt.Errorf("paper observations: window %s exceeds max %s", to.Sub(from), paperObsMaxQuerySpan)
	}
	kind = strings.TrimSpace(kind)
	if kind != "" && kind != "all" && kind != PaperObservationKindEditionCutoff && kind != PaperObservationKindBacklogSample {
		return PaperObservationQueryResult{}, fmt.Errorf("paper observations: invalid kind %q", kind)
	}
	if kind == "all" {
		kind = ""
	}
	dir, err := s.paperObservationsDir()
	if err != nil {
		return PaperObservationQueryResult{}, err
	}

	type parsedRecord struct {
		rec    PaperObservationRecord
		slotAt time.Time
	}
	seen := map[string]parsedRecord{}
	var anomalies []string

	s.paperObs.fileMu.RLock()
	startDay := time.Date(from.Year(), from.Month(), from.Day(), 0, 0, 0, 0, time.UTC)
	endT := to.Add(-time.Nanosecond).UTC()
	endDay := time.Date(endT.Year(), endT.Month(), endT.Day(), 0, 0, 0, 0, time.UTC)
	for day := startDay; !day.After(endDay); day = day.AddDate(0, 0, 1) {
		expectedDay := day.Format("2006-01-02")
		plainPath := filepath.Join(dir, expectedDay+".jsonl")
		rc, err := openArtifactGCLog(plainPath)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			s.paperObs.fileMu.RUnlock()
			return PaperObservationQueryResult{}, fmt.Errorf("paper observations: open %s: %w", plainPath, err)
		}
		sc := bufio.NewScanner(rc)
		sc.Buffer(make([]byte, 0, 64<<10), 16<<20)
		lineNo := 0
		for sc.Scan() {
			lineNo++
			text := strings.TrimSpace(sc.Text())
			if text == "" {
				continue
			}
			var rec PaperObservationRecord
			if err := json.Unmarshal([]byte(text), &rec); err != nil {
				anomalies = append(anomalies, fmt.Sprintf("%s:%d: corrupt JSON: %v", expectedDay, lineNo, err))
				continue
			}
			if rec.Schema != PaperObservationSchema {
				anomalies = append(anomalies, fmt.Sprintf("%s:%d: unsupported schema %q", expectedDay, lineNo, rec.Schema))
				continue
			}
			if rec.Kind != PaperObservationKindEditionCutoff && rec.Kind != PaperObservationKindBacklogSample {
				anomalies = append(anomalies, fmt.Sprintf("%s:%d: invalid kind %q", expectedDay, lineNo, rec.Kind))
				continue
			}
			if rec.Kind == PaperObservationKindEditionCutoff {
				if rec.Edition == nil {
					anomalies = append(anomalies, fmt.Sprintf("%s:%d: edition_cutoff missing edition payload", expectedDay, lineNo))
					continue
				}
				if rec.Edition.Status != PaperEditionObserved && rec.Edition.Status != PaperEditionUnavailable {
					anomalies = append(anomalies, fmt.Sprintf("%s:%d: invalid edition status %q", expectedDay, lineNo, rec.Edition.Status))
					continue
				}
			}
			if rec.Kind == PaperObservationKindBacklogSample && rec.Backlog == nil {
				anomalies = append(anomalies, fmt.Sprintf("%s:%d: backlog_sample missing backlog payload", expectedDay, lineNo))
				continue
			}
			slotAt, err := parsePaperTimestamp(rec.SlotClock)
			if err != nil {
				anomalies = append(anomalies, fmt.Sprintf("%s:%d: invalid slot_clock %q", expectedDay, lineNo, rec.SlotClock))
				continue
			}
			if gotDay := slotAt.UTC().Format("2006-01-02"); gotDay != expectedDay {
				anomalies = append(anomalies, fmt.Sprintf("%s:%d: slot_clock %q belongs to UTC day %s", expectedDay, lineNo, rec.SlotClock, gotDay))
				continue
			}
			if slotAt.Before(from) || !slotAt.Before(to) {
				continue
			}
			wantSHA, err := computePaperObservationSHA256(rec)
			if err != nil || strings.TrimSpace(rec.ContentSHA256) == "" || rec.ContentSHA256 != wantSHA {
				anomalies = append(anomalies, fmt.Sprintf("%s:%d: content_sha256 mismatch (stored=%q computed=%q)", expectedDay, lineNo, rec.ContentSHA256, wantSHA))
				continue
			}
			id := strings.TrimSpace(rec.ObservationID)
			if id == "" {
				id = paperObservationID(rec.Kind, slotAt)
				rec.ObservationID = id
			}
			if existing, dup := seen[id]; dup {
				if existing.rec.ContentSHA256 != rec.ContentSHA256 {
					anomalies = append(anomalies, fmt.Sprintf("conflicting duplicate %s: kept %s, ignored %s", id, existing.rec.ContentSHA256, rec.ContentSHA256))
				}
				continue
			}
			seen[id] = parsedRecord{rec: rec, slotAt: slotAt}
		}
		if err := sc.Err(); err != nil {
			_ = rc.Close()
			s.paperObs.fileMu.RUnlock()
			return PaperObservationQueryResult{}, fmt.Errorf("paper observations: scan %s: %w", plainPath, err)
		}
		_ = rc.Close()
	}
	s.paperObs.fileMu.RUnlock()

	sortedEntries := make([]parsedRecord, 0, len(seen))
	editionSeen := map[string]PaperObservationRecord{}
	backlogSeen := map[string]PaperObservationRecord{}
	for _, entry := range seen {
		canonKey := entry.slotAt.UTC().Format(time.RFC3339Nano)
		switch entry.rec.Kind {
		case PaperObservationKindEditionCutoff:
			editionSeen[canonKey] = entry.rec
		case PaperObservationKindBacklogSample:
			backlogSeen[canonKey] = entry.rec
		}
		if kind == "" || entry.rec.Kind == kind {
			sortedEntries = append(sortedEntries, entry)
		}
	}
	// Sort chronologically by parsed time.Time (NOT ASCII string order, where
	// '.' < 'Z' would place 12:00:00.5Z before 12:00:00Z).
	sort.Slice(sortedEntries, func(i, j int) bool {
		if !sortedEntries[i].slotAt.Equal(sortedEntries[j].slotAt) {
			return sortedEntries[i].slotAt.Before(sortedEntries[j].slotAt)
		}
		if sortedEntries[i].rec.Kind != sortedEntries[j].rec.Kind {
			return sortedEntries[i].rec.Kind < sortedEntries[j].rec.Kind
		}
		return sortedEntries[i].rec.ObservationID < sortedEntries[j].rec.ObservationID
	})
	allRecords := make([]PaperObservationRecord, len(sortedEntries))
	for i, entry := range sortedEntries {
		allRecords[i] = entry.rec
	}

	// Compute exact expected UTC clock grids over [from, to) so downtime gaps
	// are always surfaced explicitly.
	expectedEdition := fixedUTCGrid(from, to, editionInterval)
	expectedBacklog := fixedUTCGrid(from, to, backlogInterval)

	cov := PaperObservationCoverage{
		ExpectedEditionSlots:     len(expectedEdition),
		UnavailableEditionClocks: []string{},
		MissingEditionSlots:      []string{},
		ExpectedBacklogSlots:     len(expectedBacklog),
		MissingBacklogSlots:      []string{},
	}
	for _, slot := range expectedEdition {
		if rec, ok := editionSeen[slot]; ok && rec.Edition != nil {
			switch rec.Edition.Status {
			case PaperEditionUnavailable:
				cov.UnavailableEditionSlots++
				cov.UnavailableEditionClocks = append(cov.UnavailableEditionClocks, slot)
			case PaperEditionObserved:
				cov.ObservedEditionSlots++
				if rec.Edition.QuietInterval {
					cov.QuietEditionSlots++
				}
			default:
				cov.MissingEditionSlotCount++
				cov.MissingEditionSlots = append(cov.MissingEditionSlots, slot)
			}
		} else {
			cov.MissingEditionSlotCount++
			cov.MissingEditionSlots = append(cov.MissingEditionSlots, slot)
		}
	}
	for _, slot := range expectedBacklog {
		if rec, ok := backlogSeen[slot]; ok && rec.Backlog != nil {
			cov.ObservedBacklogSlots++
			switch rec.Backlog.Status {
			case PaperBacklogObserved:
				cov.BacklogObservedCount++
			case PaperBacklogPartial:
				cov.BacklogPartialCount++
			default:
				cov.BacklogMissingCount++
			}
		} else {
			cov.MissingBacklogSlots = append(cov.MissingBacklogSlots, slot)
		}
	}

	truncated := false
	if limit > 0 && len(allRecords) > limit {
		allRecords = allRecords[:limit]
		truncated = true
	}

	// Build projected N0-ready views bounded consistently with allRecords.
	editionCutoffs := make([]PaperEditionCutoffView, 0)
	backlogSamples := make([]PaperBacklogSampleView, 0)
	for _, rec := range allRecords {
		switch rec.Kind {
		case PaperObservationKindEditionCutoff:
			view := PaperEditionCutoffView{
				EditionID:     rec.EditionID,
				Clock:         rec.SlotClock,
				SampleClock:   rec.SampleClock,
				ContentSHA256: rec.ContentSHA256,
			}
			if rec.Edition != nil {
				view.Status = rec.Edition.Status
				view.ExactAsOfSlot = rec.Edition.ExactAsOfSlot
				view.UnavailableReason = rec.Edition.UnavailableReason
				view.CanonicalDigest = rec.Edition.CanonicalDigest
				view.QuietInterval = rec.Edition.QuietInterval
				view.StoryCount = rec.Edition.CanonicalStoryCount
				view.ScoreOverlayStatus = rec.Edition.ScoreOverlayStatus
			}
			editionCutoffs = append(editionCutoffs, view)
		case PaperObservationKindBacklogSample:
			view := PaperBacklogSampleView{
				At:            rec.SlotClock,
				SampleClock:   rec.SampleClock,
				Status:        PaperBacklogMissing,
				ContentSHA256: rec.ContentSHA256,
			}
			if rec.Backlog != nil {
				view.Status = rec.Backlog.Status
				view.MissingReason = rec.Backlog.MissingReason
				view.QueueDepth = rec.Backlog.QueueDepth
				view.QueueWaitMS = rec.Backlog.QueueWaitMS
				view.QueueWaitExact = rec.Backlog.QueueWaitExact
			}
			backlogSamples = append(backlogSamples, view)
		}
	}

	return PaperObservationQueryResult{
		Schema:                 PaperObservationWindowSchema,
		From:                   from.Format(time.RFC3339Nano),
		To:                     to.Format(time.RFC3339Nano),
		EditionIntervalSeconds: int64(editionInterval / time.Second),
		BacklogIntervalSeconds: int64(backlogInterval / time.Second),
		Truncated:              truncated,
		Records:                allRecords,
		Coverage:               cov,
		EditionCutoffs:         editionCutoffs,
		BacklogSamples:         backlogSamples,
		Anomalies:              anomalies,
	}, nil
}

// fixedUTCGrid returns every exact UTC multiple of step in [from, to).
func fixedUTCGrid(from, to time.Time, step time.Duration) []string {
	if step <= 0 || !to.After(from) {
		return []string{}
	}
	first := from.UTC().Truncate(step)
	if first.Before(from.UTC()) {
		first = first.Add(step)
	}
	out := []string{}
	for t := first; t.Before(to.UTC()); t = t.Add(step) {
		out = append(out, t.Format(time.RFC3339))
	}
	return out
}
