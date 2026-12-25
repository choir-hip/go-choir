package platform

// Extension signals of the related-stories walk: stored story-passage
// vectors (vec_story_passages), publication relies_on citation edges in both
// directions, and batched reverse-edge reads. All derived data: every read
// degrades to what is available and never fails the walk because a vector
// table is absent, an embedder is down, or a capture has no vector yet.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/embedder"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
)

// relatedRelianceCandidates adds both directions of the relies_on edge:
// earlier stories this story relies on ("cited") and later stories that rely
// on this story ("cited_by"). A candidate must still be an eligible published
// Autopaper story and pass frontStory now.
func (s *Service) relatedRelianceCandidates(ctx context.Context, og *ObjectGraphStore, selfPub string, t relatedTuning) ([]relatedCandidate, error) {
	live := false
	limit := max(t.MaxCandidates*2, 24)
	reasons := map[string]string{}
	outgoing, err := og.ListEdges(ctx, objectgraph.EdgeFilter{FromID: selfPub, Kind: objectgraph.EdgeReliesOn, Tombstone: &live, Limit: limit})
	if err != nil {
		return nil, fmt.Errorf("related: relied_on of %s: %w", selfPub, err)
	}
	for _, e := range outgoing {
		if e.ToID != "" && e.ToID != selfPub {
			reasons[e.ToID] = relatedReasonCited
		}
	}
	incoming, err := og.ListEdges(ctx, objectgraph.EdgeFilter{ToID: selfPub, Kind: objectgraph.EdgeReliesOn, Tombstone: &live, Limit: limit})
	if err != nil {
		return nil, fmt.Errorf("related: relied_on by %s: %w", selfPub, err)
	}
	for _, e := range incoming {
		if e.FromID == "" || e.FromID == selfPub {
			continue
		}
		if _, seen := reasons[e.FromID]; !seen {
			reasons[e.FromID] = relatedReasonCitedBy
		}
	}
	if len(reasons) == 0 {
		return nil, nil
	}
	ids := map[string]bool{}
	for id := range reasons {
		ids[id] = true
	}
	pubs, err := s.relatedPublications(ctx, og, ids)
	if err != nil {
		return nil, err
	}
	ordered := make([]string, 0, len(reasons))
	for id := range reasons {
		if info, ok := pubs[id]; ok && info.eligible {
			ordered = append(ordered, id)
		}
	}
	sort.Strings(ordered)
	var stories []FrontStory
	var order []string
	for _, id := range ordered {
		info := pubs[id]
		row, ok, err := s.frontStory(ctx, og, frontPublicationRow{CanonicalID: id, Metadata: info.obj.Metadata, UpdatedAt: info.obj.UpdatedAt.UTC()})
		if err != nil {
			return nil, err
		}
		if ok {
			stories = append(stories, row)
			order = append(order, id)
		}
	}
	s.attachFrontImportance(stories)
	cands := make([]relatedCandidate, 0, len(stories))
	for i, story := range stories {
		cands = append(cands, relatedCandidate{Story: story, Reliance: reasons[order[i]]})
	}
	return cands, nil
}

