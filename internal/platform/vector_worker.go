package platform

// The embed worker (station V2). Its work list is derived at the start of
// every pass from what should have a vector and does not: the versions of
// published stories newest first, then public captures newest first. Nothing
// is queued in memory beyond the pass in hand, nothing is dropped, nothing is
// refused and nothing is capped. A crash restart resumes nothing: the first
// pass re-derives the gap, as the full-text catch-up and the capture
// projection's reconcile do (CLAUDE.md, Restarts). It does not pace itself
// (see vectorBatch), logs remaining= and a rate, and when the embedder is
// down backs off after its real failure and says so once.
//
// One writer: corpusd alone writes vector rows. A vector made by this worker
// and one made on the Mac (vector_import.go) go through the same checks and
// the same write functions: the model's hash, the text_sha of the passage this
// host cuts itself, and, for an import, a sample re-embedded here.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/yusefmosiah/go-choir/internal/capturefts"
	"github.com/yusefmosiah/go-choir/internal/embedder"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/texturedoc"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// Variables so tests can shrink them.
var (
	// vectorBatch is how many inputs go in one embedder call, a size and not a
	// limit. The worker sends one batch at a time and waits for its answer, so
	// a search's query, which goes to the same unit, waits behind at most one
	// batch: four passages of about 300 tokens is one to three seconds on the
	// unit's four threads (350 tokens a second measured on this CPU, batches
	// of four no slower per token than one). The worker does not rest for
	// searches or space its calls: the unit's low CPU weight is what lets
	// guests win (CLAUDE.md, no limits on our own model calls).
	vectorBatch = 4
	// vectorGapPage is how many gap rows one statement reads. The gap statement
	// scans every projected capture of the computer (about 2 s at 217,000), so it
	// runs once per page and the page is fed to the embedder vectorBatch at a
	// time; it is a size of one read, not a limit on the embedder's calls.
	vectorGapPage = 512
	// vectorInboxCheckEvery is how often, at most, a running pass looks between
	// embed batches for a file in the spool inbox, and yields to it.
	vectorInboxCheckEvery = 60 * time.Second
	// vectorStartDelay is how long after boot the first pass waits.
	vectorStartDelay = 30 * time.Second
	// vectorIdleInterval is how long a worker with nothing to do waits before
	// it looks again (a kick ends the wait).
	vectorIdleInterval = 5 * time.Minute
	// vectorStorySweepInterval is how long the story-vector sweep waits when
	// no publication or version changed; a changed story mark runs it sooner.
	vectorStorySweepInterval = time.Hour
	// vectorProgressEvery is how often a pass logs progress.
	vectorProgressEvery = 30 * time.Second
	// vectorBackoffStart and vectorBackoffMax bound the wait after a failed pass.
	vectorBackoffStart = 5 * time.Second
	vectorBackoffMax   = 5 * time.Minute
	// vectorStoryMark reads the story mark for a pass; a test seam for a mark
	// error.
	vectorStoryMark = func(s *Service, ctx context.Context) (storyMarkT, error) { return s.storyMark(ctx) }
)

// logEmbedGap writes the gap reader's line (scripts/status-vectors): the
// vectors held, the rows that should have one, and what remains, for stories
// (versions: a version's passages are written whole) or captures. rows is
// what the batch embedded. Written at the start of a pass, at each batch
// boundary and at the end of a phase, never per row. refused counts the
// passages (stories) or leads (captures) the embedder refused and that are
// recorded as such; they are not in the gap. want counts only what satisfies
// the one SQL predicate (captures) or the versions held and the gap (versions),
// so remaining is exact: a capture that can never be eligible is in neither
// have nor want. The exceptions are a capture whose text blob cannot be read
// now and a version the pass finds not public, which leave want when the pass
// reaches them.
func logEmbedGap(shape string, since time.Time, rows int, have, want, refused int64) {
	remaining := max(want-have, 0)
	log.Printf("corpusd retrieval op=embed_gap shape=%s ms=%.2f rows=%d have=%d want=%d remaining=%d model=%s refused=%d",
		shape, float64(time.Since(since).Microseconds())/1000, rows, have, want, remaining, embedder.ModelHash[:12], refused)
}

// vecIdleMark is what the last complete story walk saw (see storyMark): the
// next pass skips the walk while the tables still show the same.
type vecIdleMark struct {
	valid      bool
	mark       storyMarkT
	want, have int64
}

// storyMarkT is the cheap summary of the publications and versions: the newest
// publication's update time, the counts of live publications and versions, and
// the vector rows held.
type storyMarkT struct {
	newest         time.Time
	pubs, versions int64
	// latest is the newest creation time of a live version: a tombstone and a
	// new version in one interval leave the counts alone but move it.
	latest time.Time
	// held is the story vector rows of the current model, so a table that
	// lost or changed rows since the walk is walked again.
	held int64
}

// storyMark reads the mark: one row and three counts.
func (s *Service) storyMark(ctx context.Context) (storyMarkT, error) {
	var m storyMarkT
	rows, err := s.frontPublicationBatch(ctx, nil, 1)
	if err != nil {
		return m, err
	}
	if len(rows) > 0 {
		m.newest = rows[0].UpdatedAt
	}
	db := s.store.corpus()
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM og_objects WHERE object_kind = 'choir.publication' AND NOT tombstone`).Scan(&m.pubs); err != nil {
		return m, err
	}
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(MAX(created_at), 'epoch'::timestamptz) FROM og_objects WHERE object_kind = 'choir.publication_version' AND NOT tombstone`).Scan(&m.versions, &m.latest); err != nil {
		return m, err
	}
	err = db.QueryRowContext(ctx, `SELECT COUNT(*) FROM vec_story_passages WHERE model = ?`, embedder.ModelHash).Scan(&m.held)
	return m, err
}

// sameStoryChange compares the publication/version part of two marks (held
// rows are not a reason to sweep: they are the sweeper's own output).
func (m storyMarkT) sameStoryChange(o storyMarkT) bool {
	return m.newest.Equal(o.newest) && m.pubs == o.pubs && m.versions == o.versions && m.latest.Equal(o.latest)
}

// storySweepDue reports whether the story-vector sweep should run now: once on
// a fresh process, hourly, or when the story mark changed.
func (s *Service) storySweepDue(mark storyMarkT) bool {
	if s.storySweepAt.IsZero() {
		return true
	}
	return time.Since(s.storySweepAt) >= vectorStorySweepInterval || !mark.sameStoryChange(s.storySweepMark)
}

// errEmbedderDown marks a pass that stopped because the embedder cannot answer.
var errEmbedderDown = errors.New("embedder down")

// VectorPassResult is what one pass did.
type VectorPassResult struct {
	StoryVersions, StoryPassages int
	Captures                     int
	Takes                        int
	PodcastPassages              int
	PodcastClips                 int
	// Served are the captures, embedded or refused, the write path named to the
	// pass (serveNamedCaptures); they are in Captures and Refused too.
	Served int
	// FastServed are just-written takes, clips, transcripts and stories served
	// by id during this pass; they are in their own counts and Refused too.
	FastServed int
	// Skipped are items that could not be embedded now (unreadable text, an
	// input the server refused); they stay in the gap and the next pass tries
	// them again.
	Skipped int
	// Refused are passages and leads the embedder refused in this pass; they
	// are recorded (no vector, the reason) and are not retried until the model
	// changes.
	Refused int
	// Imports are inbox files brought to an outcome (done/ or refused/) in this
	// pass, at most one; a file put back to wait is not counted.
	Imports int
	// Yielded says the pass stopped early because the spool inbox holds a file
	// the next pass would take; the worker starts that pass at once.
	Yielded bool
	// Removed are vectors deleted because their text is no longer public.
	Removed int
	// StoryGap is the versions without a vector at the start; CaptureGap is
	// the captures without one when the pass comes to them, after the stories
	// and after the captures named meanwhile were embedded.
	StoryGap, CaptureGap int64
	TakeGap              int64
	PodcastGap           int64
}

// Worked says the pass found something to embed or remove. Captures named to
// it while it ran are not that: they are embedded, and a steady stream of them
// is no reason to run pass after pass.
func (r VectorPassResult) Worked() bool {
	return r.StoryVersions+r.Captures+r.Takes+r.PodcastPassages+r.PodcastClips+r.Removed+r.Refused+r.Imports-r.Served-r.FastServed > 0
}

// ---- what the text of a vector is ----

// captureVectorSource reads what the vector index needs of a capture object:
// its title and the text blob its lead passage is cut from (empty when it has
// none). ok is false for a capture that must not have a vector: a tombstoned
// or superseded one, one with no scope, and above all an owner-private one,
// the same exclusion the full-text index makes (capture_fulltext.go).
func captureVectorSource(obj objectgraph.Object) (title, textHash string, ok bool) {
	if obj.ObjectKind != objectgraph.WebCaptureObjectKind {
		return "", "", false
	}
	if strings.TrimSpace(obj.OwnerID) == "" || strings.TrimSpace(obj.ComputerID) == "" {
		return "", "", false
	}
	if obj.Tombstone || strings.TrimSpace(obj.SupersededBy) != "" || types.LabelsFromMetadata(obj.Metadata).OwnerPrivate() {
		return "", "", false
	}
	meta, err := objectgraph.WebCaptureMetadataFromObject(obj)
	if err != nil {
		return "", "", false
	}
	hash := strings.TrimPrefix(strings.TrimSpace(meta.ExtractedTextBlobID), "sha256:")
	if len(hash) != 64 {
		hash = ""
	}
	return strings.TrimSpace(meta.Title), hash, true
}

// captureLeadPassage is a capture's first passage: the first span
// capturefts.Passages cuts over the first 256 KiB of its text. A capture with
// no text has an empty lead (its vector is its title's).
func captureLeadPassage(bodies *CaptureBodyStore, textHash string) (string, error) {
	if textHash == "" || bodies == nil {
		return "", nil
	}
	// The first 256 KiB plus 8 bytes, as the Mac's export reads
	// (scripts/embed-pass-export.py: blob(..., MAX_INDEXED_BYTES + 8)).
	raw, err := bodies.Prefix(textHash, capturefts.MaxIndexedBytes+8)
	if err != nil {
		return "", err
	}
	text := string(raw)
	spans := capturefts.Passages(text)
	if len(spans) == 0 {
		return "", nil
	}
	return passageText(text[spans[0].Start:spans[0].End]), nil
}

// passageText is a passage as the text the vector is made of: cut on the raw
// bytes, then each invalid byte becomes U+FFFD, as the export decodes a
// passage (bytes.decode("utf-8", "replace") after cutting). Nothing is
// stripped. (A truncated multi-byte sequence is one U+FFFD in the export and
// one per byte here; such a passage then differs in text_sha and the import
// drops its row rather than take it.)
func passageText(p string) string {
	if utf8.ValidString(p) {
		return p
	}
	return string([]rune(p))
}

// captureDay is the day a capture stands for: published, else fetched, else
// the object's update.
func captureDay(obj objectgraph.Object) time.Time {
	if meta, err := objectgraph.WebCaptureMetadataFromObject(obj); err == nil {
		if t := parseCaptureTime(meta.PublishedAt); t.Valid {
			return t.Time.UTC()
		}
		if t := parseCaptureTime(meta.FetchedAt); t.Valid {
			return t.Time.UTC()
		}
	}
	return obj.UpdatedAt.UTC()
}

