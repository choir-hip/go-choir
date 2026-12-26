package platform

// Host-internal semantic podcast passage hints (V-Host-1b).
//
// Reuses the embeddings already stored in vec_story_passages for each front
// story's latest published version and searches vec_podcast_passages without
// making any embedding or model call. Returned episode ids are bare ep-...
// identifiers (matching the rest of the podcast API), filtered strictly to
// live, non-tombstoned episodes from featured feeds.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/embedder"
)

const (
	podcastMaxHintStoriesPerRequest = 25
	podcastDefaultHintsPerStory     = 16
	podcastMaxHintsPerStory         = 32
	podcastStoryHintPassages        = 2
	podcastHintsDefaultTimeout      = 15 * time.Second
)

// PodcastPassageHintsRequest asks for semantic podcast passage hints for a
// batch of front story bare routes. Since (inclusive) and Until (exclusive) are
// optional RFC 3339 timestamps whose UTC calendar dates bound vec_podcast_passages.day.
type PodcastPassageHintsRequest struct {
	Stories  []string `json:"stories"`
	Since    string   `json:"since,omitempty"`
	Until    string   `json:"until,omitempty"`
	PerStory int      `json:"per_story,omitempty"`
}

// PodcastPassageHint identifies one eligible featured podcast passage span.
// EpisodeID is the bare episode id (ep-...), not the canonical object id.
type PodcastPassageHint struct {
	EpisodeID string  `json:"episode_id"`
	Ordinal   int     `json:"ordinal"`
	StartSec  float64 `json:"start_sec"`
	EndSec    float64 `json:"end_sec"`
	FirstSeg  int     `json:"first_seg"`
	LastSeg   int     `json:"last_seg"`
	Score     float64 `json:"score"`
}

// PodcastPassageHintsResponse maps each requested story bare route that had
// hints to its highest-scoring eligible passage spans. Unavailable is set
// (with a nil error) when vectors cannot answer right now.
type PodcastPassageHintsResponse struct {
	Hints       map[string][]PodcastPassageHint `json:"hints"`
	Unavailable string                          `json:"unavailable,omitempty"`
}