// relatedVectorCandidates reads semantic neighbours from the stored story
// passage vectors of the story's latest version (storiesNearVersion; no
// embedder call), filters by vecStoryEligibleSQL and the related walk's publication
// checks, and returns story candidates with their best cosine score. Absent
// tables, an unsupported pgvector, or a story with no vector yield no
// candidates.
func (s *Service) relatedVectorCandidates(ctx context.Context, og *ObjectGraphStore, selfPub, selfVersion string, t relatedTuning) ([]relatedCandidate, error) {
	if s == nil || s.store == nil || selfVersion == "" || t.VectorLimit <= 0 || t.VectorThreshold <= 0 {
		return nil, nil
	}
	if why := s.store.vec.unsupportedReason(); why != "" {
		return nil, nil
	}
	if !s.store.VectorsReady() {
		present, err := s.store.vectorTablesPresent(ctx)
		if err != nil || !present {
			return nil, nil
		}
	}
	ask := max(t.VectorLimit*3, 24)
	perPassage := max(t.VectorLimit/2, 8)
	near, err := s.store.storiesNearVersion(ctx, selfVersion, perPassage)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if isStatementTimeout(err) || errors.Is(err, context.DeadlineExceeded) {
			// Out of time is a partial walk, which is not cached.
			return nil, err
		}
		// Missing pgvector or an older schema is unavailable, not a failure.
		log.Printf("related: story vectors unavailable: %v", err)
		return nil, nil
	}
	if len(near) > ask {
		near = near[:ask]
	}
	scores := map[string]float64{}
	for _, h := range near {
		if h.PublicationID == "" || h.PublicationID == selfPub || math.IsNaN(h.Score) || h.Score < t.VectorThreshold {
			continue
		}
		scores[h.PublicationID] = min(h.Score, 1)
	}
	if len(scores) == 0 {
		return nil, nil
	}
	ids := map[string]bool{}
	for id := range scores {
		ids[id] = true
	}
	pubs, err := s.relatedPublications(ctx, og, ids)
	if err != nil {
		return nil, err
	}
	ordered := make([]string, 0, len(scores))
	for id := range scores {
		if info, ok := pubs[id]; ok && info.eligible {
			ordered = append(ordered, id)
		}
	}
	sort.Slice(ordered, func(i, j int) bool {
		if scores[ordered[i]] != scores[ordered[j]] {
			return scores[ordered[i]] > scores[ordered[j]]
		}
		return ordered[i] < ordered[j]
	})
	if len(ordered) > t.VectorLimit {
		ordered = ordered[:t.VectorLimit]
	}
	var stories []FrontStory
	var order []string
	for _, id := range ordered {
		info := pubs[id]
		row, ok, err := s.frontStory(ctx, og, frontPublicationRow{CanonicalID: id, Metadata: info.obj.Metadata, UpdatedAt: info.obj.UpdatedAt.UTC()})
		if err != nil {
			return nil, err
		}
		if ok {
			stories = append(stories, row)
			order = append(order, id)
		}
	}
	s.attachFrontImportance(stories)
	cands := make([]relatedCandidate, 0, len(stories))
	for i, story := range stories {
		cands = append(cands, relatedCandidate{Story: story, Semantic: scores[order[i]]})
	}
	return cands, nil
}

// mergeRelatedSemanticCandidates adds vector neighbours, taking the better
// score when another signal already found the story.
func mergeRelatedSemanticCandidates(cands, extra []relatedCandidate) []relatedCandidate {
	byPub := map[string]int{}
	for i, c := range cands {
		byPub[c.Story.PublicationID] = i
	}
	for _, e := range extra {
		if i, ok := byPub[e.Story.PublicationID]; ok {
			if e.Semantic > cands[i].Semantic {
				cands[i].Semantic = e.Semantic
			}
			continue
		}
		byPub[e.Story.PublicationID] = len(cands)
		cands = append(cands, e)
	}
	return cands
}

// mergeRelatedRelianceCandidates adds relies_on citation candidates,
// preserving the existing tally of a story another signal already found.
func mergeRelatedRelianceCandidates(cands, extra []relatedCandidate) []relatedCandidate {
	byPub := map[string]int{}
	for i, c := range cands {
		byPub[c.Story.PublicationID] = i
	}
	for _, e := range extra {
		if i, ok := byPub[e.Story.PublicationID]; ok {
			if cands[i].Reliance == "" {
				cands[i].Reliance = e.Reliance
			}
			continue
		}
		byPub[e.Story.PublicationID] = len(cands)
		cands = append(cands, e)
	}
	return cands
}

