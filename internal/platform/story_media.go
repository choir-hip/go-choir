package platform

// Story media (WM12 Slice A,
// docs/design/wm12-webxtract-and-story-image-graph-2026-12-22.md): the real,
// license-clear pictures the object graph and the image corpus already hold,
// linked to the story version they illustrate. The collection is served to
// Sources, and its first picture is the story's hero when Texture has chosen
// none.
//
// Candidates come from two places and cost no model call:
//   - the pictures of the story's central entities that are a person,
//     organization or place (image_source_entity.go): those with a Wikidata
//     id, then those the headline or first paragraph names by a proper name,
//     looked up by that exact name and checked for kind;
//   - image corpus items near the story's text (the local embedder).
//
// Only Commons-sourced, non-AI corpus items under CC0, CC BY or CC BY-SA are
// eligible, and every read checks that again against the corpus row, so a
// withdrawn image disappears at once. Nothing here generates an image.
//
// The work runs on one background worker, off the publish response path: a
// slow or refusing Wikimedia never delays or fails a publish.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/yusefmosiah/go-choir/internal/embedder"
	"github.com/yusefmosiah/go-choir/internal/imagecorpus"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/types"
)

const (
	// Labels: a picture that was not taken for this story says so.
	storyMediaFilePhoto = "File photo"
	storyMediaLogo      = "Logo"
	storyMediaMap       = "Map"

	// storyMediaLimit bounds one version's served collection.
	storyMediaLimit = 6

	// Rank classes, lowest first: the prior version's hero, an entity's
	// photograph, a corpus match, an entity's logo, an entity's map.
	rankCarried = 0
	rankPhoto   = 100
	rankCorpus  = 200
	rankLogo    = 300
	rankMap     = 400
	// rankByName puts a picture found by name after every one of its class
	// whose entity carries a Wikidata id, whichever pass linked it first. An
	// entity's place within its class is capped below it, so that no number of
	// entities moves a picture into another group.
	rankByName = 50

	// publicationImageRefused is the image_attachments error of an explicit
	// editorial "no image" refusal for a version: no fallback hero is served.
	publicationImageRefused = "editorial: no image"
)

// storyMediaEligible is the rights gate, over image_corpus_items as i.
const storyMediaEligible = ` NOT i.tombstone AND NOT i.ai_generated AND i.rights IN ('cc0','cc-by','source-licensed')
	AND i.source_url LIKE 'https://commons.wikimedia.org/%'`

// MediaCandidate is one picture of a story version's collection.
type MediaCandidate struct {
	ImageID    string `json:"corpus_image_id"`
	ImageURL   string `json:"image_url"`
	ImageAlt   string `json:"image_alt,omitempty"`
	Caption    string `json:"caption,omitempty"`
	Label      string `json:"label"`
	Credit     string `json:"attribution"`
	Creator    string `json:"creator,omitempty"`
	License    string `json:"license,omitempty"`
	LicenseURL string `json:"license_url,omitempty"`
	SourceURL  string `json:"source_url,omitempty"`
	SourceKind string `json:"source_kind"`
	WikidataID string `json:"wikidata_id,omitempty"`

	rights string
}

type storyMediaCandidateRow struct {
	imageID, sourceKind, wikidataID, caption, label string
	rank                                            int
}

// storyMediaCandidates is a version's eligible collection in rank order.
func (s *Service) storyMediaCandidates(ctx context.Context, versionID string) []MediaCandidate {
	if strings.TrimSpace(versionID) == "" {
		return nil
	}
	rows, err := s.store.corpus().QueryContext(ctx, `SELECT c.image_id,c.source_kind,c.wikidata_id,c.caption,c.label,
		i.alt_text,i.rights,i.attribution_text,i.creator,i.license_name,i.license_url,i.source_url
		FROM story_media_candidates c JOIN image_corpus_items i USING(image_id)
		WHERE c.publication_version_id=? AND`+storyMediaEligible+`
		ORDER BY c.rank, c.image_id LIMIT ?`, versionID, storyMediaLimit)
	if err != nil {
		log.Printf("corpusd: story media read: %v", err)
		return nil
	}
	defer rows.Close()
	var out []MediaCandidate
	for rows.Next() {
		var c MediaCandidate
		if err := rows.Scan(&c.ImageID, &c.SourceKind, &c.WikidataID, &c.Caption, &c.Label, &c.ImageAlt,
			&c.rights, &c.Credit, &c.Creator, &c.License, &c.LicenseURL, &c.SourceURL); err != nil {
			log.Printf("corpusd: story media read: %v", err)
			return nil
		}
		c.ImageURL = s.publicBase() + PublicImageCorpusPrefix + c.ImageID + "/web"
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		log.Printf("corpusd: story media read: %v", err)
		return nil
	}
	return out
}

