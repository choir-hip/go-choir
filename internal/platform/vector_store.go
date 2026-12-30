package platform

// Vectors in pgvector (docs/reference/EMBEDDINGGEMMA.md "The server",
// station V2 of docs/definitions/choir-night-exact-vectors-learning-2026-11-19.md).
//
// Two tables in corpusd's graph database beside the capture projection:
//
//	vec_story_passages  one row per passage of every published story version,
//	                    keyed (story_id, version_id, ordinal)
//	vec_captures        one row per public capture: its title and lead passage
//
// A vector row names the text it came from (text_sha, the SHA-256 of the
// passage text) and the model that made it (the GGUF's SHA-256), and a version
// or capture id never changes its text, so a vector cannot be taken for
// another text's. A vector outlives nothing: the worker's sweep removes the
// rows of a withdrawn story, a deleted or tombstoned capture, and a capture
// that became owner-private.
//
// One writer: corpusd alone writes these tables. The worker (vector_worker.go)
// and the import of the Mac's first pass (vector_import.go) end in the same
// two write functions after the same checks.
//
// Everything here is derived state. The authority is Store B and the text
// blobs; a lost table costs a re-embed and nothing else. The worker's list of
// work is derived at every pass from what has no vector (vector_worker.go);
// nothing is queued, and a restart resumes nothing.
//
// pgvector is created by the host (nix/postgresql.nix, as postgres: the
// extension is not trusted, so the application role cannot create it). The
// check below creates it only where the connecting role may (test clusters).

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"log"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/yusefmosiah/go-choir/internal/embedder"
)

const (
	vecStoryTable          = "vec_story_passages"
	vecCaptureTable        = "vec_captures"
	vecTakeTable           = "vec_takes"
	vecPodcastPassageTable = "vec_podcast_passages"
	vecPodcastClipTable    = "vec_podcast_clips"
	vecStoryIndex          = "idx_vsp_hnsw"
	vecCaptureIndex        = "idx_vc_hnsw"
	vecTakeIndex           = "idx_vtk_hnsw"
	vecPodcastPassageIndex = "idx_vpp_hnsw"
	vecPodcastClipIndex    = "idx_vpc_hnsw"
	vecImageCorpusTable    = "vec_image_corpus"
	vecImageCorpusIndex    = "idx_vic_hnsw"
	// Advisory lock keys of the index builds: one process builds an index
	// at a time, and a process that finds the lock taken goes on.
	vecStoryIndexLockKey          = 7330212470811
	vecCaptureIndexLockKey        = 7330212470812
	vecImageCorpusIndexLockKey    = 7330212470814
	vecTakeIndexLockKey           = 7330212470815
	vecPodcastPassageIndexLockKey = 7330212470816
	vecPodcastClipIndexLockKey    = 7330212470817
)

// The tables. A row with a NULL embedding and a non-empty refused is a passage
// (or a capture's lead) the embedder will not take: it keeps its version or
// capture out of the gap so the model is not asked again, until the model
// (the row's model column) changes; a search ignores it. Created only when
// absent: a CREATE TABLE or INDEX run on every pass would take locks that
// conflict with a concurrent HNSW build.
const vectorTablesDDL = `
CREATE TABLE IF NOT EXISTS vec_story_passages (
	story_id    TEXT NOT NULL,
	version_id  TEXT NOT NULL,
	ordinal     INTEGER NOT NULL,
	text_sha    TEXT NOT NULL,
	day         DATE NOT NULL,
	model       TEXT NOT NULL,
	embedding   halfvec(256),
	refused     TEXT NOT NULL DEFAULT '',
	embedded_on DATE NOT NULL,
	publish_mode TEXT NOT NULL DEFAULT 'auto',
	PRIMARY KEY (story_id, version_id, ordinal)
);
CREATE TABLE IF NOT EXISTS vec_captures (
	capture_id  TEXT NOT NULL PRIMARY KEY,
	owner_id    TEXT NOT NULL,
	computer_id TEXT NOT NULL,
	text_sha    TEXT NOT NULL,
	day         DATE NOT NULL,
	model       TEXT NOT NULL,
	embedding   halfvec(256),
	refused     TEXT NOT NULL DEFAULT '',
	embedded_on DATE NOT NULL
);
CREATE TABLE IF NOT EXISTS vec_takes (
	take_id           TEXT NOT NULL PRIMARY KEY,
	publisher_key     TEXT NOT NULL,
	responds_to_route TEXT NOT NULL DEFAULT '',
	text_sha          TEXT NOT NULL,
	day               DATE NOT NULL,
	model             TEXT NOT NULL,
	embedding         halfvec(256),
	refused           TEXT NOT NULL DEFAULT '',
	embedded_on       DATE NOT NULL
);
CREATE TABLE IF NOT EXISTS vec_podcast_passages (
	episode_id TEXT NOT NULL,
	ordinal    INTEGER NOT NULL,
	start_sec  DOUBLE PRECISION NOT NULL,
	end_sec    DOUBLE PRECISION NOT NULL,
	first_seg  INTEGER NOT NULL,
	last_seg   INTEGER NOT NULL,
	text_sha   TEXT NOT NULL,
	day        DATE NOT NULL,
	model      TEXT NOT NULL,
	embedding  halfvec(256),
	refused    TEXT NOT NULL DEFAULT '',
	embedded_on DATE NOT NULL,
	PRIMARY KEY (episode_id, ordinal)
);
CREATE TABLE IF NOT EXISTS vec_podcast_clips (
	clip_id     TEXT NOT NULL PRIMARY KEY,
	episode_id  TEXT NOT NULL,
	story_route TEXT NOT NULL,
	start_sec   DOUBLE PRECISION NOT NULL,
	end_sec     DOUBLE PRECISION NOT NULL,
	text_sha    TEXT NOT NULL,
	day         DATE NOT NULL,
	model       TEXT NOT NULL,
	embedding   halfvec(256),
	refused     TEXT NOT NULL DEFAULT '',
	embedded_on DATE NOT NULL
);
`

