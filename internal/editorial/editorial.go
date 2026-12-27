// Package editorial implements bounded incremental editorial projections and
// fixed-head/fixed-clock witnesses. Each event has a tape-like sequence and an
// idempotency key; Apply writes events and the affected story read models plus
// the cursor in one SQLite transaction. Out-of-order arrivals recompute only
// their affected stories in canonical (sequence, op id) order, so an
// incremental read equals a full reconstruction at the same head, clock,
// calibration and eligibility. No wall clock is read inside the reducer: the
// witness clock is explicit. The package does not infer missing scores or
// forecasts (explicit zero and absent are distinct), binds each forecast to
// its exact revision so a queued old revision cannot inherit a later forecast,
// and keeps corrections, supersession and withdrawal as rendered history.
package editorial

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

const (
	SchemaName = "choir.editorial-projection.v1"

	KindRevisionQueued     = "revision.queued"
	KindRevisionPublished  = "revision.published"
	KindRevisionCorrected  = "revision.corrected"
	KindRevisionSuperseded = "revision.superseded"
	KindRevisionWithdrawn  = "revision.withdrawn"
	KindForecastRecorded   = "forecast.recorded"
	KindScoreRecorded      = "score.recorded"
)

var (
	ErrInvalidEvent = errors.New("editorial: invalid event")
	ErrDuplicate    = errors.New("editorial: conflicting duplicate op")
	ErrStaleHead    = errors.New("editorial: witness head is behind the applied cursor")
	ErrFutureHead   = errors.New("editorial: witness head is ahead of the applied cursor")
)

// Event is one editorial input. Pointer scores/probabilities distinguish an
// explicit zero from absent (nil). Sequence is the fixed tape/event order,
// independent of arrival order. ForecastRevisionID binds a forecast to one
// exact revision; it is never inherited by another revision.
type Event struct {
	OpID                 string     `json:"op_id"`
	Sequence             uint64     `json:"sequence"`
	Kind                 string     `json:"kind"`
	StoryID              string     `json:"story_id,omitempty"`
	RevisionID           string     `json:"revision_id,omitempty"`
	DocID                string     `json:"doc_id,omitempty"`
	Section              string     `json:"section,omitempty"`
	Version              int        `json:"version,omitempty"`
	ParentRevisionID     string     `json:"parent_revision_id,omitempty"`
	CorrectsRevisionID   string     `json:"corrects_revision_id,omitempty"`
	SupersedesRevisionID string     `json:"supersedes_revision_id,omitempty"`
	WithdrawsRevisionID  string     `json:"withdraws_revision_id,omitempty"`
	ContentDigest        string     `json:"content_digest,omitempty"`
	Eligibility          string     `json:"eligibility,omitempty"`
	HistoricalRef        string     `json:"historical_ref,omitempty"`
	ForecastID           string     `json:"forecast_id,omitempty"`
	ForecastRevisionID   string     `json:"forecast_revision_id,omitempty"`
	Probability          *float64   `json:"probability,omitempty"`
	ForecastBasis        string     `json:"forecast_basis,omitempty"`
	ExpiresAt            *time.Time `json:"expires_at,omitempty"`
	Calibration          string     `json:"calibration,omitempty"`
	Score                *float64   `json:"score,omitempty"`
	ScoreBasis           string     `json:"score_basis,omitempty"`
	OccurredAt           time.Time  `json:"occurred_at,omitempty"`
}