// relatedCitingCaptureEdges reads the cites_capture reverse edges for many
// captures in batched SQL instead of one query per capture. It returns the
// first perCapture edges per capture (oldest first) and each capture's raw
// total edge count, so a hub is bounded in rows read and still counted.
func (s *Service) relatedCitingCaptureEdges(ctx context.Context, captureIDs []string, perCapture int) (map[string][]objectgraph.Edge, map[string]int, error) {
	out := map[string][]objectgraph.Edge{}
	totals := map[string]int{}
	if s == nil || s.store == nil || len(captureIDs) == 0 {
		return out, totals, nil
	}
	if perCapture <= 0 {
		perCapture = objectgraph.NormalizedLimit(0)
	}
	const chunk = 100
	for start := 0; start < len(captureIDs); start += chunk {
		end := min(start+chunk, len(captureIDs))
		ids := captureIDs[start:end]
		marks := make([]string, len(ids))
		args := make([]any, 0, len(ids)+1)
		for i, id := range ids {
			marks[i] = "?"
			args = append(args, id)
		}
		args = append(args, perCapture)
		q := `SELECT to_id, edge_id, from_id, kind, metadata, created_at, tombstone, rn, total FROM (
			SELECT to_id, edge_id, from_id, kind, metadata, created_at, tombstone,
				ROW_NUMBER() OVER (PARTITION BY to_id ORDER BY created_at, edge_id) AS rn,
				COUNT(*) OVER (PARTITION BY to_id) AS total
			FROM og_edges WHERE kind = ? AND tombstone = FALSE AND to_id IN (` + strings.Join(marks, ",") + `)
		) t WHERE t.rn <= ? ORDER BY t.to_id, t.created_at, t.edge_id`
		// Put the kind parameter first in placeholder order (the WHERE kind
		// placeholder precedes the to_id marks).
		args = append([]any{string(edgeCitesCapture)}, args...)
		rows, err := s.store.corpus().QueryContext(ctx, q, args...)
		if err != nil {
			return out, totals, fmt.Errorf("related: citing captures: %w", err)
		}
		for rows.Next() {
			var toID, edgeID, fromID, kind, metadata string
			var createdAt time.Time
			var tombstone bool
			var rn, total int
			if err := rows.Scan(&toID, &edgeID, &fromID, &kind, &metadata, &createdAt, &tombstone, &rn, &total); err != nil {
				_ = rows.Close()
				return out, totals, err
			}
			out[toID] = append(out[toID], objectgraph.Edge{
				EdgeID: edgeID, FromID: fromID, ToID: toID, Kind: objectgraph.EdgeKind(kind),
				Metadata: []byte(metadata), CreatedAt: createdAt.UTC(), Tombstone: tombstone,
			})
			if total > totals[toID] {
				totals[toID] = total
			}
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return out, totals, err
		}
		_ = rows.Close()
	}
	return out, totals, nil
}

// relatedPublicationOfBatch maps versions to publications in one batched
// read of their has_version edges, caching each result in the version to
// publication memo. Versions with no live publication are omitted.
func (s *Service) relatedPublicationOfBatch(ctx context.Context, og *ObjectGraphStore, versions []string) (map[string]string, error) {
	out := map[string]string{}
	if len(versions) == 0 {
		return out, nil
	}
	sort.Strings(versions)
	const chunk = 200
	for start := 0; start < len(versions); start += chunk {
		end := min(start+chunk, len(versions))
		part := versions[start:end]
		marks := make([]string, len(part))
		args := make([]any, 0, len(part)+1)
		for i, v := range part {
			marks[i] = "?"
			args = append(args, v)
		}
		q := `SELECT to_id, from_id FROM og_edges WHERE kind = ? AND tombstone = FALSE AND to_id IN (` +
			strings.Join(marks, ",") + `) ORDER BY created_at, edge_id`
		args = append([]any{"has_version"}, args...)
		rows, err := s.store.corpus().QueryContext(ctx, q, args...)
		if err != nil {
			return out, fmt.Errorf("related: publications of versions: %w", err)
		}
		for rows.Next() {
			var version, pub string
			if err := rows.Scan(&version, &pub); err != nil {
				_ = rows.Close()
				return out, err
			}
			if _, seen := out[version]; !seen && pub != "" {
				out[version] = pub
				s.related.setPubOf(version, pub)
			}
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return out, err
		}
		_ = rows.Close()
	}
	return out, nil
}

