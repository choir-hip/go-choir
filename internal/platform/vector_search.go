package platform

// The vector search of station V2: for a query, the nearest story passages and
// the nearest captures with their scores, and an optional day window. It does
// not fuse with BM25 or walk from a story to the pages it cites; the fused
// search (station V4) calls it.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/embedder"
)

const (
	vectorSearchDefaultLimit = 20
	vectorSearchMaxLimit     = 500
	// vectorEfSearch is the HNSW candidate list a search reads; it is raised
	// from pgvector's 40 (docs/reference/EMBEDDINGGEMMA.md 0.11.2).
	vectorEfSearch = 200
	// vectorMinPgvector is the oldest pgvector the code runs on: iterative
	// index scans (hnsw.iterative_scan, hnsw.max_scan_tuples) are 0.8.0's.
	vectorMinPgvector = "0.8.0"
)

// vectorSearchTimeout is the statement deadline of a search whose context
// carries none. A caller that has a deadline (the ranked answer's, 4 s:
// capture_rank.go) has that one only: each statement gets what is left of
// it, so the two never race. A variable so a test can move it.
var vectorSearchTimeout = 5 * time.Second

// vectorStatementTimeout is nine tenths of the time left to the context's
// deadline, in whole milliseconds (at least 1), or vectorSearchTimeout when it
// has none. It is the one deadline, kept a little short so that an exact read
// that passes it can still hand back the index's list as partial before the
// context ends.
func vectorStatementTimeout(ctx context.Context) string {
	d, ok := ctx.Deadline()
	if !ok {
		return fmt.Sprintf("%dms", vectorSearchTimeout.Milliseconds())
	}
	ms := time.Until(d).Milliseconds() * 9 / 10
	if ms < 1 {
		ms = 1
	}
	return fmt.Sprintf("%dms", ms)
}

// vectorMaxScanTuples is how many index tuples an iterative scan may visit
// before it gives up (pgvector's default is 20,000). A variable so a test can
// make the index scan end early.
var vectorMaxScanTuples = 100000

// vectorExactMaxRows is how many filtered rows a list may have and still be
// read exactly. Beyond it the list is the HNSW index's approximate nearest.
var vectorExactMaxRows = 100000

// vectorSearchStageHook runs inside a savepoint before the "count", "exact"
// and "index" statements (tests make them fail or pass the deadline).
var vectorSearchStageHook func(ctx context.Context, tx *sql.Tx, stage string) error

// vectorSearchTxHook runs inside each list's transaction, after the settings
// and before the first statement (tests steer the planner with it).
var vectorSearchTxHook func(ctx context.Context, tx *sql.Tx) error

// VectorSearchRequest is one vector search. Give Query (the Node B embedder
// makes its vector with the query prompt) or Vector (a 256-value unit vector,
// for a caller that has one). Since is inclusive and Until exclusive, as days
// (UTC); either may be zero.
type VectorSearchRequest struct {
	Query  string
	Vector []float32
	Since  time.Time
	Until  time.Time
	// Owner and Computer scope the capture half: a capture of another scope
	// is never returned. With both empty the capture half is skipped, since
	// captures are not public.
	Owner, Computer string
	StoryLimit      int
	CaptureLimit    int
}

// VectorStoryHit is one story passage. PublicationID is the story (the
// publication) and VersionID the version the passage is from, so a caller
// can keep a publication's latest version and drop the others.
type VectorStoryHit struct {
	PublicationID string  `json:"publication_id"`
	VersionID     string  `json:"version_id"`
	Ordinal       int     `json:"ordinal"`
	Score         float64 `json:"score"`
	Day           string  `json:"day"`
	TextSHA       string  `json:"text_sha"`
}

// VectorCaptureHit is one capture.
type VectorCaptureHit struct {
	CaptureID string  `json:"capture_id"`
	Score     float64 `json:"score"`
	Day       string  `json:"day"`
	TextSHA   string  `json:"text_sha"`
}

