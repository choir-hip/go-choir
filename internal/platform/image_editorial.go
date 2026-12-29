package platform

// Editorial image search and selection for a story version (Research and
// Texture desks). A search finds real, rights-permitted photographs from two
// places and no model call: the vetted image corpus (non-AI CC0 / CC BY /
// source-licensed rows, by meaning or words) and Wikimedia Commons (the same
// strict license filter the entity lookup uses, through the learned pacer in
// image_source_wikimedia.go). A selection attaches one vetted result to a
// published story version after revalidating it; refusal records the existing
// publicationImageRefused marker. Neither changes the automatic story-media
// fallback for a story that neither selected nor refused an image.

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/yusefmosiah/go-choir/internal/embedder"
	"github.com/yusefmosiah/go-choir/internal/imagecorpus"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/provider"
)

const (
	ImageSearchPath                 = "/internal/platform/images/search"
	ImageViewPath                   = "/internal/platform/images/view"
	PublicationImagePath            = "/internal/platform/publications/image"
	storyImageChoiceLabel           = "File photo"
	editorialImageViewMax           = 6
	editorialImageViewMaxItemBytes  = 2 << 20
	editorialImageViewMaxTotalBytes = 8 << 20
	// storyEditorialPendingSubject is the document-scoped editorial choice or
	// refusal keyed by (owner_id, computer_id, doc_id) until the story's next
	// published version exists (first publication included).
	storyEditorialPendingSubject = "story_editorial_pending"
)

var (
	errImageNotEligible       = errors.New("image is not a rights-permitted real photograph")
	errStoryImageNotPublished = errors.New("story version is not a published public Autopaper story")
	errStoryImageUnavailable  = errors.New("story image request is invalid")
	errStoryImageForbidden    = errors.New("story image request is not authorized")
)

const (
	// editorialImageEligible is the rights gate for an editorial candidate in
	// the image corpus: a live, non-AI, rights-permitted photograph.
	editorialImageEligible = ` NOT i.tombstone AND NOT i.ai_generated
		AND i.rights IN ('cc0','cc-by','source-licensed')`

	// editorialImageMatchMinScore is the corpus match floor for an editorial
	// search. EmbeddingGemma's unrelated pair smoke score is 0.679
	// (docs/reference/EMBEDDINGGEMMA.md); 0.70 is just above it, while the
	// 0.80 image reuse floor in image_corpus.go remains for identical-query
	// reuse.
	editorialImageMatchMinScore = 0.70
	editorialImageSearchMax     = 12
	editorialImageSearchDefault = 6
	// Fewer vetted Commons hits than this and the search also asks Wikidata
	// P18, so a thin or busy Commons answer still leaves choices.
	editorialWikidataFallbackMin = 3

	// Strict corpusd-side bounds on editorial image request fields.
	editorialMaxQueryRunes     = 2048
	editorialMaxEntities       = 16
	editorialMaxEntityRunes    = 256
	editorialMaxIDRunes        = 256
	editorialMaxCandidateRunes = 512
	editorialMaxCommonsTitle   = 300
	editorialMaxAltRunes       = 1000
	editorialMaxCaptionRunes   = 2000
	editorialMaxLabelRunes     = 80
	editorialMaxReasonRunes    = 1000
)

type ImageSearchRequest struct {
	OwnerID    string   `json:"owner_id"`
	ComputerID string   `json:"computer_id"`
	Query      string   `json:"query"`
	Entities   []string `json:"entities,omitempty"`
	Limit      int      `json:"limit,omitempty"`
}

type ImageViewRequest struct {
	OwnerID      string   `json:"owner_id"`
	ComputerID   string   `json:"computer_id"`
	CandidateIDs []string `json:"candidate_ids"`
}

type ImageViewItem struct {
	CandidateID   string `json:"candidate_id"`
	CorpusImageID string `json:"corpus_image_id"`
	Title         string `json:"title"`
	Description   string `json:"description,omitempty"`
	Caption       string `json:"caption,omitempty"`
	Alt           string `json:"alt,omitempty"`
	Width         int    `json:"width,omitempty"`
	Height        int    `json:"height,omitempty"`
	Rights        string `json:"rights"`
	License       string `json:"license,omitempty"`
	LicenseURL    string `json:"license_url,omitempty"`
	Attribution   string `json:"attribution"`
	Creator       string `json:"creator,omitempty"`
	SourceURL     string `json:"source_url,omitempty"`
	MIMEType      string `json:"mime_type"`
	DataBase64    string `json:"data_base64"`
}

type ImageViewError struct {
	CandidateID string `json:"candidate_id"`
	Error       string `json:"error"`
}

type ImageViewResult struct {
	Items  []ImageViewItem  `json:"items"`
	Errors []ImageViewError `json:"errors,omitempty"`
}

type ImageSearchCandidate struct {
	CandidateID   string   `json:"candidate_id"`
	Source        string   `json:"source"`
	CorpusImageID string   `json:"corpus_image_id,omitempty"`
	CommonsTitle  string   `json:"commons_title,omitempty"`
	Title         string   `json:"title"`
	Description   string   `json:"description,omitempty"`
	Caption       string   `json:"caption,omitempty"`
	Alt           string   `json:"alt,omitempty"`
	Width         int      `json:"width,omitempty"`
	Height        int      `json:"height,omitempty"`
	Rights        string   `json:"rights"`
	License       string   `json:"license,omitempty"`
	LicenseURL    string   `json:"license_url,omitempty"`
	Attribution   string   `json:"attribution"`
	Creator       string   `json:"creator,omitempty"`
	SourceURL     string   `json:"source_url,omitempty"`
	InCorpus      bool     `json:"in_corpus"`
	Score         *float64 `json:"score,omitempty"`
}

type ImageSearchResult struct {
	Query          string                 `json:"query"`
	Candidates     []ImageSearchCandidate `json:"candidates"`
	CorpusHits     int                    `json:"corpus_hits"`
	CommonsHits    int                    `json:"commons_hits"`
	WikidataHits   int                    `json:"wikidata_hits,omitempty"`
	RejectedRights int                    `json:"rejected_rights"`
	CirrusBusy     bool                   `json:"cirrus_busy,omitempty"`
	FallbackUsed   bool                   `json:"fallback_used,omitempty"`
	Note           string                 `json:"note,omitempty"`
	CommonsNote    string                 `json:"commons_note,omitempty"`
}

type PublicationImageRequest struct {
	OwnerID              string `json:"owner_id"`
	ComputerID           string `json:"computer_id"`
	DocID                string `json:"doc_id,omitempty"`
	PublicationVersionID string `json:"publication_version_id,omitempty"`
	Action               string `json:"action"`
	CandidateID          string `json:"candidate_id,omitempty"`
	ImageID              string `json:"image_id,omitempty"`
	CommonsTitle         string `json:"commons_title,omitempty"`
	AltText              string `json:"alt_text,omitempty"`
	Caption              string `json:"caption,omitempty"`
	Label                string `json:"label,omitempty"`
	Reason               string `json:"reason,omitempty"`
}

type PublicationImageResult struct {
	Action               string           `json:"action"`
	PublicationVersionID string           `json:"publication_version_id,omitempty"`
	ImageID              string           `json:"image_id,omitempty"`
	CandidateID          string           `json:"candidate_id,omitempty"`
	ImageURL             string           `json:"image_url,omitempty"`
	AltText              string           `json:"alt_text,omitempty"`
	Caption              string           `json:"caption,omitempty"`
	Label                string           `json:"label,omitempty"`
	Provenance           *ImageProvenance `json:"image_provenance,omitempty"`
	Refused              bool             `json:"refused,omitempty"`
	Reason               string           `json:"reason,omitempty"`
	// Pending is true when no published version existed yet and the choice or
	// refusal is stored for the document's next published version.
	Pending bool `json:"pending,omitempty"`
}