// vectorPlainIndexes are the btrees, each created only when pg_class lacks it.
var vectorPlainIndexes = []struct{ name, ddl string }{
	{"idx_vsp_version", `CREATE INDEX idx_vsp_version ON vec_story_passages(version_id)`},
	{"idx_vsp_day", `CREATE INDEX idx_vsp_day ON vec_story_passages(day)`},
	{"idx_vc_scope_day", `CREATE INDEX idx_vc_scope_day ON vec_captures(owner_id, computer_id, day)`},
	// the per-pass refused counts filter by model and refused
	{"idx_vsp_refused_model", `CREATE INDEX idx_vsp_refused_model ON vec_story_passages(model) WHERE refused <> ''`},
	{"idx_vc_refused_model", `CREATE INDEX idx_vc_refused_model ON vec_captures(model) WHERE refused <> ''`},
	{"idx_vtk_day", `CREATE INDEX idx_vtk_day ON vec_takes(day)`},
	{"idx_vtk_responds_to", `CREATE INDEX idx_vtk_responds_to ON vec_takes(responds_to_route)`},
	{"idx_vtk_refused_model", `CREATE INDEX idx_vtk_refused_model ON vec_takes(model) WHERE refused <> ''`},
	{"idx_vpp_episode", `CREATE INDEX idx_vpp_episode ON vec_podcast_passages(episode_id)`},
	{"idx_vpp_day", `CREATE INDEX idx_vpp_day ON vec_podcast_passages(day)`},
	{"idx_vpp_refused_model", `CREATE INDEX idx_vpp_refused_model ON vec_podcast_passages(model) WHERE refused <> ''`},
	{"idx_vpc_story_route", `CREATE INDEX idx_vpc_story_route ON vec_podcast_clips(story_route)`},
	{"idx_vpc_episode", `CREATE INDEX idx_vpc_episode ON vec_podcast_clips(episode_id)`},
	{"idx_vpc_day", `CREATE INDEX idx_vpc_day ON vec_podcast_clips(day)`},
	{"idx_vpc_refused_model", `CREATE INDEX idx_vpc_refused_model ON vec_podcast_clips(model) WHERE refused <> ''`},
}

