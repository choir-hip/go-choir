package platform

// Vector metrics and the operator's podcast export.
//
// GET /internal/platform/vectors/status (internal authority like its
// neighbours) reports, per vector table, eligible, embedded, refused, gap,
// coverage percent, freshness (the age in seconds of the oldest eligible row
// without a vector) and the process's fast-step versus backfill counts.
//
// GET /internal/platform/vectors/podcast-export streams one JSON line per
// missing podcast input (kind, id, ordinal, text_sha, input) for episodes and
// clips with no vector of the model, newest first, cut by the same Go cutter
// the worker uses. It has the import's host-internal authority only: guests
// and the public proxy are refused.

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/embedder"
	"github.com/yusefmosiah/go-choir/internal/server"
)

const (
	VectorStatusPath        = "/internal/platform/vectors/status"
	VectorPodcastExportPath = "/internal/platform/vectors/podcast-export"
)

// RegisterVectorRoutes registers the vector status, podcast export, and K27 N0
// capture-readiness / embedding-usage telemetry routes. They are host-internal
// only (corpusd's loopback port, internal credential; not relayed to sites).
func RegisterVectorRoutes(s *server.Server, h *Handler) {
	s.HandleFunc(VectorStatusPath, h.HandleVectorStatus)
	s.HandleFunc(VectorPodcastExportPath, h.HandleVectorPodcastExport)
	s.HandleFunc(CaptureReadinessPath, h.HandleCaptureReadiness)
	s.HandleFunc(EmbeddingUsagePath, h.HandleEmbeddingUsage)
}

type VectorTableStatus struct {
	Table            string  `json:"table"`
	Unit             string  `json:"unit,omitempty"`
	Eligible         int64   `json:"eligible"`
	Embedded         int64   `json:"embedded"`
	Refused          int64   `json:"refused"`
	Gap              int64   `json:"gap"`
	CoveragePercent  float64 `json:"coverage_percent"`
	FreshnessSeconds float64 `json:"freshness_seconds"`
	FastStep         int64   `json:"fast_step"`
	Backfill         int64   `json:"backfill"`
}

type VectorStatus struct {
	Ready       bool                         `json:"ready"`
	Model       string                       `json:"model"`
	Unsupported string                       `json:"unsupported,omitempty"`
	Tables      map[string]VectorTableStatus `json:"tables"`
}

func statusAge(now time.Time, oldest time.Time) float64 {
	if oldest.IsZero() {
		return 0
	}
	d := now.Sub(oldest).Seconds()
	if d < 0 {
		return 0
	}
	return d
}

func pct(embedded, eligible int64) float64 {
	if eligible <= 0 {
		return 0
	}
	p := float64(embedded) / float64(eligible) * 100
	if p > 100 {
		p = 100
	}
	return p
}

func (s *Store) takeTableStatus(ctx context.Context, now time.Time) (VectorTableStatus, error) {
	st := VectorTableStatus{Table: "takes", Unit: "takes"}
	db := s.corpus()
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM og_objects o WHERE o.object_kind='choir.take' AND o.owner_id='platform' AND NOT o.tombstone AND `+vecTakeObjectEligibleSQL).Scan(&st.Eligible); err != nil {
		return st, err
	}
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FILTER (WHERE v.embedding IS NOT NULL), COUNT(*) FILTER (WHERE v.refused <> '')
		FROM vec_takes v WHERE v.model = ? AND `+vecTakeEligibleSQL, embedder.ModelHash).Scan(&st.Embedded, &st.Refused); err != nil {
		return st, err
	}
	st.Gap = max(st.Eligible-st.Embedded-st.Refused, 0)
	st.CoveragePercent = pct(st.Embedded+st.Refused, st.Eligible)
	if st.Gap > 0 {
		var oldest *time.Time
		if err := db.QueryRowContext(ctx, `SELECT MIN(o.updated_at) FROM og_objects o WHERE o.object_kind='choir.take' AND o.owner_id='platform' AND NOT o.tombstone
			AND `+vecTakeObjectEligibleSQL+` AND NOT EXISTS (SELECT 1 FROM vec_takes x WHERE x.take_id = o.canonical_id AND x.model = ?)`, embedder.ModelHash).Scan(&oldest); err != nil {
			return st, err
		}
		if oldest != nil {
			st.FreshnessSeconds = statusAge(now, *oldest)
		}
	}
	st.FastStep = s.vec.writes.Takes.Fast.Load()
	st.Backfill = s.vec.writes.Takes.Backfill.Load()
	return st, nil
}