// heroFields is a candidate served as a story's image.
func (c MediaCandidate) heroFields() ImageFields {
	alt := c.ImageAlt
	if alt == "" {
		alt = c.Caption
	}
	return ImageFields{ImageURL: c.ImageURL, ImageAlt: alt, ImageProvenance: &ImageProvenance{
		Rights: c.rights, Attribution: c.Credit, License: c.License, LicenseURL: c.LicenseURL, SourceURL: c.SourceURL,
		Creator: c.Creator, ImageID: c.ImageID, SourceKind: c.SourceKind, Label: c.Label,
	}}
}

// publicationHero is the image a story version shows: Texture's explicit
// "no image", else its attached image (chosen or carried over), else the
// first picture of the version's collection, else (until the worker has
// reached this version) the superseded version's.
func (s *Service) publicationHero(ctx context.Context, versionID, supersedesVersionID string) ImageFields {
	refused, err := s.publicationImageIsRefused(ctx, versionID)
	if err != nil {
		log.Printf("corpusd: story media: %v", err)
		return ImageFields{}
	}
	if refused {
		return ImageFields{}
	}
	if fields := s.readImageAttachment(ctx, publicationImageSubject, versionID); fields.ImageURL != "" {
		return fields
	}
	for _, id := range []string{versionID, strings.TrimSpace(supersedesVersionID)} {
		if c := s.storyMediaCandidates(ctx, id); len(c) > 0 {
			return c[0].heroFields()
		}
	}
	return ImageFields{}
}

func (s *Service) publicationImageIsRefused(ctx context.Context, versionID string) (bool, error) {
	var n int
	err := s.store.corpus().QueryRowContext(ctx, `SELECT COUNT(*) FROM image_attachments
		WHERE subject_kind=? AND subject_id=? AND status='failed' AND error=?`,
		publicationImageSubject, versionID, publicationImageRefused).Scan(&n)
	return n > 0, err
}

// RefusePublicationImage records Texture's explicit "no image" for a story
// version, replacing any attached image.
func (s *Service) RefusePublicationImage(ctx context.Context, versionID string) error {
	versionID = strings.TrimSpace(versionID)
	if versionID == "" {
		return errors.New("story media: a publication version id is required")
	}
	_, err := s.store.corpus().ExecContext(ctx, `INSERT INTO image_attachments (subject_kind,subject_id,status,error)
		VALUES (?,?,'failed',?) ON CONFLICT (subject_kind, subject_id) DO UPDATE SET
		status='failed',image_id=NULL,provenance_json='{}',alt_text='',error=excluded.error,updated_at=NOW()`,
		publicationImageSubject, versionID, publicationImageRefused)
	return err
}

// storyMediaQueue is the one worker's work list, keyed by publication.
type storyMediaQueue struct {
	mu      sync.Mutex
	pending []string
	queued  map[string]bool
	busy    bool
	wake    chan struct{}
	done    chan struct{}
	cancel  context.CancelFunc
}

func (q *storyMediaQueue) add(publicationCanonical string) {
	q.mu.Lock()
	if !q.queued[publicationCanonical] {
		q.queued[publicationCanonical] = true
		q.pending = append(q.pending, publicationCanonical)
	}
	q.mu.Unlock()
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

func (q *storyMediaQueue) next() (string, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.pending) == 0 {
		q.busy = false
		return "", false
	}
	id := q.pending[0]
	q.pending = q.pending[1:]
	delete(q.queued, id)
	q.busy = true
	return id, true
}

func (s *Service) storyMediaWork() *storyMediaQueue {
	s.mediaMu.Lock()
	defer s.mediaMu.Unlock()
	return s.media
}

// queueStoryMedia asks the worker to look at a publication's latest version.
// It never blocks.
func (s *Service) queueStoryMedia(publicationCanonical string) {
	if q := s.storyMediaWork(); q != nil && publicationCanonical != "" {
		q.add(publicationCanonical)
	}
}