// vectorState is the vector index's in-memory state: the embedder and the
// counts that coordinate the worker with searches. None of it is durable.
type vectorState struct {
	mu       sync.RWMutex
	embedder embedder.Embedder
	// queryEmbedder, when not nil, embeds search queries and nothing else.
	queryEmbedder embedder.Embedder
	ready         atomic.Bool
	// unsupported is why the installed pgvector is too old ("" when it is
	// not); set by ensureVectorTables, read by the search.
	unsupported atomic.Value
	kick        chan struct{}
	kickOnce    sync.Once
	// pending holds the ids of captures written since the worker last looked,
	// and wake tells an idle worker there are some (NoteCapturesWritten). In
	// memory only: a restart forgets them and the full pass finds them.
	pendMu   sync.Mutex
	pending  map[string]uint64 // id -> sequence of its latest naming
	pendSeq  uint64
	stepLog  stepSummary
	wake     chan struct{}
	wakeOnce sync.Once
	started  sync.Once
	// remaining is the last pass's count of rows still without a vector.
	remaining atomic.Int64
	importMu  sync.Mutex
	jobs      map[string]*VectorImportJob
	jobOrder  []string
	lastJob   string
	// inboxDeferred maps inbox files that could not be imported now and wait to
	// the time they were last tried; a file not waiting is taken before them, and
	// among them the one tried longest ago. In memory only: a restart forgets it,
	// which only makes every waiter new again.
	inboxDeferred map[string]time.Time
	// inboxShort counts, per inbox file, consecutive imports whose sample fell
	// short of the floor in a draw of only part of the file (countShortDraw).
	inboxShort map[string]int
	// Named ids of the other kinds written since the worker last looked, and
	// the process's fast-step versus backfill write counts (none durable).
	pendingStories     map[string]uint64
	pendingTakes       map[string]uint64
	pendingTranscripts map[string]uint64
	pendingClips       map[string]uint64
	writes             vectorWritePaths
	fastBusy           [5]atomic.Bool
	// storyModeChecked remembers that the one-time backfill of existing
	// publish_mode rows has run in this process.
	storyModeChecked atomic.Bool
	// Non-blocking telemetry write-error counters, synchronized async
	// embedding-usage writer, and in-flight purge tracker (K27 N0 GAP-N0-1/4).
	readinessWriteErrors atomic.Int64
	usageWriteErrors     atomic.Int64
	usageDropped         atomic.Int64
	usageWriterMu        sync.Mutex
	usageWriter          *embeddingUsageWriter
	usageWriterClosed    bool
	usagePurgeMu         sync.Mutex
	usageInFlight        map[uint64]*embedUsageInFlight
	usageInFlightSeq     uint64
	usageActivePurge     map[string]int
	usageWatermarkFloor  time.Time
	usageLatestAttempt   time.Time // protected by usagePurgeMu, advanced only by dispatch
	// Test seams (nil in production).
	usageWriteHook  func(context.Context, EmbeddingUsageRecord) error
	usageListHook   func() error
	capturePrepHook func()
}

// vectorPathCount counts rows embedded or refused through the fast named
// path and through the gap/backfill path. In memory only.
type vectorPathCount struct {
	Fast, Backfill atomic.Int64
}

type vectorWritePaths struct {
	Takes           vectorPathCount
	Stories         vectorPathCount
	Captures        vectorPathCount
	PodcastPassages vectorPathCount
	PodcastClips    vectorPathCount
}

func (v *vectorState) kickChan() chan struct{} {
	v.kickOnce.Do(func() { v.kick = make(chan struct{}, 1) })
	return v.kick
}

// SetEmbedder names the embedder the worker and the import use for documents.
// It also serves search queries when no query embedder is set
// (SetQueryEmbedder).
func (s *Store) SetEmbedder(e embedder.Embedder) {
	s.vec.mu.Lock()
	s.vec.embedder = e
	s.vec.mu.Unlock()
}

// SetQueryEmbedder names the embedder that embeds the text of a search query
// (nix/embedder.nix, the second unit). The worker, the import's sample and
// every other document embed keep using the embedder SetEmbedder names. With
// none set, queries go to that one embedder (tests, a developer's machine).
//
// A query never falls back to the bulk embedder when this one is down or
// slow: the vector half is then unavailable, as for any embedder that cannot
// answer. A fallback would put the query behind the worker's passages in the
// bulk unit's slots again, which is the defect this exists to remove
// (docs/problems/search-waits-four-seconds-behind-the-embed-worker-2026-11-19.md).
func (s *Store) SetQueryEmbedder(e embedder.Embedder) {
	s.vec.mu.Lock()
	s.vec.queryEmbedder = e
	s.vec.mu.Unlock()
}

// searchEmbedder is the embedder for a search query: the query embedder when
// one is set, else the one embedder.
func (s *Store) searchEmbedder() embedder.Embedder {
	emb, _ := s.searchEmbedderWithUnit()
	return emb
}