type editorialCorpusRow struct {
	imageID, alt, caption, rights, attribution, license, licenseURL, creator, sourceURL, sourceKind string
	width, height                                                                                   int
}

func (s *Service) searchEmbeddedCorpusImages(ctx context.Context, queryText string, limit int) ([]ImageSearchCandidate, string) {
	emb, unit := s.store.searchEmbedderWithUnit()
	if emb == nil {
		return nil, "semantic image search unavailable: no embedder is configured"
	}
	v, err := s.store.corpusVector(ctx, emb, embedCallOpts{
		Shape: "image_query", Caller: "image_editorial_search", Unit: unit, Attempt: 1,
	}, embedder.QueryInput(queryText))
	if err != nil {
		return nil, "semantic image search unavailable: " + err.Error()
	}
	literal := vecLiteral(v)
	rows, err := s.store.corpus().QueryContext(ctx, `SELECT i.image_id,i.alt_text,i.caption,i.rights,i.attribution_text,
		i.license_name,i.license_url,i.creator,i.source_url,i.source_kind,i.width,i.height,
		1-(v.embedding <=> ?::halfvec)
		FROM vec_image_corpus v JOIN image_corpus_items i USING(image_id)
		WHERE v.model=? AND v.embedding IS NOT NULL AND`+editorialImageEligible+`
		ORDER BY v.embedding <=> ?::halfvec LIMIT ?`, literal, embedder.ModelHash, literal, limit*2)
	if err != nil {
		return nil, "semantic image search unavailable: " + err.Error()
	}
	defer rows.Close()
	var out []ImageSearchCandidate
	for rows.Next() {
		var row editorialCorpusRow
		var score float64
		if err := rows.Scan(&row.imageID, &row.alt, &row.caption, &row.rights, &row.attribution,
			&row.license, &row.licenseURL, &row.creator, &row.sourceURL, &row.sourceKind, &row.width, &row.height, &score); err != nil {
			return nil, "semantic image search unavailable: " + err.Error()
		}
		if score < editorialImageMatchMinScore || score > 1.000001 {
			continue
		}
		cp := min(score, 1.0)
		out = append(out, corpusCandidate(row, &cp))
		if len(out) >= limit {
			break
		}
	}
	if err := rows.Err(); err != nil {
		return out, "semantic image search ended early: " + err.Error()
	}
	return out, ""
}

func corpusCandidate(row editorialCorpusRow, score *float64) ImageSearchCandidate {
	alt, caption := strings.TrimSpace(row.alt), strings.TrimSpace(row.caption)
	title := firstNonEmpty(caption, alt, "Untitled image")
	return ImageSearchCandidate{
		CandidateID: row.imageID, Source: "corpus", CorpusImageID: row.imageID, Title: title,
		Description: firstNonEmpty(alt, caption), Caption: caption, Alt: alt,
		Width: row.width, Height: row.height, Rights: row.rights, License: row.license,
		LicenseURL: row.licenseURL, Attribution: row.attribution, Creator: row.creator,
		SourceURL: row.sourceURL, InCorpus: true, Score: score,
	}
}

// searchLexicalCorpusImages finds eligible corpus rows whose index text
// contains one of the query's distinctive words. It is the fallback when the
// embedder is down and a supplement to the semantic hits.
func (s *Service) searchLexicalCorpusImages(ctx context.Context, queryText string, limit int) []ImageSearchCandidate {
	terms := editorialSearchTerms(queryText)
	if len(terms) == 0 {
		return nil
	}
	clauses := make([]string, 0, len(terms))
	args := make([]any, 0, len(terms)+1)
	for _, term := range terms {
		clauses = append(clauses, `i.index_text ILIKE ?`)
		args = append(args, "%"+term+"%")
	}
	args = append(args, limit)
	rows, err := s.store.corpus().QueryContext(ctx, `SELECT i.image_id,i.alt_text,i.caption,i.rights,i.attribution_text,
		i.license_name,i.license_url,i.creator,i.source_url,i.source_kind,i.width,i.height
		FROM image_corpus_items i WHERE`+editorialImageEligible+` AND (`+strings.Join(clauses, " OR ")+`)
		ORDER BY i.image_id LIMIT ?`, args...)
	if err != nil {
		log.Printf("corpusd: editorial image lexical search: %v", err)
		return nil
	}
	defer rows.Close()
	var out []ImageSearchCandidate
	for rows.Next() {
		var row editorialCorpusRow
		if err := rows.Scan(&row.imageID, &row.alt, &row.caption, &row.rights, &row.attribution,
			&row.license, &row.licenseURL, &row.creator, &row.sourceURL, &row.sourceKind, &row.width, &row.height); err != nil {
			log.Printf("corpusd: editorial image lexical scan: %v", err)
			return out
		}
		out = append(out, corpusCandidate(row, nil))
	}
	return out
}

var editorialSearchStopwords = func() map[string]struct{} {
	m := map[string]struct{}{}
	for _, w := range strings.Fields(`the and for from with that this these those have has had was were are is been
		its their our your his her they them we you who what when where which will would could should about after
		before over under into out more most than then also just news story photo image picture file
		new says said city state year years report reports world people officials government country
		first before after over under into more most some many time today week month day days make made
		take took back still plan plans talks calls show shows high low part two three four five`) {
		m[w] = struct{}{}
	}
	return m
}()

func editorialSearchTerms(text string) []string {
	var out []string
	seen := map[string]bool{}
	for _, w := range strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r >= 0x80)
	}) {
		if len([]rune(w)) < 3 || seen[w] {
			continue
		}
		if _, stop := editorialSearchStopwords[w]; stop {
			continue
		}
		seen[w] = true
		out = append(out, w)
		if len(out) >= 5 {
			break
		}
	}
	return out
}

type commonsSearchOutcome struct {
	candidates     []ImageSearchCandidate
	rejectedRights int
	note           string
	cirrusBusy     bool
	queryFallback  bool
	backoff        bool
}

func (s *Service) searchCommonsImages(ctx context.Context, terms []string, limit int) commonsSearchOutcome {
	var out commonsSearchOutcome
	if s.wikimedia == nil {
		out.note = "Wikimedia Commons is not configured"
		return out
	}
	if len(terms) == 0 {
		out.note = "no distinctive search terms"
		return out
	}
	searched, err := s.wikimedia.searchOutcome(ctx, terms)
	out.cirrusBusy, out.queryFallback = searched.cirrusBusy, searched.queryFallback
	if err != nil {
		out.note = "Wikimedia Commons search unavailable: " + err.Error()
		out.backoff = errors.Is(err, errWikimediaBackoff)
		return out
	}
	pages := searched.pages
	sortWikimediaPages(pages)
	for _, page := range pages {
		if len(page.ImageInfo) == 0 {
			continue
		}
		cand, reason, ok := acceptWikimediaCandidateChecked(page.Title, page.ImageInfo[0], terms, false, page.categoryTitles()...)
		if !ok {
			if reason == "rights" {
				out.rejectedRights++
			}
			continue
		}
		out.candidates = append(out.candidates, s.commonsSearchCandidate(ctx, page, cand))
		if len(out.candidates) >= limit {
			break
		}
	}
	return out
}