// captureSiblingKey names one page's key a capture group resolves siblings by.
type captureSiblingKey struct {
	idx      int
	owner    string
	computer string
	column   string
	key      string
}

// capturesSharingKeysBatched finds the newest captures sharing each page key
// in two batched statements (canonical keys and URL keys) instead of one
// query per cited page.
func (s *Store) capturesSharingKeysBatched(ctx context.Context, keys []captureSiblingKey, limit int) ([][]string, error) {
	out := make([][]string, len(keys))
	if s == nil || s.db == nil || len(keys) == 0 {
		return out, nil
	}
	if limit <= 0 {
		limit = 20
	}
	for _, column := range []string{"canonical_key", "url_key"} {
		var group []captureSiblingKey
		for _, k := range keys {
			if k.column == column {
				group = append(group, k)
			}
		}
		if len(group) == 0 {
			continue
		}
		var b strings.Builder
		args := make([]any, 0, len(group)*4)
		b.WriteString(`SELECT q.idx, p.capture_id FROM (VALUES `)
		for i, k := range group {
			if i > 0 {
				b.WriteString(",")
			}
			fmt.Fprintf(&b, "(%d, ?, ?, ?)", k.idx)
			args = append(args, k.owner, k.computer, k.key)
		}
		b.WriteString(") AS q(idx, owner_id, computer_id, key) JOIN proj_capture_index p ON p.owner_id = q.owner_id AND p.computer_id = q.computer_id AND p.")
		b.WriteString(column)
		b.WriteString(` = q.key ORDER BY q.idx, p.fetched_at DESC NULLS LAST, p.capture_id`)
		rows, err := s.corpus().QueryContext(ctx, b.String(), args...)
		if err != nil {
			return out, err
		}
		counts := map[int]int{}
		for rows.Next() {
			var idx int
			var id string
			if err := rows.Scan(&idx, &id); err != nil {
				_ = rows.Close()
				return out, err
			}
			if counts[idx] >= limit {
				continue
			}
			index := -1
			for i := range keys {
				if keys[i].idx == idx {
					index = i
					break
				}
			}
			if index >= 0 {
				out[index] = append(out[index], id)
				counts[idx]++
			}
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return out, err
		}
		_ = rows.Close()
	}
	return out, nil
}

// storiesNearVersion returns the other stories nearest to a version's first 16
// passages, each once with its best passage, nearest first: for each passage the
// perPassage nearest eligible ones, read as the story search reads them
// (readNearestStories), so a crowd of withdrawn neighbours hides no open one.
// All its statements share one deadline.
func (s *Store) storiesNearVersion(ctx context.Context, version string, perPassage int) ([]VectorStoryHit, error) {
	ctx, cancel := withVectorDeadline(ctx)
	defer cancel()
	tx, err := s.beginVectorRead(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	type passage struct{ story, vec string }
	own, err := queryRows(ctx, tx, `SELECT story_id, embedding::text FROM vec_story_passages
		WHERE version_id = ? AND model = ? AND publish_mode IN ('auto','opinion') AND embedding IS NOT NULL ORDER BY ordinal LIMIT 16`, []any{version, embedder.ModelHash}, func(rows *sql.Rows) (passage, error) {
		var p passage
		err := rows.Scan(&p.story, &p.vec)
		return p, err
	})
	if err != nil {
		return nil, err
	}
	best := map[string]VectorStoryHit{}
	for _, p := range own {
		others := func(args []any) (string, []any) { return ` AND v.story_id <> ?`, append(args, p.story) }
		hits, err := readNearestStories(ctx, tx, p.vec, others, perPassage)
		if err != nil {
			return nil, err
		}
		for _, h := range hits {
			if b, ok := best[h.PublicationID]; !ok || h.Score > b.Score {
				best[h.PublicationID] = h
			}
		}
	}
	out := make([]VectorStoryHit, 0, len(best))
	for _, h := range best {
		out = append(out, h)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		return out[i].PublicationID < out[j].PublicationID
	})
	return out, nil
}