// StartStoryMedia starts the association worker. Its first work is one pass
// over the current front stories; after that a publish or a story's entity
// export queues the story. StartImageCorpus must have run.
func (s *Service) StartStoryMedia(ctx context.Context) {
	s.mediaMu.Lock()
	defer s.mediaMu.Unlock()
	if s.media != nil {
		return
	}
	ctx, cancel := context.WithCancel(ctx)
	q := &storyMediaQueue{queued: map[string]bool{}, busy: true,
		wake: make(chan struct{}, 1), done: make(chan struct{}), cancel: cancel}
	s.media = q
	go s.runStoryMedia(ctx, q)
}

// stopStoryMedia cancels the worker and waits for it to leave.
func (s *Service) stopStoryMedia() {
	if q := s.storyMediaWork(); q != nil {
		q.cancel()
		<-q.done
	}
}

// storyMediaIdle reports that no story is queued or being worked (tests).
func (s *Service) storyMediaIdle() bool {
	q := s.storyMediaWork()
	if q == nil {
		return true
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	return !q.busy && len(q.pending) == 0
}

func (s *Service) runStoryMedia(ctx context.Context, q *storyMediaQueue) {
	defer close(q.done)
	if err := s.queueFrontStoryMedia(ctx, q); err != nil && ctx.Err() == nil {
		log.Printf("corpusd: story media startup pass: %v", err)
	}
	for ctx.Err() == nil {
		id, ok := q.next()
		if !ok {
			select {
			case <-ctx.Done():
				return
			case <-q.wake:
			}
			continue
		}
		retryAfter, err := s.associateStoryMedia(ctx, id)
		if err != nil && ctx.Err() == nil {
			log.Printf("corpusd: story media for %s: %v", id, err)
		}
		if retryAfter > 0 {
			// The provider asked clients to wait: look again after that.
			time.AfterFunc(retryAfter, func() {
				if ctx.Err() == nil {
					q.add(id)
				}
			})
		}
	}
}

// queueFrontStoryMedia queues the current front stories that have no
// collection yet. It is bounded by the front window.
func (s *Service) queueFrontStoryMedia(ctx context.Context, q *storyMediaQueue) error {
	og := s.ogStore()
	if og == nil {
		return errors.New("object graph store unavailable")
	}
	var after *frontCursor
	for stories := 0; stories < imageBackfillFrontWindow; {
		batch, err := s.frontPublicationBatch(ctx, after, publishedPieceBatch)
		if err != nil {
			return err
		}
		if len(batch) == 0 {
			return nil
		}
		for _, pub := range batch {
			after = frontCursorAt(pub)
			story, ok, err := s.storyMediaSubject(ctx, og, pub.CanonicalID)
			if err != nil {
				log.Printf("corpusd: story media startup pass: %v", err)
				continue
			}
			if !ok {
				continue
			}
			if len(s.storyMediaCandidates(ctx, story.versionID)) == 0 {
				q.add(pub.CanonicalID)
			}
			if stories++; stories >= imageBackfillFrontWindow {
				break
			}
		}
	}
	return nil
}

type storyMediaStory struct {
	versionID, supersedesVersionID, title, dek string
}

// storyMediaSubject is a published public Autopaper story's latest version.
func (s *Service) storyMediaSubject(ctx context.Context, og *ObjectGraphStore, publicationCanonical string) (storyMediaStory, bool, error) {
	var out storyMediaStory
	obj, err := og.GetObject(ctx, publicationCanonical)
	if err != nil {
		return out, false, fmt.Errorf("publication %s: %w", publicationCanonical, err)
	}
	var meta frontPublicationMeta
	if json.Unmarshal(obj.Metadata, &meta) != nil || meta.State != "published" || !s.isAutopaperStory(meta) {
		return out, false, nil
	}
	versions, err := publishedVersions(ctx, og, publicationCanonical)
	if err != nil || len(versions) == 0 {
		return out, false, err
	}
	versionObj, err := og.GetObject(ctx, versions[len(versions)-1].CanonicalID)
	if err != nil {
		return out, false, err
	}
	versionMeta, err := decodeVersionMetadata(versionObj)
	if err != nil {
		return out, false, err
	}
	manifest, err := s.frontManifest(ctx, og, versionObj.CanonicalID)
	if err != nil || !publicationAccessPolicyAllowsPublicRoute(manifest.AccessPolicy) {
		return out, false, err
	}
	out.versionID = strings.TrimSpace(versionMeta.PublicationVersionID)
	out.supersedesVersionID = strings.TrimSpace(versionMeta.SupersedesVersionID)
	out.title = firstNonEmpty(strings.TrimSpace(meta.Title), strings.TrimSpace(manifest.Title))
	out.dek = dekFromBodyDoc(manifest.BodyDoc)
	if out.dek == "" && manifest.StorageRef != "" {
		if content, err := s.readBlob(manifest.StorageRef); err == nil {
			out.dek = dekFromText(string(content))
		}
	}
	return out, out.versionID != "", nil
}

// associateStoryMedia links the pictures of a publication's latest version.
// It only adds rows (a better source raises a picture's rank), so a repeat or
// a half-finished pass never loses one. retryAfter is non-zero when the
// provider asked for a wait and entity pictures are still to be read.
func (s *Service) associateStoryMedia(ctx context.Context, publicationCanonical string) (retryAfter time.Duration, err error) {
	og := s.ogStore()
	if og == nil {
		return 0, errors.New("object graph store unavailable")
	}
	story, ok, err := s.storyMediaSubject(ctx, og, publicationCanonical)
	if err != nil || !ok {
		return 0, err
	}
	var errs []error
	// The superseded version's hero stays first while it is still eligible.
	if prior := s.storyMediaCandidates(ctx, story.supersedesVersionID); len(prior) > 0 {
		h := prior[0]
		errs = append(errs, s.addStoryMedia(ctx, story.versionID, storyMediaCandidateRow{
			imageID: h.ImageID, rank: rankCarried, sourceKind: h.SourceKind, wikidataID: h.WikidataID,
			caption: h.Caption, label: h.Label}))
	}
	// Local corpus first: it never waits on a provider.
	errs = append(errs, s.addCorpusStoryMedia(ctx, story))
	retryAfter, err = s.addEntityStoryMedia(ctx, og, publicationCanonical, story)
	errs = append(errs, err)
	return retryAfter, errors.Join(errs...)
}

func (s *Service) addStoryMedia(ctx context.Context, versionID string, c storyMediaCandidateRow) error {
	// The insert selects from the corpus, so an ineligible image is never
	// linked.
	_, err := s.store.corpus().ExecContext(ctx, `INSERT INTO story_media_candidates AS m
		(publication_version_id,image_id,rank,source_kind,wikidata_id,caption,label)
		SELECT ?,i.image_id,?,?,?,COALESCE(NULLIF(?,''),NULLIF(i.caption,''),i.alt_text),?
		FROM image_corpus_items i WHERE i.image_id=? AND`+storyMediaEligible+`
		ON CONFLICT (publication_version_id, image_id) DO UPDATE SET rank=excluded.rank,
		source_kind=excluded.source_kind, wikidata_id=excluded.wikidata_id, caption=excluded.caption, label=excluded.label
		WHERE excluded.rank < m.rank`,
		versionID, c.rank, c.sourceKind, c.wikidataID, c.caption, c.label, c.imageID)
	return err
}

// addCorpusStoryMedia links corpus images near the story's text. The 0.80
// identical-query reuse floor is kept for an image's own editorial query
// (image_corpus.go); a story's headline and dek are a different query, so a
// semantic score just above the model's measured unrelated-pair cosine
// (0.679, docs/reference/EMBEDDINGGEMMA.md) is accepted only when the image's
// text also shares a distinctive word with the story. The rights gate is not
// changed and AI images are never eligible.
func (s *Service) addCorpusStoryMedia(ctx context.Context, story storyMediaStory) error {
	const storyMediaCorpusMinScore = 0.70
	emb, unit := s.store.searchEmbedderWithUnit()
	query := imagecorpus.IndexText(story.title, story.dek)
	if emb == nil || query == "" {
		return nil
	}
	v, err := s.store.corpusVector(ctx, emb, embedCallOpts{
		Shape: "image_query", Caller: "story_media_corpus", Unit: unit, Attempt: 1,
	}, embedder.QueryInput(query))
	if err != nil {
		return fmt.Errorf("corpus search: %w", err)
	}
	literal := vecLiteral(v)
	rows, err := s.store.corpus().QueryContext(ctx, `SELECT i.image_id,i.index_text,1-(v.embedding <=> ?::halfvec)
		FROM vec_image_corpus v JOIN image_corpus_items i USING(image_id)
		WHERE v.model=? AND v.embedding IS NOT NULL AND`+storyMediaEligible+`
		ORDER BY v.embedding <=> ?::halfvec LIMIT ?`, literal, embedder.ModelHash, literal, 24)
	if err != nil {
		return fmt.Errorf("corpus search: %w", err)
	}
	var ids []string
	var best float64
	scanned := 0
	for rows.Next() {
		var id, indexText string
		var score float64
		if err := rows.Scan(&id, &indexText, &score); err != nil {
			rows.Close()
			return err
		}
		scanned++
		if score > best {
			best = score
		}
		matched := score >= imageCorpusReuseMinScore ||
			(score >= storyMediaCorpusMinScore && storyMediaSharesTerm(query, indexText))
		if matched && len(ids) < storyMediaLimit {
			ids = append(ids, id)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	log.Printf("corpusd: story media corpus reuse version=%s query=%q candidates=%d matched=%d best=%.3f min=%.2f",
		story.versionID, clipLogText(query, 160), scanned, len(ids), best, storyMediaCorpusMinScore)
	for i, id := range ids {
		if err := s.addStoryMedia(ctx, story.versionID, storyMediaCandidateRow{
			imageID: id, rank: rankCorpus + i, sourceKind: "corpus-match", label: storyMediaFilePhoto}); err != nil {
			return err
		}
	}
	return nil
}

// storyMediaSharesTerm reports whether the story query and an image's index
// text share a distinctive word (whole word, case-insensitive).
func storyMediaSharesTerm(storyQuery, imageText string) bool {
	storyTerms := editorialSearchTerms(storyQuery)
	if len(storyTerms) == 0 {
		return false
	}
	words := map[string]bool{}
	for _, w := range strings.FieldsFunc(strings.ToLower(imageText), func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r >= 0x80)
	}) {
		words[w] = true
	}
	for _, term := range storyTerms {
		if words[term] {
			return true
		}
	}
	return false
}

// addEntityStoryMedia links the pictures of the story's central persons,
// organizations and places. One without a Wikidata id is looked up by name
// only when verifiedStoryEntities allows the name: "Support" or "Woman" would
// match something.
func (s *Service) addEntityStoryMedia(ctx context.Context, og *ObjectGraphStore, publicationCanonical string, story storyMediaStory) (time.Duration, error) {
	if s.wikimedia == nil {
		return 0, nil
	}
	edges, err := og.ListEdgesFromAny(ctx, []string{publicationCanonical}, edgeMentionsEntity, mentionEdgeLimit)
	if err != nil {
		return 0, fmt.Errorf("story entities: %w", err)
	}
	var ids []string
	for _, e := range edges {
		if mentionRole(e) == types.EntityRoleCentral {
			ids = append(ids, e.ToID)
		}
	}
	if len(ids) == 0 {
		return 0, nil
	}
	objects, err := og.GetObjects(ctx, ids)
	if err != nil {
		return 0, fmt.Errorf("story entities: %w", err)
	}
	subjects := verifiedStoryEntities(ids, objects, story)
	var errs []error
	for i, subject := range subjects {
		res, err := s.EnsureEntityVisual(ctx, subject)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if res.Status == EntityVisualBackoff {
			return max(s.wikimedia.backoffLeft(), time.Second), errors.Join(errs...)
		}
		if res.Status != EntityVisualReady {
			continue
		}
		place := min(i, rankByName-1)
		row := storyMediaCandidateRow{imageID: res.ImageID, rank: rankPhoto + place, sourceKind: "wikidata-p18",
			wikidataID: firstNonEmpty(subject.WikidataID, res.WikidataID), caption: subject.Name, label: storyMediaFilePhoto}
		switch res.Property {
		case "P154":
			row.rank, row.sourceKind, row.label = rankLogo+place, "wikidata-p154", storyMediaLogo
		case "P242":
			row.rank, row.sourceKind, row.label = rankMap+place, "wikidata-p242", storyMediaMap
		}
		if subject.WikidataID == "" {
			row.rank += rankByName
		}
		errs = append(errs, s.addStoryMedia(ctx, story.versionID, row))
	}
	return 0, errors.Join(errs...)
}

// verifiedStoryEntities keeps persons, organizations and places: first those
// with a Wikidata id (headline, then first paragraph, then body), then those
// without one that the headline or first paragraph names by a lookupable name.
func verifiedStoryEntities(ids []string, objects map[string]objectgraph.Object, story storyMediaStory) []EntityVisualSubject {
	sort.Strings(ids)
	title, dek := strings.ToLower(story.title), strings.ToLower(story.dek)
	const inTitle, inDek, inBody, byName = 0, 1, 2, 3
	var out [2 * byName][]EntityVisualSubject
	for _, id := range ids {
		obj, ok := objects[id]
		if !ok || obj.Tombstone {
			continue
		}
		var row entityRow
		if json.Unmarshal(obj.Metadata, &row) != nil {
			continue
		}
		switch row.Type {
		case types.EntityTypePerson, types.EntityTypeOrganization, types.EntityTypePlace:
		default:
			continue
		}
		qid, identified := NormalizeWikidataID(row.WikidataID)
		if !identified {
			qid, identified = NormalizeWikidataID(row.EntityID)
		}
		// An acronym is matched in its own case: "who" does not name "WHO".
		name, inTitleText, inDekText := strings.ToLower(strings.TrimSpace(row.Name)), title, dek
		if acronym, ok := acronymName(row.Name); ok {
			name, inTitleText, inDekText = acronym, story.title, story.dek
		}
		where := inBody
		if containsName(inTitleText, name) {
			where = inTitle
		} else if containsName(inDekText, name) {
			where = inDek
		}
		if !identified {
			if where == inBody || !lookupableEntityName(row.Name, row.Type) {
				continue
			}
			where += byName
		}
		out[where] = append(out[where], EntityVisualSubject{CanonicalID: id, Name: row.Name, WikidataID: qid, EntityType: row.Type})
	}
	return slices.Concat(out[:]...)
}

// containsName reports that text holds name as whole words: "Iran" is not
// named by "Iranian".
func containsName(text, name string) bool {
	if name == "" {
		return false
	}
	inWord := func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }
	for from := 0; ; {
		i := strings.Index(text[from:], name)
		if i < 0 {
			return false
		}
		start := from + i
		before, _ := utf8.DecodeLastRuneInString(text[:start])
		after, _ := utf8.DecodeRuneInString(text[start+len(name):])
		if !inWord(before) && !inWord(after) {
			return true
		}
		_, size := utf8.DecodeRuneInString(text[start:])
		from = start + size
	}
}