// searchEmbedderWithUnit returns the embedder for a search query alongside
// which host unit ("query" or "bulk") it targets.
func (s *Store) searchEmbedderWithUnit() (embedder.Embedder, string) {
	s.vec.mu.RLock()
	defer s.vec.mu.RUnlock()
	if s.vec.queryEmbedder != nil {
		return s.vec.queryEmbedder, EmbedderUnitQuery
	}
	return s.vec.embedder, EmbedderUnitBulk
}

func (s *Store) embedder() embedder.Embedder {
	s.vec.mu.RLock()
	defer s.vec.mu.RUnlock()
	return s.vec.embedder
}

// vectorPendingMax is the most capture ids the write path holds for the worker.
// It bounds memory, not work: when the set is full the OLDEST id is dropped
// (the event flush wants the newest captures) and the full pass finds the
// dropped capture, as it did before ids were handed over.
var vectorPendingMax = 5000

// vectorStepLogEvery is how often the id steps' summary line is written.
const vectorStepLogEvery = time.Minute

// stepSummary folds the id steps into one log line per vectorStepLogEvery
// (steps, ids named, embedded, skipped, refused, ms), so a steady stream of
// captures does not write a line a step. A failing step logs at once.
type stepSummary struct {
	mu                                    sync.Mutex
	every                                 time.Duration // 0 means vectorStepLogEvery
	since                                 time.Time
	steps, named, embedded, skipped, refd int
	took                                  time.Duration
}

func (l *stepSummary) add(named, embedded, skipped, refused int, took time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	if l.since.IsZero() {
		l.since = now
	}
	l.steps++
	l.named += named
	l.embedded += embedded
	l.skipped += skipped
	l.refd += refused
	l.took += took
	every := l.every
	if every == 0 {
		every = vectorStepLogEvery
	}
	if now.Sub(l.since) < every {
		return
	}
	log.Printf("corpusd vectors ids steps=%d named=%d embedded=%d skipped=%d refused=%d ms=%.0f over=%s",
		l.steps, l.named, l.embedded, l.skipped, l.refd, float64(l.took.Microseconds())/1000, now.Sub(l.since).Round(time.Second))
	l.since, l.steps, l.named, l.embedded, l.skipped, l.refd, l.took = now, 0, 0, 0, 0, 0, 0
}

// vectorWholeTableQueries counts the statements that read the whole capture
// projection or the whole vector table (the counts and the gap walk of a full
// pass). A wake by ids must not issue one; a test reads the counter.
var vectorWholeTableQueries atomic.Int64

func (v *vectorState) wakeChan() chan struct{} {
	v.wakeOnce.Do(func() { v.wake = make(chan struct{}, 1) })
	return v.wake
}

// NoteCapturesWritten hands the worker the ids of captures just written and
// wakes it if it is idle. It never blocks and starts nothing: ids accumulate
// in a set (a repeat is one) while the worker is busy or backing off, and one
// wake is held. A wake is not a call to the embedder.
func (s *Store) NoteCapturesWritten(ids ...string) {
	if s == nil || len(ids) == 0 {
		return
	}
	s.vec.pendMu.Lock()
	if s.vec.pending == nil {
		s.vec.pending = map[string]uint64{}
	}
	for _, id := range ids {
		if _, held := s.vec.pending[id]; !held && len(s.vec.pending) >= vectorPendingMax {
			oldest, oldestSeq := "", uint64(0)
			for k, q := range s.vec.pending {
				if oldest == "" || q < oldestSeq {
					oldest, oldestSeq = k, q
				}
			}
			delete(s.vec.pending, oldest)
		}
		s.vec.pendSeq++
		s.vec.pending[id] = s.vec.pendSeq
	}
	s.vec.pendMu.Unlock()
	select {
	case s.vec.wakeChan() <- struct{}{}:
	default:
	}
}

// notePending adds ids to one kind's pending map under pendMu. It keeps the
// same memory bound as captures: the oldest id is dropped when the set is full.
func (s *Store) notePending(m *map[string]uint64, ids ...string) {
	if s == nil || len(ids) == 0 {
		return
	}
	s.vec.pendMu.Lock()
	if *m == nil {
		*m = map[string]uint64{}
	}
	for _, id := range ids {
		if id == "" {
			continue
		}
		if _, held := (*m)[id]; !held && len(*m) >= vectorPendingMax {
			oldest, oldestSeq := "", uint64(0)
			for k, q := range *m {
				if oldest == "" || q < oldestSeq {
					oldest, oldestSeq = k, q
				}
			}
			delete(*m, oldest)
		}
		s.vec.pendSeq++
		(*m)[id] = s.vec.pendSeq
	}
	s.vec.pendMu.Unlock()
	select {
	case s.vec.wakeChan() <- struct{}{}:
	default:
	}
}