func podcastEligibleTranscriptSQL(alias string) string {
	return `(o.object_kind = 'choir.podcast_transcript' AND o.owner_id = 'platform' AND NOT o.tombstone
		AND EXISTS (SELECT 1 FROM og_objects ep WHERE ep.canonical_id = replace(o.canonical_id, 'obj:choir.podcast_transcript:', 'obj:choir.podcast_episode:')
			AND ep.object_kind = 'choir.podcast_episode' AND NOT ep.tombstone))`
}

func (s *Store) podcastPassageTableStatus(ctx context.Context, now time.Time) (VectorTableStatus, error) {
	st := VectorTableStatus{Table: "podcast_passages", Unit: "episodes"}
	db := s.corpus()
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM og_objects o WHERE `+podcastEligibleTranscriptSQL("o")).Scan(&st.Eligible); err != nil {
		return st, err
	}
	if err := db.QueryRowContext(ctx, `SELECT COUNT(DISTINCT v.episode_id) FROM vec_podcast_passages v WHERE v.model = ? AND `+vecPodcastPassageEligibleSQL, embedder.ModelHash).Scan(&st.Embedded); err != nil {
		return st, err
	}
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM vec_podcast_passages v WHERE v.model = ? AND v.refused <> ''`, embedder.ModelHash).Scan(&st.Refused); err != nil {
		return st, err
	}
	st.Gap = max(st.Eligible-st.Embedded, 0)
	st.CoveragePercent = pct(st.Embedded, st.Eligible)
	if st.Gap > 0 {
		var oldest *time.Time
		if err := db.QueryRowContext(ctx, `SELECT MIN(o.updated_at) FROM og_objects o WHERE `+podcastEligibleTranscriptSQL("o")+`
			AND NOT EXISTS (SELECT 1 FROM vec_podcast_passages x WHERE x.episode_id = replace(o.canonical_id, 'obj:choir.podcast_transcript:', 'obj:choir.podcast_episode:')
				AND x.model = ? AND x.embedded_on >= (o.updated_at AT TIME ZONE 'UTC')::date)`, embedder.ModelHash).Scan(&oldest); err != nil {
			return st, err
		}
		if oldest != nil {
			st.FreshnessSeconds = statusAge(now, *oldest)
		}
	}
	st.FastStep = s.vec.writes.PodcastPassages.Fast.Load()
	st.Backfill = s.vec.writes.PodcastPassages.Backfill.Load()
	return st, nil
}

func (s *Store) podcastClipTableStatus(ctx context.Context, now time.Time) (VectorTableStatus, error) {
	st := VectorTableStatus{Table: "podcast_clips", Unit: "clips"}
	db := s.corpus()
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM og_objects c WHERE `+podcastClipLiveSQL).Scan(&st.Eligible); err != nil {
		return st, err
	}
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FILTER (WHERE v.embedding IS NOT NULL), COUNT(*) FILTER (WHERE v.refused <> '')
		FROM vec_podcast_clips v WHERE v.model = ? AND `+vecPodcastClipEligibleSQL, embedder.ModelHash).Scan(&st.Embedded, &st.Refused); err != nil {
		return st, err
	}
	st.Gap = max(st.Eligible-st.Embedded-st.Refused, 0)
	st.CoveragePercent = pct(st.Embedded+st.Refused, st.Eligible)
	if st.Gap > 0 {
		var oldest *time.Time
		if err := db.QueryRowContext(ctx, `SELECT MIN(c.updated_at) FROM og_objects c WHERE `+podcastClipLiveSQL+`
			AND NOT EXISTS (SELECT 1 FROM vec_podcast_clips x WHERE x.clip_id = c.canonical_id AND x.model = ?)`, embedder.ModelHash).Scan(&oldest); err != nil {
			return st, err
		}
		if oldest != nil {
			st.FreshnessSeconds = statusAge(now, *oldest)
		}
	}
	st.FastStep = s.vec.writes.PodcastClips.Fast.Load()
	st.Backfill = s.vec.writes.PodcastClips.Backfill.Load()
	return st, nil
}