// VectorSearchResult holds the two lists, each best first. Score is the
// cosine similarity (1 minus pgvector's cosine distance).
type VectorSearchResult struct {
	Stories  []VectorStoryHit   `json:"stories"`
	Captures []VectorCaptureHit `json:"captures"`
	// Unavailable is set, with a nil error, when the vectors cannot answer now
	// (no embedder, the unit down, the tables not ready): the lists are empty
	// and the caller answers from what it has, naming the gap. A search for
	// meaning never fails the caller's search.
	Unavailable string `json:"unavailable,omitempty"`
	// ExactScan names the lists ("stories", "captures") answered by an exact
	// scan: their filtered rows number at most vectorExactMaxRows, or the
	// index came back short of the limit (filters apply after an approximate
	// index scan). Such a list is the true nearest of the rows it covers.
	// Approximate names the lists answered by the HNSW index alone: the
	// approximate nearest, as pgvector's index gives it (docs/reference/
	// EMBEDDINGGEMMA.md 0.11.2 says what that does and does not guarantee).
	ExactScan   []string `json:"exact_scan,omitempty"`
	Approximate []string `json:"approximate,omitempty"`
	// Partial is set when a list could not be completed (the exact scan
	// passed the statement deadline): the list holds what the index gave and
	// may lack nearer rows. A result without Partial is complete.
	Partial string `json:"partial,omitempty"`
}

// errVectorsUnsupported is a pgvector without iterative scans (below 0.8.0).
var errVectorsUnsupported = errors.New("the installed pgvector has no iterative index scans (needs 0.8.0 or later)")

// ErrVectorsUnavailable says the vector tables do not exist yet.
var ErrVectorsUnavailable = errors.New("vector index is not ready")

// SearchVectors answers one vector search. A request that cannot be answered
// now because the vectors are unavailable (no embedder, the unit down, the
// tables not ready) returns no error and a result whose Unavailable says why;
// only a malformed request or a failed query is an error.
// setVectorTimeout gives the next statements of a read what is left of its one
// deadline. A read of several statements asks before each.
func setVectorTimeout(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `SET LOCAL statement_timeout = '`+vectorStatementTimeout(ctx)+`'`)
	return err
}

// withVectorDeadline gives a read of several statements one deadline when its
// caller has none.
func withVectorDeadline(ctx context.Context) (context.Context, context.CancelFunc) {
	if _, ok := ctx.Deadline(); ok {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, vectorSearchTimeout)
}