// personNameParticles are the lower-case words a person's name may hold.
var personNameParticles = map[string]bool{
	"al": true, "bin": true, "bint": true, "da": true, "das": true, "de": true, "del": true, "della": true,
	"den": true, "der": true, "di": true, "dos": true, "du": true, "el": true, "ibn": true, "la": true,
	"le": true, "ten": true, "ter": true, "van": true, "von": true, "y": true,
}

// genericEntityNames are nouns that alone name no one organization or place.
var genericEntityNames = map[string]bool{
	"agency": true, "bank": true, "city": true, "committee": true, "company": true, "council": true,
	"country": true, "court": true, "department": true, "government": true, "group": true, "man": true,
	"ministry": true, "office": true, "party": true, "police": true, "region": true, "service": true,
	"state": true, "support": true, "union": true, "woman": true,
}

// lookupableEntityName reports that a name is specific enough to look up. A
// person needs at least two words, each capitalised or a particle; an
// organization or place a capitalised name of three letters or more (dots not
// counted, so not "U.N.") that is not a generic noun.
func lookupableEntityName(name, entityType string) bool {
	words := strings.Fields(name)
	capitalised := func(w string) bool {
		r, _ := utf8.DecodeRuneInString(w)
		return unicode.IsUpper(r)
	}
	if entityType == types.EntityTypePerson {
		if len(words) < 2 {
			return false
		}
		for i, w := range words {
			// "al-Sisi" is a particle joined to a capitalised name.
			if head, tail, ok := strings.Cut(w, "-"); ok && personNameParticles[head] {
				w = tail
			}
			// The last word is the name itself, never a particle.
			if !capitalised(w) && (i == len(words)-1 || !personNameParticles[w]) {
				return false
			}
		}
		return true
	}
	if len(words) > 0 && strings.EqualFold(words[0], "the") {
		words = words[1:]
	}
	bare := strings.Join(words, " ")
	return utf8.RuneCountInString(strings.ReplaceAll(bare, ".", "")) >= 3 && strings.ToLower(bare) != bare &&
		!genericEntityNames[strings.ToLower(bare)] && types.NormalizeEntityName(bare) != ""
}

// publicationImageRefusalCarried copies Texture's "no image" from a
// superseded version onto the new one.
func (s *Service) publicationImageRefusalCarried(ctx context.Context, fromVersionID, toVersionID string) (bool, error) {
	refused, err := s.publicationImageIsRefused(ctx, fromVersionID)
	if err != nil || !refused {
		return false, err
	}
	_, err = s.store.corpus().ExecContext(ctx, `INSERT INTO image_attachments (subject_kind,subject_id,status,error)
		VALUES (?,?,'failed',?) ON CONFLICT (subject_kind, subject_id) DO NOTHING`,
		publicationImageSubject, toVersionID, publicationImageRefused)
	return err == nil, err
}