// storyVersionRef names one published version of a story that should have
// vectors.
type storyVersionRef struct {
	StoryID, VersionID string
	Revision           int
	Title              string
	// PublishMode is the publication's mode: auto, opinion or owner.
	PublishMode string
}

// storyVersionText is a version's passages: what the vectors are made of.
type storyVersionText struct {
	Title       string
	Day         time.Time
	PublishMode string
	Passages    []string
}

// loadStoryVersionText reads a published version's text and cuts its
// passages with capturefts.Passages (1,800 runes, at most 2,400). ok is false
// for a version that cannot or must not have vectors: one whose access policy
// is not public, or whose blob is unreadable (err says why).
func (s *Service) loadStoryVersionText(ctx context.Context, og *ObjectGraphStore, storyID, versionID string) (storyVersionText, bool, error) {
	var out storyVersionText
	storyObj, err := og.GetObject(ctx, storyID)
	if err != nil {
		return out, false, fmt.Errorf("story %s: %w", storyID, err)
	}
	var meta frontPublicationMeta
	if storyObj.Tombstone || json.Unmarshal(storyObj.Metadata, &meta) != nil {
		return out, false, nil
	}
	mode := s.vectorStoryMode(meta)
	if mode == "" {
		return out, false, nil
	}
	versionObj, err := og.GetObject(ctx, versionID)
	if err != nil {
		return out, false, fmt.Errorf("version %s: %w", versionID, err)
	}
	if versionObj.Tombstone {
		return out, false, nil
	}
	manifest, err := s.vectorStoryManifest(ctx, og, versionID)
	if err != nil {
		return out, false, err
	}
	if !publicationAccessPolicyAllowsPublicRoute(manifest.AccessPolicy) || manifest.StorageRef == "" {
		return out, false, nil
	}
	raw, err := s.readBlob(manifest.StorageRef)
	if err != nil {
		return out, false, err
	}
	content := string(raw)
	// A choir.texture_doc.v2 body's stored content is the owner-audience
	// projection. Project strictly for the public audience; if that fails the
	// version is skipped and the raw/owner text is never embedded.
	if isTextureDocV2(manifest.BodyDoc) {
		public, ok := publicV2Text(manifest.BodyDoc, manifest.SourceEntities)
		if !ok {
			return out, false, nil
		}
		content = public
	}
	// The title as the Mac's export takes it (embed-pass-export.py:
	// str(man.get("title") or pmeta.get("title") or "").strip()): the
	// version's manifest title, else the publication's, then stripped. A
	// whitespace-only manifest title is a title (and strips to none).
	out.Title = strings.TrimSpace(manifest.Title)
	if manifest.Title == "" {
		out.Title = strings.TrimSpace(meta.Title)
	}
	out.Day = versionObj.CreatedAt.UTC()
	out.PublishMode = mode
	for _, sp := range capturefts.Passages(content) {
		out.Passages = append(out.Passages, passageText(content[sp.Start:sp.End]))
	}
	return out, true, nil
}

// vectorStoryMode names the publish mode of a publication that may have
// vectors: auto stories and opinion pieces as before, and public owner-mode
// Textures (hand published). Owner mode follows the Autopaper owner allowlist
// (CORPUSD_AUTOPAPER_OWNERS), so test/drill owners stay excluded in production.
func (s *Service) vectorStoryMode(meta frontPublicationMeta) string {
	if meta.State != "published" || strings.TrimSpace(meta.RoutePath) == "" {
		return ""
	}
	switch meta.PublishMode {
	case PublishModeAuto:
		if s.isAutopaperStory(meta) {
			return PublishModeAuto
		}
	case PublishModeOpinion:
		if s.isOpinionPiece(meta) {
			return PublishModeOpinion
		}
	case PublishModeOwner:
		owner := strings.TrimSpace(meta.OwnerID)
		if owner == "" {
			return ""
		}
		if s.ownerAllowedForStoryVectors(owner) {
			return PublishModeOwner
		}
	}
	return ""
}

func (s *Service) ownerAllowedForStoryVectors(ownerID string) bool {
	ownerID = strings.TrimSpace(ownerID)
	if ownerID == "" {
		return false
	}
	s.frontMu.RLock()
	defer s.frontMu.RUnlock()
	return s.autopaperOwners == nil || s.autopaperOwners[ownerID]
}

// vectorStoryManifestFields is the manifest data the vector loader needs,
// including the structured body and source entities a v2 body must be
// projected with.
type vectorStoryManifestFields struct {
	Title          string
	StorageRef     string
	AccessPolicy   json.RawMessage
	BodyDoc        json.RawMessage
	SourceEntities json.RawMessage
}

func (s *Service) vectorStoryManifest(ctx context.Context, og *ObjectGraphStore, versionCanonicalID string) (vectorStoryManifestFields, error) {
	var out vectorStoryManifestFields
	edges, err := og.ListEdgesByKind(ctx, versionCanonicalID, "has_manifest")
	if err != nil {
		return out, fmt.Errorf("platform vectors: manifest edges of %s: %w", versionCanonicalID, err)
	}
	if len(edges) == 0 {
		return out, fmt.Errorf("platform vectors: no manifest for %s", versionCanonicalID)
	}
	obj, err := og.GetObject(ctx, edges[0].ToID)
	if err != nil {
		return out, fmt.Errorf("platform vectors: get manifest of %s: %w", versionCanonicalID, err)
	}
	var raw struct {
		Title                    string          `json:"title"`
		StorageRef               string          `json:"storage_ref"`
		AccessPolicy             json.RawMessage `json:"access_policy"`
		BodyDoc                  json.RawMessage `json:"body_doc"`
		StructuredSourceEntities json.RawMessage `json:"structured_source_entities"`
	}
	if err := json.Unmarshal(obj.Body, &raw); err != nil {
		return out, fmt.Errorf("platform vectors: parse manifest of %s: %w", versionCanonicalID, err)
	}
	out.Title, out.StorageRef, out.AccessPolicy = raw.Title, raw.StorageRef, raw.AccessPolicy
	out.BodyDoc, out.SourceEntities = raw.BodyDoc, raw.StructuredSourceEntities
	return out, nil
}

// isTextureDocV2 reports whether a stored body_doc carries the v2 schema tag.
func isTextureDocV2(raw json.RawMessage) bool {
	if len(strings.TrimSpace(string(raw))) == 0 {
		return false
	}
	var head struct {
		Schema string `json:"schema"`
	}
	return json.Unmarshal(raw, &head) == nil && head.Schema == texturedoc.SchemaV2
}

// publicV2Text is the public text projection of a v2 body through texturedoc's
// validated audience-public projection. ok is false for any parse, entity or
// validation failure (never falls back to raw/owner text).
func publicV2Text(bodyDoc, entitiesRaw json.RawMessage) (string, bool) {
	doc, err := texturedoc.ParseV2(bodyDoc)
	if err != nil {
		return "", false
	}
	var entities []texturedoc.SourceEntity
	if trimmed := strings.TrimSpace(string(entitiesRaw)); trimmed != "" && trimmed != "null" {
		if err := json.Unmarshal(entitiesRaw, &entities); err != nil {
			return "", false
		}
	}
	proj, err := texturedoc.ProjectV2(doc, entities, texturedoc.ProjectOptions{Audience: texturedoc.AudiencePublic})
	if err != nil {
		return "", false
	}
	return proj.Text, true
}

// ---- the derived work list ----