// NoteStoryVersionsWritten hands the worker publication version canonical ids
// just committed. Non-blocking; a repeat is one id.
func (s *Store) NoteStoryVersionsWritten(ids ...string) {
	s.notePending(&s.vec.pendingStories, ids...)
}

// NoteTakesWritten hands the worker take canonical ids just committed.
func (s *Store) NoteTakesWritten(ids ...string) {
	s.notePending(&s.vec.pendingTakes, ids...)
}

// NotePodcastTranscriptsWritten hands the worker episode canonical ids whose
// transcript was just written or kept.
func (s *Store) NotePodcastTranscriptsWritten(ids ...string) {
	s.notePending(&s.vec.pendingTranscripts, ids...)
}

// NotePodcastClipsWritten hands the worker clip canonical ids just committed.
func (s *Store) NotePodcastClipsWritten(ids ...string) {
	s.notePending(&s.vec.pendingClips, ids...)
}

func (s *Store) takePendingMap(m *map[string]uint64) []string {
	s.vec.pendMu.Lock()
	ids := make([]string, 0, len(*m))
	for id := range *m {
		ids = append(ids, id)
	}
	*m = nil
	s.vec.pendMu.Unlock()
	sort.Strings(ids)
	return ids
}

func (s *Store) pendingMapCount(m *map[string]uint64) int {
	s.vec.pendMu.Lock()
	defer s.vec.pendMu.Unlock()
	return len(*m)
}

func (s *Store) takePendingStoryVersions() []string { return s.takePendingMap(&s.vec.pendingStories) }
func (s *Store) takePendingTakes() []string         { return s.takePendingMap(&s.vec.pendingTakes) }
func (s *Store) takePendingPodcastTranscripts() []string {
	return s.takePendingMap(&s.vec.pendingTranscripts)
}
func (s *Store) takePendingPodcastClips() []string { return s.takePendingMap(&s.vec.pendingClips) }

// pendingNamedTotal counts all named ids held for the worker.
func (s *Store) pendingNamedTotal() int {
	s.vec.pendMu.Lock()
	defer s.vec.pendMu.Unlock()
	return len(s.vec.pending) + len(s.vec.pendingStories) + len(s.vec.pendingTakes) + len(s.vec.pendingTranscripts) + len(s.vec.pendingClips)
}

// takePendingCaptures empties the set and returns its ids, sorted.
func (s *Store) takePendingCaptures() []string {
	s.vec.pendMu.Lock()
	ids := make([]string, 0, len(s.vec.pending))
	for id := range s.vec.pending {
		ids = append(ids, id)
	}
	s.vec.pending = nil
	s.vec.pendMu.Unlock()
	sort.Strings(ids)
	return ids
}

func (s *Store) pendingCaptureCount() int {
	s.vec.pendMu.Lock()
	defer s.vec.pendMu.Unlock()
	return len(s.vec.pending)
}

// KickVectors asks the worker for a pass now (non-blocking).
func (s *Store) KickVectors() {
	select {
	case s.vec.kickChan() <- struct{}{}:
	default:
	}
}

// vecLiteral is a vector as pgvector reads it in text form.
func vecLiteral(v []float32) string {
	var b strings.Builder
	b.WriteByte('[')
	for i, x := range v {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(strconv.FormatFloat(float64(x), 'g', 8, 32))
	}
	b.WriteByte(']')
	return b.String()
}

// vectorTablesPresent reports whether both tables exist (a catalog read; no
// lock on them).
func (s *Store) vectorTablesPresent(ctx context.Context) (bool, error) {
	var ok bool
	err := s.corpus().QueryRowContext(ctx, `SELECT to_regclass('vec_story_passages') IS NOT NULL AND to_regclass('vec_captures') IS NOT NULL
		AND to_regclass('vec_takes') IS NOT NULL AND to_regclass('vec_podcast_passages') IS NOT NULL AND to_regclass('vec_podcast_clips') IS NOT NULL`).Scan(&ok)
	return ok, err
}

var errVectorExtensionUnavailable = errors.New("pgvector unavailable")