func (s *Store) storyTableStatus(ctx context.Context, now time.Time, have, want, gap, refused int64) VectorTableStatus {
	st := VectorTableStatus{Table: "story_passages", Unit: "versions", Eligible: want, Embedded: have - 0, Refused: refused, Gap: gap}
	if st.Embedded > st.Eligible {
		st.Embedded = st.Eligible
	}
	st.CoveragePercent = pct(st.Embedded, st.Eligible)
	st.FastStep = s.vec.writes.Stories.Fast.Load()
	st.Backfill = s.vec.writes.Stories.Backfill.Load()
	return st
}

func (s *Store) captureTableStatus(ctx context.Context, now time.Time, have, want, gap, refused int64) VectorTableStatus {
	st := VectorTableStatus{Table: "captures", Unit: "captures", Eligible: want, Embedded: have, Refused: refused, Gap: gap}
	if st.Embedded > st.Eligible {
		st.Embedded = st.Eligible
	}
	st.CoveragePercent = pct(st.Embedded, st.Eligible)
	st.FastStep = s.vec.writes.Captures.Fast.Load()
	st.Backfill = s.vec.writes.Captures.Backfill.Load()
	return st
}

// VectorStatus computes the status of every vector table on demand. It runs
// whole-table counts, so it is called by the status route and once per pass
// for the journal line, never per embed batch.
func (s *Service) VectorStatus(ctx context.Context) (VectorStatus, error) {
	out := VectorStatus{Ready: s != nil && s.store != nil && s.store.VectorsReady(), Model: embedder.ModelHash, Tables: map[string]VectorTableStatus{}}
	if s == nil || s.store == nil {
		return out, nil
	}
	if why := s.store.vec.unsupportedReason(); why != "" {
		out.Unsupported = why
	}
	if !out.Ready {
		present, err := s.store.vectorTablesPresent(ctx)
		if err != nil {
			return out, err
		}
		out.Ready = present
	}
	if !out.Ready {
		return out, nil
	}
	now := time.Now().UTC()
	if st, err := s.store.takeTableStatus(ctx, now); err != nil {
		return out, err
	} else {
		out.Tables["takes"] = st
	}
	if st, err := s.store.podcastPassageTableStatus(ctx, now); err != nil {
		return out, err
	} else {
		out.Tables["podcast_passages"] = st
	}
	if st, err := s.store.podcastClipTableStatus(ctx, now); err != nil {
		return out, err
	} else {
		out.Tables["podcast_clips"] = st
	}
	// Stories: the gap and held version counts the pass already knows.
	gapRefs, err := s.storyVersionGap(ctx, embedder.ModelHash)
	if err != nil {
		return out, err
	}
	held, err := s.store.storyVersionsHeld(ctx, embedder.ModelHash)
	if err != nil {
		return out, err
	}
	refused, err := s.store.vectorRefusedCountsAll(ctx, embedder.ModelHash)
	if err != nil {
		return out, err
	}
	storyStatus := s.store.storyTableStatus(ctx, now, held, held+int64(len(gapRefs)), int64(len(gapRefs)), refused.Stories)
	if len(gapRefs) > 0 {
		oldest, err := s.oldestVersionCreatedAt(ctx, gapRefs)
		if err != nil {
			return out, err
		}
		storyStatus.FreshnessSeconds = statusAge(now, oldest)
	}
	out.Tables["story_passages"] = storyStatus
	// Captures: existing counts and the oldest eligible capture without one.
	capGap, err := s.store.captureGapCount(ctx, embedder.ModelHash)
	if err != nil {
		return out, err
	}
	capHeld, err := s.store.capturesHeld(ctx, embedder.ModelHash)
	if err != nil {
		return out, err
	}
	capStatus := s.store.captureTableStatus(ctx, now, capHeld, capHeld+capGap, capGap, refused.Captures)
	if capGap > 0 {
		var oldest *time.Time
		if err := s.store.corpus().QueryRowContext(ctx, `SELECT MIN(COALESCE(v.published_at, v.fetched_at, v.updated_at)) FROM proj_capture_index v
			WHERE `+vecCaptureEligibleSQL+` AND NOT EXISTS (SELECT 1 FROM vec_captures x WHERE x.capture_id = v.capture_id AND x.model = ?)`, embedder.ModelHash).Scan(&oldest); err != nil {
			return out, err
		}
		if oldest != nil {
			capStatus.FreshnessSeconds = statusAge(now, *oldest)
		}
	}
	out.Tables["captures"] = capStatus
	return out, nil
}