// podcastsNearVersion returns featured-eligible podcast clip and passage
// candidates nearest to up to the story version's first 3 stored auto/opinion
// passage embeddings (zero embedder calls). Missing or empty podcast tables
// degrade silently via SAVEPOINT.
func (s *Store) podcastsNearVersion(ctx context.Context, version string, perPassage int) ([]VectorPodcastClipHit, []VectorPodcastPassageHit, error) {
	if s == nil || version == "" || perPassage <= 0 {
		return nil, nil, nil
	}
	ctx, cancel := withVectorDeadline(ctx)
	defer cancel()
	tx, err := s.beginVectorRead(ctx)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = tx.Rollback() }()
	own, err := queryRows(ctx, tx, `SELECT embedding::text FROM vec_story_passages
		WHERE version_id = ? AND model = ? AND publish_mode IN ('auto','opinion') AND embedding IS NOT NULL ORDER BY ordinal LIMIT 3`,
		[]any{version, embedder.ModelHash}, func(rows *sql.Rows) (string, error) {
			var vec string
			return vec, rows.Scan(&vec)
		})
	if err != nil || len(own) == 0 {
		return nil, nil, err
	}
	bestClips := map[string]VectorPodcastClipHit{}
	bestPassages := map[string]VectorPodcastPassageHit{}
	tryRead := func(fn func() error) error {
		if _, serr := tx.ExecContext(ctx, `SAVEPOINT rel_pod`); serr != nil {
			return serr
		}
		if rerr := fn(); rerr != nil {
			_, _ = tx.ExecContext(ctx, `ROLLBACK TO SAVEPOINT rel_pod`)
			if ctx.Err() != nil || isStatementTimeout(rerr) || errors.Is(rerr, context.DeadlineExceeded) {
				return rerr
			}
			if strings.Contains(rerr.Error(), "does not exist") || strings.Contains(rerr.Error(), "42P01") {
				return nil
			}
			return rerr
		}
		_, _ = tx.ExecContext(ctx, `RELEASE SAVEPOINT rel_pod`)
		return nil
	}
	for _, lit := range own {
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		if rerr := tryRead(func() error {
			hits, err := readNearestWidening(ctx, tx, perPassage, func(near int) (string, []any) {
				return `SELECT v.clip_id, v.episode_id, v.story_route, v.start_sec, v.end_sec, v.text_sha, to_char(v.day, 'YYYY-MM-DD'), 1 - v.dist AS score, ` + vecPodcastClipEligibleSQL + ` AS eligible
					FROM (SELECT v.clip_id, v.episode_id, v.story_route, v.start_sec, v.end_sec, v.text_sha, v.day, v.embedding <=> ?::halfvec(256) AS dist
						FROM vec_podcast_clips v WHERE v.model = ? AND v.embedding IS NOT NULL
						ORDER BY v.embedding <=> ?::halfvec(256) LIMIT ?) v`, []any{lit, embedder.ModelHash, lit, near}
			}, func(rows *sql.Rows) (VectorPodcastClipHit, bool, error) {
				var h VectorPodcastClipHit
				var eligible bool
				err := rows.Scan(&h.ClipID, &h.EpisodeID, &h.StoryRoute, &h.StartSec, &h.EndSec, &h.TextSHA, &h.Day, &h.Score, &eligible)
				return h, eligible, err
			})
			if err != nil {
				return err
			}
			for _, h := range hits {
				if b, ok := bestClips[h.ClipID]; !ok || h.Score > b.Score {
					bestClips[h.ClipID] = h
				}
			}
			return nil
		}); rerr != nil {
			return nil, nil, rerr
		}
		if rerr := tryRead(func() error {
			hits, err := readNearestWidening(ctx, tx, perPassage, func(near int) (string, []any) {
				return `SELECT v.episode_id, v.ordinal, v.start_sec, v.end_sec, v.first_seg, v.last_seg, v.text_sha, to_char(v.day, 'YYYY-MM-DD'), 1 - v.dist AS score, ` + vecPodcastPassageEligibleSQL + ` AS eligible
					FROM (SELECT v.episode_id, v.ordinal, v.start_sec, v.end_sec, v.first_seg, v.last_seg, v.text_sha, v.day, v.embedding <=> ?::halfvec(256) AS dist
						FROM vec_podcast_passages v WHERE v.model = ? AND v.embedding IS NOT NULL
						ORDER BY v.embedding <=> ?::halfvec(256) LIMIT ?) v`, []any{lit, embedder.ModelHash, lit, near}
			}, func(rows *sql.Rows) (VectorPodcastPassageHit, bool, error) {
				var h VectorPodcastPassageHit
				var eligible bool
				err := rows.Scan(&h.EpisodeID, &h.Ordinal, &h.StartSec, &h.EndSec, &h.FirstSeg, &h.LastSeg, &h.TextSHA, &h.Day, &h.Score, &eligible)
				return h, eligible, err
			})
			if err != nil {
				return err
			}
			for _, h := range hits {
				if b, ok := bestPassages[h.EpisodeID]; !ok || h.Score > b.Score {
					bestPassages[h.EpisodeID] = h
				}
			}
			return nil
		}); rerr != nil {
			return nil, nil, rerr
		}
	}
	clips := make([]VectorPodcastClipHit, 0, len(bestClips))
	for _, h := range bestClips {
		clips = append(clips, h)
	}
	sort.Slice(clips, func(i, j int) bool {
		if clips[i].Score != clips[j].Score {
			return clips[i].Score > clips[j].Score
		}
		return clips[i].ClipID < clips[j].ClipID
	})
	passages := make([]VectorPodcastPassageHit, 0, len(bestPassages))
	for _, h := range bestPassages {
		passages = append(passages, h)
	}
	sort.Slice(passages, func(i, j int) bool {
		if passages[i].Score != passages[j].Score {
			return passages[i].Score > passages[j].Score
		}
		return passages[i].EpisodeID < passages[j].EpisodeID
	})
	return clips, passages, nil
}