func (s *Store) SearchVectors(ctx context.Context, req VectorSearchRequest) (res VectorSearchResult, err error) {
	if s == nil {
		return res, errors.New("vector search: nil store")
	}
	if req.Vector == nil && strings.TrimSpace(req.Query) == "" {
		return res, errors.New("vector search: a query or a vector is required")
	}
	if req.Vector != nil && len(req.Vector) != embedder.Dim {
		return res, fmt.Errorf("vector search: vector of %d values, want %d", len(req.Vector), embedder.Dim)
	}
	if why := s.vec.unsupportedReason(); why != "" {
		res.Unavailable = why
		return res, nil
	}
	// A search never runs DDL: the worker makes the tables and indexes.
	if !s.VectorsReady() {
		present, err := s.vectorTablesPresent(ctx)
		if err != nil || !present {
			res.Unavailable = "the vector tables do not exist yet"
			if err != nil {
				res.Unavailable += ": " + err.Error()
			}
			return res, nil
		}
		s.vec.ready.Store(true)
	}
	q := req.Vector
	if q == nil {
		// The query embedder when one is set (never the bulk one in that
		// case, even when it is down: see SetQueryEmbedder). A query longer
		// than the unit's slot is refused by the server (embedder.
		// InputRefusedError); like any other failure it is "unavailable", not
		// an error to the caller.
		emb, unit := s.searchEmbedderWithUnit()
		if emb == nil {
			res.Unavailable = "no embedder is configured"
			return res, nil
		}
		doneEmbed := s.retrievalTimer(retrievalVectorEmbed)
		vs, err := s.embedWithUsage(ctx, emb, embedCallOpts{
			Shape: "query", Caller: "vector_search", Unit: unit, Attempt: 1,
			OwnerID: req.Owner, ComputerID: req.Computer,
		}, []string{embedder.QueryInput(req.Query)})
		doneEmbed("query", 1, err)
		if err != nil {
			res.Unavailable = "the embedder did not answer: " + err.Error()
			return res, nil
		}
		q = vs[0]
	}
	lit := vecLiteral(q)
	clamp := func(n int) int {
		if n <= 0 {
			return vectorSearchDefaultLimit
		}
		return min(n, vectorSearchMaxLimit)
	}
	window := func(args []any) (string, []any) {
		var b strings.Builder
		if !req.Since.IsZero() {
			b.WriteString(` AND v.day >= ?::date`)
			args = append(args, req.Since.UTC().Format("2006-01-02"))
		}
		if !req.Until.IsZero() {
			b.WriteString(` AND v.day < ?::date`)
			args = append(args, req.Until.UTC().Format("2006-01-02"))
		}
		return b.String(), args
	}

	storyLimit := clamp(req.StoryLimit)
	doneStories := s.retrievalTimer(retrievalVectorSearch)
	cw, cargsS := window([]any{embedder.ModelHash})
	stories, mode, partial, err := runVectorList(ctx, s, storyLimit, boundedCountSQL(`vec_story_passages v WHERE v.model = ? AND v.embedding IS NOT NULL`+cw), cargsS, func(ctx context.Context, tx *sql.Tx) ([]VectorStoryHit, error) {
		return readNearestStories(ctx, tx, lit, window, storyLimit)
	})
	doneStories("vector_stories", len(stories), err)
	if errors.Is(err, errVectorsUnsupported) {
		res.Unavailable = err.Error()
		return res, nil
	}
	if err != nil {
		return res, err
	}
	sort.SliceStable(stories, func(i, j int) bool { return stories[i].Score > stories[j].Score })
	res.Stories = stories
	res.noteMode("stories", mode)
	res.Partial = joinPartial(res.Partial, "stories", partial)

	if strings.TrimSpace(req.Owner) != "" && strings.TrimSpace(req.Computer) != "" {
		capLimit := clamp(req.CaptureLimit)
		doneCaptures := s.retrievalTimer(retrievalVectorSearch)
		cq, cargs := vectorCaptureQuery(lit, req.Owner, req.Computer, window, capLimit)
		cw, cargsC := window([]any{embedder.ModelHash, req.Owner, req.Computer})
		caps, mode, partial, err := runVectorList(ctx, s, capLimit, boundedCountSQL(`vec_captures v WHERE v.model = ? AND v.embedding IS NOT NULL AND v.owner_id = ? AND v.computer_id = ?`+cw), cargsC, func(ctx context.Context, tx *sql.Tx) ([]VectorCaptureHit, error) {
			return queryRows(ctx, tx, cq, cargs, func(rows *sql.Rows) (VectorCaptureHit, error) {
				var h VectorCaptureHit
				err := rows.Scan(&h.CaptureID, &h.Day, &h.TextSHA, &h.Score)
				return h, err
			})
		})
		doneCaptures("vector_captures", len(caps), err)
		if errors.Is(err, errVectorsUnsupported) {
			res.Unavailable = err.Error()
			return res, nil
		}
		if err != nil {
			return res, err
		}
		sort.SliceStable(caps, func(i, j int) bool { return caps[i].Score > caps[j].Score })
		res.Captures = caps
		res.noteMode("captures", mode)
		res.Partial = joinPartial(res.Partial, "captures", partial)
	}
	return res, nil
}

func (r *VectorSearchResult) noteMode(list, mode string) {
	if mode == vecModeIndex {
		r.Approximate = append(r.Approximate, list)
	} else {
		r.ExactScan = append(r.ExactScan, list)
	}
}

const (
	vecModeIndex = "index"
	vecModeExact = "exact"
)

func joinPartial(have, list, why string) string {
	if why == "" {
		return have
	}
	if have != "" {
		have += "; "
	}
	return have + list + ": " + why
}

// vectorStoryQuery is one read of the story list: the near nearest passages
// by distance alone, each with whether vecStoryVectorEligibleSQL keeps it now. A
// passage whose text stopped being public is so marked and the caller drops
// it, before the sweep has removed its vector.
//
// The predicate is not in the WHERE of the ordered read. There, the planner
// joined it from og_objects and og_edges: it expected one eligible passage (all
// but none are), so it priced the ordered index read as a read of the whole
// table and took a plan that checked every passage first. On the paper's store
// that passed every deadline, so each search waited 3.6 s and got no story
// (docs/problems/corpusd-story-search-returns-nothing-2026-12-25.md). In the
// select list of a limited subquery it is one probe per nearest passage.
func vectorStoryQuery(lit string, window func([]any) (string, []any), near int) (string, []any) {
	args := []any{lit, embedder.ModelHash}
	w, args := window(args)
	args = append(args, lit, near)
	return `SELECT v.story_id, v.version_id, v.ordinal, to_char(v.day, 'YYYY-MM-DD'), v.text_sha, 1 - v.dist AS score, ` + vecStoryVectorEligibleSQL + ` AS eligible
		FROM (SELECT v.story_id, v.version_id, v.ordinal, v.day, v.text_sha, v.publish_mode, v.embedding <=> ?::halfvec(256) AS dist
			FROM vec_story_passages v WHERE v.model = ? AND v.embedding IS NOT NULL` + w + `
			ORDER BY v.embedding <=> ?::halfvec(256) LIMIT ?) v`, args
}