// storyVersionGap lists the versions of published stories and opinion pieces
// that hold no vector of the model, newest publication first and newest
// version first within a publication. One statement names the has_version
// edges whose version has no vector; only their publications are then read,
// with the reading of the edges publishedVersions makes (first edge of a
// revision wins, revision above zero), and vecStoryEligibleSQL is asked of
// what is left. Whether a version's access policy is public is read again
// when it is embedded.
//
// The walk this replaces read every publication, every version edge and the
// predicate of every version (19,000 and 69,000 on the paper's store, 53 s)
// each time a story was published, to find the few new ones. This reads no
// timestamp and keeps no state, so a minor update that leaves the
// publication's updated_at alone, a merge or a restored story is found all
// the same.
func (s *Service) storyVersionGap(ctx context.Context, model string) ([]storyVersionRef, error) {
	rows, err := s.store.corpus().QueryContext(ctx, `SELECT e.from_id, e.to_id FROM og_edges e WHERE e.kind = 'has_version' AND e.tombstone = FALSE
		AND NOT EXISTS (SELECT 1 FROM vec_story_passages x WHERE x.version_id = e.to_id AND x.model = ?)`, model)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	missing, seen := map[string]bool{}, map[string]bool{}
	var ids []string
	for rows.Next() {
		var pub, version string
		if err := rows.Scan(&pub, &version); err != nil {
			return nil, err
		}
		missing[version] = true
		if !seen[pub] {
			seen[pub] = true
			ids = append(ids, pub)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	pubs, err := s.store.livePublications(ctx, ids)
	if err != nil {
		return nil, err
	}
	refs, err := s.storyVersionsOf(ctx, pubs)
	if err != nil {
		return nil, err
	}
	var bare []storyVersionRef
	for _, ref := range refs {
		if missing[ref.VersionID] {
			bare = append(bare, ref)
		}
	}
	ok, err := s.store.sqlEligibleStoryVersions(ctx, bare)
	if err != nil {
		return nil, err
	}
	var gap []storyVersionRef
	for _, ref := range bare {
		if ok[ref.VersionID] {
			gap = append(gap, ref)
		}
	}
	return gap, nil
}

// livePublications reads the live publications among ids, newest updated
// first, as frontPublicationBatch orders them.
func (s *Store) livePublications(ctx context.Context, ids []string) ([]frontPublicationRow, error) {
	var out []frontPublicationRow
	for start := 0; start < len(ids); start += 500 {
		chunk := ids[start:min(start+500, len(ids))]
		args := make([]any, len(chunk))
		for i, id := range chunk {
			args[i] = id
		}
		rows, err := s.corpus().QueryContext(ctx, `SELECT canonical_id, metadata, updated_at FROM og_objects
			WHERE canonical_id IN (?`+strings.Repeat(",?", len(chunk)-1)+`) AND object_kind = 'choir.publication' AND tombstone = FALSE`, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var row frontPublicationRow
			var meta string
			if err := rows.Scan(&row.CanonicalID, &meta, &row.UpdatedAt); err != nil {
				_ = rows.Close()
				return nil, err
			}
			row.Metadata = json.RawMessage(meta)
			out = append(out, row)
		}
		err = rows.Err()
		_ = rows.Close()
		if err != nil {
			return nil, err
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].UpdatedAt.Equal(out[j].UpdatedAt) {
			return out[i].UpdatedAt.After(out[j].UpdatedAt)
		}
		return out[i].CanonicalID > out[j].CanonicalID
	})
	return out, nil
}

// storyVersionsOf lists every version of the published stories and opinion
// pieces among pubs, in their order, newest version first within each.
func (s *Service) storyVersionsOf(ctx context.Context, pubs []frontPublicationRow) ([]storyVersionRef, error) {
	var out []storyVersionRef
	for start := 0; start < len(pubs); start += 500 {
		var ids []string
		titles := map[string]string{}
		modes := map[string]string{}
		for _, row := range pubs[start:min(start+500, len(pubs))] {
			var meta frontPublicationMeta
			if json.Unmarshal(row.Metadata, &meta) != nil {
				continue
			}
			mode := s.vectorStoryMode(meta)
			if mode == "" {
				continue
			}
			ids = append(ids, row.CanonicalID)
			titles[row.CanonicalID] = meta.Title
			modes[row.CanonicalID] = mode
		}
		byPub, err := s.store.publishedVersionsOf(ctx, ids)
		if err != nil {
			return nil, err
		}
		for _, id := range ids {
			vs := byPub[id]
			for i := len(vs) - 1; i >= 0; i-- {
				out = append(out, storyVersionRef{StoryID: id, VersionID: vs[i].CanonicalID, Revision: vs[i].Revision, Title: titles[id], PublishMode: modes[id]})
			}
		}
	}
	return out, nil
}

// publishedVersionsOf reads the has_version edges of many publications in one
// statement and returns each publication's published versions, oldest
// revision first, exactly as publishedVersions reads one.
func (s *Store) publishedVersionsOf(ctx context.Context, pubIDs []string) (out map[string][]publishedVersion, err error) {
	done := s.retrievalTimer(retrievalPublishedVersionsOf)
	defer func() { done("chunk", len(out), err) }()
	out = map[string][]publishedVersion{}
	if len(pubIDs) == 0 {
		return out, nil
	}
	args := make([]any, len(pubIDs))
	for i, id := range pubIDs {
		args[i] = id
	}
	rows, err := s.corpus().QueryContext(ctx, `SELECT from_id, to_id, metadata FROM og_edges
		WHERE kind = 'has_version' AND tombstone = FALSE AND from_id IN (?`+strings.Repeat(",?", len(pubIDs)-1)+`) ORDER BY from_id, created_at, edge_id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	seen := map[string]bool{}
	for rows.Next() {
		var from, to, meta string
		if err := rows.Scan(&from, &to, &meta); err != nil {
			return nil, err
		}
		var m struct {
			Revision int `json:"revision"`
		}
		if json.Unmarshal([]byte(meta), &m) != nil || m.Revision <= 0 {
			continue
		}
		key := from + "#" + strconv.Itoa(m.Revision)
		if seen[key] {
			continue
		}
		seen[key] = true
		out[from] = append(out[from], publishedVersion{Revision: m.Revision, CanonicalID: to})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for id := range out {
		vs := out[id]
		sort.Slice(vs, func(i, j int) bool { return vs[i].Revision < vs[j].Revision })
	}
	return out, nil
}

// storyVersionsHeld counts the versions that hold vectors of the current
// model, whether or not a version is still wanted: until the next sweep it
// counts a withdrawn story's too. A version is written whole in one transaction, so one row means all
// its passages.
func (s *Store) storyVersionsHeld(ctx context.Context, model string) (n int64, err error) {
	err = s.corpus().QueryRowContext(ctx, `SELECT COUNT(DISTINCT version_id) FROM vec_story_passages WHERE model = ?`, model).Scan(&n)
	return n, err
}

// capturesHeld counts the vectors held of the model whose capture satisfies
// vecCaptureEligibleSQL, the one predicate the sweep and the search use (a row
// recording a refusal counts as held).
func (s *Store) capturesHeld(ctx context.Context, model string) (n int64, err error) {
	vectorWholeTableQueries.Add(1)
	err = s.corpus().QueryRowContext(ctx, `SELECT COUNT(*) FROM vec_captures v WHERE v.model = ? AND `+vecCaptureEligibleSQL, model).Scan(&n)
	return n, err
}

// captureGapCount counts eligible projected captures without a row of the
// model.
func (s *Store) captureGapCount(ctx context.Context, model string) (int64, error) {
	vectorWholeTableQueries.Add(1)
	var n int64
	err := s.corpus().QueryRowContext(ctx, `SELECT COUNT(*) FROM proj_capture_index v
		WHERE `+vecCaptureEligibleSQL+` AND NOT EXISTS (SELECT 1 FROM vec_captures x WHERE x.capture_id = v.capture_id AND x.model = ?)`, model).Scan(&n)
	return n, err
}

type captureGapRow struct {
	ID    string
	Owner string
	Eff   time.Time
}

// captureGapBatchHook is a test seam: it runs before each gap statement of the
// capture walk, so a test can count them. Set it only while no pass runs.
var captureGapBatchHook func()

// captureGapBatch is the next batch of eligible projected captures without a
// row of the model, newest first, after the keyset cursor (eff, id).
func (s *Store) captureGapBatch(ctx context.Context, model string, afterEff *time.Time, afterID string, n int) ([]captureGapRow, error) {
	vectorWholeTableQueries.Add(1)
	if captureGapBatchHook != nil {
		captureGapBatchHook()
	}
	q := `SELECT v.capture_id, v.owner_id, COALESCE(v.published_at, v.fetched_at, v.updated_at) AS eff FROM proj_capture_index v
		WHERE ` + vecCaptureEligibleSQL + ` AND NOT EXISTS (SELECT 1 FROM vec_captures x WHERE x.capture_id = v.capture_id AND x.model = ?)`
	args := []any{model}
	if afterEff != nil {
		q += ` AND (COALESCE(v.published_at, v.fetched_at, v.updated_at), v.capture_id) < (?::timestamptz, ?)`
		args = append(args, *afterEff, afterID)
	}
	q += ` ORDER BY eff DESC, v.capture_id DESC LIMIT ?`
	args = append(args, n)
	rows, err := s.corpus().QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []captureGapRow
	for rows.Next() {
		var r captureGapRow
		if err := rows.Scan(&r.ID, &r.Owner, &r.Eff); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// embedInputs embeds inputs in batches. When a batch fails and the embedder
// still answers its health check, its inputs are tried one by one so one bad
// input does not hold the rest. What a failure of one input means is decided
// here, in one place, and by one rule:
//
//   - the server identifies the input as the problem (embedder.InputRefusedError:
//     the two "too large" messages): the vector is nil and refusals names the
//     reason; the caller may record it durably;
//   - a status error of any other kind (a 500, a 503, a 429, a 404) is the
//     server's state, not the input's: the error wraps errEmbedderDown, nothing
//     is recorded, the pass stops and backs off, the items are retried;
//   - a transport or decode failure of one input while the server is healthy:
//     the input is left out of this pass (failed names it) and the others go
//     on; it is tried again next pass.
//
// When the embedder cannot answer its health check the error wraps errEmbedderDown.
func (s *Service) embedInputs(ctx context.Context, shape string, inputs []string) (out [][]float32, refusals map[int]string, failed map[int]error, err error) {
	return s.embedInputsBetweenWith(ctx, embedCallOpts{Shape: shape, Unit: EmbedderUnitBulk}, inputs, nil)
}

// embedInputsBetween is embedInputs with between called between every batch of
// up to vectorBatch inputs (and after the last): the worker uses it to serve
// just-written captures/stories between the batches of a long transcript or a
// backlog story. A between error stops the call the same way an embedder error
// does.
func (s *Service) embedInputsBetween(ctx context.Context, shape string, inputs []string, between func() error) (out [][]float32, refusals map[int]string, failed map[int]error, err error) {
	return s.embedInputsBetweenWith(ctx, embedCallOpts{Shape: shape, Unit: EmbedderUnitBulk}, inputs, between)
}

func (s *Service) embedInputsBetweenWith(ctx context.Context, baseOpts embedCallOpts, inputs []string, between func() error) (out [][]float32, refusals map[int]string, failed map[int]error, err error) {
	if len(inputs) == 0 {
		return nil, nil, nil, nil
	}
	if baseOpts.Unit == "" {
		baseOpts.Unit = EmbedderUnitBulk
	}
	emb := s.store.embedder()
	allOwners := collectEmbedOwners(baseOpts.OwnerID, baseOpts.ItemScopes)
	parentInFlight, parentStartedAt := s.store.beginEmbedUsageInFlight(allOwners, baseOpts.parentInFlight)
	defer s.store.finishEmbedUsageInFlight(parentInFlight)

	if emb == nil {
		unconfOpts := baseOpts
		unconfOpts.BatchID = newEmbedLedgerID("eb", parentStartedAt)
		unconfOpts.Attempt = 1
		unconfOpts.parentInFlight = parentInFlight
		_, uerr := s.store.embedWithUsage(ctx, nil, unconfOpts, inputs)
		return nil, nil, nil, uerr
	}
	out = make([][]float32, len(inputs))
	for start := 0; start < len(inputs); start += vectorBatch {
		end := min(start+vectorBatch, len(inputs))
		batchOpts := baseOpts
		batchOpts.BatchID = newEmbedLedgerID("eb", parentStartedAt)
		batchOpts.Attempt = 1
		batchOpts.parentInFlight = parentInFlight
		if len(baseOpts.ItemScopes) == len(inputs) {
			batchOpts.OwnerID = ""
			batchOpts.ComputerID = ""
			batchOpts.ItemScopes = baseOpts.ItemScopes[start:end]
		}
		done := s.store.retrievalTimer(retrievalVectorEmbed)
		vecs, err := s.store.embedWithUsage(ctx, emb, batchOpts, inputs[start:end])
		done(baseOpts.Shape, end-start, err)
		if err == nil {
			copy(out[start:end], vecs)
			if between != nil {
				if berr := between(); berr != nil {
					return nil, nil, nil, berr
				}
			}
			continue
		}
		if ctx.Err() != nil {
			return nil, nil, nil, ctx.Err()
		}
		if herr := emb.Health(ctx); herr != nil {
			return nil, nil, nil, fmt.Errorf("%w: %v", errEmbedderDown, herr)
		}
		for i := start; i < end; i++ {
			retryOpts := batchOpts
			retryOpts.Attempt = 2
			retryOpts.ItemScopes = nil
			retryOpts.parentInFlight = parentInFlight
			if len(baseOpts.ItemScopes) == len(inputs) {
				retryOpts.OwnerID = baseOpts.ItemScopes[i].OwnerID
				retryOpts.ComputerID = baseOpts.ItemScopes[i].ComputerID
			}
			one, err := s.store.embedWithUsage(ctx, emb, retryOpts, inputs[i:i+1])
			if err == nil {
				out[i] = one[0]
				continue
			}
			if ctx.Err() != nil {
				return nil, nil, nil, ctx.Err()
			}
			if herr := emb.Health(ctx); herr != nil {
				return nil, nil, nil, fmt.Errorf("%w: %v", errEmbedderDown, herr)
			}
			switch classifyEmbedOutcome(err) {
			case effectRefused:
				log.Printf("corpusd vectors embed refused shape=%s err=%v", baseOpts.Shape, err)
				if refusals == nil {
					refusals = map[int]string{}
				}
				refusals[i] = clipRunes(strings.TrimSpace(err.Error()), 200)
			case effectDown:
				return nil, nil, nil, fmt.Errorf("%w: the server answered %v", errEmbedderDown, err)
			default:
				if failed == nil {
					failed = map[int]error{}
				}
				failed[i] = err
			}
		}
		if between != nil {
			if berr := between(); berr != nil {
				return nil, nil, nil, berr
			}
		}
	}
	return out, refusals, failed, nil
}

// RunVectorPass derives the gap and embeds it: stories, then captures, then
// the sweeps that remove vectors whose text is no longer public. It returns
// when the gap it found is closed, the context ends, or the embedder fails.
func (s *Service) RunVectorPass(ctx context.Context) (VectorPassResult, error) {
	return s.runVectorPass(ctx, vectorInboxCheckEvery, vectorIdleInterval)
}

// runVectorPass is RunVectorPass with the two timings it needs given, so the
// worker passes the values it read once at start. Between embed batches, at most
// once per checkEvery, the pass asks whether the spool inbox holds a file the
// next pass would take (vectorInboxHasFileForPass; a waiter tried less than
// idleInterval ago does not count, which bounds the passes a permanently waiting
// file can cause to one per idleInterval) and, if so, returns early with
// Yielded set, so a file placed during a long pass is not left waiting for it.
func (s *Service) runVectorPass(ctx context.Context, checkEvery, idleInterval time.Duration) (VectorPassResult, error) {
	var res VectorPassResult
	if s == nil || s.store == nil {
		return res, errors.New("vectors: nil service")
	}
	if err := s.store.ensureVectorTables(ctx); err != nil && (!s.store.VectorsReady() || s.store.vec.unsupportedReason() != "") {
		return res, err
	}
	// The story mark decides whether the story sweep is due and is reused by
	// the story walk below. A story mark error must not skip the capture
	// sweep, which runs every pass and needs no story mark; it fails the pass
	// after that sweep.
	mark, markErr := vectorStoryMark(s, ctx)
	if markErr != nil {
		log.Printf("corpusd vectors story mark: %v", markErr)
	}
	// The capture sweep runs every pass; the story sweep runs hourly or when
	// the story mark changed. Neither needs the embedder.
	sweepStories := markErr == nil && s.storySweepDue(mark)
	removed, err := s.store.sweepVectors(ctx, sweepStories)
	res.Removed += removed
	if err != nil {
		return res, err
	}
	if markErr != nil {
		return res, fmt.Errorf("vectors: story mark: %w", markErr)
	}
	if sweepStories {
		s.storySweepAt = time.Now()
		s.storySweepMark = mark
	}
	emb := s.store.embedder()
	if emb == nil {
		return res, fmt.Errorf("%w: no embedder configured", errEmbedderDown)
	}
	if err := emb.Health(ctx); err != nil {
		return res, fmt.Errorf("%w: %v", errEmbedderDown, err)
	}
	// A file waiting in the spool inbox is imported before the gap work, so the
	// gap it leaves is what the worker then fills.
	taken, ierr := s.ProcessVectorInbox(ctx)
	if taken > 0 {
		s.vecIdle = vecIdleMark{}
		res.Imports += taken
	}
	if ierr != nil {
		if errors.Is(ierr, errEmbedderDown) {
			return res, ierr
		}
		log.Printf("corpusd vectors inbox: %v", ierr)
	}
	// The ids the write path named (captures first, then stories, takes,
	// clips and new transcripts) go before the gap work and again between
	// every step and every embed batch below. What a step cannot embed now is
	// in the gap the pass derives.
	served := 0
	servedSkipped := map[string]bool{}
	var refusedStories, refusedCaptures int64
	serve := func() error {
		nref, err := s.serveNamedFast(ctx, &res, servedSkipped)
		refusedCaptures += int64(nref)
		served = res.Served
		return err
	}
	if err := serve(); err != nil {
		return res, err
	}
	model := embedder.ModelHash
	started := time.Now()
	lastLog := started

	// Stories, newest first. An idle pass costs one row and two counts: when
	// the newest publication and the counts of publications and versions are
	// what the last complete walk saw, the walk (a publication's edge read each)
	// is not repeated. The mark is a hint derived from the tables and held in
	// this process only; a restart walks once.
	refusedCounts, err := s.store.vectorRefusedCountsAll(ctx, model)
	if err != nil {
		return res, err
	}
	refusedStories, refusedCaptures = refusedCounts.Stories, refusedCounts.Captures
	refusedTakes, refusedPassages, refusedClips := refusedCounts.Takes, refusedCounts.PodcastPassages, refusedCounts.PodcastClips
	var gap []storyVersionRef
	walk := !(s.vecIdle.valid && s.vecIdle.mark == mark)
	storyWant, storyHave := s.vecIdle.want, s.vecIdle.have
	if walk {
		if gap, err = s.storyVersionGap(ctx, model); err != nil {
			return res, fmt.Errorf("vectors: list stories: %w", err)
		}
		if storyHave, err = s.store.storyVersionsHeld(ctx, model); err != nil {
			return res, err
		}
		storyWant = storyHave + int64(len(gap))
	}
	res.StoryGap = int64(len(gap))
	s.logPassNewTableStatus(ctx)
	if walk || res.StoryGap == 0 {
		logVectorStatusLine(s.store.storyTableStatus(ctx, time.Now().UTC(), storyHave, storyWant, res.StoryGap, refusedStories))
	}
	s.store.vec.remaining.Store(res.StoryGap)
	if res.StoryGap > 0 {
		log.Printf("corpusd vectors pass start stories=%d", res.StoryGap)
	}
	var embeddedTotal atomic.Int64
	progress := func(kind string) {
		if time.Since(lastLog) < vectorProgressEvery {
			return
		}
		lastLog = time.Now()
		el := time.Since(started).Seconds()
		rate := 0.0
		if el > 0 {
			rate = float64(embeddedTotal.Load()) / el
		}
		log.Printf("corpusd vectors embed kind=%s remaining=%d rate=%.2f/s elapsed=%.0fs", kind, s.store.vec.remaining.Load(), rate, el)
	}
	lastInboxCheck := time.Now()
	yieldToInbox := func() bool {
		if time.Since(lastInboxCheck) < checkEvery {
			return false
		}
		lastInboxCheck = time.Now()
		if !s.vectorInboxHasFileForPass(idleInterval) {
			return false
		}
		s.vecIdle = vecIdleMark{}
		res.Yielded = true
		log.Printf("corpusd vectors pass yields to the inbox remaining=%d", s.store.vec.remaining.Load())
		return true
	}
	og := s.ogStore()
	if err := serve(); err != nil {
		return res, err
	}
	if walk {
		logEmbedGap("stories", started, 0, storyHave, storyWant, refusedStories)
	}
	batchStart, batchRows, batchUnits := time.Now(), 0, 0
	storyErrs := 0
	for _, ref := range gap {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		n, nref, err := s.embedStoryVersionWith(ctx, og, ref, vectorPathBackfill, serve)
		s.store.vec.remaining.Add(-1)
		switch {
		case errors.Is(err, errEmbedderDown) || ctx.Err() != nil:
			if ctx.Err() != nil {
				return res, ctx.Err()
			}
			return res, err
		case err != nil:
			res.Skipped++
			storyErrs++
			storyWant--
			log.Printf("corpusd vectors story version=%s skipped err=%v", ref.VersionID, err)
		case n+nref > 0:
			res.StoryVersions++
			res.StoryPassages += n
			res.Refused += nref
			refusedStories += int64(nref)
			storyHave++
			batchRows += n
			embeddedTotal.Add(int64(n))
		default:
			res.Skipped++ // not public, or no passages
			storyWant--
		}
		if batchUnits++; batchUnits >= vectorBatch {
			logEmbedGap("stories", batchStart, batchRows, storyHave, storyWant, refusedStories)
			batchStart, batchRows, batchUnits = time.Now(), 0, 0
		}
		progress("story")
		if yieldToInbox() {
			return res, nil
		}
		if err := serve(); err != nil {
			return res, err
		}
	}
	if batchUnits > 0 || len(gap) > 0 {
		logEmbedGap("stories", batchStart, batchRows, storyHave, storyWant, refusedStories)
	}
	if walk && storyErrs == 0 {
		// The held count is read after the writes of this walk; the rest of
		// the mark before it, so a publication that arrived meanwhile shows.
		if err := s.store.corpus().QueryRowContext(ctx, `SELECT COUNT(*) FROM vec_story_passages WHERE model = ?`, model).Scan(&mark.held); err != nil {
			return res, err
		}
		s.vecIdle = vecIdleMark{valid: true, mark: mark, want: storyWant, have: storyHave}
	}

	takeGap, err := s.store.takeGapCount(ctx, model)
	if err != nil {
		return res, err
	}
	res.TakeGap = takeGap
	passGapEpisodes, clipGap, err := s.store.podcastGapCounts(ctx, model)
	if err != nil {
		return res, err
	}
	res.PodcastGap = passGapEpisodes
	s.store.vec.remaining.Store(res.TakeGap + passGapEpisodes + clipGap)

	// Takes, newest first. One vector per live, non-drill take.
	if res.TakeGap > 0 || walk {
		takeHave, herr := s.store.takesHeld(ctx, model)
		if herr != nil {
			return res, herr
		}
		takeWant := takeHave + res.TakeGap
		if res.TakeGap > 0 {
			logEmbedGap("takes", started, 0, takeHave, takeWant, refusedTakes)
		}
		var afterTake *time.Time
		afterTakeID := ""
		for res.TakeGap > 0 {
			if err := serve(); err != nil {
				return res, err
			}
			page, err := s.store.takeGapBatch(ctx, model, afterTake, afterTakeID, vectorGapPage)
			if err != nil {
				return res, err
			}
			if len(page) == 0 {
				break
			}
			last := page[len(page)-1]
			afterTake, afterTakeID = &last.UpdatedAt, last.ID
			for start := 0; start < len(page); start += vectorBatch {
				if err := ctx.Err(); err != nil {
					return res, err
				}
				rows := page[start:min(start+vectorBatch, len(page))]
				ids := make([]string, len(rows))
				for i := range rows {
					ids[i] = rows[i].ID
				}
				haveMap, herr := s.store.takeIDsWithVector(ctx, ids, model)
				if herr != nil {
					return res, herr
				}
				var todo []string
				for _, r := range rows {
					if !haveMap[r.ID] {
						todo = append(todo, r.ID)
					}
				}
				batchAt := time.Now()
				n, nref, sk, err := s.embedTakeBatch(ctx, og, todo, vectorPathBackfill, serve)
				s.store.vec.remaining.Add(-int64(len(todo)))
				res.Takes += n
				res.Skipped += sk
				res.Refused += nref
				refusedTakes += int64(nref)
				takeHave += int64(n + nref)
				takeWant -= int64(sk)
				embeddedTotal.Add(int64(n))
				logEmbedGap("takes", batchAt, n, takeHave, takeWant, refusedTakes)
				if err != nil {
					return res, err
				}
				progress("take")
				if yieldToInbox() {
					return res, nil
				}
				if err := serve(); err != nil {
					return res, err
				}
			}
			if len(page) < vectorGapPage {
				break
			}
		}
	}

	// Captures, newest first. The keyset cursor passes over a capture that
	// cannot have a vector (owner-private, no title and no text) once.
	// Counted here and not at the start: what is named while the stories are
	// embedded is embedded by serve, so an earlier count names captures that
	// have their vector by now. Nothing is served between the count and the
	// first page.
	if err := serve(); err != nil {
		return res, err
	}
	if res.CaptureGap, err = s.store.captureGapCount(ctx, model); err != nil {
		return res, err
	}
	s.store.vec.remaining.Store(res.CaptureGap + res.TakeGap + passGapEpisodes + clipGap)
	capHave, err := s.store.capturesHeld(ctx, model)
	if err != nil {
		return res, err
	}
	capWant := capHave + res.CaptureGap
	logVectorStatusLine(s.store.captureTableStatus(ctx, time.Now().UTC(), capHave, capWant, res.CaptureGap, refusedCaptures))
	if res.CaptureGap > 0 || walk {
		logEmbedGap("captures", started, 0, capHave, capWant, refusedCaptures)
	}
	var afterEff *time.Time
	afterID := ""
	// No gap, no walk: a capture written since the count was named to the
	// worker by its id (runCaptureIDStep), and the next pass counts again.
	for res.CaptureGap > 0 {
		if err := serve(); err != nil {
			return res, err
		}
		servedAtPage := served
		page, err := s.store.captureGapBatch(ctx, model, afterEff, afterID, vectorGapPage)
		if err != nil {
			return res, err
		}
		if len(page) == 0 {
			break
		}
		last := page[len(page)-1]
		afterEff, afterID = &last.Eff, last.ID
		// The page is a snapshot. embedCaptureBatch re-checks each row's
		// eligibility (sqlEligibleCaptures) just before embedding and skips one
		// that is no longer eligible, and writeCaptureVectors upserts by capture
		// id, so a row that got a vector meanwhile is only overwritten with the
		// same model's row; a stale page cannot write a vector for an ineligible
		// capture.
		for start := 0; start < len(page); start += vectorBatch {
			if err := ctx.Err(); err != nil {
				return res, err
			}
			rows := page[start:min(start+vectorBatch, len(page))]
			// The whole slice leaves the gap here: what serve embedded, too.
			s.store.vec.remaining.Add(-int64(len(rows)))
			if served != servedAtPage {
				all := len(rows)
				// Something was served since the page was read: a row of it may
				// have its vector already.
				if rows, err = s.store.withoutVector(ctx, rows, model); err != nil {
					return res, err
				}
				capHave += int64(all - len(rows))
			}
			if len(servedSkipped) > 0 && len(rows) > 0 {
				var kept []captureGapRow
				for _, r := range rows {
					if servedSkipped[r.ID] {
						capWant--
						continue
					}
					kept = append(kept, r)
				}
				rows = kept
			}
			batchAt := time.Now()
			var n, skipped, nref int
			if len(rows) > 0 {
				n, skipped, nref, err = s.embedCaptureBatch(ctx, rows, nil)
				s.addWriteCount(vectorPathBackfill, &s.store.vec.writes.Captures, n+nref)
			}
			res.Captures += n
			res.Skipped += skipped
			res.Refused += nref
			refusedCaptures += int64(nref)
			capHave += int64(n + nref)
			capWant -= int64(skipped)
			embeddedTotal.Add(int64(n))
			logEmbedGap("captures", batchAt, n, capHave, capWant, refusedCaptures)
			if err != nil {
				return res, err
			}
			progress("capture")
			if yieldToInbox() {
				return res, nil
			}
			if err := serve(); err != nil {
				return res, err
			}
		}
		if len(page) < vectorGapPage {
			break // a short page is the end of the gap
		}
	}

	// Podcast backfill: missing clips and transcripts newest first. Each
	// transcript's passages are embedded in batches of four and the named ids
	// are served between batches, so a capture never waits behind an episode.
	if passGapEpisodes > 0 || clipGap > 0 {
		passHave, clipHave, pherr := s.store.podcastHeld(ctx, model)
		if pherr != nil {
			return res, pherr
		}
		passWant := passHave + passGapEpisodes
		clipWant := clipHave + clipGap
		logEmbedGap("podcast_passages", started, 0, passHave, passWant, refusedPassages)
		logEmbedGap("podcast_clips", started, 0, clipHave, clipWant, refusedClips)
		var afterUpd *time.Time
		afterPodID := ""
		var clipBuf []string
		flushClips := func() error {
			if len(clipBuf) == 0 {
				return nil
			}
			ids := clipBuf
			clipBuf = nil
			haveMap, herr := s.store.clipIDsWithVector(ctx, ids, model)
			if herr != nil {
				return herr
			}
			var todo []string
			for _, id := range ids {
				if !haveMap[id] {
					todo = append(todo, id)
				}
			}
			if len(todo) == 0 {
				return nil
			}
			at := time.Now()
			n, nref, sk, err := s.embedClipBatch(ctx, og, todo, vectorPathBackfill, serve)
			s.store.vec.remaining.Add(-int64(len(todo)))
			res.PodcastClips += n
			res.Skipped += sk
			res.Refused += nref
			refusedClips += int64(nref)
			clipHave += int64(n + nref)
			clipWant -= int64(sk)
			embeddedTotal.Add(int64(n))
			logEmbedGap("podcast_clips", at, n, clipHave, clipWant, refusedClips)
			return err
		}
		for passGapEpisodes+clipGap > 0 {
			if err := serve(); err != nil {
				return res, err
			}
			page, err := s.store.podcastGapBatch(ctx, model, afterUpd, afterPodID, vectorGapPage)
			if err != nil {
				return res, err
			}
			if len(page) == 0 {
				break
			}
			last := page[len(page)-1]
			afterUpd, afterPodID = &last.UpdatedAt, last.ID
			for i, r := range page {
				if err := ctx.Err(); err != nil {
					return res, err
				}
				if r.Kind == string(ogKindPodcastClip) {
					clipBuf = append(clipBuf, r.ID)
					if len(clipBuf) >= vectorBatch || i == len(page)-1 {
						if err := flushClips(); err != nil {
							return res, err
						}
					}
					continue
				}
				if err := flushClips(); err != nil {
					return res, err
				}
				at := time.Now()
				epCanonical := r.ID
				if r.Kind == string(ogKindPodcastTranscript) {
					if got, cerr := episodeCanonicalFromTranscript(r.ID); cerr == nil {
						epCanonical = got
					}
				}
				haveNow, herr := s.store.episodeIDsWithVector(ctx, []string{epCanonical}, model)
				if herr != nil {
					return res, herr
				}
				if haveNow[epCanonical] {
					// A concurrent import wrote it since this page was read.
					s.store.vec.remaining.Add(-1)
					passHave++
					passWant--
					continue
				}
				n, nref, ok, err := s.embedPodcastEpisode(ctx, og, epCanonical, vectorPathBackfill, serve)
				s.store.vec.remaining.Add(-1)
				if err != nil {
					if ctx.Err() != nil {
						return res, ctx.Err()
					}
					if errors.Is(err, errEmbedderDown) {
						return res, err
					}
					res.Skipped++
					passWant--
					log.Printf("corpusd vectors transcript episode=%s skipped err=%v", r.ID, err)
				} else if !ok {
					res.Skipped++
					passWant--
				} else {
					res.PodcastPassages += n
					res.Refused += nref
					refusedPassages += int64(nref)
					passHave++
					passWant--
					embeddedTotal.Add(int64(n))
				}
				logEmbedGap("podcast_passages", at, n, passHave, passWant, refusedPassages)
				progress("podcast_passage")
				if yieldToInbox() {
					return res, nil
				}
				if err := serve(); err != nil {
					return res, err
				}
			}
			if err := flushClips(); err != nil {
				return res, err
			}
			if len(page) < vectorGapPage {
				break
			}
		}
	}

	s.store.vec.remaining.Store(0)
	if err := s.backfillCorpusImageVectors(ctx, emb); err != nil {
		return res, fmt.Errorf("vectors: backfill image corpus: %w", err)
	}
	if res.Worked() || res.Skipped > 0 {
		el := time.Since(started).Seconds()
		rate := 0.0
		if el > 0 {
			rate = float64(res.StoryPassages+res.Captures) / el
		}
		log.Printf("corpusd vectors pass done story_versions=%d story_passages=%d captures=%d skipped=%d removed=%d remaining=0 rate=%.2f/s elapsed=%.0fs",
			res.StoryVersions, res.StoryPassages, res.Captures, res.Skipped, res.Removed, rate, el)
	}
	return res, nil
}

// embedStoryVersion embeds every passage of one published version and writes
// them in one transaction, replacing any rows the version had (another model's).
// A passage the embedder refuses is written as a row without a vector and with
// the reason, so the version is whole in the table, is not in the gap, and the
// model is not asked again until the model changes; a search finds the
// version's other passages and never that one. It returns the passages
// embedded, 0 for a version that must not have vectors.
func (s *Service) embedStoryVersion(ctx context.Context, og *ObjectGraphStore, ref storyVersionRef) (embedded, refused int, err error) {
	return s.embedStoryVersionWith(ctx, og, ref, vectorPathBackfill, nil)
}

type storyVectorRow struct {
	StoryID, VersionID string
	Ordinal            int
	TextSHA            string
	Day                time.Time
	PublishMode        string
	// Vec is nil for a passage the embedder refused; Refused says why.
	Vec     []float32
	Refused string
}

// vecParam is a vector as a statement parameter: its text form, or an empty
// string (NULLIF turns it into NULL) for a refused passage.
func vecParam(v []float32) string {
	if v == nil {
		return ""
	}
	return vecLiteral(v)
}

// writeStoryVersionVectors replaces a version's rows with rows, whole. Two
// writers of one version (the worker and an import, or two corpusd processes
// at a deploy overlap) do not abort each other: the second's inserts update
// the first's rows.
func (s *Store) writeStoryVersionVectors(ctx context.Context, storyID, versionID string, rows []storyVectorRow) (err error) {
	done := s.retrievalTimer(retrievalVectorWrite)
	defer func() { done("story", len(rows), err) }()
	tx, err := s.corpus().BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	// One writer of a version at a time: concurrent delete-and-insert of the
	// same rows can deadlock on lock order (seen with eight writers). The lock
	// ends with the transaction.
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended(?, 7330212470813))`, versionID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM vec_story_passages WHERE version_id = ?`, versionID); err != nil {
		return err
	}
	for _, r := range rows {
		mode := r.PublishMode
		if mode == "" {
			mode = PublishModeAuto
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO vec_story_passages (story_id, version_id, ordinal, text_sha, day, model, embedding, refused, embedded_on, publish_mode)
			VALUES (?, ?, ?, ?, ?::date, ?, NULLIF(?, '')::halfvec(256), ?, (now() AT TIME ZONE 'UTC')::date, ?)
			ON CONFLICT (story_id, version_id, ordinal) DO UPDATE SET text_sha = EXCLUDED.text_sha, day = EXCLUDED.day, model = EXCLUDED.model,
				embedding = EXCLUDED.embedding, refused = EXCLUDED.refused, embedded_on = EXCLUDED.embedded_on, publish_mode = EXCLUDED.publish_mode`,
			storyID, versionID, r.Ordinal, r.TextSHA, r.Day.UTC().Format("2006-01-02"), embedder.ModelHash, vecParam(r.Vec), r.Refused, mode); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// embedCaptureBatch embeds the captures of rows that may have a vector and
// writes them. skipped counts the ones that may not or could not; when
// skippedOut is non-nil, their capture ids are recorded in it.
func (s *Service) embedCaptureBatch(ctx context.Context, rows []captureGapRow, skippedOut map[string]bool) (written, skipped, refused int, err error) {
	return s.embedCaptureBatchWithSource(ctx, rows, skippedOut, CaptureReadySourceWorkerBackfill)
}

func (s *Service) embedCaptureBatchWithSource(ctx context.Context, rows []captureGapRow, skippedOut map[string]bool, readySource string) (written, skipped, refused int, err error) {
	markSkipped := func(id string) {
		skipped++
		if skippedOut != nil {
			skippedOut[id] = true
		}
	}
	ids := make([]string, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	objs, err := s.store.captureObjectsByIDAny(ctx, ids)
	if err != nil {
		return 0, 0, 0, err
	}
	type item struct {
		obj           objectgraph.Object
		lead, title   string
		input, textID string
	}
	var batchObjs []objectgraph.Object
	for _, r := range rows {
		if obj, ok := objs[r.ID]; ok {
			batchObjs = append(batchObjs, obj)
		}
	}
	okSQL, err := s.store.sqlEligibleCaptures(ctx, batchObjs)
	if err != nil {
		return 0, 0, 0, err
	}
	var items []item
	// Captures the predicate keeps but that have nothing to embed are recorded
	// as refused, so they leave the gap (and the remaining count) for good.
	var norow []captureVectorRow
	record := func(obj objectgraph.Object, why string) {
		norow = append(norow, captureVectorRow{ID: obj.CanonicalID, Owner: obj.OwnerID, Computer: obj.ComputerID, TextSHA: embedder.TextSHA(""), Day: captureDay(obj), Refused: why})
	}
	for _, r := range rows {
		obj, ok := objs[r.ID]
		if !ok || !okSQL[r.ID] {
			markSkipped(r.ID)
			continue
		}
		title, hash, ok := captureVectorSource(obj)
		if !ok {
			// The predicate keeps it and the Go reader cannot read its metadata:
			// unreadable is not an identified refusal, so it is skipped and read
			// again next pass.
			markSkipped(r.ID)
			log.Printf("corpusd vectors capture=%s skipped: its metadata cannot be read now", r.ID)
			continue
		}
		lead, err := captureLeadPassage(s.captureBodies, hash)
		if err != nil {
			markSkipped(r.ID)
			log.Printf("corpusd vectors capture=%s skipped: read text: %v", r.ID, err)
			continue
		}
		if title == "" && strings.TrimSpace(lead) == "" {
			record(obj, "empty: no title and no text")
			continue
		}
		items = append(items, item{obj: obj, lead: lead, title: title, input: embedder.DocumentInput(title, lead), textID: embedder.TextSHA(lead)})
	}
	if len(items) == 0 {
		if err := s.store.writeCaptureVectorsWithSource(ctx, norow, readySource); err != nil {
			return 0, skipped, 0, err
		}
		return 0, skipped, len(norow), nil
	}
	if hook := s.store.vec.capturePrepHook; hook != nil {
		hook()
	}
	// Register a purge-only lifetime guard BEFORE re-validating live non-private
	// og_objects membership:
	//   - If PurgeAccountData(U) deleted U's captures before this check,
	//     livePublicCaptureIDs drops U's items before any embedder call or usage row.
	//   - If PurgeAccountData(U) deletes U's captures after this check, its
	//     subsequent PurgeEmbeddingUsageOwner(U) is guaranteed to see prepGuard
	//     and scrub U from every downstream batch/retry usage record.
	prepScopes := make([]embedItemScope, len(items))
	prepObjs := make([]objectgraph.Object, len(items))
	for i, it := range items {
		prepScopes[i] = embedItemScope{OwnerID: it.obj.OwnerID, ComputerID: it.obj.ComputerID}
		prepObjs[i] = it.obj
	}
	prepGuard := s.store.beginEmbedUsagePurgeGuard(collectEmbedOwners("", prepScopes))
	defer s.store.finishEmbedUsageInFlight(prepGuard)

	liveIDs, err := s.store.livePublicCaptureIDs(ctx, prepObjs)
	if err != nil {
		return 0, skipped, 0, err
	}
	liveItems := items[:0]
	for _, it := range items {
		if scope, ok := liveIDs[it.obj.CanonicalID]; !ok || scope.OwnerID != it.obj.OwnerID || scope.ComputerID != it.obj.ComputerID {
			markSkipped(it.obj.CanonicalID)
			continue
		}
		liveItems = append(liveItems, it)
	}
	items = liveItems
	if len(items) == 0 {
		if err := s.store.writeCaptureVectorsWithSource(ctx, norow, readySource); err != nil {
			return 0, skipped, 0, err
		}
		return 0, skipped, len(norow), nil
	}
	// Preserve original single batched dispatch (even across mixed owners) so
	// accounting never multiplies upstream embedder calls. Per-scope attribution
	// is detached into embedding_usage_scopes while the shared cost is recorded once.
	inputs := make([]string, len(items))
	scopes := make([]embedItemScope, len(items))
	for i, it := range items {
		inputs[i] = it.input
		scopes[i] = embedItemScope{OwnerID: it.obj.OwnerID, ComputerID: it.obj.ComputerID}
	}
	vecs, refusals, failed, err := s.embedInputsBetweenWith(ctx, embedCallOpts{
		Shape: "capture", Caller: readySource, Unit: EmbedderUnitBulk,
		ItemScopes: scopes, parentInFlight: prepGuard,
	}, inputs, nil)
	if err != nil {
		return 0, skipped, 0, err
	}
	out := norow
	refused = len(norow)
	embedded := 0
	for i, it := range items {
		if ferr, bad := failed[i]; bad {
			// Left out of this pass, tried again next: one line per capture per
			// pass, and passes that do no other work are 5 minutes apart.
			markSkipped(it.obj.CanonicalID)
			log.Printf("corpusd vectors capture=%s could not be embedded now (tried again next pass): %v", it.obj.CanonicalID, ferr)
			continue
		}
		out = append(out, captureVectorRow{ID: it.obj.CanonicalID, Owner: it.obj.OwnerID, Computer: it.obj.ComputerID, TextSHA: it.textID, Day: captureDay(it.obj), Vec: vecs[i], Refused: refusals[i]})
		if vecs[i] != nil {
			embedded++
		} else {
			refused++
		}
	}
	if err := s.store.writeCaptureVectorsWithSource(ctx, out, readySource); err != nil {
		return 0, skipped, 0, err
	}
	return embedded, skipped, refused, nil
}

type captureVectorRow struct {
	ID, Owner, Computer, TextSHA string
	Day                          time.Time
	Vec                          []float32
	Refused                      string
}

func (s *Store) writeCaptureVectors(ctx context.Context, rows []captureVectorRow) (err error) {
	return s.writeCaptureVectorsWithSource(ctx, rows, CaptureReadySourceWorkerBackfill)
}

func (s *Store) writeCaptureVectorsWithSource(ctx context.Context, rows []captureVectorRow, readySource string) (err error) {
	if len(rows) == 0 {
		return nil
	}
	if readySource == "" {
		readySource = CaptureReadySourceWorkerBackfill
	}
	if err := s.ensureCaptureReadinessTable(ctx); err != nil {
		// Readiness table creation failure must never block writing vectors.
		s.vec.readinessWriteErrors.Add(1)
		log.Printf("corpusd capture_readiness ensure before vector write: %v", err)
	}
	done := s.retrievalTimer(retrievalVectorWrite)
	defer func() { done("capture", len(rows), err) }()
	// Rows in key order, so two writers of overlapping batches lock in the
	// same order.
	rows = append([]captureVectorRow(nil), rows...)
	sort.Slice(rows, func(i, j int) bool { return rows[i].ID < rows[j].ID })
	tx, err := s.corpus().BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var readyEvents []captureVectorReadyEvent
	for _, r := range rows {
		// Transactionally verify and FOR SHARE-lock the live non-private source
		// capture in og_objects (in sorted canonical_id order) so an in-flight
		// vector batch serializes against BOTH deletes (FOR UPDATE) AND non-key
		// metadata/tombstone/superseded_by updates (FOR NO KEY UPDATE from
		// PutObject/PutBatch), preventing resurrection or privacy races even on
		// historic uncatalogued captures with no capture_readiness row.
		var rawMeta string
		if err := tx.QueryRowContext(ctx, `SELECT COALESCE(metadata, '') FROM og_objects
			WHERE canonical_id = ? AND object_kind = ? AND owner_id = ? AND computer_id = ?
			  AND NOT tombstone AND COALESCE(superseded_by, '') = ''
			FOR SHARE`,
			r.ID, string(objectgraph.WebCaptureObjectKind), r.Owner, r.Computer).Scan(&rawMeta); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			return err
		}
		if captureMetadataIsOwnerPrivate([]byte(rawMeta)) {
			continue
		}
		var inserted bool
		if err := tx.QueryRowContext(ctx, `INSERT INTO vec_captures (capture_id, owner_id, computer_id, text_sha, day, model, embedding, refused, embedded_on)
			VALUES (?, ?, ?, ?, ?::date, ?, NULLIF(?, '')::halfvec(256), ?, (now() AT TIME ZONE 'UTC')::date)
			ON CONFLICT (capture_id) DO UPDATE SET owner_id = EXCLUDED.owner_id, computer_id = EXCLUDED.computer_id, text_sha = EXCLUDED.text_sha,
				day = EXCLUDED.day, model = EXCLUDED.model, embedding = EXCLUDED.embedding, refused = EXCLUDED.refused, embedded_on = EXCLUDED.embedded_on
			RETURNING (xmax = 0)`,
			r.ID, r.Owner, r.Computer, r.TextSHA, r.Day.UTC().Format("2006-01-02"), embedder.ModelHash, vecParam(r.Vec), r.Refused).Scan(&inserted); err != nil {
			return err
		}
		if inserted {
			reason := CaptureReadyReasonVectorStored
			errClass := ""
			if r.Vec == nil {
				reason = CaptureReadyReasonVectorRefused
				errClass = sanitizeCaptureRefusalClass(r.Refused)
			}
			readyEvents = append(readyEvents, captureVectorReadyEvent{
				CaptureID:  r.ID,
				OwnerID:    r.Owner,
				ComputerID: r.Computer,
				Reason:     reason,
				ErrorClass: errClass,
				Source:     readySource,
				Model:      embedder.ModelHash,
			})
		}
	}
	// Record first vector readiness inside the same transaction via SAVEPOINT
	// so normal writes commit vec_captures + capture_readiness atomically while
	// any readiness table failure rolls back only the savepoint and never blocks
	// vector storage.
	if len(readyEvents) > 0 && s.retrievalState.captureReadinessReady.Load() {
		s.recordCaptureVectorReadyTxSavepoint(ctx, tx, readyEvents)
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.confirmCaptureVisibility(ctx, readyEvents)
	return nil
}

// livePublicCaptureIDs re-validates that each capture in objs is still a live,
// non-private row in og_objects owned by the same owner_id. Used right after
// registering a purge lifetime guard in embedCaptureBatchWithSource so captures
// purged or privatized during preparation are dropped before embedding.
func (s *Store) livePublicCaptureIDs(ctx context.Context, objs []objectgraph.Object) (map[string]embedItemScope, error) {
	out := map[string]embedItemScope{}
	if len(objs) == 0 {
		return out, nil
	}
	wanted := make(map[string]embedItemScope, len(objs))
	args := make([]any, 0, len(objs)+1)
	args = append(args, string(objectgraph.WebCaptureObjectKind))
	ph := make([]string, 0, len(objs))
	for _, obj := range objs {
		if _, dup := wanted[obj.CanonicalID]; dup {
			continue
		}
		wanted[obj.CanonicalID] = embedItemScope{OwnerID: obj.OwnerID, ComputerID: obj.ComputerID}
		args = append(args, obj.CanonicalID)
		ph = append(ph, "?")
	}
	rows, err := s.corpus().QueryContext(ctx, `SELECT canonical_id, owner_id, computer_id, COALESCE(metadata, '')
		FROM og_objects
		WHERE object_kind = ? AND canonical_id IN (`+strings.Join(ph, ",")+`)
		  AND NOT tombstone AND COALESCE(superseded_by, '') = ''`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, owner, computer, rawMeta string
		if err := rows.Scan(&id, &owner, &computer, &rawMeta); err != nil {
			return nil, err
		}
		if wanted[id].OwnerID != owner || wanted[id].ComputerID != computer || captureMetadataIsOwnerPrivate([]byte(rawMeta)) {
			continue
		}
		out[id] = embedItemScope{OwnerID: owner, ComputerID: computer}
	}
	return out, rows.Err()
}

// captureObjectsByIDAny reads capture objects by id whatever their scope (the
// worker has no request to scope by; each object carries its own).
func (s *Store) captureObjectsByIDAny(ctx context.Context, ids []string) (map[string]objectgraph.Object, error) {
	out := map[string]objectgraph.Object{}
	if len(ids) == 0 {
		return out, nil
	}
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	args = append(args, string(objectgraph.WebCaptureObjectKind))
	rows, err := s.corpus().QueryContext(ctx, `SELECT canonical_id, owner_id, computer_id, metadata, tombstone, superseded_by, created_at, updated_at
		FROM og_objects WHERE canonical_id IN (?`+strings.Repeat(",?", len(ids)-1)+`) AND object_kind = ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		obj := objectgraph.Object{ObjectKind: objectgraph.WebCaptureObjectKind}
		var meta string
		var superseded sql.NullString
		if err := rows.Scan(&obj.CanonicalID, &obj.OwnerID, &obj.ComputerID, &meta, &obj.Tombstone, &superseded, &obj.CreatedAt, &obj.UpdatedAt); err != nil {
			return nil, err
		}
		obj.Metadata = json.RawMessage(meta)
		obj.SupersededBy = superseded.String
		out[obj.CanonicalID] = obj
	}
	return out, rows.Err()
}

// ---- eligibility and sweeps ----

// The predicates below are the one statement of which vectors may be returned
// and which must be removed. A search filters by them in the same statement
// that reads the index, so removal latency cannot leak a private capture's id
// or a withdrawn story's passages; the sweep deletes by their negation, at the
// start of every pass and without the embedder. A capture's vector is
// eligible while its object is not tombstoned or superseded, belongs to the
// row's owner and computer, and carries no owner-private label (the full-text
// index's exclusion, taken conservatively: the label's prefix anywhere in the
// metadata text hides the capture). A story passage's is eligible while its
// version and publication are not tombstoned and the publication is published
// with a route, and no policy object of the version fails the read route's test
// (service_publication_read.go:465-481 with publicationAccessPolicyAllowsPublicRoute:
// access_policy_json absent, empty, malformed or not public is NOT public; a
// version with no policy object is the default, public). The CASE keeps
// malformed data from raising; TestVectorSQLPolicyAgreesWithTheReadRoute runs
// the same inputs through both so they cannot drift. The manifest's policy,
// the Mac export's source, is checked in Go when vectors are written.
//
// The capture predicate ends in OFFSET 0, which changes no result: it is
// PostgreSQL's fence against pulling an EXISTS up into a join. Pulled up, the
// planner drove the worker's gap count on the paper from og_objects (it
// estimated 2 eligible web captures, there were 221,335) into an index range
// of proj_capture_index holding every capture of the computer, a quadratic
// nested loop that ran 25 minutes without ending (2026-11-19). Fenced, the
// predicate is one primary-key read of og_objects per driving row: the same
// count took 2.3 s there. TestCaptureEligibilityIsProbedPerRowNotJoined holds
// the shape. The cost that stays: a count or a sweep over a computer's
// captures is one probe per capture, every pass.
var (
	vecCaptureEligibleSQL = `EXISTS (SELECT 1 FROM og_objects o WHERE o.canonical_id = v.capture_id AND o.object_kind = '` + string(objectgraph.WebCaptureObjectKind) + `'
		AND NOT o.tombstone AND COALESCE(o.superseded_by, '') = '' AND o.owner_id = v.owner_id AND o.computer_id = v.computer_id AND v.owner_id <> '' AND v.computer_id <> ''
		AND position('` + types.LabelOwnerPrivatePrefix + `' in o.metadata) = 0 OFFSET 0)`
	vecStoryPublicSQL = `(EXISTS (SELECT 1 FROM og_objects ver WHERE ver.canonical_id = v.version_id AND NOT ver.tombstone)
		AND EXISTS (SELECT 1 FROM og_objects pub WHERE pub.canonical_id = v.story_id AND pub.object_kind = 'choir.publication' AND NOT pub.tombstone
			AND ` + vecStoryOpenSQL + `)
		AND NOT EXISTS (SELECT 1 FROM og_edges pe JOIN og_objects po ON po.canonical_id = pe.to_id
			WHERE pe.from_id = v.version_id AND pe.kind = 'has_policy' AND NOT pe.tombstone
			AND ` + vecPolicyClosedSQL + ` OFFSET 0))`
	// vecStoryEligibleSQL is the public predicate over the publication and
	// version objects alone (no vector-table reference), so a published story
	// that has no vector row yet, or a database without vec_story_passages,
	// still answers eligibility. The sweep, the writer's gap and the corpus
	// pair check use it.
	vecStoryEligibleSQL = vecStoryPublicSQL
	// vecStoryVectorEligibleSQL is the same public predicate for a
	// vec_story_passages row alias v, restricted to the default publish modes
	// (auto stories and opinion pieces; owner-mode rows never appear in a
	// default vector read).
	vecStoryVectorEligibleSQL = `(` + vecStoryPublicSQL + ` AND v.publish_mode IN ('auto','opinion'))`
	// vecStoryWritableSQL is the public predicate the writer's gap and the
	// sweep use: owner-mode rows are public too and must not be swept.
	vecStoryWritableSQL = vecStoryPublicSQL
	// vecPolicyClosedSQL says a policy object (alias po) is not public.
	vecPolicyClosedSQL = `CASE WHEN NOT pg_input_is_valid(po.metadata, 'jsonb') THEN true
				WHEN NOT pg_input_is_valid(COALESCE(po.metadata::jsonb->>'access_policy_json', ''), 'jsonb') THEN true
				WHEN COALESCE(po.metadata::jsonb->>'access_policy_json', '') = '' THEN true
				ELSE NOT (lower(btrim(COALESCE((po.metadata::jsonb->>'access_policy_json')::jsonb->>'visibility', ''))) = 'public'
					AND lower(btrim(COALESCE((po.metadata::jsonb->>'access_policy_json')::jsonb->>'route', ''))) IN ('', 'public')) END`
	// vecStoryOpenSQL says a publication (alias pub) is published with a route.
	// A malformed one is not: the planner may ask this of publications other
	// than the row's own, and one bad object must not fail every statement.
	vecStoryOpenSQL = `CASE WHEN pg_input_is_valid(pub.metadata, 'jsonb')
				THEN pub.metadata::jsonb->>'state' = 'published' AND btrim(COALESCE(pub.metadata::jsonb->>'route_path', '')) <> '' ELSE FALSE END`
)

// sqlEligibleCaptures returns which of objs satisfy vecCaptureEligibleSQL, the
// one predicate the sweep and the search use, so that the worker never writes
// a vector those would remove at once (a label the Go reader drops but the
// predicate keeps would otherwise be embedded and swept in turn).
func (s *Store) sqlEligibleCaptures(ctx context.Context, objs []objectgraph.Object) (map[string]bool, error) {
	out := map[string]bool{}
	for start := 0; start < len(objs); start += 200 {
		chunk := objs[start:min(start+200, len(objs))]
		args := make([]any, 0, 3*len(chunk))
		vals := make([]string, len(chunk))
		for i, o := range chunk {
			vals[i] = "(?::text, ?::text, ?::text)"
			args = append(args, o.CanonicalID, o.OwnerID, o.ComputerID)
		}
		rows, err := s.corpus().QueryContext(ctx, `SELECT v.capture_id FROM (VALUES `+strings.Join(vals, ",")+`) AS v(capture_id, owner_id, computer_id) WHERE `+vecCaptureEligibleSQL, args...)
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

// sqlEligibleStoryVersions returns the version ids among refs that satisfy
// vecStoryEligibleSQL.
func (s *Store) sqlEligibleStoryVersions(ctx context.Context, refs []storyVersionRef) (map[string]bool, error) {
	out := map[string]bool{}
	for start := 0; start < len(refs); start += 200 {
		chunk := refs[start:min(start+200, len(refs))]
		args := make([]any, 0, 2*len(chunk))
		vals := make([]string, len(chunk))
		for i, r := range chunk {
			vals[i] = "(?::text, ?::text)"
			args = append(args, r.StoryID, r.VersionID)
		}
		rows, err := s.corpus().QueryContext(ctx, `SELECT v.version_id FROM (VALUES `+strings.Join(vals, ",")+`) AS v(story_id, version_id) WHERE `+vecStoryWritableSQL, args...)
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

// storyVectorSweepDeleteSQL is the story vector sweep's statement. pub's
// object_kind lets idx_og_objects_kind_owner serve the publication check, and
// the policy subquery's OFFSET 0 keeps it a probe per version through
// idx_og_edges_from rather than a hashed SubPlan over every og_edges row.
func storyVectorSweepDeleteSQL() string {
	return `DELETE FROM ` + vecStoryTable + ` v WHERE NOT ` + vecStoryWritableSQL
}

// closedStoryVersions names the versions holding vectors that may no longer be
// public. It reads four sets whole (versions held, open publications, live
// versions, versions under a policy that is not public) and compares them
// here, where the predicate as a DELETE's filter was three index probes and a
// JSON parse per passage (150,000 on the paper's store, 33 s). It may name a
// version that is public; the delete asks vecStoryEligibleSQL again, so that
// predicate alone decides what goes. The held set is read first, so a version
// written meanwhile is not in it.
func (s *Store) closedStoryVersions(ctx context.Context) ([]string, error) {
	type pair struct{ story, version string }
	var held []pair
	if err := s.eachRow(ctx, `SELECT DISTINCT story_id, version_id FROM vec_story_passages`, func(rows *sql.Rows) error {
		var p pair
		err := rows.Scan(&p.story, &p.version)
		held = append(held, p)
		return err
	}); err != nil || len(held) == 0 {
		return nil, err
	}
	set := func(q string) (map[string]bool, error) {
		out := map[string]bool{}
		err := s.eachRow(ctx, q, func(rows *sql.Rows) error {
			var id string
			err := rows.Scan(&id)
			out[id] = true
			return err
		})
		return out, err
	}
	open, err := set(`SELECT pub.canonical_id FROM og_objects pub WHERE pub.object_kind = 'choir.publication' AND NOT pub.tombstone
		AND ` + vecStoryOpenSQL)
	if err != nil {
		return nil, err
	}
	live, err := set(`SELECT canonical_id FROM og_objects WHERE object_kind = 'choir.publication_version' AND NOT tombstone`)
	if err != nil {
		return nil, err
	}
	// Few policy objects serve every version, so each is judged once.
	closed, err := set(`WITH pol AS MATERIALIZED (SELECT DISTINCT to_id FROM og_edges WHERE kind = 'has_policy' AND NOT tombstone),
		shut AS MATERIALIZED (SELECT po.canonical_id FROM pol JOIN og_objects po ON po.canonical_id = pol.to_id WHERE ` + vecPolicyClosedSQL + `)
		SELECT e.from_id FROM shut JOIN og_edges e ON e.to_id = shut.canonical_id WHERE e.kind = 'has_policy' AND NOT e.tombstone`)
	if err != nil {
		return nil, err
	}
	var out []string
	named := map[string]bool{}
	for _, p := range held {
		if (!open[p.story] || !live[p.version] || closed[p.version]) && !named[p.version] {
			named[p.version] = true
			out = append(out, p.version)
		}
	}
	return out, nil
}

// eachRow runs q and calls f on each row.
func (s *Store) eachRow(ctx context.Context, q string, f func(*sql.Rows) error) error {
	rows, err := s.corpus().QueryContext(ctx, q)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := f(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

// sweepStoryVectors deletes the vectors of versions that are no longer public.
func (s *Store) sweepStoryVectors(ctx context.Context) (removed int, err error) {
	ids, err := s.closedStoryVersions(ctx)
	if err != nil {
		return 0, err
	}
	for start := 0; start < len(ids); start += 200 {
		chunk := ids[start:min(start+200, len(ids))]
		args := make([]any, len(chunk))
		for i, id := range chunk {
			args[i] = id
		}
		res, err := s.corpus().ExecContext(ctx, storyVectorSweepDeleteSQL()+` AND v.version_id IN (?`+strings.Repeat(",?", len(chunk)-1)+`)`, args...)
		if err != nil {
			return removed, err
		}
		if n, err := res.RowsAffected(); err == nil {
			removed += int(n)
		}
	}
	return removed, nil
}

// sweepVectors deletes the vectors whose text is no longer public, of the
// scheduled kinds, and returns the rows deleted. sweepStories is scheduled by
// the caller (hourly or when the story mark changed); the capture sweep runs
// each pass.
func (s *Store) sweepVectors(ctx context.Context, sweepStories bool) (n int, err error) {
	done := s.retrievalTimer(retrievalVectorSweep)
	shape := "captures"
	if sweepStories {
		shape = "both"
	}
	defer func() { done(shape, n, err) }()
	removed := 0
	if sweepStories {
		got, err := s.sweepStoryVectors(ctx)
		removed += got
		if err != nil {
			return removed, fmt.Errorf("vectors: sweep %s: %w", vecStoryTable, err)
		}
	}
	res, err := s.corpus().ExecContext(ctx, `DELETE FROM `+vecCaptureTable+` v WHERE NOT `+vecCaptureEligibleSQL)
	if err != nil {
		return removed, fmt.Errorf("vectors: sweep %s: %w", vecCaptureTable, err)
	}
	if got, err := res.RowsAffected(); err == nil {
		removed += int(got)
	}
	if got, nerr := s.sweepNewVectors(ctx); nerr != nil {
		return removed, fmt.Errorf("vectors: sweep takes/podcasts: %w", nerr)
	} else {
		removed += got
	}
	if removed > 0 {
		log.Printf("corpusd vectors sweep removed=%d (text no longer public)", removed)
	}
	return removed, nil
}

// runCaptureIDStep embeds the captures the write path named since the last
// look: those that are eligible and have no vector of the model. It reads no
// count and walks no gap (a full pass does that on its own interval), takes
// the ids in one set whatever their number, and returns when they are done.
// A capture it cannot embed now (a transport failure of one input) is left
// for the full pass. An embedder that cannot answer returns an error wrapping
// errEmbedderDown; the caller leaves the retry to the full pass and its
// back-off.
func (s *Service) runCaptureIDStep(ctx context.Context) (embedded int, err error) {
	embedded, _, _, err = s.runCaptureIDs(ctx, nil)
	return embedded, err
}

func (s *Service) runCaptureIDs(ctx context.Context, skippedOut map[string]bool) (embedded, skipped, refused int, err error) {
	defer func() {
		if err != nil && ctx.Err() == nil {
			log.Printf("corpusd vectors ids step err=%v (the full pass takes the retry)", err)
		}
	}()
	if s == nil || s.store == nil || !s.store.VectorsReady() || s.store.embedder() == nil {
		return 0, 0, 0, nil
	}
	ids := s.store.takePendingCaptures()
	if len(ids) == 0 {
		return 0, 0, 0, nil
	}
	started := time.Now()
	have, err := s.store.captureIDsWithVector(ctx, ids, embedder.ModelHash)
	if err != nil {
		return 0, 0, 0, err
	}
	var rows []captureGapRow
	for _, id := range ids {
		if !have[id] {
			rows = append(rows, captureGapRow{ID: id})
		}
	}
	for start := 0; start < len(rows); start += vectorBatch {
		if err := ctx.Err(); err != nil {
			return embedded, skipped, refused, err
		}
		n, sk, nref, err := s.embedCaptureBatchWithSource(ctx, rows[start:min(start+vectorBatch, len(rows))], skippedOut, CaptureReadySourceWorkerFast)
		embedded += n
		skipped += sk
		refused += nref
		if err != nil {
			return embedded, skipped, refused, err
		}
	}
	s.addWriteCount(vectorPathFast, &s.store.vec.writes.Captures, embedded+refused)
	s.store.vec.stepLog.add(len(ids), embedded, skipped, refused, time.Since(started))
	return embedded, skipped, refused, nil
}

// serveNamedCaptures embeds the captures written since the last look, from
// inside a full pass. The event flush asks for a capture's neighbours about a
// minute after it is written, and one without a vector becomes an event of its
// own; on the paper's store passes ran back to back for ten minutes while the
// captures of that time waited behind them (2026-12-25). It returns only what
// must end the pass: a cancelled context, or an embedder that is down.
// One look takes the whole set, so under a burst the pass advances a story, or a
// batch of the backlog, between looks: slower, never stopped.
func (s *Service) serveNamedCaptures(ctx context.Context, skippedOut map[string]bool) (embedded, skipped, refused int, err error) {
	if err := ctx.Err(); err != nil {
		return 0, 0, 0, err
	}
	if s.store.pendingCaptureCount() == 0 {
		return 0, 0, 0, nil
	}
	embedded, skipped, refused, err = s.runCaptureIDs(ctx, skippedOut)
	if ctx.Err() != nil || errors.Is(err, errEmbedderDown) {
		return embedded, skipped, refused, err
	}
	return embedded, skipped, refused, nil // any other failure is logged there, and the gap still holds the capture
}

// withoutVector drops the rows that have a vector of the model by now.
func (s *Store) withoutVector(ctx context.Context, rows []captureGapRow, model string) ([]captureGapRow, error) {
	ids := make([]string, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	have, err := s.captureIDsWithVector(ctx, ids, model)
	if err != nil {
		return nil, err
	}
	var out []captureGapRow
	for _, r := range rows {
		if !have[r.ID] {
			out = append(out, r)
		}
	}
	return out, nil
}

// captureIDsWithVector returns which of ids have a row of the model, by
// primary key.
func (s *Store) captureIDsWithVector(ctx context.Context, ids []string, model string) (map[string]bool, error) {
	out := map[string]bool{}
	for start := 0; start < len(ids); start += 500 {
		chunk := ids[start:min(start+500, len(ids))]
		args := []any{model}
		ph := make([]string, len(chunk))
		for i, id := range chunk {
			ph[i] = "?"
			args = append(args, id)
		}
		rows, err := s.corpus().QueryContext(ctx, `SELECT capture_id FROM vec_captures WHERE model = ? AND capture_id IN (`+strings.Join(ph, ",")+`)`, args...)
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

// ---- the loop ----

// StartVectorWorker runs passes in the background: one a little after boot,
// then whenever one did work, when kicked, and every vectorIdleInterval. It
// returns at once. An embedder that cannot answer is logged once and retried
// with a doubling wait; stored vectors and searches are untouched.
func (s *Service) StartVectorWorker(ctx context.Context) {
	if s == nil || s.store == nil {
		return
	}
	s.store.vec.started.Do(func() {
		// These five timings are read once, here, before the goroutine exists:
		// the loop reads the locals, so a test that changes the four and puts
		// them back does not race with a worker that is still stopping. Keep
		// the capture outside the goroutine. (The batch sizes are still read
		// by a pass as package variables; a test that changes one must not
		// overlap a running worker.)
		startDelay, backoffStart, backoffMax, idle, checkEvery := vectorStartDelay, vectorBackoffStart, vectorBackoffMax, vectorIdleInterval, vectorInboxCheckEvery
		s.removeStaleVectorSpool()
		s.recoverVectorInbox()
		go func() {
			select {
			case <-ctx.Done():
				return
			case <-time.After(startDelay):
			}
			backoff := backoffStart
			down := false
			backingOff := false
			for {
				if !backingOff {
					// A pass that worked is followed at once by another, which
					// sweeps and counts first; what was just written goes before
					// it. An embedder that fails here is the pass's to find.
					_ = s.runNamedFastStep(ctx)
				}
				res, err := s.runVectorPass(ctx, checkEvery, idle)
				if ctx.Err() != nil {
					return
				}
				wait := idle
				backingOff = false
				switch {
				case errors.Is(err, errEmbedderDown):
					if !down {
						log.Printf("corpusd vectors embedder down, backing off (retry in %s, doubling to %s): %v", backoff, backoffMax, err)
						down = true
					}
					wait = backoff
					backingOff = true
					backoff = min(2*backoff, backoffMax)
				case err != nil:
					log.Printf("corpusd vectors pass err=%v (retry in %s)", err, backoff)
					wait = backoff
					backingOff = true
					backoff = min(2*backoff, backoffMax)
				default:
					if down {
						log.Printf("corpusd vectors embedder is back")
						down = false
					}
					backoff = backoffStart
					if res.Worked() || res.Yielded {
						wait = 0 // a yielded pass is followed at once by the one that takes the file
					}
				}
				if wait > 0 {
					timer := time.NewTimer(wait)
				waiting:
					for {
						select {
						case <-ctx.Done():
							timer.Stop()
							return
						case <-timer.C:
							break waiting
						case <-s.store.vec.kickChan():
							timer.Stop()
							break waiting
						case <-s.store.vec.wakeChan():
							// Captures were written. While backing off the ids
							// wait in their set (the full pass at the back-off's
							// end covers them) and the wake changes nothing.
							if backingOff {
								continue
							}
							if err := s.runNamedFastStep(ctx); err != nil && ctx.Err() == nil {
								// Hand the retry to a full pass, which tells an
								// embedder that is down from a failure of one
								// input and owns the back-off.
								timer.Stop()
								break waiting
							}
						}
					}
				}
			}
		}()
	})
}