func (s *Service) commonsSearchCandidate(ctx context.Context, page wikimediaPage, cand wikimediaCandidate) ImageSearchCandidate {
	title := strings.TrimSpace(strings.TrimPrefix(page.Title, "File:"))
	if title == "" {
		title = cand.title
	}
	info := page.ImageInfo[0]
	candidate := ImageSearchCandidate{
		CandidateID:  "commons:" + page.Title,
		Source:       "commons",
		CommonsTitle: page.Title,
		Title:        title,
		Description:  cand.description,
		Caption:      firstNonEmpty(cand.description, title),
		Alt:          cand.alt,
		Width:        info.Width,
		Height:       info.Height,
		Rights:       cand.rights.Kind,
		License:      cand.rights.License,
		LicenseURL:   cand.rights.LicenseURL,
		Attribution:  cand.rights.Attribution,
		Creator:      cand.rights.Creator,
		SourceURL:    cand.rights.SourceURL,
	}
	var corpusID string
	if err := s.store.corpus().QueryRowContext(ctx, `SELECT image_id FROM image_corpus_items
		WHERE NOT tombstone AND source_url=? ORDER BY image_id LIMIT 1`, cand.rights.SourceURL).Scan(&corpusID); err == nil {
		candidate.InCorpus, candidate.CorpusImageID = true, corpusID
	}
	return candidate
}

func sortWikimediaPages(pages []wikimediaPage) {
	for i := 1; i < len(pages); i++ {
		for j := i; j > 0 && pages[j].Index < pages[j-1].Index; j-- {
			pages[j], pages[j-1] = pages[j-1], pages[j]
		}
	}
}

// mergeEditorialCandidates interleaves the corpus and Wikimedia Commons hits
// under the search limit. When both have hits, at least half the returned
// slots go to Commons (alternating, starting with Commons on an odd limit) so
// a deep corpus never crowds out fresh Commons photographs, and neither source
// can exceed its available hits.
func mergeEditorialCandidates(corpus, commons []ImageSearchCandidate, limit int) []ImageSearchCandidate {
	if limit <= 0 {
		return nil
	}
	seen := map[string]bool{}
	filter := func(in []ImageSearchCandidate) []ImageSearchCandidate {
		out := make([]ImageSearchCandidate, 0, len(in))
		for _, c := range in {
			if c.CandidateID == "" || seen[c.CandidateID] {
				continue
			}
			seen[c.CandidateID] = true
			out = append(out, c)
		}
		return out
	}
	corpus = filter(corpus)
	commons = filter(commons)
	out := make([]ImageSearchCandidate, 0, limit)
	ci, wi := 0, 0
	commonsTurn := len(corpus) > 0 && len(commons) > 0 && limit%2 == 1
	for len(out) < limit && (ci < len(corpus) || wi < len(commons)) {
		takeCommons := false
		switch {
		case ci >= len(corpus):
			takeCommons = true
		case wi >= len(commons):
			takeCommons = false
		default:
			takeCommons = commonsTurn
		}
		if takeCommons {
			out = append(out, commons[wi])
			wi++
			commonsTurn = false
		} else {
			out = append(out, corpus[ci])
			ci++
			commonsTurn = true
		}
	}
	return out
}

// SearchEditorialImages searches the vetted corpus and Wikimedia Commons for
// real rights-permitted photographs for a story's topic and entity terms.
func (s *Service) SearchEditorialImages(ctx context.Context, req ImageSearchRequest) (ImageSearchResult, error) {
	req.OwnerID = strings.TrimSpace(req.OwnerID)
	req.ComputerID = strings.TrimSpace(req.ComputerID)
	req.Query = strings.TrimSpace(req.Query)
	if err := validateImageSearchRequest(req); err != nil {
		return ImageSearchResult{}, err
	}
	if err := s.requireEditorialPlatformTier(req.ComputerID); err != nil {
		return ImageSearchResult{}, err
	}
	limit := req.Limit
	if limit <= 0 {
		limit = editorialImageSearchDefault
	}
	queryText := imagecorpus.IndexText(req.Query, strings.Join(req.Entities, " "))
	result := ImageSearchResult{Query: req.Query}
	var notes []string
	pool := min(max(limit*2, editorialImageSearchMax), 24)
	semantic, semNote := s.searchEmbeddedCorpusImages(ctx, queryText, pool)
	corpus := make([]ImageSearchCandidate, 0, len(semantic)+limit)
	corpus = append(corpus, semantic...)
	corpus = append(corpus, s.searchLexicalCorpusImages(ctx, queryText, pool)...)
	// Dedupe the corpus pool by candidate id (a semantic hit can repeat in the
	// lexical fallback) without dropping any eligible candidate.
	seenCorpus := map[string]bool{}
	corpusDedup := corpus[:0]
	for _, c := range corpus {
		if c.CandidateID != "" && !seenCorpus[c.CandidateID] {
			seenCorpus[c.CandidateID] = true
			corpusDedup = append(corpusDedup, c)
		}
	}
	corpus = corpusDedup
	if semNote != "" {
		notes = append(notes, semNote)
	}
	result.CorpusHits = len(corpus)
	terms := wikimediaQueryTerms(ImageSubject{Title: req.Query, Description: strings.Join(req.Entities, " ")})
	commons := s.searchCommonsImages(ctx, terms, limit)
	result.RejectedRights = commons.rejectedRights
	result.CommonsHits = len(commons.candidates)
	result.CommonsNote = commons.note
	result.CirrusBusy = commons.cirrusBusy
	fallbackUsed := commons.queryFallback
	allCommons := commons.candidates
	// Commons CirrusSearch busy, or too few vetted Commons hits, falls back to
	// Wikidata wbsearchentities -> P18 -> Commons fileInfo with the same
	// rights/dimension/AI gates. A provider HTTP 429/503 backoff is not
	// bypassed by this fallback.
	if !commons.backoff && len(terms) > 0 &&
		(commons.cirrusBusy || len(commons.candidates) < min(editorialWikidataFallbackMin, limit)) {
		fallbackUsed = true
		wikidata, rejected, wdErr := s.searchWikidataEditorialImages(ctx, req.Query, req.Entities, terms, limit, allCommons)
		if wdErr != nil {
			if !errors.Is(wdErr, errWikimediaBackoff) {
				log.Printf("corpusd: wikidata image fallback unavailable: %v", wdErr)
			}
			if result.CommonsNote == "" {
				result.CommonsNote = "Wikidata image fallback unavailable: " + wdErr.Error()
			}
		}
		result.WikidataHits = len(wikidata)
		result.RejectedRights += rejected
		allCommons = append(allCommons, wikidata...)
	}
	result.FallbackUsed = fallbackUsed
	result.Candidates = mergeEditorialCandidates(corpus, allCommons, limit)
	if len(notes) > 0 {
		result.Note = strings.Join(notes, "; ")
	}
	if result.Candidates == nil {
		result.Candidates = []ImageSearchCandidate{}
	}
	log.Printf("corpusd: image search owner=%s computer=%s query=%q corpus_hits=%d commons_hits=%d wikidata_hits=%d rejected_rights=%d returned=%d cirrus_busy=%t fallback_used=%t notes=%q",
		req.OwnerID, req.ComputerID, clipLogText(req.Query, 160),
		result.CorpusHits, result.CommonsHits, result.WikidataHits, result.RejectedRights,
		len(result.Candidates), result.CirrusBusy, result.FallbackUsed, result.CommonsNote)
	return result, nil
}

func clipLogText(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > max {
		return string(r[:max]) + "…"
	}
	return s
}

// editorialStoryTarget is the document and, when one exists, the published
// public Autopaper version an editorial choice or refusal targets.
type editorialStoryTarget struct {
	docID                  string
	publicationID          string
	publicationCanonicalID string
	versionID              string
	versionCanonicalID     string
	published              bool
	boundComputerID        string
	supersedesVersionID    string
}

type editorialImageChoice struct {
	row                 editorialCorpusRow
	alt, caption, label string
	prov                *ImageProvenance
}

func (s *Service) requireEditorialPlatformTier(computerID string) error {
	id := strings.TrimSpace(computerID)
	if id == "" {
		return fmt.Errorf("%w: computer_id is required", errStoryImageUnavailable)
	}
	tier := s.relationTier
	if tier == nil {
		tier = platformComputer
	}
	if platform, err := tier(id); err != nil || !platform {
		return fmt.Errorf("%w: story image routes are accepted from a platform computer only", errStoryImageForbidden)
	}
	return nil
}

