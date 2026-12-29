package platform

// Vectors for takes, podcast transcripts and clips beside the story and capture
// vectors (vector_store.go): the one cutter, loader and writer the worker, the
// import and the operator export share.
//
// A take has one vector of its transcript under its responds_to title. A
// podcast transcript is cut on PodcastSegment boundaries into passages of
// about 1,800 runes (at most 2,400; a single longer segment is split); every
// passage of an episode is replaced whole in one transaction. A clip has one
// vector of its quote and the transcript's span inside the clip's times, at
// most 2,400 runes. All id columns hold canonical object ids:
//
//	vec_takes.take_id                 canonical choir.take id
//	vec_takes.publisher_key           takeRow.PublisherKey (blocked filter)
//	vec_podcast_passages.episode_id   canonical choir.podcast_episode id
//	vec_podcast_clips.clip_id         canonical choir.podcast_clip id
//	vec_podcast_clips.episode_id      canonical choir.podcast_episode id

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"sort"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/yusefmosiah/go-choir/internal/embedder"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
)

const (
	podcastPassageTargetRunes = 1800
	podcastPassageMaxRunes    = 2400
	podcastClipMaxRunes       = 2400
)

const (
	vectorPathFast     = "fast"
	vectorPathBackfill = "backfill"
)

// transcriptBodyReads counts transcript body loads by the worker/import/export
// cutters; an idle pass reads none (test seam).
var transcriptBodyReads atomic.Int64

// ---- eligibility SQL (default alias v where noted) ----

var (
	// vecTakeObjectEligibleSQL judges an og_objects row alias o a live,
	// non-drill take.
	vecTakeObjectEligibleSQL = `(o.object_kind = 'choir.take' AND NOT o.tombstone
		AND CASE WHEN pg_input_is_valid(o.metadata, 'jsonb') THEN
			COALESCE(o.metadata::jsonb->>'state', '') = 'live' AND COALESCE(o.metadata::jsonb->>'drill', 'false') <> 'true'
		ELSE FALSE END)`
	// vecTakeEligibleSQL judges a vec_takes row alias v.
	vecTakeEligibleSQL = `(EXISTS (SELECT 1 FROM og_objects o WHERE o.canonical_id = v.take_id AND ` + vecTakeObjectEligibleSQL + ` OFFSET 0))`

	// vecPodcastTranscriptLiveSQL judges a transcript object alias tr whose
	// episode object is also live.
	vecPodcastTranscriptLiveSQL = `(tr.object_kind = 'choir.podcast_transcript' AND NOT tr.tombstone
		AND EXISTS (SELECT 1 FROM og_objects ep WHERE ep.canonical_id = replace(tr.canonical_id, 'obj:choir.podcast_transcript:', 'obj:choir.podcast_episode:')
			AND ep.object_kind = 'choir.podcast_episode' AND NOT ep.tombstone))`

	// vecPodcastPassageEligibleSQL judges vec_podcast_passages alias v
	// (episode_id is the episode canonical id).
	vecPodcastPassageEligibleSQL = `(EXISTS (SELECT 1 FROM og_objects ep WHERE ep.canonical_id = v.episode_id AND ep.object_kind = 'choir.podcast_episode' AND NOT ep.tombstone)
		AND EXISTS (SELECT 1 FROM og_objects tr WHERE tr.canonical_id = replace(v.episode_id, 'obj:choir.podcast_episode:', 'obj:choir.podcast_transcript:')
			AND ` + vecPodcastTranscriptLiveSQL + `))`

	// vecPodcastClipEligibleSQL judges vec_podcast_clips alias v.
	vecPodcastClipEligibleSQL = `(EXISTS (SELECT 1 FROM og_objects c WHERE c.canonical_id = v.clip_id AND c.object_kind = 'choir.podcast_clip' AND NOT c.tombstone)
		AND ` + vecPodcastPassageEligibleSQL + `)`
)

// podcastClipLiveSQL judges a clip object alias c whose episode and transcript
// are live (the clip metadata names the visible episode id; transcript metadata
// names the same episode id).
var podcastClipLiveSQL = `(c.object_kind = 'choir.podcast_clip' AND NOT c.tombstone
	AND CASE WHEN pg_input_is_valid(c.metadata, 'jsonb') THEN EXISTS (
		SELECT 1 FROM og_objects tr WHERE tr.object_kind = 'choir.podcast_transcript' AND NOT tr.tombstone
			AND pg_input_is_valid(tr.metadata, 'jsonb')
			AND tr.metadata::jsonb->>'episode_id' = c.metadata::jsonb->>'episode_id'
			AND EXISTS (SELECT 1 FROM og_objects ep WHERE ep.canonical_id = replace(tr.canonical_id, 'obj:choir.podcast_transcript:', 'obj:choir.podcast_episode:')
				AND ep.object_kind = 'choir.podcast_episode' AND NOT ep.tombstone))
	ELSE FALSE END)`

func transcriptCanonicalFromEpisode(episodeCanonical string) (string, error) {
	kind, owner, suffix, err := objectgraph.ParseCanonicalID(episodeCanonical)
	if err != nil || kind != ogKindPodcastEpisode {
		return "", fmt.Errorf("not an episode canonical id: %q", episodeCanonical)
	}
	return objectgraph.BuildCanonicalID(ogKindPodcastTranscript, owner, suffix)
}

func episodeCanonicalFromTranscript(transcriptCanonical string) (string, error) {
	kind, owner, suffix, err := objectgraph.ParseCanonicalID(transcriptCanonical)
	if err != nil || kind != ogKindPodcastTranscript {
		return "", fmt.Errorf("not a transcript canonical id: %q", transcriptCanonical)
	}
	return objectgraph.BuildCanonicalID(ogKindPodcastEpisode, owner, suffix)
}

// ---- the one podcast cutter ----

// podcastPassagePlan is one cut passage of a transcript: its text and the
// segments and times it spans (first_seg/last_seg are 0-based indices into
// PodcastTranscript.Segments; a split single segment has first_seg == last_seg
// for each piece).
type podcastPassagePlan struct {
	Text     string
	StartSec float64
	EndSec   float64
	FirstSeg int
	LastSeg  int
}

func runeCount(s string) int { return utf8.RuneCountInString(s) }

func cutRunes(s string, maxRunes int) string {
	if maxRunes <= 0 || runeCount(s) <= maxRunes {
		return s
	}
	r := []rune(s)
	return string(r[:maxRunes])
}

func lastSpaceIndex(r []rune, upto int) int {
	if upto > len(r) {
		upto = len(r)
	}
	for i := upto; i > 0; i-- {
		if r[i-1] == ' ' || r[i-1] == '\n' || r[i-1] == '\t' {
			return i - 1
		}
	}
	return -1
}