// vectorStoryNearSpare is how many passages beyond the limit the first read of
// the story list takes, for the ones that are no longer public.
const vectorStoryNearSpare = 20

// readNearestStories returns the limit nearest eligible passages. When the
// nearest passages read held too few eligible ones, it reads four times as
// many, until the limit is met or the read gave every passage it could. All its
// statements share one deadline.
func readNearestStories(ctx context.Context, tx *sql.Tx, lit string, window func([]any) (string, []any), limit int) ([]VectorStoryHit, error) {
	type nearHit struct {
		hit      VectorStoryHit
		eligible bool
	}
	ctx, cancel := withVectorDeadline(ctx)
	defer cancel()
	for near := limit + vectorStoryNearSpare; ; near *= 4 {
		if err := setVectorTimeout(ctx, tx); err != nil {
			return nil, err
		}
		q, args := vectorStoryQuery(lit, window, near)
		read, err := queryRows(ctx, tx, q, args, func(rows *sql.Rows) (nearHit, error) {
			var h nearHit
			err := rows.Scan(&h.hit.PublicationID, &h.hit.VersionID, &h.hit.Ordinal, &h.hit.Day, &h.hit.TextSHA, &h.hit.Score, &h.eligible)
			return h, err
		})
		if err != nil {
			return nil, err
		}
		var out []VectorStoryHit
		for _, h := range read {
			if h.eligible {
				out = append(out, h.hit)
			}
		}
		if len(out) >= limit || len(read) < near {
			sort.SliceStable(out, func(i, j int) bool { return out[i].Score > out[j].Score })
			return out[:min(limit, len(out))], nil
		}
	}
}

// boundedCountSQL counts the rows of a FROM clause no further than the
// question asked of it: whether there are more than vectorExactMaxRows.
func boundedCountSQL(from string) string {
	return fmt.Sprintf(`SELECT COUNT(*) FROM (SELECT 1 FROM %s LIMIT %d) z`, from, vectorExactMaxRows+1)
}

func queryRows[T any](ctx context.Context, tx *sql.Tx, query string, args []any, scan func(*sql.Rows) (T, error)) ([]T, error) {
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var got []T
	for rows.Next() {
		item, err := scan(rows)
		if err != nil {
			return nil, err
		}
		got = append(got, item)
	}
	return got, rows.Err()
}

// vectorCaptureQuery is the capture list's statement, scoped to one owner and
// computer and filtered by the same eligibility predicate.
func vectorCaptureQuery(lit, owner, computer string, window func([]any) (string, []any), limit int) (string, []any) {
	args := []any{lit, embedder.ModelHash, owner, computer}
	w, args := window(args)
	args = append(args, lit, limit)
	return `SELECT v.capture_id, to_char(v.day, 'YYYY-MM-DD'), v.text_sha, 1 - (v.embedding <=> ?::halfvec(256)) AS score
		FROM vec_captures v WHERE v.model = ? AND v.embedding IS NOT NULL AND v.owner_id = ? AND v.computer_id = ?` + w + ` AND ` + vecCaptureEligibleSQL + `
		ORDER BY v.embedding <=> ?::halfvec(256) LIMIT ?`, args
}

// beginVectorRead begins a transaction with the settings of a vector read. The
// caller rolls it back.
func (s *Store) beginVectorRead(ctx context.Context) (*sql.Tx, error) {
	tx, err := s.corpus().BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	for _, stmt := range []string{
		`SET LOCAL statement_timeout = '` + vectorStatementTimeout(ctx) + `'`,
		// strict_order keeps the answer in distance order whatever the filter
		// drops; iterative scan keeps reading the graph until the limit is met.
		`SET LOCAL hnsw.iterative_scan = strict_order`,
		fmt.Sprintf(`SET LOCAL hnsw.ef_search = %d`, vectorEfSearch),
		fmt.Sprintf(`SET LOCAL hnsw.max_scan_tuples = %d`, vectorMaxScanTuples),
		// A generic plan does not know the LIMIT, and reads the table whole.
		`SET LOCAL plan_cache_mode = force_custom_plan`,
	} {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			if strings.Contains(err.Error(), "unrecognized configuration parameter") {
				return nil, errors.Join(errVectorsUnsupported, tx.Rollback())
			}
			return nil, errors.Join(err, tx.Rollback())
		}
	}
	return tx, nil
}