func hasEditorialControlRune(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

func validEditorialText(s string, max int) bool {
	return utf8.RuneCountInString(s) <= max && !hasEditorialControlRune(s)
}

func validEditorialID(s string, max int) bool {
	s = strings.TrimSpace(s)
	if s == "" || s == "." || s == ".." || utf8.RuneCountInString(s) > max {
		return false
	}
	return !hasEditorialControlRune(s)
}

func clipEditorialRunes(s string, max int) string {
	if r := []rune(s); len(r) > max {
		return string(r[:max])
	}
	return s
}

func validateImageSearchRequest(req ImageSearchRequest) error {
	if !validEditorialID(req.OwnerID, editorialMaxIDRunes) || !validEditorialID(req.ComputerID, editorialMaxIDRunes) {
		return fmt.Errorf("%w: owner_id and computer_id are required and bounded", errStoryImageUnavailable)
	}
	if req.Query == "" || !validEditorialText(req.Query, editorialMaxQueryRunes) {
		return fmt.Errorf("%w: query is required and at most %d characters", errStoryImageUnavailable, editorialMaxQueryRunes)
	}
	if len(req.Entities) > editorialMaxEntities {
		return fmt.Errorf("%w: at most %d entities are allowed", errStoryImageUnavailable, editorialMaxEntities)
	}
	for _, e := range req.Entities {
		e = strings.TrimSpace(e)
		if e != "" && !validEditorialText(e, editorialMaxEntityRunes) {
			return fmt.Errorf("%w: entity text is too long or malformed", errStoryImageUnavailable)
		}
	}
	if req.Limit < 0 || req.Limit > editorialImageSearchMax {
		return fmt.Errorf("%w: limit must be between 0 and %d", errStoryImageUnavailable, editorialImageSearchMax)
	}
	return nil
}

func normalizePublicationImageRequest(req PublicationImageRequest) PublicationImageRequest {
	req.OwnerID = strings.TrimSpace(req.OwnerID)
	req.ComputerID = strings.TrimSpace(req.ComputerID)
	req.DocID = strings.TrimSpace(req.DocID)
	req.PublicationVersionID = strings.TrimSpace(req.PublicationVersionID)
	req.Action = strings.TrimSpace(req.Action)
	req.CandidateID = strings.TrimSpace(req.CandidateID)
	req.ImageID = strings.TrimSpace(req.ImageID)
	req.CommonsTitle = strings.TrimSpace(req.CommonsTitle)
	req.AltText = strings.TrimSpace(req.AltText)
	req.Caption = strings.TrimSpace(req.Caption)
	req.Label = strings.TrimSpace(req.Label)
	req.Reason = strings.TrimSpace(req.Reason)
	return req
}

func validatePublicationImageRequest(req PublicationImageRequest, action string) error {
	if !validEditorialID(req.OwnerID, editorialMaxIDRunes) || !validEditorialID(req.ComputerID, editorialMaxIDRunes) {
		return fmt.Errorf("%w: owner_id and computer_id are required and bounded", errStoryImageUnavailable)
	}
	if req.Action != "" && !strings.EqualFold(req.Action, action) {
		return fmt.Errorf("%w: action must be %s", errStoryImageUnavailable, action)
	}
	if req.DocID == "" && req.PublicationVersionID == "" {
		return fmt.Errorf("%w: doc_id or publication_version_id is required", errStoryImageUnavailable)
	}
	if req.DocID != "" && !validEditorialID(req.DocID, editorialMaxIDRunes) {
		return fmt.Errorf("%w: doc_id is malformed", errStoryImageUnavailable)
	}
	if req.PublicationVersionID != "" && !validEditorialID(req.PublicationVersionID, editorialMaxIDRunes) {
		return fmt.Errorf("%w: publication_version_id is malformed", errStoryImageUnavailable)
	}
	if req.ImageID != "" && !validEditorialText(req.ImageID, editorialMaxCandidateRunes) {
		return fmt.Errorf("%w: image_id is too long or malformed", errStoryImageUnavailable)
	}
	if req.CandidateID != "" && !validEditorialText(req.CandidateID, editorialMaxCandidateRunes) {
		return fmt.Errorf("%w: candidate_id is too long or malformed", errStoryImageUnavailable)
	}
	if req.CommonsTitle != "" && !validEditorialText(req.CommonsTitle, editorialMaxCommonsTitle) {
		return fmt.Errorf("%w: commons_title is too long or malformed", errStoryImageUnavailable)
	}
	if req.AltText != "" && !validEditorialText(req.AltText, editorialMaxAltRunes) {
		return fmt.Errorf("%w: alt_text is too long or malformed", errStoryImageUnavailable)
	}
	if req.Caption != "" && !validEditorialText(req.Caption, editorialMaxCaptionRunes) {
		return fmt.Errorf("%w: caption is too long or malformed", errStoryImageUnavailable)
	}
	if req.Label != "" && !validEditorialText(req.Label, editorialMaxLabelRunes) {
		return fmt.Errorf("%w: label is too long or malformed", errStoryImageUnavailable)
	}
	if req.Reason != "" && !validEditorialText(req.Reason, editorialMaxReasonRunes) {
		return fmt.Errorf("%w: reason is too long or malformed", errStoryImageUnavailable)
	}
	if action == "select" {
		imageID := req.ImageID
		if imageID == "" {
			imageID = req.CandidateID
		}
		if imageID == "" {
			return fmt.Errorf("%w: candidate_id or image_id is required", errStoryImageUnavailable)
		}
	}
	return nil
}

// resolveEditorialTarget resolves the story document and its latest published
// public Autopaper version when one exists. An unpublished document is
// admitted so Texture can choose or refuse its image before first publication;
// the choice is stored document-scoped for that publisher.
func (s *Service) resolveEditorialTarget(ctx context.Context, owner, docID, versionID string) (editorialStoryTarget, error) {
	owner, docID, versionID = strings.TrimSpace(owner), strings.TrimSpace(docID), strings.TrimSpace(versionID)
	target := editorialStoryTarget{docID: docID}
	if owner == "" {
		return target, fmt.Errorf("%w: owner_id is required", errStoryImageUnavailable)
	}
	og := s.ogStore()
	if og == nil {
		return target, errors.New("story image: object graph store unavailable")
	}
	if versionID != "" {
		read, err := s.ReadPublicationVersion(ctx, versionID)
		if err != nil {
			if errors.Is(err, errVersionNotReadable) {
				return target, fmt.Errorf("%w: %s is not a published public version", errStoryImageNotPublished, versionID)
			}
			return target, err
		}
		if strings.TrimSpace(read.OwnerID) != owner {
			return target, fmt.Errorf("%w: version %s belongs to another owner", errStoryImageNotPublished, versionID)
		}
		found, err := og.ListObjectsByMetadata(ctx, "choir.publication_version", "$.publication_version_id", read.PublicationVersionID, 1)
		if err != nil {
			return target, err
		}
		if len(found) == 0 {
			return target, fmt.Errorf("%w: version %s has no metadata", errStoryImageNotPublished, versionID)
		}
		versionMeta, err := decodeVersionMetadata(found[0])
		if err != nil {
			return target, err
		}
		if docID == "" {
			docID = strings.TrimSpace(versionMeta.SourceDocID)
		}
		ident, err := publicationIdentityFor(owner, docID)
		if err != nil || ident.PublicationID != read.PublicationID {
			return target, fmt.Errorf("%w: version %s is not the story %q", errStoryImageNotPublished, versionID, docID)
		}
		pubObj, err := og.GetObject(ctx, ident.CanonicalID)
		if err != nil {
			return target, err
		}
		var meta frontPublicationMeta
		if json.Unmarshal(pubObj.Metadata, &meta) != nil || pubObj.Tombstone || meta.State != "published" ||
			meta.OwnerID != owner || meta.PublishMode != PublishModeAuto {
			return target, fmt.Errorf("%w: version %s", errStoryImageNotPublished, versionID)
		}
		return editorialStoryTarget{
			docID: docID, publicationID: ident.PublicationID, publicationCanonicalID: ident.CanonicalID,
			versionID: strings.TrimSpace(read.PublicationVersionID), versionCanonicalID: found[0].CanonicalID,
			published: true, boundComputerID: strings.TrimSpace(versionMeta.PublishedByComputerID),
			supersedesVersionID: strings.TrimSpace(versionMeta.SupersedesVersionID),
		}, nil
	}
	if docID == "" {
		return target, fmt.Errorf("%w: doc_id or publication_version_id is required", errStoryImageUnavailable)
	}
	ident, err := publicationIdentityFor(owner, docID)
	if err != nil {
		return target, fmt.Errorf("%w: doc_id is not a story document id", errStoryImageUnavailable)
	}
	target.publicationID, target.publicationCanonicalID = ident.PublicationID, ident.CanonicalID
	pubObj, err := og.GetObject(ctx, ident.CanonicalID)
	if errors.Is(err, objectgraph.ErrNotFound) {
		// Never target a document id another owner already published: one
		// owner's story id must not become another owner's pending target.
		others, listErr := og.ListObjectsByMetadata(ctx, "choir.publication", "$.source_doc_id", docID, 4)
		if listErr != nil {
			return target, listErr
		}
		for _, other := range others {
			if !other.Tombstone && strings.TrimSpace(other.OwnerID) != owner {
				return target, fmt.Errorf("%w: document %s belongs to another owner", errStoryImageForbidden, docID)
			}
		}
		// Not published yet: the pending document-scoped choice/refusal is
		// applied when the story publishes its first version.
		return target, nil
	}
	if err != nil {
		return target, err
	}
	var meta frontPublicationMeta
	if pubObj.Tombstone || json.Unmarshal(pubObj.Metadata, &meta) != nil || meta.State != "published" ||
		meta.OwnerID != owner || meta.PublishMode != PublishModeAuto {
		return target, fmt.Errorf("%w: story %s is not a published public Autopaper story", errStoryImageNotPublished, docID)
	}
	versions, err := publishedVersions(ctx, og, pubObj.CanonicalID)
	if err != nil {
		return target, err
	}
	if len(versions) == 0 {
		return target, fmt.Errorf("%w: story %s has no published version", errStoryImageNotPublished, docID)
	}
	latest := versions[len(versions)-1]
	versionObj, err := og.GetObject(ctx, latest.CanonicalID)
	if err != nil {
		return target, err
	}
	versionMeta, err := decodeVersionMetadata(versionObj)
	if err != nil {
		return target, err
	}
	manifest, err := s.frontManifest(ctx, og, versionObj.CanonicalID)
	if err != nil || !publicationAccessPolicyAllowsPublicRoute(manifest.AccessPolicy) {
		return target, fmt.Errorf("%w: story %s is not on the public route", errStoryImageNotPublished, docID)
	}
	id := strings.TrimSpace(versionMeta.PublicationVersionID)
	if id == "" {
		id = publicationVersionID(ident.PublicationID, latest.Revision)
	}
	target.versionID, target.versionCanonicalID = id, versionObj.CanonicalID
	target.published = true
	target.boundComputerID = strings.TrimSpace(versionMeta.PublishedByComputerID)
	target.supersedesVersionID = strings.TrimSpace(versionMeta.SupersedesVersionID)
	return target, nil
}

func checkEditorialTargetAuthority(target editorialStoryTarget, computerID string) error {
	computerID = strings.TrimSpace(computerID)
	if target.boundComputerID != "" && target.boundComputerID != computerID {
		return fmt.Errorf("%w: story %s belongs to another computer", errStoryImageForbidden, target.docID)
	}
	return nil
}

func editorialPendingSubjectID(owner, computer, doc string) string {
	return "edp-" + sha256Hex([]byte("story-editorial\x00"+owner+"\x00"+computer+"\x00"+doc))
}

func (s *Service) persistPendingEditorialChoice(ctx context.Context, owner, computer, doc string, choice *editorialImageChoice) error {
	id := editorialPendingSubjectID(owner, computer, doc)
	if choice == nil {
		_, err := s.store.corpus().ExecContext(ctx, `INSERT INTO image_attachments
			(subject_kind,subject_id,image_id,status,error,provenance_json,alt_text,variant,updated_at)
			VALUES (?,?,NULL,'failed',?,'{}','','web',NOW())
			ON CONFLICT (subject_kind,subject_id) DO UPDATE SET image_id=NULL, variant='web',
			alt_text='', provenance_json='{}', match_score=NULL, status='failed', error=excluded.error, updated_at=NOW()`,
			storyEditorialPendingSubject, id, publicationImageRefused)
		return err
	}
	_, err := s.store.corpus().ExecContext(ctx, `INSERT INTO image_attachments
		(subject_kind,subject_id,image_id,variant,alt_text,provenance_json,status,error,updated_at)
		VALUES (?,?,?,'web',?,?,'ready','',NOW())
		ON CONFLICT (subject_kind,subject_id) DO UPDATE SET image_id=excluded.image_id, variant='web',
		alt_text=excluded.alt_text, provenance_json=excluded.provenance_json, match_score=NULL,
		status='ready', error='', updated_at=NOW()`,
		storyEditorialPendingSubject, id, choice.row.imageID, choice.alt, mustJSON(choice.prov))
	return err
}

// applyPendingEditorialImage applies the document-scoped editorial choice or
// refusal recorded for this publisher to a newly published version, before the
// automatic carryover runs. It returns true when a pending choice or refusal
// was applied.
func (s *Service) applyPendingEditorialImage(ctx context.Context, owner, computer, doc, versionID string) (bool, error) {
	owner, computer, doc, versionID = strings.TrimSpace(owner), strings.TrimSpace(computer), strings.TrimSpace(doc), strings.TrimSpace(versionID)
	if owner == "" || computer == "" || doc == "" || versionID == "" {
		return false, nil
	}
	id := editorialPendingSubjectID(owner, computer, doc)
	var status, errText string
	err := s.store.corpus().QueryRowContext(ctx, `SELECT status,error FROM image_attachments
		WHERE subject_kind=? AND subject_id=?`, storyEditorialPendingSubject, id).Scan(&status, &errText)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if status == "failed" && strings.TrimSpace(errText) == publicationImageRefused {
		return true, s.RefusePublicationImage(ctx, versionID)
	}
	if status != "ready" {
		return false, nil
	}
	res, err := s.store.corpus().ExecContext(ctx, `INSERT INTO image_attachments
		(subject_kind,subject_id,image_id,variant,alt_text,provenance_json,status,error,updated_at)
		SELECT ?,?,a.image_id,a.variant,a.alt_text,a.provenance_json,'ready','',NOW()
		FROM image_attachments a JOIN image_corpus_items i ON i.image_id=a.image_id
		WHERE a.subject_kind=? AND a.subject_id=? AND a.status='ready' AND a.image_id IS NOT NULL
		AND NOT i.tombstone AND NOT i.ai_generated AND i.rights IN ('cc0','cc-by','source-licensed')
		ON CONFLICT (subject_kind,subject_id) DO UPDATE SET image_id=excluded.image_id, variant=excluded.variant,
		alt_text=excluded.alt_text, provenance_json=excluded.provenance_json, match_score=NULL,
		status='ready', error='', updated_at=NOW()`,
		publicationImageSubject, versionID, storyEditorialPendingSubject, id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func (s *Service) attachEditorialImage(ctx context.Context, versionID string, choice *editorialImageChoice) error {
	_, err := s.store.corpus().ExecContext(ctx, `INSERT INTO image_attachments
		(subject_kind,subject_id,image_id,variant,alt_text,provenance_json,status,error,updated_at)
		VALUES (?,?,?,'web',?,?,'ready','',NOW())
		ON CONFLICT (subject_kind,subject_id) DO UPDATE SET image_id=excluded.image_id, variant='web',
		alt_text=excluded.alt_text, provenance_json=excluded.provenance_json, match_score=NULL,
		status='ready', error='', updated_at=NOW()`,
		publicationImageSubject, versionID, choice.row.imageID, choice.alt, mustJSON(choice.prov))
	return err
}

func (s *Service) readEditorialImageRecord(ctx context.Context, imageID string) (editorialCorpusRow, error) {
	var row editorialCorpusRow
	err := s.store.corpus().QueryRowContext(ctx, `SELECT i.image_id,i.alt_text,i.caption,i.rights,i.attribution_text,
		i.license_name,i.license_url,i.creator,i.source_url,i.source_kind,i.width,i.height
		FROM image_corpus_items i WHERE i.image_id=? AND`+editorialImageEligible, imageID).Scan(
		&row.imageID, &row.alt, &row.caption, &row.rights, &row.attribution, &row.license, &row.licenseURL,
		&row.creator, &row.sourceURL, &row.sourceKind, &row.width, &row.height)
	if errors.Is(err, sql.ErrNoRows) {
		return row, errImageNotEligible
	}
	return row, err
}

func (s *Service) selectCommonsCandidate(ctx context.Context, req PublicationImageRequest) (editorialCorpusRow, string, error) {
	if s.wikimedia == nil {
		return editorialCorpusRow{}, "", errors.New("Wikimedia Commons is not configured")
	}
	title := strings.TrimSpace(req.CommonsTitle)
	candidateID := strings.TrimSpace(req.CandidateID)
	if title == "" && strings.HasPrefix(candidateID, "commons:") {
		title = strings.TrimSpace(strings.TrimPrefix(candidateID, "commons:"))
	}
	if title == "" || !validEditorialText(title, editorialMaxCommonsTitle) {
		return editorialCorpusRow{}, "", fmt.Errorf("%w: commons_title is required and bounded", errStoryImageUnavailable)
	}
	if !strings.HasPrefix(title, "File:") {
		title = "File:" + title
	}
	page, err := s.wikimedia.fileInfo(ctx, title)
	if err != nil {
		if errors.Is(err, errWikimediaNoMatch) {
			return editorialCorpusRow{}, "", fmt.Errorf("%w: %s is not on Wikimedia Commons", errImageNotEligible, title)
		}
		return editorialCorpusRow{}, "", err
	}
	if len(page.ImageInfo) == 0 {
		return editorialCorpusRow{}, "", fmt.Errorf("%w: %s has no image metadata", errImageNotEligible, title)
	}
	info := page.ImageInfo[0]
	if info.MIME != "image/jpeg" && info.MIME != "image/png" {
		return editorialCorpusRow{}, "", fmt.Errorf("%w: %s is not a JPEG or PNG photograph", errImageNotEligible, page.Title)
	}
	cand, reason, ok := acceptWikimediaCandidateChecked(page.Title, info, nil, true, page.categoryTitles()...)
	if !ok {
		if reason == "rights" {
			return editorialCorpusRow{}, "", fmt.Errorf("%w: %s failed the rights filter", errImageNotEligible, page.Title)
		}
		return editorialCorpusRow{}, "", fmt.Errorf("%w: %s is not an eligible photograph (%s)", errImageNotEligible, page.Title, reason)
	}
	data, err := s.wikimedia.download(ctx, cand.downloadURL)
	if err != nil {
		return editorialCorpusRow{}, "", err
	}
	if mime := imageCorpusSniffType(data); mime != "image/jpeg" && mime != "image/png" {
		return editorialCorpusRow{}, "", fmt.Errorf("%w: %s is not a JPEG or PNG", errImageNotEligible, page.Title)
	}
	// The shared corpus row carries ONLY Wikimedia Commons's own verified
	// metadata. Never a guest request's alt text, caption, label or document
	// text: one story's editorial copy must never poison every other owner's
	// shared corpus search, prompts or fallback hero. The story-specific copy
	// is stored only on the publication attachment.
	item, err := s.registerCorpusImage(ctx, ImageRegistration{
		Rights: cand.rights, Data: data, Title: cand.title,
		Description: imagecorpus.IndexText(cand.description, cand.title),
		Alt:         cand.alt, Caption: cand.description,
	})
	if err != nil {
		return editorialCorpusRow{}, "", err
	}
	row, err := s.readEditorialImageRecord(ctx, item.Asset.ID())
	if err != nil {
		return editorialCorpusRow{}, "", err
	}
	return row, "commons:" + page.Title, nil
}

func (s *Service) prepareEditorialChoice(ctx context.Context, req PublicationImageRequest) (*editorialImageChoice, string, error) {
	imageID := req.ImageID
	if imageID == "" {
		imageID = req.CandidateID
	}
	var row editorialCorpusRow
	candidateID := req.CandidateID
	var err error
	switch {
	case strings.HasPrefix(imageID, "img-"):
		row, err = s.readEditorialImageRecord(ctx, imageID)
		if err != nil {
			return nil, "", err
		}
		candidateID = row.imageID
	case strings.HasPrefix(req.CandidateID, "commons:") || req.CommonsTitle != "":
		row, candidateID, err = s.selectCommonsCandidate(ctx, req)
		if err != nil {
			return nil, "", err
		}
	default:
		return nil, "", fmt.Errorf("%w: candidate_id must name a corpus image or a Commons file", errStoryImageUnavailable)
	}
	label := req.Label
	if label == "" {
		label = storyImageChoiceLabel
	}
	alt := firstNonEmpty(req.AltText, row.alt, row.caption)
	if strings.TrimSpace(alt) == "" {
		return nil, "", fmt.Errorf("%w: alt_text is required for an image with no stored alt text", errStoryImageUnavailable)
	}
	caption := firstNonEmpty(req.Caption, row.caption, row.alt)
	alt = clipEditorialRunes(strings.TrimSpace(alt), editorialMaxAltRunes)
	caption = clipEditorialRunes(strings.TrimSpace(caption), editorialMaxCaptionRunes)
	label = clipEditorialRunes(strings.TrimSpace(label), editorialMaxLabelRunes)
	prov := &ImageProvenance{
		Rights: row.rights, Attribution: row.attribution, License: row.license, LicenseURL: row.licenseURL,
		SourceURL: row.sourceURL, Creator: row.creator, ImageID: row.imageID, SourceKind: "editorial-choice",
		AI: false, Label: label, Caption: caption,
	}
	return &editorialImageChoice{row: row, alt: alt, caption: caption, label: label, prov: prov}, candidateID, nil
}

// SelectPublicationImage records one vetted editorial image choice for the
// owner's document and publisher. When the document is already published the
// choice attaches to its latest published version immediately; when it is not
// yet published (including first publication) the choice is stored
// document-scoped and applied when PublishTexture publishes the story.
func (s *Service) SelectPublicationImage(ctx context.Context, req PublicationImageRequest) (PublicationImageResult, error) {
	req = normalizePublicationImageRequest(req)
	if err := validatePublicationImageRequest(req, "select"); err != nil {
		return PublicationImageResult{}, err
	}
	if err := s.requireEditorialPlatformTier(req.ComputerID); err != nil {
		return PublicationImageResult{}, err
	}
	// Refuse an unauthorized or foreign-computer target before any Commons
	// egress or corpus ingest, then re-resolve under the publish lock below.
	if early, err := s.resolveEditorialTarget(ctx, req.OwnerID, req.DocID, req.PublicationVersionID); err != nil {
		return PublicationImageResult{}, err
	} else if err := checkEditorialTargetAuthority(early, req.ComputerID); err != nil {
		return PublicationImageResult{}, err
	}
	choice, candidateID, err := s.prepareEditorialChoice(ctx, req)
	if err != nil {
		return PublicationImageResult{}, err
	}
	// Serializing with PublishTexture (writeMu) closes the in-flight publish
	// race: a selection is either recorded before the publish applies the
	// pending document choice, or attaches to the just-published version.
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	target, err := s.resolveEditorialTarget(ctx, req.OwnerID, req.DocID, req.PublicationVersionID)
	if err != nil {
		return PublicationImageResult{}, err
	}
	if err := checkEditorialTargetAuthority(target, req.ComputerID); err != nil {
		return PublicationImageResult{}, err
	}
	if err := s.persistPendingEditorialChoice(ctx, req.OwnerID, req.ComputerID, target.docID, choice); err != nil {
		return PublicationImageResult{}, err
	}
	if target.versionID != "" {
		if err := s.attachEditorialImage(ctx, target.versionID, choice); err != nil {
			return PublicationImageResult{}, err
		}
	}
	s.recordEditorialOutcomeForForecasts(ctx, req.OwnerID, req.ComputerID, target.docID, "select", choice.row.imageID)
	res := PublicationImageResult{
		Action: "select", PublicationVersionID: target.versionID, ImageID: choice.row.imageID, CandidateID: candidateID,
		ImageURL: s.publicBase() + PublicImageCorpusPrefix + choice.row.imageID + "/web", AltText: choice.alt,
		Caption: choice.caption, Label: choice.label, Provenance: choice.prov, Pending: target.versionID == "",
	}
	log.Printf("corpusd: publication image selected owner=%s computer=%s doc=%s version=%s pending=%t image=%s candidate=%s label=%q source=%s",
		req.OwnerID, req.ComputerID, target.docID, target.versionID, res.Pending, choice.row.imageID, candidateID, choice.label, choice.row.sourceKind)
	return res, nil
}

// RefuseStoryImage records Texture's explicit "no image" for the document and
// its latest published version (when one exists), clearing any attachment and
// carrying the refusal to the next published version.
func (s *Service) RefuseStoryImage(ctx context.Context, req PublicationImageRequest) (PublicationImageResult, error) {
	req = normalizePublicationImageRequest(req)
	if err := validatePublicationImageRequest(req, "refuse"); err != nil {
		return PublicationImageResult{}, err
	}
	if err := s.requireEditorialPlatformTier(req.ComputerID); err != nil {
		return PublicationImageResult{}, err
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	target, err := s.resolveEditorialTarget(ctx, req.OwnerID, req.DocID, req.PublicationVersionID)
	if err != nil {
		return PublicationImageResult{}, err
	}
	if err := checkEditorialTargetAuthority(target, req.ComputerID); err != nil {
		return PublicationImageResult{}, err
	}
	if err := s.persistPendingEditorialChoice(ctx, req.OwnerID, req.ComputerID, target.docID, nil); err != nil {
		return PublicationImageResult{}, err
	}
	if target.versionID != "" {
		if err := s.RefusePublicationImage(ctx, target.versionID); err != nil {
			return PublicationImageResult{}, err
		}
	}
	s.recordEditorialOutcomeForForecasts(ctx, req.OwnerID, req.ComputerID, target.docID, "refuse", "")
	reason := clipLogText(req.Reason, 160)
	log.Printf("corpusd: publication image refused owner=%s computer=%s doc=%s version=%s pending=%t reason=%q",
		req.OwnerID, req.ComputerID, target.docID, target.versionID, target.versionID == "", reason)
	return PublicationImageResult{Action: "refuse", PublicationVersionID: target.versionID, Refused: true,
		Reason: strings.TrimSpace(req.Reason), Pending: target.versionID == ""}, nil
}

func imageCorpusSniffType(data []byte) string {
	return provider.SniffImageType(data)
}

func decodeEditorialImageRequest(w http.ResponseWriter, r *http.Request, out any) bool {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return false
	}
	if r.Body == nil {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid request body"})
		return false
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(out); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeJSON(w, http.StatusRequestEntityTooLarge, apiError{Error: "request body is too large"})
			return false
		}
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid request body"})
		return false
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeJSON(w, http.StatusRequestEntityTooLarge, apiError{Error: "request body is too large"})
			return false
		}
		writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid request body"})
		return false
	}
	return true
}

// HandleImageSearch serves POST /internal/platform/images/search for a bound
// guest's owner and computer, or a host-internal caller.
func (h *ObjectGraphHandler) HandleImageSearch(w http.ResponseWriter, r *http.Request) {
	var req ImageSearchRequest
	if !decodeEditorialImageRequest(w, r, &req) {
		return
	}
	req.OwnerID, req.ComputerID = strings.TrimSpace(req.OwnerID), strings.TrimSpace(req.ComputerID)
	if req.OwnerID == "" || req.ComputerID == "" {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "owner_id and computer_id are required"})
		return
	}
	if err := h.requireInternalOrBoundGuest(r, req.OwnerID, req.ComputerID, false); err != nil {
		writeJSON(w, http.StatusForbidden, apiError{Error: err.Error()})
		return
	}
	if h.readyService == nil {
		writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "image search unavailable"})
		return
	}
	res, err := h.readyService.SearchEditorialImages(r.Context(), req)
	if err != nil {
		log.Printf("corpusd: image search failed owner=%s computer=%s query=%q err=%v",
			req.OwnerID, req.ComputerID, clipLogText(req.Query, 160), err)
		status := http.StatusBadRequest
		switch {
		case errors.Is(err, errStoryImageForbidden):
			status = http.StatusForbidden
		case errors.Is(err, errWikimediaBackoff):
			status = http.StatusServiceUnavailable
		}
		writeJSON(w, status, apiError{Error: err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// HandleImageView serves POST /internal/platform/images/view for a bound
// guest's owner and computer, or a host-internal caller. It returns the web
// variant bytes (base64) and verified metadata for 1..6 rights-permitted,
// non-AI photographs so Research and Texture desks can visually inspect
// candidates in their next model turn.
func (h *ObjectGraphHandler) HandleImageView(w http.ResponseWriter, r *http.Request) {
	var req ImageViewRequest
	if !decodeEditorialImageRequest(w, r, &req) {
		return
	}
	req.OwnerID, req.ComputerID = strings.TrimSpace(req.OwnerID), strings.TrimSpace(req.ComputerID)
	if req.OwnerID == "" || req.ComputerID == "" {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "owner_id and computer_id are required"})
		return
	}
	if err := h.requireInternalOrBoundGuest(r, req.OwnerID, req.ComputerID, false); err != nil {
		writeJSON(w, http.StatusForbidden, apiError{Error: err.Error()})
		return
	}
	if h.readyService == nil {
		writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "image view unavailable"})
		return
	}
	res, err := h.readyService.ViewEditorialImages(r.Context(), req)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, errStoryImageForbidden) {
			status = http.StatusForbidden
		}
		log.Printf("corpusd: image view failed owner=%s computer=%s err=%v", req.OwnerID, req.ComputerID, err)
		writeJSON(w, status, apiError{Error: err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func validateAndDedupeImageViewRequest(req ImageViewRequest) ([]string, error) {
	if !validEditorialID(req.OwnerID, editorialMaxIDRunes) || !validEditorialID(req.ComputerID, editorialMaxIDRunes) {
		return nil, fmt.Errorf("%w: owner_id and computer_id are required and bounded", errStoryImageUnavailable)
	}
	if len(req.CandidateIDs) == 0 || len(req.CandidateIDs) > editorialImageViewMax {
		return nil, fmt.Errorf("%w: candidate_ids must hold between 1 and %d entries", errStoryImageUnavailable, editorialImageViewMax)
	}
	seen := make(map[string]bool, len(req.CandidateIDs))
	ids := make([]string, 0, len(req.CandidateIDs))
	for _, raw := range req.CandidateIDs {
		cid := strings.TrimSpace(raw)
		if cid == "" {
			continue
		}
		if !validEditorialText(cid, editorialMaxCandidateRunes) {
			return nil, fmt.Errorf("%w: candidate_id is too long or malformed", errStoryImageUnavailable)
		}
		if seen[cid] {
			continue
		}
		seen[cid] = true
		ids = append(ids, cid)
	}
	if len(ids) == 0 {
		return nil, fmt.Errorf("%w: candidate_ids must hold at least one candidate", errStoryImageUnavailable)
	}
	return ids, nil
}

// ViewEditorialImages resolves 1..6 vetted non-AI corpus or Wikimedia Commons
// image candidates and returns their web variant bytes plus verified metadata.
// Per-candidate refusals or caps are reported in Errors without failing other
// eligible images.
func (s *Service) ViewEditorialImages(ctx context.Context, req ImageViewRequest) (ImageViewResult, error) {
	ids, err := validateAndDedupeImageViewRequest(req)
	if err != nil {
		return ImageViewResult{}, err
	}
	if err := s.requireEditorialPlatformTier(req.ComputerID); err != nil {
		return ImageViewResult{}, err
	}
	out := ImageViewResult{Items: []ImageViewItem{}}
	seenImageID := make(map[string]bool, len(ids))
	totalBytes := 0
	for _, cid := range ids {
		var row editorialCorpusRow
		resolvedID := cid
		switch {
		case strings.HasPrefix(cid, "img-"):
			row, err = s.readEditorialImageRecord(ctx, cid)
			if err != nil {
				out.Errors = append(out.Errors, ImageViewError{CandidateID: cid, Error: err.Error()})
				continue
			}
			resolvedID = row.imageID
		case strings.HasPrefix(cid, "commons:"):
			row, resolvedID, err = s.selectCommonsCandidate(ctx, PublicationImageRequest{CandidateID: cid})
			if err != nil {
				out.Errors = append(out.Errors, ImageViewError{CandidateID: cid, Error: err.Error()})
				continue
			}
		default:
			out.Errors = append(out.Errors, ImageViewError{CandidateID: cid, Error: "candidate_id must name a corpus image (img-...) or Commons file (commons:File:...)"})
			continue
		}
		if seenImageID[row.imageID] {
			continue
		}
		seenImageID[row.imageID] = true
		item, err := s.readCorpusImage(ctx, row.imageID)
		if err != nil {
			out.Errors = append(out.Errors, ImageViewError{CandidateID: cid, Error: "image record unavailable"})
			continue
		}
		v, ok := item.Asset.Variants["web"]
		if !ok || v.Digest == "" {
			v, ok = item.Asset.Variants["full"]
		}
		if !ok || v.Digest == "" {
			out.Errors = append(out.Errors, ImageViewError{CandidateID: cid, Error: "image variant unavailable"})
			continue
		}
		if v.Bytes > editorialImageViewMaxItemBytes {
			out.Errors = append(out.Errors, ImageViewError{CandidateID: cid, Error: fmt.Sprintf("image exceeds %d byte item limit", editorialImageViewMaxItemBytes)})
			continue
		}
		data, mime, err := s.imageCAS().Get("artifact:sha256:" + v.Digest)
		if err != nil || mime != v.MIME || len(data) != v.Bytes {
			out.Errors = append(out.Errors, ImageViewError{CandidateID: cid, Error: "image bytes unavailable"})
			continue
		}
		if len(data) > editorialImageViewMaxItemBytes {
			out.Errors = append(out.Errors, ImageViewError{CandidateID: cid, Error: fmt.Sprintf("image exceeds %d byte item limit", editorialImageViewMaxItemBytes)})
			continue
		}
		if totalBytes+len(data) > editorialImageViewMaxTotalBytes {
			out.Errors = append(out.Errors, ImageViewError{CandidateID: cid, Error: fmt.Sprintf("total image bytes exceed %d byte limit", editorialImageViewMaxTotalBytes)})
			continue
		}
		totalBytes += len(data)
		alt, caption := strings.TrimSpace(row.alt), strings.TrimSpace(row.caption)
		w, h := v.Width, v.Height
		if w <= 0 {
			w = row.width
		}
		if h <= 0 {
			h = row.height
		}
		out.Items = append(out.Items, ImageViewItem{
			CandidateID:   resolvedID,
			CorpusImageID: row.imageID,
			Title:         clipEditorialRunes(firstNonEmpty(caption, alt, "Untitled image"), 200),
			Description:   clipEditorialRunes(firstNonEmpty(alt, caption), 500),
			Caption:       clipEditorialRunes(caption, 500),
			Alt:           clipEditorialRunes(alt, 500),
			Width:         w,
			Height:        h,
			Rights:        clipEditorialRunes(row.rights, 40),
			License:       clipEditorialRunes(row.license, 80),
			LicenseURL:    clipEditorialRunes(row.licenseURL, 512),
			Attribution:   clipEditorialRunes(row.attribution, 240),
			Creator:       clipEditorialRunes(row.creator, 160),
			SourceURL:     clipEditorialRunes(row.sourceURL, 512),
			MIMEType:      mime,
			DataBase64:    base64.StdEncoding.EncodeToString(data),
		})
	}
	return out, nil
}

// HandlePublicationImage serves POST /internal/platform/publications/image:
// Texture's explicit select or refusal for one of its own story versions.
func (h *ObjectGraphHandler) HandlePublicationImage(w http.ResponseWriter, r *http.Request) {
	var req PublicationImageRequest
	if !decodeEditorialImageRequest(w, r, &req) {
		return
	}
	req.OwnerID, req.ComputerID = strings.TrimSpace(req.OwnerID), strings.TrimSpace(req.ComputerID)
	if req.OwnerID == "" || req.ComputerID == "" {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "owner_id and computer_id are required"})
		return
	}
	if err := h.requireInternalOrBoundGuest(r, req.OwnerID, req.ComputerID, false); err != nil {
		writeJSON(w, http.StatusForbidden, apiError{Error: err.Error()})
		return
	}
	if h.readyService == nil {
		writeJSON(w, http.StatusServiceUnavailable, apiError{Error: "publication image unavailable"})
		return
	}
	var res PublicationImageResult
	var err error
	switch strings.ToLower(strings.TrimSpace(req.Action)) {
	case "select":
		res, err = h.readyService.SelectPublicationImage(r.Context(), req)
	case "refuse":
		res, err = h.readyService.RefuseStoryImage(r.Context(), req)
	default:
		writeJSON(w, http.StatusBadRequest, apiError{Error: "action must be select or refuse"})
		return
	}
	if err != nil {
		status := http.StatusBadRequest
		switch {
		case errors.Is(err, errStoryImageForbidden):
			status = http.StatusForbidden
		case errors.Is(err, errImageNotEligible):
			status = http.StatusUnprocessableEntity
		case errors.Is(err, errStoryImageNotPublished):
			status = http.StatusConflict
		case errors.Is(err, errWikimediaBackoff):
			status = http.StatusServiceUnavailable
		}
		log.Printf("corpusd: publication image %s failed owner=%s computer=%s doc=%q version=%q candidate=%q err=%v",
			req.Action, req.OwnerID, req.ComputerID, req.DocID, req.PublicationVersionID, req.CandidateID, err)
		writeJSON(w, status, apiError{Error: err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, res)
}