func (s *Service) oldestVersionCreatedAt(ctx context.Context, refs []storyVersionRef) (time.Time, error) {
	var oldest time.Time
	for start := 0; start < len(refs); start += 500 {
		chunk := refs[start:min(start+500, len(refs))]
		args := make([]any, len(chunk))
		ph := make([]string, len(chunk))
		for i, r := range chunk {
			ph[i] = "?"
			args[i] = r.VersionID
		}
		var t *time.Time
		if err := s.store.corpus().QueryRowContext(ctx, `SELECT MIN(created_at) FROM og_objects WHERE canonical_id IN (`+strings.Join(ph, ",")+`)`, args...).Scan(&t); err != nil {
			return time.Time{}, err
		}
		if t != nil && (oldest.IsZero() || t.Before(oldest)) {
			oldest = t.UTC()
		}
	}
	return oldest, nil
}

func logVectorStatusLine(st VectorTableStatus) {
	log.Printf("corpusd retrieval op=vector_status shape=%s eligible=%d embedded=%d refused=%d gap=%d coverage=%.2f freshness_s=%.0f fast_step=%d backfill=%d",
		st.Table, st.Eligible, st.Embedded, st.Refused, st.Gap, st.CoveragePercent, st.FreshnessSeconds, st.FastStep, st.Backfill)
}

// logPassNewTableStatus logs the new tables' status once at the start of a
// pass (whole-table counts, never per batch).
func (s *Service) logPassNewTableStatus(ctx context.Context) {
	if s == nil || s.store == nil || s.store.corpus() == nil {
		return
	}
	now := time.Now().UTC()
	if st, err := s.store.takeTableStatus(ctx, now); err == nil {
		logVectorStatusLine(st)
	}
	if st, err := s.store.podcastPassageTableStatus(ctx, now); err == nil {
		logVectorStatusLine(st)
	}
	if st, err := s.store.podcastClipTableStatus(ctx, now); err == nil {
		logVectorStatusLine(st)
	}
}

// HandleVectorStatus serves GET /internal/platform/vectors/status with the
// internal caller authority of its neighbours.
func (h *Handler) HandleVectorStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	if !trustedInternalCaller(r) {
		writeJSON(w, http.StatusForbidden, apiError{Error: "internal caller required"})
		return
	}
	if h == nil || h.service == nil {
		writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "platform service unavailable"})
		return
	}
	st, err := h.service.VectorStatus(r.Context())
	if err != nil {
		log.Printf("corpusd vectors status: %v", err)
		writeJSON(w, http.StatusInternalServerError, apiError{Error: "vector status failed"})
		return
	}
	writeJSON(w, http.StatusOK, st)
}

// ---- podcast export for the operator's Mac pass ----

type VectorPodcastExportCursor struct {
	UpdatedAt time.Time
	ID        string
}

type VectorPodcastExportItem struct {
	Kind      string `json:"kind"`
	ID        string `json:"id"`
	Ordinal   int    `json:"ordinal"`
	TextSHA   string `json:"text_sha"`
	Input     string `json:"input"`
	InputText string `json:"-"`
}