// runVectorList runs one list in its own transaction under a statement
// deadline and says how it was answered. pgvector applies a WHERE after the
// approximate HNSW scan: a filter that excludes most of the nearest rows
// leaves the scan short, and iterative scans stop at hnsw.max_scan_tuples or
// work_mem (pgvector 0.8.7 README, "Filtering", "Iterative Index Scans";
// src/hnswscan.c:256-264), with no signal when they stop. So:
//
//   - a list whose filtered rows number at most vectorExactMaxRows is read
//     exactly (index scans off: the planner reads the filtered rows by the
//     btree on scope and day or the table and sorts by distance): the true
//     nearest, a guarantee;
//   - a larger list is the index's answer with iterative scans on: ordered by
//     distance among the rows it found, approximate in which rows it found
//     (HNSW recall, widened by ef_search 200), and if it comes back short of the
//     limit it is read again exactly;
//   - an exact read that passes the statement deadline falls back to what the
//     index gave, and partial says so.
func runVectorList[T any](ctx context.Context, s *Store, limit int, countQuery string, countArgs []any, read func(context.Context, *sql.Tx) ([]T, error)) (out []T, mode string, partial string, err error) {
	tx, err := s.beginVectorRead(ctx)
	if err != nil {
		return nil, "", "", err
	}
	defer func() { _ = tx.Rollback() }()
	if vectorSearchTxHook != nil {
		if err := vectorSearchTxHook(ctx, tx); err != nil {
			return nil, "", "", err
		}
	}
	collect := func() ([]T, error) { return read(ctx, tx) }
	// The count and the exact read each run under a savepoint: a statement
	// that passes the deadline (or fails) is undone and the list falls back to
	// what the index gives, flagged partial; it never fails the search.
	attempt := func(stage string, fn func() error) (failure string) {
		if _, err := tx.ExecContext(ctx, `SAVEPOINT vec_try`); err != nil {
			return err.Error()
		}
		err := func() error {
			if vectorSearchStageHook != nil {
				if err := vectorSearchStageHook(ctx, tx, stage); err != nil {
					return err
				}
			}
			return fn()
		}()
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err().Error()
			}
			if _, rerr := tx.ExecContext(ctx, `ROLLBACK TO SAVEPOINT vec_try`); rerr != nil {
				return err.Error() + "; " + rerr.Error()
			}
			return err.Error()
		}
		_, _ = tx.ExecContext(ctx, `RELEASE SAVEPOINT vec_try`)
		return ""
	}
	// The index read is under a savepoint too: a deadline there returns an
	// empty list and says partial; no statement of a search is a hard failure
	// except a transaction that cannot begin or a cancelled caller.
	indexCollect := func() ([]T, string) {
		var got []T
		why := attempt("index", func() error {
			var err error
			got, err = collect()
			return err
		})
		if why != "" {
			return nil, "the index scan did not finish: " + why
		}
		return got, ""
	}
	indexList := func(partial string) ([]T, string, string, error) {
		got, p := indexCollect()
		if ctx.Err() != nil {
			return nil, "", "", ctx.Err()
		}
		return got, vecModeIndex, joinSentence(partial, p), nil
	}
	filtered := int64(-1)
	if why := attempt("count", func() error {
		return tx.QueryRowContext(ctx, countQuery, countArgs...).Scan(&filtered)
	}); why != "" {
		if ctx.Err() != nil {
			return nil, "", "", ctx.Err()
		}
		partial = "the filtered rows could not be counted: " + why
		filtered = int64(vectorExactMaxRows) + 1 // unknown: take the index
	}
	if filtered <= int64(vectorExactMaxRows) {
		var got []T
		why := attempt("exact", func() error {
			if _, err := tx.ExecContext(ctx, `SET LOCAL enable_indexscan = off`); err != nil {
				return err
			}
			var err error
			got, err = collect()
			return err
		})
		if why == "" {
			return got, vecModeExact, "", nil
		}
		if ctx.Err() != nil {
			return nil, "", "", ctx.Err()
		}
		return indexList(joinSentence(partial, "the exact scan did not finish: "+why))
	}
	out, partialIdx := indexCollect()
	if ctx.Err() != nil {
		return nil, "", "", ctx.Err()
	}
	if partialIdx != "" {
		return out, vecModeIndex, joinSentence(partial, partialIdx), nil
	}
	if len(out) >= limit {
		return out, vecModeIndex, partial, nil
	}
	var again []T
	why := attempt("exact", func() error {
		if _, err := tx.ExecContext(ctx, `SET LOCAL enable_indexscan = off`); err != nil {
			return err
		}
		var err error
		again, err = collect()
		return err
	})
	if why != "" {
		if ctx.Err() != nil {
			return nil, "", "", ctx.Err()
		}
		return out, vecModeIndex, joinSentence(partial, "the exact scan did not finish: "+why), nil
	}
	return again, vecModeExact, partial, nil
}