// cutPodcastPassages cuts a transcript on PodcastSegment boundaries, joining
// whole segments with one space. A passage closes before a next segment once
// it has reached the 1,800-rune target or the next segment would pass 2,400
// runes. A single segment over 2,400 runes is split (word boundary near 1,800
// when one is available) into pieces of at most 2,400 runes.
func cutPodcastPassages(segments []PodcastSegment) []podcastPassagePlan {
	var out []podcastPassagePlan
	var parts []string
	curRunes := 0
	first, last := 0, 0
	start, end := 0.0, 0.0
	flush := func() {
		if len(parts) == 0 {
			return
		}
		text := strings.TrimSpace(strings.Join(parts, " "))
		if text != "" {
			out = append(out, podcastPassagePlan{Text: text, StartSec: start, EndSec: end, FirstSeg: first, LastSeg: last})
		}
		parts, curRunes = nil, 0
	}
	for i, seg := range segments {
		text := strings.TrimSpace(seg.Text)
		if text == "" {
			continue
		}
		r := []rune(text)
		if len(r) > podcastPassageMaxRunes {
			flush()
			for len(r) > podcastPassageMaxRunes {
				cut := podcastPassageTargetRunes
				if cut > len(r) {
					cut = len(r)
				}
				if sp := lastSpaceIndex(r, cut); sp > cut/2 {
					cut = sp
				}
				piece := strings.TrimSpace(string(r[:cut]))
				if piece != "" {
					out = append(out, podcastPassagePlan{Text: piece, StartSec: seg.Start, EndSec: seg.End, FirstSeg: i, LastSeg: i})
				}
				r = []rune(strings.TrimSpace(string(r[cut:])))
			}
			if len(r) > 0 {
				parts = []string{string(r)}
				curRunes = len(r)
				first, last, start, end = i, i, seg.Start, seg.End
			}
			continue
		}
		n := len(r)
		if len(parts) == 0 {
			parts = []string{text}
			curRunes, first, last, start, end = n, i, i, seg.Start, seg.End
			continue
		}
		if curRunes >= podcastPassageTargetRunes || curRunes+1+n > podcastPassageMaxRunes {
			flush()
			parts = []string{text}
			curRunes, first, last, start, end = n, i, i, seg.Start, seg.End
			continue
		}
		parts = append(parts, text)
		curRunes += 1 + n
		last, end = i, seg.End
	}
	flush()
	return out
}

// podcastTitle is the document title every passage and clip of an episode
// carries: show + " — " + episode title.
func podcastTitle(ep *PodcastEpisode) string {
	return ep.Show + " — " + ep.Title
}

// podcastClipText builds a clip's document text: its quote followed by the
// transcript's segments overlapping the clip's times, trimmed to at most 2,400
// runes.
func podcastClipText(quote string, start, end float64, tr *PodcastTranscript) string {
	var parts []string
	for _, seg := range tr.Segments {
		if seg.End > start-0.5 && seg.Start < end+0.5 {
			parts = append(parts, seg.Text)
		}
	}
	span := strings.Join(strings.Fields(strings.Join(parts, " ")), " ")
	text := strings.TrimSpace(strings.TrimSpace(quote) + " " + span)
	return strings.TrimSpace(cutRunes(text, podcastClipMaxRunes))
}

// ---- loading objects for the cutters ----

type podcastEpisodeVectors struct {
	Episode             PodcastEpisode
	Transcript          PodcastTranscript
	EpisodeCanonical    string
	TranscriptCanonical string
	Passages            []podcastPassagePlan
	Day                 time.Time
}

// loadEpisodeVectors loads one episode and its transcript by the episode
// canonical id, checks both live and cuts the transcript. ok is false when the
// episode/transcript is missing, tombstoned or has no passage.
func (s *Service) loadEpisodeVectors(ctx context.Context, og *ObjectGraphStore, episodeCanonical string) (out podcastEpisodeVectors, ok bool, err error) {
	trCanonical, err := transcriptCanonicalFromEpisode(episodeCanonical)
	if err != nil {
		return out, false, nil
	}
	objs, err := og.GetObjects(ctx, []string{episodeCanonical, trCanonical})
	if err != nil {
		return out, false, err
	}
	epObj, epOK := objs[episodeCanonical]
	trObj, trOK := objs[trCanonical]
	if !epOK || !trOK || epObj.Tombstone || trObj.Tombstone || epObj.ObjectKind != ogKindPodcastEpisode || trObj.ObjectKind != ogKindPodcastTranscript {
		return out, false, nil
	}
	transcriptBodyReads.Add(1)
	if err := json.Unmarshal(epObj.Body, &out.Episode); err != nil {
		return out, false, nil
	}
	if err := json.Unmarshal(trObj.Body, &out.Transcript); err != nil {
		return out, false, nil
	}
	out.EpisodeCanonical = episodeCanonical
	out.TranscriptCanonical = trCanonical
	out.Passages = cutPodcastPassages(out.Transcript.Segments)
	out.Day = out.Episode.Published.UTC()
	if len(out.Passages) == 0 {
		return out, false, nil
	}
	return out, true, nil
}

type clipVectors struct {
	Clip             podcastClipRow
	Episode          PodcastEpisode
	Transcript       PodcastTranscript
	EpisodeCanonical string
	Text             string
	Input            string
	Title            string
	Day              time.Time
}

// loadClipVectors loads one clip, its episode and transcript by the clip
// canonical id and builds the exact input. ok is false when any object is
// missing/tombstoned.
func (s *Service) loadClipVectors(ctx context.Context, og *ObjectGraphStore, clipCanonical string) (out clipVectors, ok bool, err error) {
	objs, err := og.GetObjects(ctx, []string{clipCanonical})
	if err != nil {
		return out, false, err
	}
	clipObj, found := objs[clipCanonical]
	if !found || clipObj.Tombstone || clipObj.ObjectKind != ogKindPodcastClip {
		return out, false, nil
	}
	if err := json.Unmarshal(clipObj.Body, &out.Clip); err != nil {
		return out, false, nil
	}
	epCanonical, err := podcastCanonical(ogKindPodcastEpisode, out.Clip.EpisodeID)
	if err != nil {
		return out, false, nil
	}
	trCanonical, err := podcastCanonical(ogKindPodcastTranscript, out.Clip.EpisodeID)
	if err != nil {
		return out, false, nil
	}
	objs, err = og.GetObjects(ctx, []string{epCanonical, trCanonical})
	if err != nil {
		return out, false, err
	}
	epObj, epOK := objs[epCanonical]
	trObj, trOK := objs[trCanonical]
	if !epOK || !trOK || epObj.Tombstone || trObj.Tombstone || epObj.ObjectKind != ogKindPodcastEpisode || trObj.ObjectKind != ogKindPodcastTranscript {
		return out, false, nil
	}
	transcriptBodyReads.Add(1)
	if err := json.Unmarshal(epObj.Body, &out.Episode); err != nil {
		return out, false, nil
	}
	if err := json.Unmarshal(trObj.Body, &out.Transcript); err != nil {
		return out, false, nil
	}
	out.EpisodeCanonical = epCanonical
	out.Text = podcastClipText(out.Clip.Quote, out.Clip.Start, out.Clip.End, &out.Transcript)
	if out.Text == "" {
		return out, false, nil
	}
	out.Title = podcastTitle(&out.Episode)
	out.Input = embedder.DocumentInput(out.Title, out.Text)
	out.Day = out.Episode.Published.UTC()
	return out, true, nil
}