// VectorPodcastExportPage returns the missing podcast inputs after the cursor,
// newest first (about limit objects: an episode may give several lines). The
// next cursor is the last object page; zero means the end.
func (s *Service) VectorPodcastExportPage(ctx context.Context, after VectorPodcastExportCursor, limit int) ([]VectorPodcastExportItem, VectorPodcastExportCursor, error) {
	if s == nil || s.store == nil {
		return nil, VectorPodcastExportCursor{}, fmt.Errorf("platform service unavailable")
	}
	if limit <= 0 {
		limit = 64
	}
	og := s.ogStore()
	if og == nil {
		return nil, VectorPodcastExportCursor{}, fmt.Errorf("platform service: object graph store unavailable")
	}
	var afterUpd *time.Time
	if !after.UpdatedAt.IsZero() {
		t := after.UpdatedAt.UTC()
		afterUpd = &t
	}
	refs, err := s.store.podcastGapBatch(ctx, embedder.ModelHash, afterUpd, after.ID, limit)
	if err != nil {
		return nil, VectorPodcastExportCursor{}, err
	}
	if len(refs) == 0 {
		return nil, VectorPodcastExportCursor{}, nil
	}
	var items []VectorPodcastExportItem
	for _, ref := range refs {
		if ref.Kind == string(ogKindPodcastTranscript) {
			epCanonical, err := episodeCanonicalFromTranscript(ref.ID)
			if err != nil {
				continue
			}
			data, ok, err := s.loadEpisodeVectors(ctx, og, epCanonical)
			if err != nil {
				return items, VectorPodcastExportCursor{}, err
			}
			if !ok {
				continue
			}
			title := podcastTitle(&data.Episode)
			for i, p := range data.Passages {
				items = append(items, VectorPodcastExportItem{Kind: "podcast_passage", ID: epCanonical, Ordinal: i,
					TextSHA: embedder.TextSHA(p.Text), Input: embedder.DocumentInput(title, p.Text), InputText: p.Text})
			}
		} else if ref.Kind == string(ogKindPodcastClip) {
			cv, ok, err := s.loadClipVectors(ctx, og, ref.ID)
			if err != nil {
				return items, VectorPodcastExportCursor{}, err
			}
			if !ok {
				continue
			}
			items = append(items, VectorPodcastExportItem{Kind: "podcast_clip", ID: ref.ID, Ordinal: 0,
				TextSHA: embedder.TextSHA(cv.Text), Input: cv.Input, InputText: cv.Text})
		}
	}
	next := VectorPodcastExportCursor{UpdatedAt: refs[len(refs)-1].UpdatedAt, ID: refs[len(refs)-1].ID}
	if len(refs) < limit {
		// A short page ends the gap; a non-empty cursor still names the last
		// object so a caller may ask again and receive nothing.
		return items, next, nil
	}
	return items, next, nil
}

// encodeExportCursor / decodeExportCursor carry the keyset cursor in the
// query string without exposing anything but a time and an object id.
func encodeExportCursor(c VectorPodcastExportCursor) string {
	if c.UpdatedAt.IsZero() {
		return ""
	}
	return c.UpdatedAt.UTC().Format(time.RFC3339Nano) + "|" + c.ID
}

func decodeExportCursor(raw string) (VectorPodcastExportCursor, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return VectorPodcastExportCursor{}, nil
	}
	at, id, ok := strings.Cut(raw, "|")
	if !ok || id == "" {
		return VectorPodcastExportCursor{}, fmt.Errorf("invalid cursor")
	}
	t, err := time.Parse(time.RFC3339Nano, at)
	if err != nil {
		return VectorPodcastExportCursor{}, fmt.Errorf("invalid cursor time")
	}
	return VectorPodcastExportCursor{UpdatedAt: t.UTC(), ID: id}, nil
}

// HandleVectorPodcastExport serves GET
// /internal/platform/vectors/podcast-export?after=&limit=: a streamed JSONL
// of the missing podcast inputs (the operator's Mac pass imports the vectors
// back through the normal import route). Host-internal authority only; guests
// and the public proxy are refused.
func (h *Handler) HandleVectorPodcastExport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return
	}
	if !trustedInternalCaller(r) {
		writeJSON(w, http.StatusForbidden, apiError{Error: "internal caller required"})
		return
	}
	if h == nil || h.service == nil {
		writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "platform service unavailable"})
		return
	}
	cursor, err := decodeExportCursor(r.URL.Query().Get("after"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: err.Error()})
		return
	}
	pageSize := 64
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n <= 0 {
			writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid limit"})
			return
		}
		pageSize = n
	}
	w.Header().Set("Content-Type", "application/x-ndjson")
	w.WriteHeader(http.StatusOK)
	flusher, _ := w.(http.Flusher)
	enc := json.NewEncoder(w)
	for {
		items, next, err := h.service.VectorPodcastExportPage(r.Context(), cursor, pageSize)
		if err != nil {
			log.Printf("corpusd vectors podcast export: %v", err)
			return
		}
		if len(items) == 0 && (next.ID == "" && next.UpdatedAt.IsZero()) {
			return
		}
		for _, it := range items {
			if err := enc.Encode(it); err != nil {
				return
			}
		}
		if flusher != nil {
			flusher.Flush()
		}
		if next == cursor || (next.ID == "" && next.UpdatedAt.IsZero()) {
			return
		}
		cursor = next
	}
}