const relatedPodcastLimit = 3

// relatedPodcastCandidates reads featured-only related podcast clips and
// bounded-snippet passages using the story's stored passage embeddings (zero
// embedder calls).
func (s *Service) relatedPodcastCandidates(ctx context.Context, og *ObjectGraphStore, selfVersion string, t relatedTuning) ([]AskedPodcastClip, []AskedPodcastPassage, error) {
	if s == nil || s.store == nil || selfVersion == "" || t.VectorThreshold <= 0 {
		return nil, nil, nil
	}
	if why := s.store.vec.unsupportedReason(); why != "" {
		return nil, nil, nil
	}
	if !s.store.VectorsReady() {
		present, err := s.store.vectorTablesPresent(ctx)
		if err != nil || !present {
			return nil, nil, nil
		}
	}
	clipHits, passHits, err := s.store.podcastsNearVersion(ctx, selfVersion, max(relatedPodcastLimit*3, 8))
	if err != nil {
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		if isStatementTimeout(err) || errors.Is(err, context.DeadlineExceeded) {
			return nil, nil, err
		}
		log.Printf("related: podcast vectors unavailable: %v", err)
		return nil, nil, nil
	}
	var keptClips []VectorPodcastClipHit
	for _, h := range clipHits {
		if !math.IsNaN(h.Score) && h.Score >= t.VectorThreshold {
			keptClips = append(keptClips, h)
		}
	}
	var keptPassages []VectorPodcastPassageHit
	for _, h := range passHits {
		if !math.IsNaN(h.Score) && h.Score >= t.VectorThreshold {
			keptPassages = append(keptPassages, h)
		}
	}
	if len(keptClips) == 0 && len(keptPassages) == 0 {
		return nil, nil, nil
	}
	featured, err := s.featuredFeedSet(ctx, og)
	if err != nil || len(featured) == 0 {
		return nil, nil, err
	}
	clips := s.hydrateFeaturedPodcastClips(ctx, og, featured, keptClips, relatedPodcastLimit)
	passages := s.hydrateFeaturedPodcastPassages(ctx, og, featured, keptPassages, relatedPodcastLimit)
	return clips, passages, nil
}