// PodcastPassageHints returns featured-only semantic passage hints for live,
// published, non-opinion Autopaper front stories using stored story passage
// embeddings (zero embedder calls).
func (s *Service) PodcastPassageHints(ctx context.Context, req PodcastPassageHintsRequest) (PodcastPassageHintsResponse, error) {
	res := PodcastPassageHintsResponse{Hints: map[string][]PodcastPassageHint{}}
	if len(req.Stories) == 0 || len(req.Stories) > podcastMaxHintStoriesPerRequest {
		return res, podcastInvalid("a request names 1 to %d stories", podcastMaxHintStoriesPerRequest)
	}
	if req.PerStory < 0 {
		return res, podcastInvalid("per_story must be non-negative")
	}
	perStory := req.PerStory
	if perStory == 0 {
		perStory = podcastDefaultHintsPerStory
	} else if perStory > podcastMaxHintsPerStory {
		perStory = podcastMaxHintsPerStory
	}
	var since, until time.Time
	if raw := strings.TrimSpace(req.Since); raw != "" {
		t, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			return res, podcastInvalid("since is not RFC 3339")
		}
		since = t.UTC()
	}
	if raw := strings.TrimSpace(req.Until); raw != "" {
		t, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			return res, podcastInvalid("until is not RFC 3339")
		}
		until = t.UTC()
	}
	if !since.IsZero() && !until.IsZero() && !until.After(since) {
		return res, podcastInvalid("until must be after since")
	}
	seenRoute := make(map[string]bool, len(req.Stories))
	requested := make([]string, 0, len(req.Stories))
	for i, raw := range req.Stories {
		route := strings.TrimSpace(raw)
		if route == "" {
			return res, podcastInvalid("story %d: route is empty", i)
		}
		if !seenRoute[route] {
			seenRoute[route] = true
			requested = append(requested, route)
		}
	}
	if s == nil || s.store == nil || s.store.db == nil {
		res.Unavailable = "no vector store"
		return res, nil
	}
	if !s.store.newTableSearchReady(ctx, &res.Unavailable) {
		return res, nil
	}
	// Only requested stories are built; the walk still reads metadata rows.
	stories, err := s.recentPodcastStoriesFor(ctx, 30*24*time.Hour, seenRoute)
	if err != nil {
		return res, err
	}
	versionByRoute := make(map[string]string, len(requested))
	routesByVersion := make(map[string][]string, len(requested))
	versions := make([]string, 0, len(requested))
	seenVersion := make(map[string]bool, len(requested))
	for _, st := range stories {
		if st.VersionID == "" {
			continue
		}
		versionByRoute[st.Route] = st.VersionID
		routesByVersion[st.VersionID] = append(routesByVersion[st.VersionID], st.Route)
		if !seenVersion[st.VersionID] {
			seenVersion[st.VersionID] = true
			versions = append(versions, st.VersionID)
		}
	}
	if len(versions) == 0 {
		return res, nil
	}
	og, err := s.podcastStore()
	if err != nil {
		return res, err
	}
	featured, err := s.featuredFeedSet(ctx, og)
	if err != nil {
		return res, err
	}
	if len(featured) == 0 {
		return res, nil
	}
	qctx := ctx
	cancel := func() {}
	if _, ok := ctx.Deadline(); !ok {
		qctx, cancel = context.WithTimeout(ctx, podcastHintsDefaultTimeout)
	}
	defer cancel()

	rawByRoute, unavailable, err := s.store.podcastPassageHintsForVersions(qctx, versions, routesByVersion, since, until, min(perStory*3, 96))
	if err != nil {
		return res, err
	}
	if unavailable != "" {
		res.Unavailable = unavailable
		return res, nil
	}
	if len(rawByRoute) == 0 {
		return res, nil
	}
	epIDs := make([]string, 0, len(rawByRoute))
	seenEpCanon := map[string]bool{}
	for _, hits := range rawByRoute {
		for _, h := range hits {
			if h.EpisodeID != "" && !seenEpCanon[h.EpisodeID] {
				seenEpCanon[h.EpisodeID] = true
				epIDs = append(epIDs, h.EpisodeID)
			}
		}
	}
	if len(epIDs) == 0 {
		return res, nil
	}
	objs, err := og.GetObjects(ctx, epIDs)
	if err != nil {
		return res, err
	}
	bareByCanon := make(map[string]string, len(epIDs))
	for canon, obj := range objs {
		if obj.Tombstone || obj.ObjectKind != ogKindPodcastEpisode || obj.OwnerID != podcastOwner {
			continue
		}
		var ep PodcastEpisode
		if json.Unmarshal(obj.Body, &ep) != nil || ep.EpisodeID == "" {
			continue
		}
		if norm, nerr := NormalizeFeedURL(ep.FeedURL); nerr == nil && featured[norm] {
			bareByCanon[canon] = ep.EpisodeID
		}
	}
	for _, route := range requested {
		if _, ok := versionByRoute[route]; !ok {
			continue
		}
		hits := rawByRoute[route]
		if len(hits) == 0 {
			continue
		}
		out := make([]PodcastPassageHint, 0, min(len(hits), perStory))
		for _, h := range hits {
			bare, ok := bareByCanon[h.EpisodeID]
			if !ok {
				continue
			}
			out = append(out, PodcastPassageHint{
				EpisodeID: bare,
				Ordinal:   h.Ordinal,
				StartSec:  h.StartSec,
				EndSec:    h.EndSec,
				FirstSeg:  h.FirstSeg,
				LastSeg:   h.LastSeg,
				Score:     h.Score,
			})
		}
		if len(out) == 0 {
			continue
		}
		sort.Slice(out, func(i, j int) bool {
			if out[i].Score != out[j].Score {
				return out[i].Score > out[j].Score
			}
			if out[i].EpisodeID != out[j].EpisodeID {
				return out[i].EpisodeID < out[j].EpisodeID
			}
			if out[i].FirstSeg != out[j].FirstSeg {
				return out[i].FirstSeg < out[j].FirstSeg
			}
			return out[i].LastSeg < out[j].LastSeg
		})
		if len(out) > perStory {
			out = out[:perStory]
		}
		res.Hints[route] = out
	}
	return res, nil
}

type podcastHintSpanKey struct {
	episodeID string
	firstSeg  int
	lastSeg   int
}