func (s *Store) ensureVectorExtension(ctx context.Context) error {
	db := s.corpus()
	var have bool
	if err := db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM pg_extension WHERE extname = 'vector')`).Scan(&have); err != nil {
		return fmt.Errorf("vectors: read extensions: %w", err)
	}
	if !have {
		if _, err := db.ExecContext(ctx, `CREATE EXTENSION IF NOT EXISTS vector`); err != nil {
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) {
				switch pgErr.Code {
				case "0A000", "42501", "58P01": // unavailable extension, insufficient privilege, missing file
					err = errors.Join(errVectorExtensionUnavailable, err)
				}
			}
			return fmt.Errorf("vectors: the pgvector extension is not installed in this database and this role cannot create it (go-choir-postgresql-roles makes it as postgres): %w", err)
		}
	}
	// The code needs iterative index scans (pgvector 0.8.0): below that every
	// search statement would error. Refuse here, once per pass, and say why;
	// the search answers unavailable with the same reason.
	var extver string
	if err := db.QueryRowContext(ctx, `SELECT extversion FROM pg_extension WHERE extname = 'vector'`).Scan(&extver); err != nil {
		return fmt.Errorf("vectors: read the pgvector version: %w", err)
	}
	if versionLess(extver, vectorMinPgvector) {
		why := fmt.Sprintf("pgvector %s is older than the %s the vector search needs (hnsw.iterative_scan)", extver, vectorMinPgvector)
		s.vec.unsupported.Store(why)
		log.Printf("corpusd vectors disabled: %s", why)
		return fmt.Errorf("%w: %s", errVectorExtensionUnavailable, why)
	}
	s.vec.unsupported.Store("")
	return nil
}

func (s *Store) ensureImageCorpusVectorTable(ctx context.Context) error {
	db := s.corpus()
	var present bool
	if err := db.QueryRowContext(ctx, `SELECT to_regclass('vec_image_corpus') IS NOT NULL`).Scan(&present); err != nil {
		return fmt.Errorf("vectors: check image corpus table: %w", err)
	}
	if !present {
		if _, err := db.ExecContext(ctx, imageCorpusVectorTableDDL); err != nil {
			return fmt.Errorf("vectors: create image corpus table: %w", err)
		}
	}
	return nil
}

// ensureVectorTables checks pgvector is installed (creating it where the
// role may), creates the tables and plain indexes that are missing and builds
// the HNSW indexes. It is idempotent and safe to call concurrently, and does
// nothing to a table that is complete. A missing extension is an error that
// names the host unit that makes it. It runs DDL, so it is called by the
// worker and the import, never on a search's path.
func (s *Store) ensureVectorTables(ctx context.Context) error {
	if err := s.ensureVectorExtension(ctx); err != nil {
		return err
	}
	db := s.corpus()
	present, err := s.vectorTablesPresent(ctx)
	if err != nil {
		return fmt.Errorf("vectors: read tables: %w", err)
	}
	if !present {
		if _, err := db.ExecContext(ctx, vectorTablesDDL); err != nil {
			return fmt.Errorf("vectors: create tables: %w", err)
		}
	}
	// Whether the tables were just made or already there (one of them may be an
	// older schema), the columns are brought current; it reads the catalog first.
	if err := s.migrateVectorColumns(ctx); err != nil {
		return err
	}
	for _, ix := range vectorPlainIndexes {
		var exists bool
		if err := db.QueryRowContext(ctx, `SELECT to_regclass(?) IS NOT NULL`, ix.name).Scan(&exists); err != nil {
			return fmt.Errorf("vectors: read index %s: %w", ix.name, err)
		}
		if exists {
			continue
		}
		if _, err := db.ExecContext(ctx, ix.ddl); err != nil {
			return fmt.Errorf("vectors: create index %s: %w", ix.name, err)
		}
	}
	if err := s.ensureImageCorpusVectorTable(ctx); err != nil {
		return err
	}
	s.vec.ready.Store(true)
	var firstErr error
	for _, ix := range []struct{ table, name, key string }{
		{vecStoryTable, vecStoryIndex, "story"}, {vecCaptureTable, vecCaptureIndex, "capture"},
		{vecTakeTable, vecTakeIndex, "take"}, {vecPodcastPassageTable, vecPodcastPassageIndex, "podcast_passage"},
		{vecPodcastClipTable, vecPodcastClipIndex, "podcast_clip"},
		{vecImageCorpusTable, vecImageCorpusIndex, "image"},
	} {
		if err := s.ensureVectorIndex(ctx, ix.table, ix.name, ix.key); err != nil {
			log.Printf("corpusd retrieval vector index=%s err=%v", ix.name, err)
			if firstErr == nil {
				firstErr = err
			}
		}
	}
	return firstErr
}

// migrateVectorColumns brings a table made by an earlier schema (no refused
// column, a NOT NULL embedding) to the current one. It reads the catalog first
// and alters only what differs: an ALTER on every pass would take an exclusive
// lock that conflicts with the HNSW build.
func (s *Store) migrateVectorColumns(ctx context.Context) error {
	db := s.corpus()
	for _, table := range []string{vecStoryTable, vecCaptureTable, vecTakeTable, vecPodcastPassageTable, vecPodcastClipTable} {
		var exists bool
		if err := db.QueryRowContext(ctx, `SELECT to_regclass(?) IS NOT NULL`, table).Scan(&exists); err != nil {
			return fmt.Errorf("vectors: read %s: %w", table, err)
		}
		if !exists {
			continue
		}
		var hasRefused bool
		var embNullable string
		if err := db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM information_schema.columns WHERE table_schema = current_schema() AND table_name = ? AND column_name = 'refused'),
			COALESCE((SELECT is_nullable FROM information_schema.columns WHERE table_schema = current_schema() AND table_name = ? AND column_name = 'embedding'), 'YES')`, table, table).Scan(&hasRefused, &embNullable); err != nil {
			return fmt.Errorf("vectors: read columns of %s: %w", table, err)
		}
		if !hasRefused {
			if _, err := db.ExecContext(ctx, `ALTER TABLE `+table+` ADD COLUMN IF NOT EXISTS refused TEXT NOT NULL DEFAULT ''`); err != nil {
				return fmt.Errorf("vectors: add refused to %s: %w", table, err)
			}
		}
		if embNullable == "NO" {
			if _, err := db.ExecContext(ctx, `ALTER TABLE `+table+` ALTER COLUMN embedding DROP NOT NULL`); err != nil {
				return fmt.Errorf("vectors: embedding of %s nullable: %w", table, err)
			}
		}
	}
	// publish_mode on vec_story_passages: ADD COLUMN with a constant default is
	// metadata only in PostgreSQL 11+ (no rewrite, brief lock). Existing rows
	// are 'auto' after the add; one backfill per process fixes the opinion (and
	// any owner) rows from their publication's metadata.
	var hasMode bool
	if err := db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM information_schema.columns WHERE table_schema = current_schema() AND table_name = ? AND column_name = 'publish_mode')`, vecStoryTable).Scan(&hasMode); err != nil {
		return fmt.Errorf("vectors: read publish_mode of %s: %w", vecStoryTable, err)
	}
	if !hasMode {
		if _, err := db.ExecContext(ctx, `ALTER TABLE `+vecStoryTable+` ADD COLUMN IF NOT EXISTS publish_mode TEXT NOT NULL DEFAULT 'auto'`); err != nil {
			return fmt.Errorf("vectors: add publish_mode to %s: %w", vecStoryTable, err)
		}
		s.vec.storyModeChecked.Store(false)
	}
	if !s.vec.storyModeChecked.Swap(true) {
		if _, err := db.ExecContext(ctx, `UPDATE `+vecStoryTable+` v SET publish_mode = p.mode
			FROM (
				SELECT canonical_id, metadata::jsonb->>'publish_mode' AS mode
				FROM og_objects
				WHERE object_kind = 'choir.publication' AND pg_input_is_valid(metadata, 'jsonb')
					AND metadata::jsonb->>'publish_mode' IN ('opinion', 'owner')
			) p
			WHERE v.story_id = p.canonical_id AND v.publish_mode <> p.mode`); err != nil {
			return fmt.Errorf("vectors: backfill publish_mode: %w", err)
		}
	}
	return nil
}

// ensureVectorIndex builds the HNSW index of a table if it is missing, and
// rebuilds it if an earlier build was interrupted and left it invalid. It
// follows ensureCaptureTermsCoverIndex: one connection holds a session
// advisory lock, the build is CONCURRENTLY and outside a transaction (writers
// go on; only schema changes and vacuum wait), and a planner never uses an
// invalid index, so a search is a scan of the table until it is valid. Calls
// come from every worker pass, so an index left invalid by a process that died
// is repaired on the next one.
func (s *Store) ensureVectorIndex(ctx context.Context, table, index, which string) error {
	lockKey := int64(vecStoryIndexLockKey)
	switch which {
	case "capture":
		lockKey = vecCaptureIndexLockKey
	case "image":
		lockKey = vecImageCorpusIndexLockKey
	case "take":
		lockKey = vecTakeIndexLockKey
	case "podcast_passage":
		lockKey = vecPodcastPassageIndexLockKey
	case "podcast_clip":
		lockKey = vecPodcastClipIndexLockKey
	}
	conn, err := s.corpus().Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	var got bool
	if err := conn.QueryRowContext(ctx, `SELECT pg_try_advisory_lock(?)`, lockKey).Scan(&got); err != nil {
		// The server may hold the lock though the answer was lost: discard the
		// connection so the session, and the lock, end.
		_ = conn.Raw(func(any) error { return driver.ErrBadConn })
		return err
	}
	if !got {
		return nil // another process is building it
	}
	defer func() {
		_, _ = conn.ExecContext(context.WithoutCancel(ctx), `SELECT pg_advisory_unlock(?)`, lockKey)
	}()
	var valid sql.NullBool
	err = conn.QueryRowContext(ctx, `SELECT i.indisvalid FROM pg_index i JOIN pg_class c ON c.oid = i.indexrelid
		WHERE c.relname = ? AND i.indrelid = ?::regclass`, index, table).Scan(&valid)
	switch {
	case err == nil && valid.Bool:
		return nil
	case err == nil:
		log.Printf("corpusd retrieval migrate index=%s was left invalid by an interrupted build; rebuilding", index)
		if _, err := conn.ExecContext(ctx, `DROP INDEX CONCURRENTLY IF EXISTS `+index); err != nil {
			return fmt.Errorf("drop invalid %s: %w", index, err)
		}
	case !errors.Is(err, sql.ErrNoRows):
		return err
	}
	start := time.Now()
	// A build over 200,000 vectors wants memory for its graph. CREATE INDEX
	// CONCURRENTLY cannot run in a transaction, so the setting is
	// session-level: it is reset before the connection goes back to the pool.
	_, _ = conn.ExecContext(ctx, `SET maintenance_work_mem = '256MB'`)
	defer func() { _, _ = conn.ExecContext(context.WithoutCancel(ctx), `RESET maintenance_work_mem`) }()
	if _, err := conn.ExecContext(ctx, fmt.Sprintf(`CREATE INDEX CONCURRENTLY IF NOT EXISTS %s ON %s USING hnsw (embedding halfvec_cosine_ops)`, index, table)); err != nil {
		return fmt.Errorf("build %s: %w", index, err)
	}
	log.Printf("corpusd retrieval migrate index=%s table=%s ms=%d concurrently", index, table, time.Since(start).Milliseconds())
	return nil
}

// vectorRefusedCounts is how many story passages and capture leads of the
// current model are recorded as refused by the embedder.
func (s *Store) vectorRefusedCounts(ctx context.Context, model string) (stories, captures int64, err error) {
	vectorWholeTableQueries.Add(1)
	if err = s.corpus().QueryRowContext(ctx, `SELECT COUNT(*) FROM vec_story_passages WHERE model = ? AND refused <> ''`, model).Scan(&stories); err != nil {
		return
	}
	err = s.corpus().QueryRowContext(ctx, `SELECT COUNT(*) FROM vec_captures WHERE model = ? AND refused <> ''`, model).Scan(&captures)
	return
}

// VectorsReady reports whether the tables exist.
func (s *Store) VectorsReady() bool { return s != nil && s.vec.ready.Load() }

// VectorRemaining is the last pass's count of rows still without a vector.
func (s *Store) VectorRemaining() int64 { return s.vec.remaining.Load() }

// versionLess reports whether the dotted version a is below b (numeric parts
// compared in order; a missing part is 0).
func versionLess(a, b string) bool {
	pa, pb := strings.Split(strings.TrimSpace(a), "."), strings.Split(strings.TrimSpace(b), ".")
	for i := 0; i < max(len(pa), len(pb)); i++ {
		var x, y int
		if i < len(pa) {
			x, _ = strconv.Atoi(pa[i])
		}
		if i < len(pb) {
			y, _ = strconv.Atoi(pb[i])
		}
		if x != y {
			return x < y
		}
	}
	return false
}

func (v *vectorState) unsupportedReason() string {
	s, _ := v.unsupported.Load().(string)
	return s
}