func (e Event) Validate() error {
	if strings.TrimSpace(e.OpID) == "" || e.Sequence == 0 {
		return fmt.Errorf("%w: op_id and positive sequence are required", ErrInvalidEvent)
	}
	if strings.ContainsAny(e.OpID, "\x00\r\n") {
		return fmt.Errorf("%w: invalid op_id", ErrInvalidEvent)
	}
	needRevision := func() error {
		if strings.TrimSpace(e.RevisionID) == "" || strings.TrimSpace(e.StoryID) == "" {
			return fmt.Errorf("%w: revision and story id required for %s", ErrInvalidEvent, e.Kind)
		}
		return nil
	}
	switch e.Kind {
	case KindRevisionQueued, KindRevisionPublished:
		if err := needRevision(); err != nil {
			return err
		}
		if strings.TrimSpace(e.Section) == "" || strings.TrimSpace(e.ContentDigest) == "" {
			return fmt.Errorf("%w: section and content digest required", ErrInvalidEvent)
		}
	case KindRevisionCorrected, KindRevisionSuperseded:
		if err := needRevision(); err != nil {
			return err
		}
		if (e.Kind == KindRevisionCorrected && strings.TrimSpace(e.CorrectsRevisionID) == "") ||
			(e.Kind == KindRevisionSuperseded && strings.TrimSpace(e.SupersedesRevisionID) == "") {
			return fmt.Errorf("%w: correction/supersession target required", ErrInvalidEvent)
		}
	case KindRevisionWithdrawn:
		if strings.TrimSpace(e.WithdrawsRevisionID) == "" {
			return fmt.Errorf("%w: withdrawal target required", ErrInvalidEvent)
		}
	case KindForecastRecorded:
		if strings.TrimSpace(e.ForecastID) == "" || strings.TrimSpace(e.ForecastRevisionID) == "" {
			return fmt.Errorf("%w: forecast id and exact revision id required", ErrInvalidEvent)
		}
		if e.Probability == nil {
			return fmt.Errorf("%w: forecast probability must be explicit (use a pointer for zero)", ErrInvalidEvent)
		}
		if *e.Probability < 0 || *e.Probability > 1 {
			return fmt.Errorf("%w: probability out of range", ErrInvalidEvent)
		}
	case KindScoreRecorded:
		if strings.TrimSpace(e.RevisionID) == "" {
			return fmt.Errorf("%w: score revision id required", ErrInvalidEvent)
		}
		if e.Score == nil {
			return fmt.Errorf("%w: score must be explicit (use a pointer for zero)", ErrInvalidEvent)
		}
		if strings.TrimSpace(e.ScoreBasis) == "" {
			return fmt.Errorf("%w: score basis required", ErrInvalidEvent)
		}
	default:
		return fmt.Errorf("%w: unknown kind %q", ErrInvalidEvent, e.Kind)
	}
	return nil
}

func (e Event) canonicalHash() (string, error) {
	raw, err := json.Marshal(e)
	if err != nil {
		return "", err
	}
	return shaHex(raw), nil
}