func joinSentence(a, b string) string {
	if a == "" {
		return b
	}
	return a + "; " + b
}

// ---- takes, podcast passages and podcast clips ----

type VectorTakeHit struct {
	TakeID          string  `json:"take_id"`
	PublisherKey    string  `json:"publisher_key"`
	RespondsToRoute string  `json:"responds_to_route,omitempty"`
	TextSHA         string  `json:"text_sha"`
	Day             string  `json:"day"`
	Score           float64 `json:"score"`
}

type VectorTakeSearchResult struct {
	Hits        []VectorTakeHit `json:"hits"`
	ExactScan   bool            `json:"exact_scan"`
	Approximate bool            `json:"approximate"`
	Partial     string          `json:"partial,omitempty"`
	Unavailable string          `json:"unavailable,omitempty"`
}

type VectorPodcastPassageHit struct {
	EpisodeID string  `json:"episode_id"`
	Ordinal   int     `json:"ordinal"`
	StartSec  float64 `json:"start_sec"`
	EndSec    float64 `json:"end_sec"`
	FirstSeg  int     `json:"first_seg"`
	LastSeg   int     `json:"last_seg"`
	TextSHA   string  `json:"text_sha"`
	Day       string  `json:"day"`
	Score     float64 `json:"score"`
}

type VectorPodcastPassageSearchResult struct {
	Hits        []VectorPodcastPassageHit `json:"hits"`
	ExactScan   bool                      `json:"exact_scan"`
	Approximate bool                      `json:"approximate"`
	Partial     string                    `json:"partial,omitempty"`
	Unavailable string                    `json:"unavailable,omitempty"`
}

type VectorPodcastClipHit struct {
	ClipID     string  `json:"clip_id"`
	EpisodeID  string  `json:"episode_id"`
	StoryRoute string  `json:"story_route"`
	StartSec   float64 `json:"start_sec"`
	EndSec     float64 `json:"end_sec"`
	TextSHA    string  `json:"text_sha"`
	Day        string  `json:"day"`
	Score      float64 `json:"score"`
}

type VectorPodcastClipSearchResult struct {
	Hits        []VectorPodcastClipHit `json:"hits"`
	ExactScan   bool                   `json:"exact_scan"`
	Approximate bool                   `json:"approximate"`
	Partial     string                 `json:"partial,omitempty"`
	Unavailable string                 `json:"unavailable,omitempty"`
}

func (s *Store) newTableSearchReady(ctx context.Context, resUnavailable *string) bool {
	if s == nil {
		*resUnavailable = "no store"
		return false
	}
	if why := s.vec.unsupportedReason(); why != "" {
		*resUnavailable = why
		return false
	}
	if !s.VectorsReady() {
		present, err := s.vectorTablesPresent(ctx)
		if err != nil || !present {
			*resUnavailable = "the vector tables do not exist yet"
			if err != nil {
				*resUnavailable += ": " + err.Error()
			}
			return false
		}
		s.vec.ready.Store(true)
	}
	return true
}

func vectorSearchWindow(since, until time.Time) func([]any) (string, []any) {
	return func(args []any) (string, []any) {
		var b strings.Builder
		if !since.IsZero() {
			b.WriteString(` AND v.day >= ?::date`)
			args = append(args, since.UTC().Format("2006-01-02"))
		}
		if !until.IsZero() {
			b.WriteString(` AND v.day < ?::date`)
			args = append(args, until.UTC().Format("2006-01-02"))
		}
		return b.String(), args
	}
}

func clampVectorLimit(n int) int {
	if n <= 0 {
		return vectorSearchDefaultLimit
	}
	return min(n, vectorSearchMaxLimit)
}