// ---- vector rows and writers ----

type takeVectorRow struct {
	TakeID, PublisherKey, RespondsToRoute, TextSHA string
	Day                                            time.Time
	Vec                                            []float32
	Refused                                        string
}

type podcastPassageRow struct {
	EpisodeID, TextSHA string
	Ordinal            int
	StartSec, EndSec   float64
	FirstSeg, LastSeg  int
	Day                time.Time
	Vec                []float32
	Refused            string
}

type podcastClipVectorRow struct {
	ClipID, EpisodeID, StoryRoute, TextSHA string
	StartSec, EndSec                       float64
	Day                                    time.Time
	Vec                                    []float32
	Refused                                string
}

func (s *Store) writeTakeVectors(ctx context.Context, rows []takeVectorRow) (err error) {
	if len(rows) == 0 {
		return nil
	}
	done := s.retrievalTimer(retrievalVectorWrite)
	defer func() { done("take", len(rows), err) }()
	rows = append([]takeVectorRow(nil), rows...)
	sort.Slice(rows, func(i, j int) bool { return rows[i].TakeID < rows[j].TakeID })
	tx, err := s.corpus().BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, r := range rows {
		if _, err := tx.ExecContext(ctx, `INSERT INTO vec_takes (take_id, publisher_key, responds_to_route, text_sha, day, model, embedding, refused, embedded_on)
			VALUES (?, ?, ?, ?, ?::date, ?, NULLIF(?, '')::halfvec(256), ?, (now() AT TIME ZONE 'UTC')::date)
			ON CONFLICT (take_id) DO UPDATE SET publisher_key = EXCLUDED.publisher_key, responds_to_route = EXCLUDED.responds_to_route,
				text_sha = EXCLUDED.text_sha, day = EXCLUDED.day, model = EXCLUDED.model, embedding = EXCLUDED.embedding,
				refused = EXCLUDED.refused, embedded_on = EXCLUDED.embedded_on`,
			r.TakeID, r.PublisherKey, r.RespondsToRoute, r.TextSHA, r.Day.UTC().Format("2006-01-02"), embedder.ModelHash, vecParam(r.Vec), r.Refused); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// writePodcastPassages replaces one episode's passages whole in one
// transaction; concurrent writers of the episode serialize on an advisory
// lock (the lock ends with the transaction).
func (s *Store) writePodcastPassages(ctx context.Context, episodeID string, rows []podcastPassageRow) (err error) {
	done := s.retrievalTimer(retrievalVectorWrite)
	defer func() { done("podcast_passage", len(rows), err) }()
	tx, err := s.corpus().BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended(?, 7330212470818))`, episodeID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM vec_podcast_passages WHERE episode_id = ?`, episodeID); err != nil {
		return err
	}
	for _, r := range rows {
		if _, err := tx.ExecContext(ctx, `INSERT INTO vec_podcast_passages (episode_id, ordinal, start_sec, end_sec, first_seg, last_seg, text_sha, day, model, embedding, refused, embedded_on)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?::date, ?, NULLIF(?, '')::halfvec(256), ?, (now() AT TIME ZONE 'UTC')::date)`,
			episodeID, r.Ordinal, r.StartSec, r.EndSec, r.FirstSeg, r.LastSeg, r.TextSHA, r.Day.UTC().Format("2006-01-02"), embedder.ModelHash, vecParam(r.Vec), r.Refused); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) writePodcastClipVectors(ctx context.Context, rows []podcastClipVectorRow) (err error) {
	if len(rows) == 0 {
		return nil
	}
	done := s.retrievalTimer(retrievalVectorWrite)
	defer func() { done("podcast_clip", len(rows), err) }()
	rows = append([]podcastClipVectorRow(nil), rows...)
	sort.Slice(rows, func(i, j int) bool { return rows[i].ClipID < rows[j].ClipID })
	tx, err := s.corpus().BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, r := range rows {
		if _, err := tx.ExecContext(ctx, `INSERT INTO vec_podcast_clips (clip_id, episode_id, story_route, start_sec, end_sec, text_sha, day, model, embedding, refused, embedded_on)
			VALUES (?, ?, ?, ?, ?, ?, ?::date, ?, NULLIF(?, '')::halfvec(256), ?, (now() AT TIME ZONE 'UTC')::date)
			ON CONFLICT (clip_id) DO UPDATE SET episode_id = EXCLUDED.episode_id, story_route = EXCLUDED.story_route,
				start_sec = EXCLUDED.start_sec, end_sec = EXCLUDED.end_sec, text_sha = EXCLUDED.text_sha, day = EXCLUDED.day,
				model = EXCLUDED.model, embedding = EXCLUDED.embedding, refused = EXCLUDED.refused, embedded_on = EXCLUDED.embedded_on`,
			r.ClipID, r.EpisodeID, r.StoryRoute, r.StartSec, r.EndSec, r.TextSHA, r.Day.UTC().Format("2006-01-02"), embedder.ModelHash, vecParam(r.Vec), r.Refused); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Service) addWriteCount(path string, c *vectorPathCount, n int) {
	if n <= 0 || s == nil || s.store == nil {
		return
	}
	if path == vectorPathFast {
		c.Fast.Add(int64(n))
	} else {
		c.Backfill.Add(int64(n))
	}
}

// ---- embedding one kind ----

func (s *Service) embedTakeBatch(ctx context.Context, og *ObjectGraphStore, ids []string, path string, between func() error) (embedded, refused, skipped int, err error) {
	if len(ids) == 0 {
		return 0, 0, 0, nil
	}
	objs, err := og.GetObjects(ctx, ids)
	if err != nil {
		return 0, 0, 0, err
	}
	type item struct {
		row takeRow
		obj objectgraph.Object
		in  string
		sha string
		day time.Time
	}
	var items []item
	for _, id := range ids {
		obj, ok := objs[id]
		if !ok || obj.Tombstone || obj.ObjectKind != ogKindTake {
			skipped++
			continue
		}
		var row takeRow
		if json.Unmarshal(obj.Body, &row) != nil || row.State != TakeStateLive || row.Drill {
			skipped++
			continue
		}
		title := ""
		if row.RespondsTo != nil {
			title = row.RespondsTo.Title
		}
		day := obj.UpdatedAt.UTC()
		if at, perr := time.Parse(time.RFC3339, row.PublishedAt); perr == nil {
			day = at.UTC()
		}
		items = append(items, item{row: row, obj: obj, in: embedder.DocumentInput(title, row.Transcript), sha: embedder.TextSHA(row.Transcript), day: day})
	}
	if len(items) == 0 {
		return 0, 0, skipped, nil
	}
	inputs := make([]string, len(items))
	for i := range items {
		inputs[i] = items[i].in
	}
	vecs, refs, failed, err := s.embedInputsBetweenWith(ctx, embedCallOpts{Shape: "take", Caller: "worker_" + path, Unit: EmbedderUnitBulk}, inputs, between)
	if err != nil {
		return 0, 0, skipped, err
	}
	var rows []takeVectorRow
	for i := range items {
		if ferr, bad := failed[i]; bad {
			skipped++
			log.Printf("corpusd vectors take=%s could not be embedded now (tried again next pass): %v", items[i].obj.CanonicalID, ferr)
			continue
		}
		route := ""
		if items[i].row.RespondsTo != nil {
			route = items[i].row.RespondsTo.Route
		}
		rows = append(rows, takeVectorRow{TakeID: items[i].obj.CanonicalID, PublisherKey: items[i].row.PublisherKey, RespondsToRoute: route,
			TextSHA: items[i].sha, Day: items[i].day, Vec: vecs[i], Refused: refs[i]})
		if vecs[i] != nil {
			embedded++
		} else {
			refused++
		}
	}
	if err := s.store.writeTakeVectors(ctx, rows); err != nil {
		return 0, 0, skipped, err
	}
	s.addWriteCount(path, &s.store.vec.writes.Takes, embedded+refused)
	return embedded, refused, skipped, nil
}

// embedStoryVersionWith embeds one published version's passages through
// embedInputsBetween and writes them whole. path chooses fast/backfill counts.
func (s *Service) embedStoryVersionWith(ctx context.Context, og *ObjectGraphStore, ref storyVersionRef, path string, between func() error) (embedded, refused int, err error) {
	vt, ok, err := s.loadStoryVersionText(ctx, og, ref.StoryID, ref.VersionID)
	if err != nil || !ok || len(vt.Passages) == 0 {
		return 0, 0, err
	}
	inputs := make([]string, len(vt.Passages))
	for i, p := range vt.Passages {
		inputs[i] = embedder.DocumentInput(vt.Title, p)
	}
	vecs, refusals, failed, err := s.embedInputsBetweenWith(ctx, embedCallOpts{Shape: "story", Caller: "worker_" + path, Unit: EmbedderUnitBulk}, inputs, between)
	if err != nil {
		return 0, 0, err
	}
	if len(failed) > 0 {
		for i, ferr := range failed {
			return 0, 0, fmt.Errorf("passage %d of the version could not be embedded now (tried again next pass): %w", i, ferr)
		}
	}
	rows := make([]storyVectorRow, len(vecs))
	for i := range vecs {
		rows[i] = storyVectorRow{StoryID: ref.StoryID, VersionID: ref.VersionID, Ordinal: i, TextSHA: embedder.TextSHA(vt.Passages[i]), Day: vt.Day, PublishMode: vt.PublishMode, Vec: vecs[i], Refused: refusals[i]}
		if vecs[i] != nil {
			embedded++
		} else {
			refused++
		}
	}
	if err := s.store.writeStoryVersionVectors(ctx, ref.StoryID, ref.VersionID, rows); err != nil {
		return 0, 0, err
	}
	s.addWriteCount(path, &s.store.vec.writes.Stories, embedded+refused)
	return embedded, refused, nil
}

// embedPodcastEpisode embeds and writes all passages of one episode. ok is
// false when the episode/transcript is gone or has no passage.
func (s *Service) embedPodcastEpisode(ctx context.Context, og *ObjectGraphStore, episodeCanonical, path string, between func() error) (embedded, refused int, ok bool, err error) {
	data, ok, err := s.loadEpisodeVectors(ctx, og, episodeCanonical)
	if err != nil || !ok {
		return 0, 0, false, err
	}
	inputs := make([]string, len(data.Passages))
	for i, p := range data.Passages {
		inputs[i] = embedder.DocumentInput(podcastTitle(&data.Episode), p.Text)
	}
	vecs, refs, failed, err := s.embedInputsBetweenWith(ctx, embedCallOpts{Shape: "podcast_transcript", Caller: "worker_" + path, Unit: EmbedderUnitBulk}, inputs, between)
	if err != nil {
		return 0, 0, true, err
	}
	if len(failed) > 0 {
		for i, ferr := range failed {
			return 0, 0, true, fmt.Errorf("passage %d of episode %s could not be embedded now (tried again next pass): %w", i, episodeCanonical, ferr)
		}
	}
	rows := make([]podcastPassageRow, len(data.Passages))
	for i, p := range data.Passages {
		rows[i] = podcastPassageRow{EpisodeID: episodeCanonical, Ordinal: i, StartSec: p.StartSec, EndSec: p.EndSec, FirstSeg: p.FirstSeg, LastSeg: p.LastSeg,
			TextSHA: embedder.TextSHA(p.Text), Day: data.Day, Vec: vecs[i], Refused: refs[i]}
		if vecs[i] != nil {
			embedded++
		} else {
			refused++
		}
	}
	if err := s.store.writePodcastPassages(ctx, episodeCanonical, rows); err != nil {
		return 0, 0, true, err
	}
	s.addWriteCount(path, &s.store.vec.writes.PodcastPassages, embedded+refused)
	return embedded, refused, true, nil
}

// embedClipBatch embeds up to a batch of clips and writes them.
func (s *Service) embedClipBatch(ctx context.Context, og *ObjectGraphStore, ids []string, path string, between func() error) (embedded, refused, skipped int, err error) {
	if len(ids) == 0 {
		return 0, 0, 0, nil
	}
	var data []clipVectors
	for _, id := range ids {
		cv, ok, err := s.loadClipVectors(ctx, og, id)
		if err != nil {
			return 0, 0, skipped, err
		}
		if !ok {
			skipped++
			continue
		}
		data = append(data, cv)
	}
	if len(data) == 0 {
		return 0, 0, skipped, nil
	}
	inputs := make([]string, len(data))
	for i := range data {
		inputs[i] = data[i].Input
	}
	vecs, refs, failed, err := s.embedInputsBetweenWith(ctx, embedCallOpts{Shape: "podcast_clip", Caller: "worker_" + path, Unit: EmbedderUnitBulk}, inputs, between)
	if err != nil {
		return 0, 0, skipped, err
	}
	var rows []podcastClipVectorRow
	for i := range data {
		if ferr, bad := failed[i]; bad {
			skipped++
			log.Printf("corpusd vectors clip=%s could not be embedded now (tried again next pass): %v", ids[i], ferr)
			continue
		}
		rows = append(rows, podcastClipVectorRow{ClipID: data[i].Clip.ClipID, EpisodeID: data[i].EpisodeCanonical, StoryRoute: data[i].Clip.StoryRoute,
			StartSec: data[i].Clip.Start, EndSec: data[i].Clip.End, TextSHA: embedder.TextSHA(data[i].Text), Day: data[i].Day, Vec: vecs[i], Refused: refs[i]})
		rows[len(rows)-1].ClipID = ids[i]
		if vecs[i] != nil {
			embedded++
		} else {
			refused++
		}
	}
	if err := s.store.writePodcastClipVectors(ctx, rows); err != nil {
		return 0, 0, skipped, err
	}
	s.addWriteCount(path, &s.store.vec.writes.PodcastClips, embedded+refused)
	return embedded, refused, skipped, nil
}

// ---- id lookups and gap statements (id/kind index only; no body selected) ----

func (s *Store) storyVersionWithVector(ctx context.Context, versionID, model string) (bool, error) {
	var ok bool
	err := s.corpus().QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM vec_story_passages WHERE version_id = ? AND model = ?)`, versionID, model).Scan(&ok)
	return ok, err
}

func (s *Store) takeIDsWithVector(ctx context.Context, ids []string, model string) (map[string]bool, error) {
	return s.idsWithVector(ctx, "vec_takes", "take_id", ids, model)
}

func (s *Store) clipIDsWithVector(ctx context.Context, ids []string, model string) (map[string]bool, error) {
	return s.idsWithVector(ctx, "vec_podcast_clips", "clip_id", ids, model)
}

func (s *Store) episodeIDsWithVector(ctx context.Context, ids []string, model string) (map[string]bool, error) {
	return s.idsWithVector(ctx, "vec_podcast_passages", "episode_id", ids, model)
}

func (s *Store) idsWithVector(ctx context.Context, table, column string, ids []string, model string) (map[string]bool, error) {
	out := map[string]bool{}
	for start := 0; start < len(ids); start += 500 {
		chunk := ids[start:min(start+500, len(ids))]
		args := []any{model}
		ph := make([]string, len(chunk))
		for i, id := range chunk {
			ph[i] = "?"
			args = append(args, id)
		}
		rows, err := s.corpus().QueryContext(ctx, `SELECT `+column+` FROM `+table+` WHERE model = ? AND `+column+` IN (`+strings.Join(ph, ",")+`)`, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				_ = rows.Close()
				return nil, err
			}
			out[id] = true
		}
		err = rows.Err()
		_ = rows.Close()
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

type vectorGapRef struct {
	ID        string
	UpdatedAt time.Time
}

// takeGapSQL builds the live non-drill takes with no vector of the model.
func takeGapSQL(model string) (string, []any) {
	return `SELECT COUNT(*) FROM og_objects o WHERE o.object_kind = 'choir.take' AND o.owner_id = 'platform' AND NOT o.tombstone
		AND ` + vecTakeObjectEligibleSQL + `
		AND NOT EXISTS (SELECT 1 FROM vec_takes x WHERE x.take_id = o.canonical_id AND x.model = ?)`, []any{model}
}

func (s *Store) takeGapCount(ctx context.Context, model string) (int64, error) {
	q, args := takeGapSQL(model)
	var n int64
	err := s.corpus().QueryRowContext(ctx, q, args...).Scan(&n)
	return n, err
}

func (s *Store) takeGapBatch(ctx context.Context, model string, afterUpdated *time.Time, afterID string, n int) ([]vectorGapRef, error) {
	q := `SELECT o.canonical_id, o.updated_at FROM og_objects o WHERE o.object_kind = 'choir.take' AND o.owner_id = 'platform' AND NOT o.tombstone
		AND ` + vecTakeObjectEligibleSQL + `
		AND NOT EXISTS (SELECT 1 FROM vec_takes x WHERE x.take_id = o.canonical_id AND x.model = ?)`
	args := []any{model}
	if afterUpdated != nil {
		q += ` AND (o.updated_at, o.canonical_id) < (?, ?)`
		args = append(args, *afterUpdated, afterID)
	}
	q += ` ORDER BY o.updated_at DESC, o.canonical_id DESC LIMIT ?`
	args = append(args, n)
	rows, err := s.corpus().QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []vectorGapRef
	for rows.Next() {
		var r vectorGapRef
		if err := rows.Scan(&r.ID, &r.UpdatedAt); err != nil {
			return nil, err
		}
		r.UpdatedAt = r.UpdatedAt.UTC()
		out = append(out, r)
	}
	return out, rows.Err()
}

// podcastGapSQL builds the predicate selecting missing podcast transcripts
// (episodes without current passages, or whose passage date predates a newer
// transcript write) and clips. It selects only ids/kinds/times, never bodies.
func podcastGapWhere(model string) (string, []any) {
	// Each branch has placeholders for model twice for transcripts (missing
	// current model rows); clips twice for metadata check no placeholders and
	// missing clip rows.
	q := `o.owner_id = 'platform' AND NOT o.tombstone AND (
		(o.object_kind = 'choir.podcast_transcript'
			AND EXISTS (SELECT 1 FROM og_objects ep WHERE ep.canonical_id = replace(o.canonical_id, 'obj:choir.podcast_transcript:', 'obj:choir.podcast_episode:')
				AND ep.object_kind = 'choir.podcast_episode' AND NOT ep.tombstone)
			AND NOT EXISTS (SELECT 1 FROM vec_podcast_passages x WHERE x.episode_id = replace(o.canonical_id, 'obj:choir.podcast_transcript:', 'obj:choir.podcast_episode:')
				AND x.model = ? AND x.embedded_on >= (o.updated_at AT TIME ZONE 'UTC')::date))
		OR
		(o.object_kind = 'choir.podcast_clip'
			AND EXISTS (SELECT 1 FROM og_objects c WHERE c.canonical_id = o.canonical_id AND ` + podcastClipLiveSQL + `)
			AND NOT EXISTS (SELECT 1 FROM vec_podcast_clips x WHERE x.clip_id = o.canonical_id AND x.model = ?))
	)`
	return q, []any{model, model}
}

func (s *Store) podcastGapCounts(ctx context.Context, model string) (episodesGap, clipsGap int64, err error) {
	where, args := podcastGapWhere(model)
	var ep, cl int64
	if err = s.corpus().QueryRowContext(ctx, `SELECT
		COUNT(*) FILTER (WHERE o.object_kind = 'choir.podcast_transcript'),
		COUNT(*) FILTER (WHERE o.object_kind = 'choir.podcast_clip')
		FROM og_objects o WHERE o.object_kind IN ('choir.podcast_transcript','choir.podcast_clip') AND `+where, args...).Scan(&ep, &cl); err != nil {
		return 0, 0, err
	}
	return ep, cl, nil
}

type podcastGapRef struct {
	ID        string
	Kind      string
	UpdatedAt time.Time
}

func (s *Store) podcastGapBatch(ctx context.Context, model string, afterUpdated *time.Time, afterID string, n int) ([]podcastGapRef, error) {
	where, args := podcastGapWhere(model)
	q := `SELECT o.canonical_id, o.object_kind, o.updated_at FROM og_objects o
		WHERE o.object_kind IN ('choir.podcast_transcript','choir.podcast_clip') AND ` + where
	if afterUpdated != nil {
		q += ` AND (o.updated_at, o.canonical_id) < (?, ?)`
		args = append(args, *afterUpdated, afterID)
	}
	q += ` ORDER BY o.updated_at DESC, o.canonical_id DESC LIMIT ?`
	args = append(args, n)
	rows, err := s.corpus().QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []podcastGapRef
	for rows.Next() {
		var r podcastGapRef
		if err := rows.Scan(&r.ID, &r.Kind, &r.UpdatedAt); err != nil {
			return nil, err
		}
		r.UpdatedAt = r.UpdatedAt.UTC()
		out = append(out, r)
	}
	return out, rows.Err()
}

// ---- sweeps of the new kinds ----

func (s *Store) sweepNewVectors(ctx context.Context) (removed int, err error) {
	// Takes: one statement on the small take table.
	res, err := s.corpus().ExecContext(ctx, `DELETE FROM vec_takes v WHERE NOT (`+vecTakeEligibleSQL+`)`)
	if err != nil {
		return 0, err
	}
	if n, rerr := res.RowsAffected(); rerr == nil {
		removed += int(n)
	}
	// Podcast passages: distinct episode ids (about 5,500), batch-check the
	// episode and transcript objects by canonical key, delete the removed ones.
	type pair struct{ id string }
	var episodeIDs []string
	if err := s.eachRow(ctx, `SELECT DISTINCT episode_id FROM vec_podcast_passages`, func(rows *sql.Rows) error {
		var id string
		if err := rows.Scan(&id); err != nil {
			return err
		}
		episodeIDs = append(episodeIDs, id)
		return nil
	}); err != nil {
		return removed, err
	}
	if len(episodeIDs) > 0 {
		valid, err := s.liveEpisodeIDs(ctx, episodeIDs)
		if err != nil {
			return removed, err
		}
		var gone []string
		for _, id := range episodeIDs {
			if !valid[id] {
				gone = append(gone, id)
			}
		}
		for start := 0; start < len(gone); start += 200 {
			chunk := gone[start:min(start+200, len(gone))]
			args := make([]any, len(chunk))
			for i, id := range chunk {
				args[i] = id
			}
			res, err := s.corpus().ExecContext(ctx, `DELETE FROM vec_podcast_passages WHERE episode_id IN (?`+strings.Repeat(",?", len(chunk)-1)+`)`, args...)
			if err != nil {
				return removed, err
			}
			if n, rerr := res.RowsAffected(); rerr == nil {
				removed += int(n)
			}
		}
	}
	// Podcast clips: check clip objects live and their episode id among live
	// episodes (derived from the clip body is not needed: clip metadata names
	// the visible episode id; the transcript/episode canonical check needs the
	// clip body only for its episode visible id, so load the distinct clips in
	// chunks with bodies for this sweep only when the table is small).
	type clipRow struct{ clipID, episodeID string }
	var clips []clipRow
	if err := s.eachRow(ctx, `SELECT DISTINCT clip_id, episode_id FROM vec_podcast_clips`, func(rows *sql.Rows) error {
		var c clipRow
		if err := rows.Scan(&c.clipID, &c.episodeID); err != nil {
			return err
		}
		clips = append(clips, c)
		return nil
	}); err != nil {
		return removed, err
	}
	if len(clips) > 0 {
		live := map[string]bool{}
		for start := 0; start < len(clips); start += 200 {
			chunk := clips[start:min(start+200, len(clips))]
			// Live clips by canonical id.
			clipIDs := make([]string, len(chunk))
			epIDs := make([]string, len(chunk))
			for i, c := range chunk {
				clipIDs[i], epIDs[i] = c.clipID, c.episodeID
			}
			objs, err := s.liveCanonicalSet(ctx, clipIDs, ogKindPodcastClip)
			if err != nil {
				return removed, err
			}
			eps, err := s.liveEpisodeIDs(ctx, epIDs)
			if err != nil {
				return removed, err
			}
			for _, c := range chunk {
				if objs[c.clipID] && eps[c.episodeID] {
					live[c.clipID] = true
				}
			}
		}
		for start := 0; start < len(clips); start += 200 {
			chunk := clips[start:min(start+200, len(clips))]
			var gone []string
			for _, c := range chunk {
				if !live[c.clipID] {
					gone = append(gone, c.clipID)
				}
			}
			if len(gone) == 0 {
				continue
			}
			args := make([]any, len(gone))
			for i, id := range gone {
				args[i] = id
			}
			res, err := s.corpus().ExecContext(ctx, `DELETE FROM vec_podcast_clips WHERE clip_id IN (?`+strings.Repeat(",?", len(gone)-1)+`)`, args...)
			if err != nil {
				return removed, err
			}
			if n, rerr := res.RowsAffected(); rerr == nil {
				removed += int(n)
			}
		}
	}
	return removed, nil
}

// liveEpisodeIDs returns which of the episode canonical ids have both a live
// episode object and a live transcript object.
func (s *Store) liveEpisodeIDs(ctx context.Context, ids []string) (map[string]bool, error) {
	out := map[string]bool{}
	if len(ids) == 0 {
		return out, nil
	}
	for start := 0; start < len(ids); start += 200 {
		chunk := ids[start:min(start+200, len(ids))]
		trIDs := make([]string, len(chunk))
		for i, id := range chunk {
			trIDs[i], _ = transcriptCanonicalFromEpisode(id)
		}
		eps, err := s.liveCanonicalSet(ctx, chunk, ogKindPodcastEpisode)
		if err != nil {
			return nil, err
		}
		trs, err := s.liveCanonicalSet(ctx, trIDs, ogKindPodcastTranscript)
		if err != nil {
			return nil, err
		}
		for i, id := range chunk {
			if eps[id] && trIDs[i] != "" && trs[trIDs[i]] {
				out[id] = true
			}
		}
	}
	return out, nil
}

func (s *Store) liveCanonicalSet(ctx context.Context, ids []string, kind objectgraph.ObjectKind) (map[string]bool, error) {
	out := map[string]bool{}
	var clean []string
	for _, id := range ids {
		if id != "" {
			clean = append(clean, id)
		}
	}
	for start := 0; start < len(clean); start += 400 {
		chunk := clean[start:min(start+400, len(clean))]
		args := make([]any, 0, len(chunk)+1)
		ph := make([]string, len(chunk))
		for i, id := range chunk {
			ph[i] = "?"
			args = append(args, id)
		}
		args = append(args, string(kind))
		rows, err := s.corpus().QueryContext(ctx, `SELECT canonical_id FROM og_objects WHERE canonical_id IN (`+strings.Join(ph, ",")+`) AND object_kind = ? AND NOT tombstone`, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				_ = rows.Close()
				return nil, err
			}
			out[id] = true
		}
		err = rows.Err()
		_ = rows.Close()
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// ---- fast steps (named ids written through the normal write paths) ----

func (s *Service) runNamedFastStep(ctx context.Context) error {
	_, err := s.serveNamedFast(ctx, nil, nil)
	return err
}

// serveNamedFast embeds the ids named since the last look, in priority order:
// captures, stories, takes, clips, new transcripts. It is called from the
// worker loop, at the start of a pass and between every batch of 4 of any
// embedding (so a named capture or new story never waits behind a long
// transcript or backlog). busy flags prevent re-entering one kind from inside
// its own embedding.
func (s *Service) serveNamedFast(ctx context.Context, res *VectorPassResult, skippedOut map[string]bool) (captureRefused int, err error) {
	if s == nil || s.store == nil || !s.store.VectorsReady() || s.store.embedder() == nil {
		return 0, nil
	}
	og := s.ogStore()
	if og == nil {
		return 0, nil
	}
	// Captures.
	if s.store.pendingCaptureCount() > 0 && s.store.vec.fastBusy[0].CompareAndSwap(false, true) {
		defer s.store.vec.fastBusy[0].Store(false)
		n, skipped, ref, err := s.runCaptureIDs(ctx, skippedOut)
		if res != nil {
			res.Captures += n
			res.Skipped += skipped
			res.Refused += ref
			res.Served += n + ref
		}
		captureRefused += ref
		if err != nil && (ctx.Err() != nil || errors.Is(err, errEmbedderDown)) {
			return captureRefused, err
		}
	}
	// Stories.
	if s.store.pendingMapCount(&s.store.vec.pendingStories) > 0 && s.store.vec.fastBusy[1].CompareAndSwap(false, true) {
		defer s.store.vec.fastBusy[1].Store(false)
		ids := s.store.takePendingStoryVersions()
		have, err := s.store.storyVersionsHeldSet(ctx, ids, embedder.ModelHash)
		if err != nil {
			log.Printf("corpusd vectors story ids step err=%v (the full pass takes the retry)", err)
		} else {
			for _, id := range ids {
				if have[id] {
					continue
				}
				ref, ok, err := s.storyRefForVersion(ctx, og, id)
				if err != nil {
					log.Printf("corpusd vectors story id=%s skipped: %v", id, err)
					continue
				}
				if !ok {
					continue
				}
				n, nref, err := s.embedStoryVersionWith(ctx, og, ref, vectorPathFast, func() error {
					_, err := s.serveNamedFast(ctx, res, skippedOut)
					return err
				})
				if err != nil {
					if ctx.Err() != nil || errors.Is(err, errEmbedderDown) {
						return captureRefused, err
					}
					log.Printf("corpusd vectors story version=%s skipped err=%v", id, err)
					continue
				}
				if res != nil {
					if n+nref > 0 {
						res.StoryVersions++
						res.StoryPassages += n
						res.Refused += nref
						res.FastServed++
					}
				}
			}
		}
	}
	// Takes.
	if s.store.pendingMapCount(&s.store.vec.pendingTakes) > 0 && s.store.vec.fastBusy[2].CompareAndSwap(false, true) {
		defer s.store.vec.fastBusy[2].Store(false)
		ids := s.store.takePendingTakes()
		have, err := s.store.takeIDsWithVector(ctx, ids, embedder.ModelHash)
		if err != nil {
			log.Printf("corpusd vectors take ids step err=%v (the full pass takes the retry)", err)
		} else {
			var todo []string
			for _, id := range ids {
				if !have[id] {
					todo = append(todo, id)
				}
			}
			for start := 0; start < len(todo); start += vectorBatch {
				chunk := todo[start:min(start+vectorBatch, len(todo))]
				n, nref, _, err := s.embedTakeBatch(ctx, og, chunk, vectorPathFast, func() error {
					_, err := s.serveNamedFast(ctx, res, skippedOut)
					return err
				})
				if err != nil {
					if ctx.Err() != nil || errors.Is(err, errEmbedderDown) {
						return captureRefused, err
					}
					log.Printf("corpusd vectors take ids step err=%v (the full pass takes the retry)", err)
					break
				}
				if res != nil {
					res.Takes += n
					res.Refused += nref
					res.FastServed += n + nref
				}
			}
		}
	}
	// Clips.
	if s.store.pendingMapCount(&s.store.vec.pendingClips) > 0 && s.store.vec.fastBusy[3].CompareAndSwap(false, true) {
		defer s.store.vec.fastBusy[3].Store(false)
		ids := s.store.takePendingPodcastClips()
		have, err := s.store.clipIDsWithVector(ctx, ids, embedder.ModelHash)
		if err != nil {
			log.Printf("corpusd vectors clip ids step err=%v (the full pass takes the retry)", err)
		} else {
			var todo []string
			for _, id := range ids {
				if !have[id] {
					todo = append(todo, id)
				}
			}
			for start := 0; start < len(todo); start += vectorBatch {
				chunk := todo[start:min(start+vectorBatch, len(todo))]
				n, nref, _, err := s.embedClipBatch(ctx, og, chunk, vectorPathFast, func() error {
					_, err := s.serveNamedFast(ctx, res, skippedOut)
					return err
				})
				if err != nil {
					if ctx.Err() != nil || errors.Is(err, errEmbedderDown) {
						return captureRefused, err
					}
					log.Printf("corpusd vectors clip ids step err=%v (the full pass takes the retry)", err)
					break
				}
				if res != nil {
					res.PodcastClips += n
					res.Refused += nref
					res.FastServed += n + nref
				}
			}
		}
	}
	// New transcripts.
	if s.store.pendingMapCount(&s.store.vec.pendingTranscripts) > 0 && s.store.vec.fastBusy[4].CompareAndSwap(false, true) {
		defer s.store.vec.fastBusy[4].Store(false)
		ids := s.store.takePendingPodcastTranscripts()
		have, err := s.store.episodeIDsWithVector(ctx, ids, embedder.ModelHash)
		if err != nil {
			log.Printf("corpusd vectors transcript ids step err=%v (the full pass takes the retry)", err)
		} else {
			for _, id := range ids {
				if have[id] {
					continue
				}
				n, nref, ok, err := s.embedPodcastEpisode(ctx, og, id, vectorPathFast, func() error {
					_, err := s.serveNamedFast(ctx, res, skippedOut)
					return err
				})
				if err != nil {
					if ctx.Err() != nil || errors.Is(err, errEmbedderDown) {
						return captureRefused, err
					}
					if ok {
						log.Printf("corpusd vectors transcript episode=%s skipped err=%v", id, err)
					}
					continue
				}
				if ok && res != nil {
					res.PodcastPassages += n
					res.Refused += nref
					res.FastServed += n + nref
				}
			}
		}
	}
	return captureRefused, nil
}

// storyVersionsHeldSet returns which version ids have rows of model.
func (s *Store) storyVersionsHeldSet(ctx context.Context, ids []string, model string) (map[string]bool, error) {
	out := map[string]bool{}
	for start := 0; start < len(ids); start += 500 {
		chunk := ids[start:min(start+500, len(ids))]
		args := []any{model}
		ph := make([]string, len(chunk))
		for i, id := range chunk {
			ph[i] = "?"
			args = append(args, id)
		}
		rows, err := s.corpus().QueryContext(ctx, `SELECT DISTINCT version_id FROM vec_story_passages WHERE model = ? AND version_id IN (`+strings.Join(ph, ",")+`)`, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				_ = rows.Close()
				return nil, err
			}
			out[id] = true
		}
		err = rows.Err()
		_ = rows.Close()
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// storyRefForVersion reads the publication of one version id (the fast story
// path) and builds the ref the worker uses.
func (s *Service) storyRefForVersion(ctx context.Context, og *ObjectGraphStore, versionID string) (storyVersionRef, bool, error) {
	var pubID string
	err := s.store.corpus().QueryRowContext(ctx, `SELECT from_id FROM og_edges WHERE kind = 'has_version' AND tombstone = FALSE AND to_id = ? ORDER BY created_at, edge_id LIMIT 1`, versionID).Scan(&pubID)
	if errors.Is(err, sql.ErrNoRows) {
		return storyVersionRef{}, false, nil
	}
	if err != nil {
		return storyVersionRef{}, false, err
	}
	pubObj, err := og.GetObject(ctx, pubID)
	if err != nil || pubObj.Tombstone {
		return storyVersionRef{}, false, nil
	}
	var meta frontPublicationMeta
	if json.Unmarshal(pubObj.Metadata, &meta) != nil {
		return storyVersionRef{}, false, nil
	}
	mode := s.vectorStoryMode(meta)
	if mode == "" {
		return storyVersionRef{}, false, nil
	}
	return storyVersionRef{StoryID: pubID, VersionID: versionID, Title: meta.Title, PublishMode: mode}, true, nil
}

// deleteTakeVector removes a take's vector row right after its row is
// rewritten deleted/yanked. The table may not exist yet (early tests), which
// is not an error.
func (s *Store) deleteTakeVector(ctx context.Context, takeID string) error {
	if s == nil {
		return nil
	}
	var exists bool
	if err := s.corpus().QueryRowContext(ctx, `SELECT to_regclass('vec_takes') IS NOT NULL`).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return nil
	}
	_, err := s.corpus().ExecContext(ctx, `DELETE FROM vec_takes WHERE take_id = ?`, takeID)
	return canonicalIgnoreUndefined(err)
}

func canonicalIgnoreUndefined(err error) error {
	// Errors from a missing table are expected when the vector tables have not
	// been created yet; every other error is returned.
	if err == nil {
		return nil
	}
	if strings.Contains(err.Error(), "does not exist") || strings.Contains(err.Error(), "42P01") {
		return nil
	}
	return err
}

// deletePodcastPassagesForEpisode clears an episode's old passages when its
// transcript is replaced, so the next fast step or gap re-embeds the new text.
func (s *Store) deletePodcastPassagesForEpisode(ctx context.Context, episodeID string) error {
	if s == nil {
		return nil
	}
	var exists bool
	if err := s.corpus().QueryRowContext(ctx, `SELECT to_regclass('vec_podcast_passages') IS NOT NULL`).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return nil
	}
	_, err := s.corpus().ExecContext(ctx, `DELETE FROM vec_podcast_passages WHERE episode_id = ?`, episodeID)
	return canonicalIgnoreUndefined(err)
}

// ---- counts for gap logs and status ----

type vectorRefusedCount struct {
	Stories, Captures, Takes, PodcastPassages, PodcastClips int64
}

func (s *Store) vectorRefusedCountsAll(ctx context.Context, model string) (vectorRefusedCount, error) {
	var c vectorRefusedCount
	db := s.corpus()
	for _, q := range []struct {
		table string
		dst   *int64
	}{
		{vecStoryTable, &c.Stories}, {vecCaptureTable, &c.Captures}, {vecTakeTable, &c.Takes},
		{vecPodcastPassageTable, &c.PodcastPassages}, {vecPodcastClipTable, &c.PodcastClips},
	} {
		if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+q.table+` WHERE model = ? AND refused <> ''`, model).Scan(q.dst); err != nil {
			return c, err
		}
	}
	return c, nil
}

func (s *Store) takesHeld(ctx context.Context, model string) (int64, error) {
	var n int64
	err := s.corpus().QueryRowContext(ctx, `SELECT COUNT(*) FROM vec_takes v WHERE v.model = ? AND (`+vecTakeEligibleSQL+`)`, model).Scan(&n)
	return n, err
}

func (s *Store) podcastHeld(ctx context.Context, model string) (passages, clips int64, err error) {
	var ep, cl int64
	if err = s.corpus().QueryRowContext(ctx, `SELECT COUNT(DISTINCT v.episode_id) FROM vec_podcast_passages v WHERE v.model = ? AND `+vecPodcastPassageEligibleSQL, model).Scan(&ep); err != nil {
		return 0, 0, err
	}
	if err = s.corpus().QueryRowContext(ctx, `SELECT COUNT(*) FROM vec_podcast_clips v WHERE v.model = ? AND `+vecPodcastClipEligibleSQL, model).Scan(&cl); err != nil {
		return 0, 0, err
	}
	return ep, cl, nil
}