// Cursor is the committed incremental cursor. It changes in the same
// transaction as the events and story read models.
type Cursor struct {
	HeadSequence uint64    `json:"head_sequence"`
	EventCount   int       `json:"event_count"`
	BatchCount   int       `json:"batch_count"`
	Digest       string    `json:"digest"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// Projection is a SQLite incremental editorial read model.
type Projection struct {
	db   *sql.DB
	path string
	now  func() time.Time
}

const projectionDDL = `
CREATE TABLE IF NOT EXISTS editorial_meta (
  key TEXT PRIMARY KEY,
  value TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS editorial_events (
  op_id TEXT PRIMARY KEY,
  sequence INTEGER NOT NULL,
  kind TEXT NOT NULL,
  story_id TEXT NOT NULL DEFAULT '',
  revision_id TEXT NOT NULL DEFAULT '',
  event_json TEXT NOT NULL,
  event_hash TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_editorial_events_story ON editorial_events(story_id, sequence, op_id);
CREATE TABLE IF NOT EXISTS editorial_stories (
  story_id TEXT PRIMARY KEY,
  state_json TEXT NOT NULL,
  state_hash TEXT NOT NULL,
  max_sequence INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS editorial_cursor (
  id INTEGER PRIMARY KEY CHECK (id = 1),
  head_sequence INTEGER NOT NULL,
  event_count INTEGER NOT NULL,
  batch_count INTEGER NOT NULL,
  digest TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
`

func Open(path string) (*Projection, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return nil, errors.New("editorial: path required")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	if _, err := db.Exec(cursorPragmas()); err != nil {
		db.Close()
		return nil, err
	}
	if _, err := db.Exec(projectionDDL); err != nil {
		db.Close()
		return nil, fmt.Errorf("editorial: schema: %w", err)
	}
	p := &Projection{db: db, path: path, now: func() time.Time { return time.Now().UTC() }}
	if _, err := db.Exec(`INSERT INTO editorial_meta(key, value) VALUES ('schema', ?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, SchemaName); err != nil {
		db.Close()
		return nil, err
	}
	if _, err := db.Exec(`INSERT OR IGNORE INTO editorial_cursor(id, head_sequence, event_count, batch_count, digest, updated_at) VALUES (1,0,0,0,'',?)`, p.now().Format(time.RFC3339Nano)); err != nil {
		db.Close()
		return nil, err
	}
	return p, nil
}

func cursorPragmas() string { return "PRAGMA journal_mode=WAL; PRAGMA busy_timeout=5000;" }

func (p *Projection) Close() error {
	if p == nil || p.db == nil {
		return nil
	}
	return p.db.Close()
}

func (p *Projection) Path() string { return p.path }

func (p *Projection) SetClock(now func() time.Time) {
	if p != nil && now != nil {
		p.now = now
	}
}

func (p *Projection) Cursor(ctx context.Context) (Cursor, error) {
	var c Cursor
	var updated string
	err := p.db.QueryRowContext(ctx, `SELECT head_sequence, event_count, batch_count, digest, updated_at FROM editorial_cursor WHERE id=1`).Scan(&c.HeadSequence, &c.EventCount, &c.BatchCount, &c.Digest, &updated)
	if err != nil {
		return Cursor{}, err
	}
	c.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updated)
	return c, nil
}

// failureHook is a test seam inside Apply's transaction.
var failureHook func() error

// Apply ingests a batch of events and commits events, affected story read
// models, and the cursor in one transaction. Duplicate delivery of the same
// op with identical content is a no-op; the same op with different content is
// refused. Out-of-order events recompute only their affected stories in
// canonical order. Any validation or commit failure rolls back everything.
func (p *Projection) Apply(ctx context.Context, events []Event) (Cursor, error) {
	if p == nil || p.db == nil {
		return Cursor{}, errors.New("editorial: nil projection")
	}
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return Cursor{}, err
		}
	}
	for i := range events {
		if err := events[i].Validate(); err != nil {
			return Cursor{}, fmt.Errorf("event %d: %w", i, err)
		}
	}
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return Cursor{}, err
	}
	defer tx.Rollback()
	cur, err := readCursorTx(ctx, tx)
	if err != nil {
		return Cursor{}, err
	}
	affected := map[string]bool{}
	added := 0
	head := cur.HeadSequence
	for _, ev := range events {
		hash, err := ev.canonicalHash()
		if err != nil {
			return Cursor{}, err
		}
		raw, err := json.Marshal(ev)
		if err != nil {
			return Cursor{}, err
		}
		var existingHash string
		err = tx.QueryRowContext(ctx, `SELECT event_hash FROM editorial_events WHERE op_id=?`, ev.OpID).Scan(&existingHash)
		if err == nil {
			if existingHash != hash {
				return Cursor{}, fmt.Errorf("%w: %s", ErrDuplicate, ev.OpID)
			}
			continue
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return Cursor{}, err
		}
		storyID := storyOf(ev)
		if storyID == "" {
			return Cursor{}, fmt.Errorf("%w: %s has no story", ErrInvalidEvent, ev.OpID)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO editorial_events(op_id, sequence, kind, story_id, revision_id, event_json, event_hash) VALUES (?,?,?,?,?,?,?)`,
			ev.OpID, ev.Sequence, ev.Kind, storyID, revisionOf(ev), string(raw), hash); err != nil {
			return Cursor{}, err
		}
		affected[storyID] = true
		added++
		if ev.Sequence > head {
			head = ev.Sequence
		}
	}
	// Recompute each affected story from all ingested events for it in
	// canonical order, bounded to its own event rows.
	for storyID := range affected {
		if failureHook != nil {
			if err := failureHook(); err != nil {
				return Cursor{}, err
			}
		}
		state, err := materializeStoryTx(ctx, tx, storyID)
		if err != nil {
			return Cursor{}, err
		}
		raw, err := json.Marshal(state)
		if err != nil {
			return Cursor{}, err
		}
		stateHash := shaHex(raw)
		maxSeq := state.MaxSequence
		if _, err := tx.ExecContext(ctx, `INSERT INTO editorial_stories(story_id, state_json, state_hash, max_sequence) VALUES (?,?,?,?)
			ON CONFLICT(story_id) DO UPDATE SET state_json=excluded.state_json, state_hash=excluded.state_hash, max_sequence=excluded.max_sequence`,
			storyID, string(raw), stateHash, maxSeq); err != nil {
			return Cursor{}, err
		}
	}
	cur.HeadSequence = head
	cur.EventCount += added
	cur.BatchCount++
	cur.Digest = cursorDigest(cur, affected)
	cur.UpdatedAt = p.now().UTC()
	if _, err := tx.ExecContext(ctx, `UPDATE editorial_cursor SET head_sequence=?, event_count=?, batch_count=?, digest=?, updated_at=? WHERE id=1`,
		cur.HeadSequence, cur.EventCount, cur.BatchCount, cur.Digest, cur.UpdatedAt.Format(time.RFC3339Nano)); err != nil {
		return Cursor{}, err
	}
	if err := tx.Commit(); err != nil {
		return Cursor{}, err
	}
	return cur, nil
}

func readCursorTx(ctx context.Context, tx *sql.Tx) (Cursor, error) {
	var c Cursor
	var updated string
	err := tx.QueryRowContext(ctx, `SELECT head_sequence, event_count, batch_count, digest, updated_at FROM editorial_cursor WHERE id=1`).Scan(&c.HeadSequence, &c.EventCount, &c.BatchCount, &c.Digest, &updated)
	if err != nil {
		return Cursor{}, err
	}
	c.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updated)
	return c, nil
}

func cursorDigest(c Cursor, affected map[string]bool) string {
	names := make([]string, 0, len(affected))
	for s := range affected {
		names = append(names, s)
	}
	sort.Strings(names)
	return shaHex([]byte(fmt.Sprintf("cursor:%d:%d:%d:%s", c.HeadSequence, c.EventCount, c.BatchCount, strings.Join(names, ","))))
}

func storyOf(ev Event) string {
	if strings.TrimSpace(ev.StoryID) != "" {
		return ev.StoryID
	}
	return ""
}

func revisionOf(ev Event) string {
	switch ev.Kind {
	case KindRevisionWithdrawn:
		return ev.WithdrawsRevisionID
	case KindForecastRecorded:
		return ev.ForecastRevisionID
	default:
		return ev.RevisionID
	}
}

func materializeStoryTx(ctx context.Context, tx *sql.Tx, storyID string) (storyState, error) {
	rows, err := tx.QueryContext(ctx, `SELECT event_json FROM editorial_events WHERE story_id=? ORDER BY sequence ASC, op_id ASC`, storyID)
	if err != nil {
		return storyState{}, err
	}
	defer rows.Close()
	var events []Event
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return storyState{}, err
		}
		var ev Event
		if err := json.Unmarshal([]byte(raw), &ev); err != nil {
			return storyState{}, err
		}
		events = append(events, ev)
	}
	if err := rows.Err(); err != nil {
		return storyState{}, err
	}
	return computeStory(storyID, events), nil
}

// WitnessOptions fixes the head, clock, calibration and eligibility of a
// witness. No wall clock is read.
type WitnessOptions struct {
	Head        uint64
	Clock       time.Time
	Calibration string
	Eligibility string
}

// Witness is a deterministic fixed-head/fixed-clock editorial witness.
type Witness struct {
	Schema      string          `json:"schema"`
	Head        uint64          `json:"head"`
	Clock       string          `json:"clock"`
	Calibration string          `json:"calibration"`
	Eligibility string          `json:"eligibility"`
	Stories     []WitnessStory  `json:"stories"`
	Historical  []HistoricalRef `json:"historical_refs"`
	Digest      string          `json:"digest"`
}

type WitnessStory struct {
	StoryID      string            `json:"story_id"`
	Lead         bool              `json:"lead"`
	LeadRevision string            `json:"lead_revision"`
	Section      string            `json:"section"`
	LeadBasis    string            `json:"lead_basis"`
	OrderedIDs   []string          `json:"ordered_ids"`
	Revisions    []WitnessRevision `json:"revisions"`
	Forecasts    []WitnessForecast `json:"forecasts"`
	Historical   []HistoricalRef   `json:"historical_refs,omitempty"`

	leadScorePresent    bool
	leadScore           float64
	leadForecastExpired bool
}

type WitnessRevision struct {
	RevisionID    string  `json:"revision_id"`
	Status        string  `json:"status"`
	Section       string  `json:"section"`
	Eligibility   string  `json:"eligibility"`
	ContentDigest string  `json:"content_digest"`
	ScorePresent  bool    `json:"score_present"`
	Score         float64 `json:"score"`
	ScoreBasis    string  `json:"score_basis"`
}

type WitnessForecast struct {
	ForecastID         string  `json:"forecast_id"`
	RevisionID         string  `json:"revision_id"`
	Probability        float64 `json:"probability"`
	ProbabilityPresent bool    `json:"probability_present"`
	Basis              string  `json:"basis"`
	Calibration        string  `json:"calibration"`
	ExpiresAt          string  `json:"expires_at,omitempty"`
	Expired            bool    `json:"expired"`
	HistoricalRef      string  `json:"historical_ref,omitempty"`
}

type HistoricalRef struct {
	Ref string `json:"ref"`
}

type revisionState struct {
	RevisionID    string
	StoryID       string
	DocID         string
	Section       string
	Version       int
	Eligibility   string
	ContentDigest string
	Status        string
	HistoricalRef string
	ScorePresent  bool
	Score         float64
	ScoreBasis    string
	Forecasts     []forecastState
}

type forecastState struct {
	ForecastID  string
	RevisionID  string
	Probability float64
	Basis       string
	Calibration string
	ExpiresAt   *time.Time
}

type storyState struct {
	StoryID     string
	MaxSequence uint64
	Revisions   map[string]*revisionState
	Forecasts   map[string]forecastState
}

func computeStory(storyID string, events []Event) storyState {
	st := storyState{StoryID: storyID, Revisions: map[string]*revisionState{}, Forecasts: map[string]forecastState{}}
	ensureRev := func(ev Event, revID string) *revisionState {
		r := st.Revisions[revID]
		if r == nil {
			r = &revisionState{RevisionID: revID, StoryID: storyID}
			st.Revisions[revID] = r
		}
		return r
	}
	for _, ev := range events {
		if ev.Sequence > st.MaxSequence {
			st.MaxSequence = ev.Sequence
		}
		switch ev.Kind {
		case KindRevisionQueued, KindRevisionPublished:
			r := ensureRev(ev, ev.RevisionID)
			r.DocID = ev.DocID
			r.Section = ev.Section
			r.Version = ev.Version
			r.Eligibility = ev.Eligibility
			r.ContentDigest = ev.ContentDigest
			if ev.HistoricalRef != "" {
				r.HistoricalRef = ev.HistoricalRef
			}
			if ev.Kind == KindRevisionQueued {
				if r.Status == "" {
					r.Status = "queued"
				}
			} else {
				r.Status = "published"
			}
		case KindRevisionCorrected:
			if old := st.Revisions[ev.CorrectsRevisionID]; old != nil {
				old.Status = "corrected"
				if ev.HistoricalRef != "" {
					old.HistoricalRef = ev.HistoricalRef
				}
			}
			r := ensureRev(ev, ev.RevisionID)
			r.Section = ev.Section
			r.Version = ev.Version
			r.Eligibility = ev.Eligibility
			r.ContentDigest = ev.ContentDigest
			r.Status = "published"
		case KindRevisionSuperseded:
			if old := st.Revisions[ev.SupersedesRevisionID]; old != nil {
				old.Status = "superseded"
				if ev.HistoricalRef != "" {
					old.HistoricalRef = ev.HistoricalRef
				}
			}
			r := ensureRev(ev, ev.RevisionID)
			r.Section = ev.Section
			r.Version = ev.Version
			r.Eligibility = ev.Eligibility
			r.ContentDigest = ev.ContentDigest
			r.Status = "published"
		case KindRevisionWithdrawn:
			if r := st.Revisions[ev.WithdrawsRevisionID]; r != nil {
				r.Status = "withdrawn"
				r.HistoricalRef = ev.HistoricalRef
			}
		case KindForecastRecorded:
			st.Forecasts[ev.ForecastID] = forecastState{
				ForecastID: ev.ForecastID, RevisionID: ev.ForecastRevisionID,
				Probability: *ev.Probability, Basis: ev.ForecastBasis, Calibration: ev.Calibration, ExpiresAt: ev.ExpiresAt,
			}
		case KindScoreRecorded:
			r := ensureRev(ev, ev.RevisionID)
			r.ScorePresent = true
			r.Score = *ev.Score
			r.ScoreBasis = ev.ScoreBasis
		}
	}
	return st
}

// Witness computes the deterministic editorial view at exactly opts.Head and
// opts.Clock. It refuses a head behind or ahead of the applied cursor
// (stale/future witness) rather than leaking later events or returning empty.
func (p *Projection) Witness(ctx context.Context, opts WitnessOptions) (Witness, error) {
	if p == nil || p.db == nil {
		return Witness{}, errors.New("editorial: nil projection")
	}
	if opts.Head == 0 {
		return Witness{}, fmt.Errorf("%w: head required", ErrInvalidEvent)
	}
	clock := opts.Clock
	if clock.IsZero() {
		return Witness{}, fmt.Errorf("%w: explicit witness clock required", ErrInvalidEvent)
	}
	clock = clock.UTC()
	cur, err := p.Cursor(ctx)
	if err != nil {
		return Witness{}, err
	}
	if opts.Head < cur.HeadSequence {
		return Witness{}, fmt.Errorf("%w: requested %d, cursor %d", ErrStaleHead, opts.Head, cur.HeadSequence)
	}
	if opts.Head > cur.HeadSequence {
		return Witness{}, fmt.Errorf("%w: requested %d, cursor %d", ErrFutureHead, opts.Head, cur.HeadSequence)
	}
	rows, err := p.db.QueryContext(ctx, `SELECT state_json FROM editorial_stories ORDER BY story_id ASC`)
	if err != nil {
		return Witness{}, err
	}
	defer rows.Close()
	var states []storyState
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return Witness{}, err
		}
		var st storyState
		if err := json.Unmarshal([]byte(raw), &st); err != nil {
			return Witness{}, err
		}
		states = append(states, st)
	}
	if err := rows.Err(); err != nil {
		return Witness{}, err
	}
	return buildWitness(states, opts.Head, clock, opts.Calibration, opts.Eligibility), nil
}

func buildWitness(states []storyState, head uint64, clock time.Time, calibration, eligibility string) Witness {
	w := Witness{Schema: SchemaName, Head: head, Clock: clock.UTC().Format(time.RFC3339Nano), Calibration: calibration, Eligibility: eligibility}
	var allHist []HistoricalRef
	for _, st := range states {
		if st.MaxSequence > head {
			continue
		}
		ws, hist := witnessStory(st, clock, calibration, eligibility)
		if ws == nil {
			allHist = append(allHist, hist...)
			continue
		}
		w.Stories = append(w.Stories, *ws)
		allHist = append(allHist, hist...)
		w.Historical = append(w.Historical, hist...)
	}
	sort.SliceStable(w.Stories, func(i, j int) bool {
		a, b := w.Stories[i], w.Stories[j]
		// Lead sort: scored before absent; higher score first; then section,
		// then story id, deterministic ties.
		if a.leadScorePresent != b.leadScorePresent {
			return a.leadScorePresent
		}
		if a.leadScorePresent && a.leadScore != b.leadScore {
			return a.leadScore > b.leadScore
		}
		if a.Section != b.Section {
			return a.Section < b.Section
		}
		return a.StoryID < b.StoryID
	})
	if len(w.Stories) > 0 {
		first := w.Stories[0]
		w.Stories[0].Lead = true
		w.Stories[0].LeadBasis = leadBasis(first, true)
		for i := 1; i < len(w.Stories); i++ {
			w.Stories[i].LeadBasis = leadBasis(w.Stories[i], false)
		}
	}
	sort.Slice(allHist, func(i, j int) bool { return allHist[i].Ref < allHist[j].Ref })
	w.Historical = dedupeHistorical(allHist)
	if len(w.Historical) == 0 {
		w.Historical = []HistoricalRef{}
	}
	// Strip helper fields before hashing/witness output.
	type cleanStory struct {
		StoryID      string            `json:"story_id"`
		Lead         bool              `json:"lead"`
		LeadRevision string            `json:"lead_revision"`
		Section      string            `json:"section"`
		LeadBasis    string            `json:"lead_basis"`
		OrderedIDs   []string          `json:"ordered_ids"`
		Revisions    []WitnessRevision `json:"revisions"`
		Forecasts    []WitnessForecast `json:"forecasts"`
		Historical   []HistoricalRef   `json:"historical_refs,omitempty"`
	}
	cleaned := make([]cleanStory, 0, len(w.Stories))
	for _, s := range w.Stories {
		cleaned = append(cleaned, cleanStory{
			StoryID: s.StoryID, Lead: s.Lead, LeadRevision: s.LeadRevision, Section: s.Section,
			LeadBasis: s.LeadBasis, OrderedIDs: s.OrderedIDs, Revisions: s.Revisions, Forecasts: s.Forecasts, Historical: s.Historical,
		})
	}
	body := struct {
		Schema      string          `json:"schema"`
		Head        uint64          `json:"head"`
		Clock       string          `json:"clock"`
		Calibration string          `json:"calibration"`
		Eligibility string          `json:"eligibility"`
		Stories     []cleanStory    `json:"stories"`
		Historical  []HistoricalRef `json:"historical_refs"`
	}{Schema: w.Schema, Head: w.Head, Clock: w.Clock, Calibration: w.Calibration, Eligibility: w.Eligibility, Stories: cleaned, Historical: w.Historical}
	raw, _ := json.Marshal(body)
	w.Digest = shaHex(raw)
	// Keep helper fields out of serialized witness through a custom marshal
	// below; they are unexported so encoding/json ignores them anyway.
	return w
}

func witnessStory(st storyState, clock time.Time, calibration, eligibility string) (*WitnessStory, []HistoricalRef) {
	if len(st.Revisions) == 0 {
		return nil, nil
	}
	revIDs := make([]string, 0, len(st.Revisions))
	for id := range st.Revisions {
		revIDs = append(revIDs, id)
	}
	sort.Slice(revIDs, func(i, j int) bool {
		a, b := st.Revisions[revIDs[i]], st.Revisions[revIDs[j]]
		if a.Version != b.Version {
			return a.Version < b.Version
		}
		return a.RevisionID < b.RevisionID
	})
	ws := &WitnessStory{StoryID: st.StoryID, OrderedIDs: append([]string(nil), revIDs...)}
	var hist []HistoricalRef
	var current *revisionState
	for _, id := range revIDs {
		r := st.Revisions[id]
		if r.Status != "published" && r.Status != "corrected" && r.Status != "superseded" && r.Status != "withdrawn" && r.Status != "queued" {
			r.Status = "queued"
		}
		if r.Status == "corrected" || r.Status == "superseded" || r.Status == "withdrawn" {
			ref := r.HistoricalRef
			if ref == "" {
				ref = fmt.Sprintf("revision:%s:%s", r.RevisionID, r.Status)
			}
			hist = append(hist, HistoricalRef{Ref: ref})
			ws.Historical = append(ws.Historical, HistoricalRef{Ref: ref})
		}
		if r.Status != "published" {
			continue
		}
		if r.Eligibility != "" && eligibility != "" && r.Eligibility != eligibility {
			continue
		}
		if current == nil || r.Version > current.Version || (r.Version == current.Version && r.RevisionID > current.RevisionID) {
			current = r
		}
	}
	// All revisions are rendered in ordered_ids order; active published
	// revisions render as revisions; historical statuses remain refs.
	for _, id := range revIDs {
		r := st.Revisions[id]
		ws.Revisions = append(ws.Revisions, WitnessRevision{
			RevisionID: r.RevisionID, Status: r.Status, Section: r.Section, Eligibility: r.Eligibility,
			ContentDigest: r.ContentDigest, ScorePresent: r.ScorePresent, Score: r.Score, ScoreBasis: r.ScoreBasis,
		})
	}
	// Forecasts: bound to exact revision; include all forecasts for story's
	// revisions in deterministic order, with expiry evaluated at clock.
	fcIDs := make([]string, 0, len(st.Forecasts))
	for id := range st.Forecasts {
		fcIDs = append(fcIDs, id)
	}
	sort.Strings(fcIDs)
	for _, id := range fcIDs {
		fc := st.Forecasts[id]
		if _, ok := st.Revisions[fc.RevisionID]; !ok {
			continue
		}
		if calibration != "" && fc.Calibration != "" && fc.Calibration != calibration {
			// A forecast with another calibration basis is not silently
			// substituted; it is omitted from this calibration's witness.
			continue
		}
		expired := false
		expStr := ""
		if fc.ExpiresAt != nil {
			expStr = fc.ExpiresAt.UTC().Format(time.RFC3339Nano)
			expired = !clock.Before(fc.ExpiresAt.UTC())
		}
		wf := WitnessForecast{
			ForecastID: fc.ForecastID, RevisionID: fc.RevisionID,
			Probability: fc.Probability, ProbabilityPresent: true,
			Basis: fc.Basis, Calibration: fc.Calibration, ExpiresAt: expStr, Expired: expired,
		}
		if expired {
			wf.HistoricalRef = fmt.Sprintf("forecast:%s:revision:%s:expired@%s", fc.ForecastID, fc.RevisionID, expStr)
			hist = append(hist, HistoricalRef{Ref: wf.HistoricalRef})
		}
		ws.Forecasts = append(ws.Forecasts, wf)
	}
	if current == nil {
		if len(ws.Historical) == 0 && len(hist) == 0 {
			ws.Historical = []HistoricalRef{}
		}
		// A story with only queued/withdrawn revisions is not active; still
		// avoid rendering it as a lead story.
		return nil, hist
	}
	ws.LeadRevision = current.RevisionID
	ws.Section = current.Section
	ws.leadScorePresent = current.ScorePresent
	ws.leadScore = current.Score
	ws.leadForecastExpired = false
	// Lead basis records explicit score presence/basis and exact forecast
	// binding; a queued revision never inherits another revision's forecast.
	basisParts := []string{fmt.Sprintf("revision=%s", current.RevisionID)}
	if current.ScorePresent {
		basisParts = append(basisParts, fmt.Sprintf("score=%g", current.Score), "score_basis="+current.ScoreBasis)
	} else {
		basisParts = append(basisParts, "score=absent")
	}
	for _, fc := range st.Forecasts {
		if fc.RevisionID != current.RevisionID {
			continue
		}
		if calibration != "" && fc.Calibration != "" && fc.Calibration != calibration {
			continue
		}
		expired := fc.ExpiresAt != nil && !clock.Before(fc.ExpiresAt.UTC())
		basisParts = append(basisParts, fmt.Sprintf("forecast=%s:%g:%s:expired=%t", fc.ForecastID, fc.Probability, fc.Calibration, expired))
	}
	ws.LeadBasis = strings.Join(basisParts, ";")
	return ws, hist
}

// WitnessStory helper fields are unexported so the JSON witness does not
// carry ranking internals; leadBasis uses exported fields.
func leadBasis(s WitnessStory, lead bool) string {
	basis := s.LeadBasis
	if basis == "" {
		basis = "revision=" + s.LeadRevision
	}
	if lead {
		return "lead;" + basis
	}
	return basis
}

func dedupeHistorical(in []HistoricalRef) []HistoricalRef {
	seen := map[string]bool{}
	out := []HistoricalRef{}
	for _, h := range in {
		if h.Ref == "" || seen[h.Ref] {
			continue
		}
		seen[h.Ref] = true
		out = append(out, h)
	}
	return out
}

// FullWitness computes the same witness purely from the event list, without
// any incremental read model. It is the reconstruction oracle for parity tests
// and for a lost index rebuild comparison.
func FullWitness(events []Event, opts WitnessOptions) (Witness, error) {
	if opts.Head == 0 || opts.Clock.IsZero() {
		return Witness{}, fmt.Errorf("%w: head and explicit clock required", ErrInvalidEvent)
	}
	seen := map[string]string{}
	byStory := map[string][]Event{}
	head := uint64(0)
	for i, ev := range events {
		if err := ev.Validate(); err != nil {
			return Witness{}, fmt.Errorf("event %d: %w", i, err)
		}
		hash, err := ev.canonicalHash()
		if err != nil {
			return Witness{}, err
		}
		if prev, ok := seen[ev.OpID]; ok {
			if prev != hash {
				return Witness{}, fmt.Errorf("%w: %s", ErrDuplicate, ev.OpID)
			}
			continue
		}
		seen[ev.OpID] = hash
		if ev.Sequence > opts.Head {
			continue
		}
		if ev.Sequence > head {
			head = ev.Sequence
		}
		storyID := storyOf(ev)
		byStory[storyID] = append(byStory[storyID], ev)
	}
	states := make([]storyState, 0, len(byStory))
	for storyID, evs := range byStory {
		sort.Slice(evs, func(i, j int) bool {
			if evs[i].Sequence != evs[j].Sequence {
				return evs[i].Sequence < evs[j].Sequence
			}
			return evs[i].OpID < evs[j].OpID
		})
		st := computeStory(storyID, evs)
		if st.MaxSequence > opts.Head {
			st.MaxSequence = opts.Head
		}
		states = append(states, st)
	}
	sort.Slice(states, func(i, j int) bool { return states[i].StoryID < states[j].StoryID })
	return buildWitness(states, opts.Head, opts.Clock.UTC(), opts.Calibration, opts.Eligibility), nil
}

// Rebuild constructs a fresh incremental projection at path from the full
// event log and returns it. The target must not already exist (no silent
// overwrite). It applies all events in canonical order, so a lost read model
// is rebuildable from the log and produces the same cursor/witness.
func Rebuild(ctx context.Context, path string, events []Event) (*Projection, error) {
	if _, err := os.Stat(path); err == nil {
		return nil, fmt.Errorf("editorial: rebuild refuses existing projection %s", path)
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	sorted := append([]Event(nil), events...)
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].Sequence != sorted[j].Sequence {
			return sorted[i].Sequence < sorted[j].Sequence
		}
		return sorted[i].OpID < sorted[j].OpID
	})
	p, err := Open(path)
	if err != nil {
		return nil, err
	}
	if len(sorted) == 0 {
		return p, nil
	}
	if _, err := p.Apply(ctx, sorted); err != nil {
		_ = p.Close()
		_ = os.Remove(path)
		_ = os.Remove(path + "-wal")
		_ = os.Remove(path + "-shm")
		return nil, err
	}
	return p, nil
}

func shaHex(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}