// readNearestWidening reads rows from near (a subquery with LIMIT) and keeps
// those filtered true, widening four times until limit are kept or the read
// gave every row.
func readNearestWidening[T any](ctx context.Context, tx *sql.Tx, limit int, build func(near int) (string, []any), scan func(*sql.Rows) (T, bool, error)) ([]T, error) {
	for near := limit + vectorStoryNearSpare; ; near *= 4 {
		q, args := build(near)
		rows, err := queryRows(ctx, tx, q, args, func(rows *sql.Rows) (struct {
			v  T
			ok bool
		}, error) {
			v, ok, err := scan(rows)
			return struct {
				v  T
				ok bool
			}{v, ok}, err
		})
		if err != nil {
			return nil, err
		}
		var out []T
		for _, r := range rows {
			if r.ok {
				out = append(out, r.v)
			}
		}
		if len(out) >= limit || len(rows) < near {
			if len(out) > limit {
				out = out[:limit]
			}
			return out, nil
		}
	}
}

// SearchVectorTakes returns the nearest live, non-drill takes (never a blocked
// publisher's) for a 256-value query vector, with optional day window. blocked
// publishers are keys as TakeBlockedPublishers returns them.
func (s *Store) SearchVectorTakes(ctx context.Context, vector []float32, limit int, since, until time.Time, blockedPublishers []string) (VectorTakeSearchResult, error) {
	var res VectorTakeSearchResult
	if len(vector) != embedder.Dim {
		return res, fmt.Errorf("vector search: vector of %d values, want %d", len(vector), embedder.Dim)
	}
	if !s.newTableSearchReady(ctx, &res.Unavailable) {
		return res, nil
	}
	limit = clampVectorLimit(limit)
	lit := vecLiteral(vector)
	window := vectorSearchWindow(since, until)
	blocked := map[string]bool{}
	for _, k := range blockedPublishers {
		blocked[k] = true
	}
	cw, cargs := window([]any{embedder.ModelHash})
	out, mode, partial, err := runVectorList(ctx, s, limit, boundedCountSQL(`vec_takes v WHERE v.model = ? AND v.embedding IS NOT NULL`+cw), cargs, func(ctx context.Context, tx *sql.Tx) ([]VectorTakeHit, error) {
		return readNearestWidening(ctx, tx, limit, func(near int) (string, []any) {
			args := []any{lit, embedder.ModelHash}
			w, args := window(args)
			args = append(args, lit, near)
			return `SELECT v.take_id, v.publisher_key, v.responds_to_route, v.text_sha, to_char(v.day, 'YYYY-MM-DD'), 1 - v.dist AS score, ` + vecTakeEligibleSQL + ` AS eligible
				FROM (SELECT v.take_id, v.publisher_key, v.responds_to_route, v.text_sha, v.day, v.embedding <=> ?::halfvec(256) AS dist
					FROM vec_takes v WHERE v.model = ? AND v.embedding IS NOT NULL` + w + `
					ORDER BY v.embedding <=> ?::halfvec(256) LIMIT ?) v`, args
		}, func(rows *sql.Rows) (VectorTakeHit, bool, error) {
			var h VectorTakeHit
			var eligible bool
			err := rows.Scan(&h.TakeID, &h.PublisherKey, &h.RespondsToRoute, &h.TextSHA, &h.Day, &h.Score, &eligible)
			return h, eligible && !blocked[h.PublisherKey], err
		})
	})
	if errors.Is(err, errVectorsUnsupported) {
		res.Unavailable = err.Error()
		return res, nil
	}
	if err != nil {
		return res, err
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Score > out[j].Score })
	res.Hits = out
	res.ExactScan = mode == vecModeExact
	res.Approximate = mode == vecModeIndex
	res.Partial = partial
	return res, nil
}