func (s *Store) podcastPassageHintsForVersions(
	ctx context.Context,
	versions []string,
	routesByVersion map[string][]string,
	since, until time.Time,
	rawPerStory int,
) (map[string][]VectorPodcastPassageHit, string, error) {
	if rawPerStory <= 0 {
		return nil, "", nil
	}
	tx, err := s.beginVectorRead(ctx)
	if err != nil {
		if errors.Is(err, errVectorsUnsupported) {
			return nil, err.Error(), nil
		}
		return nil, "", err
	}
	defer func() { _ = tx.Rollback() }()

	marks := make([]string, len(versions))
	args := make([]any, 0, len(versions)+2)
	for i, v := range versions {
		marks[i] = "?"
		args = append(args, v)
	}
	args = append(args, embedder.ModelHash, podcastStoryHintPassages)
	type storyVec struct {
		version string
		vec     string
	}
	vecs, err := queryRows(ctx, tx, `SELECT version_id, embedding::text FROM vec_story_passages
		WHERE version_id IN (`+strings.Join(marks, ",")+`) AND model = ? AND publish_mode IN ('auto','opinion')
			AND embedding IS NOT NULL AND ordinal < ?
		ORDER BY version_id, ordinal`, args, func(rows *sql.Rows) (storyVec, error) {
		var sv storyVec
		err := rows.Scan(&sv.version, &sv.vec)
		return sv, err
	})
	if err != nil {
		if isMissingVectorTableError(err) {
			return nil, "story vector table does not exist yet", nil
		}
		return nil, "", err
	}
	if len(vecs) == 0 {
		return nil, "", nil
	}
	window := vectorSearchWindow(since, until)
	bestByVersion := make(map[string]map[podcastHintSpanKey]VectorPodcastPassageHit, len(versions))
	for _, sv := range vecs {
		if ctx.Err() != nil {
			return nil, "", ctx.Err()
		}
		if _, err := tx.ExecContext(ctx, `SAVEPOINT pod_hints`); err != nil {
			return nil, "", err
		}
		hits, rerr := readNearestWidening(ctx, tx, rawPerStory, func(near int) (string, []any) {
			qargs := []any{sv.vec, embedder.ModelHash}
			w, qargs := window(qargs)
			qargs = append(qargs, sv.vec, near)
			return `SELECT v.episode_id, v.ordinal, v.start_sec, v.end_sec, v.first_seg, v.last_seg, v.text_sha, to_char(v.day, 'YYYY-MM-DD'), 1 - v.dist AS score, ` + vecPodcastPassageEligibleSQL + ` AS eligible
				FROM (SELECT v.episode_id, v.ordinal, v.start_sec, v.end_sec, v.first_seg, v.last_seg, v.text_sha, v.day, v.embedding <=> ?::halfvec(256) AS dist
					FROM vec_podcast_passages v WHERE v.model = ? AND v.embedding IS NOT NULL` + w + `
					ORDER BY v.embedding <=> ?::halfvec(256) LIMIT ?) v`, qargs
		}, func(rows *sql.Rows) (VectorPodcastPassageHit, bool, error) {
			var h VectorPodcastPassageHit
			var eligible bool
			err := rows.Scan(&h.EpisodeID, &h.Ordinal, &h.StartSec, &h.EndSec, &h.FirstSeg, &h.LastSeg, &h.TextSHA, &h.Day, &h.Score, &eligible)
			return h, eligible && !math.IsNaN(h.Score), err
		})
		if rerr != nil {
			_, _ = tx.ExecContext(ctx, `ROLLBACK TO SAVEPOINT pod_hints`)
			if ctx.Err() != nil || isStatementTimeout(rerr) || errors.Is(rerr, context.DeadlineExceeded) {
				return nil, "", rerr
			}
			if isMissingVectorTableError(rerr) {
				return nil, "podcast vector table does not exist yet", nil
			}
			return nil, "", rerr
		}
		_, _ = tx.ExecContext(ctx, `RELEASE SAVEPOINT pod_hints`)
		m := bestByVersion[sv.version]
		if m == nil {
			m = map[podcastHintSpanKey]VectorPodcastPassageHit{}
			bestByVersion[sv.version] = m
		}
		for _, h := range hits {
			k := podcastHintSpanKey{episodeID: h.EpisodeID, firstSeg: h.FirstSeg, lastSeg: h.LastSeg}
			if prev, ok := m[k]; !ok || h.Score > prev.Score {
				m[k] = h
			}
		}
	}
	out := make(map[string][]VectorPodcastPassageHit, len(routesByVersion))
	for version, bySpan := range bestByVersion {
		if len(bySpan) == 0 {
			continue
		}
		hits := make([]VectorPodcastPassageHit, 0, len(bySpan))
		for _, h := range bySpan {
			hits = append(hits, h)
		}
		for _, route := range routesByVersion[version] {
			out[route] = hits
		}
	}
	return out, "", nil
}

func isMissingVectorTableError(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "does not exist") || strings.Contains(msg, "42P01")
}