// SearchVectorPodcastPassages returns the nearest eligible podcast passages
// for a query vector with optional day window. Hits carry the transcript span
// (episode id, ordinal, start/end seconds, first/last segment) and score.
func (s *Store) SearchVectorPodcastPassages(ctx context.Context, vector []float32, limit int, since, until time.Time) (VectorPodcastPassageSearchResult, error) {
	var res VectorPodcastPassageSearchResult
	if len(vector) != embedder.Dim {
		return res, fmt.Errorf("vector search: vector of %d values, want %d", len(vector), embedder.Dim)
	}
	if !s.newTableSearchReady(ctx, &res.Unavailable) {
		return res, nil
	}
	limit = clampVectorLimit(limit)
	lit := vecLiteral(vector)
	window := vectorSearchWindow(since, until)
	cw, cargs := window([]any{embedder.ModelHash})
	out, mode, partial, err := runVectorList(ctx, s, limit, boundedCountSQL(`vec_podcast_passages v WHERE v.model = ? AND v.embedding IS NOT NULL`+cw), cargs, func(ctx context.Context, tx *sql.Tx) ([]VectorPodcastPassageHit, error) {
		return readNearestWidening(ctx, tx, limit, func(near int) (string, []any) {
			args := []any{lit, embedder.ModelHash}
			w, args := window(args)
			args = append(args, lit, near)
			return `SELECT v.episode_id, v.ordinal, v.start_sec, v.end_sec, v.first_seg, v.last_seg, v.text_sha, to_char(v.day, 'YYYY-MM-DD'), 1 - v.dist AS score, ` + vecPodcastPassageEligibleSQL + ` AS eligible
				FROM (SELECT v.episode_id, v.ordinal, v.start_sec, v.end_sec, v.first_seg, v.last_seg, v.text_sha, v.day, v.embedding <=> ?::halfvec(256) AS dist
					FROM vec_podcast_passages v WHERE v.model = ? AND v.embedding IS NOT NULL` + w + `
					ORDER BY v.embedding <=> ?::halfvec(256) LIMIT ?) v`, args
		}, func(rows *sql.Rows) (VectorPodcastPassageHit, bool, error) {
			var h VectorPodcastPassageHit
			var eligible bool
			err := rows.Scan(&h.EpisodeID, &h.Ordinal, &h.StartSec, &h.EndSec, &h.FirstSeg, &h.LastSeg, &h.TextSHA, &h.Day, &h.Score, &eligible)
			return h, eligible, err
		})
	})
	if errors.Is(err, errVectorsUnsupported) {
		res.Unavailable = err.Error()
		return res, nil
	}
	if err != nil {
		return res, err
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Score > out[j].Score })
	res.Hits = out
	res.ExactScan = mode == vecModeExact
	res.Approximate = mode == vecModeIndex
	res.Partial = partial
	return res, nil
}

// SearchVectorPodcastClips returns the nearest eligible podcast clips for a
// query vector with optional day window.
func (s *Store) SearchVectorPodcastClips(ctx context.Context, vector []float32, limit int, since, until time.Time) (VectorPodcastClipSearchResult, error) {
	var res VectorPodcastClipSearchResult
	if len(vector) != embedder.Dim {
		return res, fmt.Errorf("vector search: vector of %d values, want %d", len(vector), embedder.Dim)
	}
	if !s.newTableSearchReady(ctx, &res.Unavailable) {
		return res, nil
	}
	limit = clampVectorLimit(limit)
	lit := vecLiteral(vector)
	window := vectorSearchWindow(since, until)
	cw, cargs := window([]any{embedder.ModelHash})
	out, mode, partial, err := runVectorList(ctx, s, limit, boundedCountSQL(`vec_podcast_clips v WHERE v.model = ? AND v.embedding IS NOT NULL`+cw), cargs, func(ctx context.Context, tx *sql.Tx) ([]VectorPodcastClipHit, error) {
		return readNearestWidening(ctx, tx, limit, func(near int) (string, []any) {
			args := []any{lit, embedder.ModelHash}
			w, args := window(args)
			args = append(args, lit, near)
			return `SELECT v.clip_id, v.episode_id, v.story_route, v.start_sec, v.end_sec, v.text_sha, to_char(v.day, 'YYYY-MM-DD'), 1 - v.dist AS score, ` + vecPodcastClipEligibleSQL + ` AS eligible
				FROM (SELECT v.clip_id, v.episode_id, v.story_route, v.start_sec, v.end_sec, v.text_sha, v.day, v.embedding <=> ?::halfvec(256) AS dist
					FROM vec_podcast_clips v WHERE v.model = ? AND v.embedding IS NOT NULL` + w + `
					ORDER BY v.embedding <=> ?::halfvec(256) LIMIT ?) v`, args
		}, func(rows *sql.Rows) (VectorPodcastClipHit, bool, error) {
			var h VectorPodcastClipHit
			var eligible bool
			err := rows.Scan(&h.ClipID, &h.EpisodeID, &h.StoryRoute, &h.StartSec, &h.EndSec, &h.TextSHA, &h.Day, &h.Score, &eligible)
			return h, eligible, err
		})
	})
	if errors.Is(err, errVectorsUnsupported) {
		res.Unavailable = err.Error()
		return res, nil
	}
	if err != nil {
		return res, err
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Score > out[j].Score })
	res.Hits = out
	res.ExactScan = mode == vecModeExact
	res.Approximate = mode == vecModeIndex
	res.Partial = partial
	return res, nil
}
