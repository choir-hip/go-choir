package platform

// Entity visuals: a canonical choir.entity gets one real, rights-permitted
// picture from Wikidata and Wikimedia Commons, with no model call and no AI
// generation (owner, 2026-12-21: "Yes we should do programmatic lookups before
// research desk"; docs/design/capture-desk-entity-visuals-and-exact-textures-2026-12-21.md
// section 3.1 and 4 slice 2).
//
// The entity's Wikidata item names its pictures: P18 (image), P154 (logo) and
// P242 (locator map), each a Commons file. The first property that yields an
// acceptable file wins, in that order. Each file goes through the very filter
// image_source_wikimedia.go applies to a keyword search (CC0 / public domain,
// CC BY and CC BY-SA only; NonFree, Restrictions, NC, ND, GFDL, fair use,
// unknown or missing license, missing creator and bad license URL all refuse),
// so there is one license policy, not two. The picture is registered in
// image_corpus_items and attached to image_attachments with
// subject_kind='entity' and subject_id=<the entity's canonical id>. One
// attachment per entity (the table's key), idempotent, and never an AI image.
//
// It is not run on a story's publication and is not a switch: the host calls
// EnsureEntityVisual (or the route in objectgraph_entity_visual.go, which the
// research desk's choir.EntityVisual reaches) for entities that want a picture.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/yusefmosiah/go-choir/internal/imagecorpus"
	"github.com/yusefmosiah/go-choir/internal/provider"
	"github.com/yusefmosiah/go-choir/internal/types"
)

const (
	// entityImageSubject is image_attachments.subject_kind of an entity picture.
	entityImageSubject = "entity"

	wikidataAPIBase = "https://www.wikidata.org/w/api.php"

	// entityVisualNone is the error a "nothing acceptable" attachment carries.
	// It is a cache of the answer: the lookup is not repeated before
	// entityVisualNoneTTL has passed, because Wikidata and Commons rarely gain a
	// freely licensed picture within a day.
	entityVisualNone    = "no rights-permitted Wikidata/Commons visual"
	entityVisualNoneTTL = 24 * time.Hour

	wikidataSearchLimit = 5
)

// Entity visual statuses a caller sees.
const (
	EntityVisualReady   = "ready"
	EntityVisualNone    = "none"
	EntityVisualPending = "pending"
	EntityVisualBackoff = "backoff"
)

// entityVisualProperties are the Wikidata properties that name a picture of an
// item, in the order they are tried.
var entityVisualProperties = []struct{ ID, Label string }{
	{"P18", "image"},
	{"P154", "logo"},
	{"P242", "map"},
}

// EntityVisualSubject names the entity a picture is for.
type EntityVisualSubject struct {
	// CanonicalID is the choir.entity's canonical object id; the attachment's
	// subject_id.
	CanonicalID string
	Name        string
	// WikidataID is wd:Q<n> or Q<n>; empty when the entity has none, in which
	// case the name is looked up on Wikidata (exact label match only).
	WikidataID string
	// EntityType, when set, is the choir.entity type a name lookup's item must
	// agree with ("instance of"). It is not consulted when WikidataID is set.
	EntityType string
}

// EntityVisual is what EnsureEntityVisual answers.
type EntityVisual struct {
	Entity string `json:"entity"`
	Status string `json:"status"`
	// Property is the Wikidata property the picture came from (P18, P154, P242).
	Property string `json:"property,omitempty"`
	ImageID  string `json:"image_id,omitempty"`
	// WikidataID is the item the picture came from, also when the name found it.
	WikidataID string `json:"wikidata_id,omitempty"`
	ImageFields
	// Retry names how long a backoff status asks the caller to wait.
	RetryAfterSeconds int `json:"retry_after_seconds,omitempty"`
}

type entityVisualFound struct {
	QID      string
	Property string
	Image    *wikimediaImage
}

var errEntityVisualNone = errors.New(entityVisualNone)

// entityAttachmentProvenance is an entity attachment's provenance_json: the
// served provenance and the Wikidata item, kept so a cached answer names it.
type entityAttachmentProvenance struct {
	*ImageProvenance
	WikidataID string `json:"wikidata_id,omitempty"`
}

const wikidataHuman = "Q5"

// wikidataNeverNamedKinds are "instance of" values that veto an organization or
// place even beside an allowed one: a name that finds one found something else.
var wikidataNeverNamedKinds = map[string]bool{
	wikidataHuman: true,
	"Q4167410":    true, // disambiguation page
	"Q22808320":   true, // human name disambiguation page
	"Q101352":     true, // family name
	"Q202444":     true, // given name
	"Q4167836":    true, // Wikimedia category
	"Q11266439":   true, // Wikimedia template
	"Q13406463":   true, // Wikimedia list article
	"Q11424":      true, // film
	"Q5398426":    true, // television series
	"Q482994":     true, // album
	"Q134556":     true, // single
	"Q7366":       true, // song
	"Q571":        true, // book
}

// wikidataKindAllowed reports whether an item of these "instance of" values can
// be the entity type a name was looked up for. A person must be a human; an
// organization or place must name a kind on its list, so no P31 is refused.
func wikidataKindAllowed(entityType string, instanceOf []string) bool {
	switch entityType {
	case "":
		return true
	case types.EntityTypePerson:
		return slices.Contains(instanceOf, wikidataHuman)
	case types.EntityTypeOrganization:
		return wikidataListedKind(instanceOf, wikidataOrganizationKinds)
	case types.EntityTypePlace:
		return wikidataListedKind(instanceOf, wikidataPlaceKinds)
	}
	return false
}

func wikidataListedKind(instanceOf []string, allowed map[string]bool) bool {
	return slices.ContainsFunc(instanceOf, func(id string) bool { return allowed[id] }) &&
		!slices.ContainsFunc(instanceOf, func(id string) bool { return wikidataNeverNamedKinds[id] })
}

// acronymName reports that name, less a leading "the", is one word with letters
// and no lower-case one ("WHO", "F.B.I."): an acronym, whose case tells it apart
// from a common word.
func acronymName(name string) (string, bool) {
	words := strings.Fields(name)
	if len(words) > 1 && strings.EqualFold(words[0], "the") {
		words = words[1:]
	}
	if len(words) != 1 || strings.IndexFunc(words[0], unicode.IsLower) >= 0 ||
		strings.IndexFunc(words[0], unicode.IsUpper) < 0 {
		return "", false
	}
	return words[0], true
}

// NormalizeWikidataID returns Q<n> for wd:Q<n>, Q<n> or q<n>.
func NormalizeWikidataID(raw string) (string, bool) {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(strings.TrimPrefix(s, "wd:"), "WD:")
	s = strings.ToUpper(s)
	if !types.WikidataQIDRE.MatchString(s) {
		return "", false
	}
	return s, true
}

// wikidataGet is one Wikidata API read, through the client's pacing.
func (c *wikimediaClient) wikidataGet(ctx context.Context, wikidataBase string, q url.Values) ([]byte, error) {
	q.Set("format", "json")
	q.Set("formatversion", "2")
	body, err := c.get(ctx, wikidataBase+"?"+q.Encode())
	if err != nil {
		return nil, err
	}
	c.noteSuccess()
	return body, nil
}

// wikidataPictureFiles reads the item's P18, P154 and P242 statements: for each
// property the Commons file names in preference order (preferred rank before
// normal, deprecated dropped, a statement with no value dropped). A non-empty
// entityType also requires the item's "instance of" values to agree with it.
func (c *wikimediaClient) wikidataPictureFiles(ctx context.Context, wikidataBase, qid, entityType string) (map[string][]string, error) {
	q := url.Values{}
	q.Set("action", "wbgetentities")
	q.Set("ids", qid)
	q.Set("props", "claims")
	body, err := c.wikidataGet(ctx, wikidataBase, q)
	if err != nil {
		return nil, err
	}
	var resp struct {
		Entities map[string]struct {
			Claims map[string][]struct {
				Rank     string `json:"rank"`
				Mainsnak struct {
					Snaktype  string `json:"snaktype"`
					Datavalue struct {
						Value json.RawMessage `json:"value"`
					} `json:"datavalue"`
				} `json:"mainsnak"`
			} `json:"claims"`
		} `json:"entities"`
		Error *struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("wikidata response: %w", err)
	}
	if resp.Error != nil {
		return nil, fmt.Errorf("wikidata refused: %s", resp.Error.Code)
	}
	out := map[string][]string{}
	entity := resp.Entities[qid]
	// An item with "subclass of" is a kind of thing ("woman", "right"), not
	// one person, organization or place: its picture illustrates no story.
	for _, st := range entity.Claims["P279"] {
		if st.Rank != "deprecated" {
			return out, nil
		}
	}
	var instanceOf []string
	for _, st := range entity.Claims["P31"] {
		var item struct {
			ID string `json:"id"`
		}
		if st.Rank != "deprecated" && st.Mainsnak.Snaktype == "value" &&
			json.Unmarshal(st.Mainsnak.Datavalue.Value, &item) == nil {
			instanceOf = append(instanceOf, item.ID)
		}
	}
	if !wikidataKindAllowed(entityType, instanceOf) {
		return out, nil
	}
	for _, prop := range entityVisualProperties {
		type ranked struct {
			name string
			pref int
		}
		var files []ranked
		for _, st := range entity.Claims[prop.ID] {
			if st.Rank == "deprecated" || st.Mainsnak.Snaktype != "value" {
				continue
			}
			var name string
			if json.Unmarshal(st.Mainsnak.Datavalue.Value, &name) != nil || !validCommonsFileName(name) {
				continue
			}
			pref := 1
			if st.Rank == "preferred" {
				pref = 0
			}
			files = append(files, ranked{name, pref})
		}
		sort.SliceStable(files, func(i, j int) bool { return files[i].pref < files[j].pref })
		for _, f := range files {
			out[prop.ID] = append(out[prop.ID], f.name)
		}
	}
	return out, nil
}

// validCommonsFileName refuses a name that could change the query it is put
// in: control characters, the title separator and a namespace prefix.
func validCommonsFileName(name string) bool {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 240 || strings.ContainsAny(name, "|\n\r\t\x00#<>[]{}") {
		return false
	}
	return !strings.Contains(name, ":")
}

// commonsFile reads one Commons file's image info (the same fields the keyword
// search reads) by title.
func (c *wikimediaClient) commonsFile(ctx context.Context, name string) (wikimediaPage, bool, error) {
	q := url.Values{}
	q.Set("action", "query")
	q.Set("format", "json")
	q.Set("formatversion", "2")
	q.Set("titles", "File:"+name)
	q.Set("prop", "imageinfo")
	q.Set("iiprop", "url|size|mime|extmetadata")
	q.Set("iiurlwidth", strconv.Itoa(wikimediaThumbWidth))
	body, err := c.get(ctx, c.baseURL+"?"+q.Encode())
	if err != nil {
		return wikimediaPage{}, false, err
	}
	var resp wikimediaResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return wikimediaPage{}, false, fmt.Errorf("wikimedia file response: %w", err)
	}
	if resp.Error != nil {
		return wikimediaPage{}, false, fmt.Errorf("wikimedia file refused: %s", resp.Error.Code)
	}
	c.noteSuccess()
	for _, p := range resp.Query.Pages {
		if len(p.ImageInfo) > 0 {
			return p, true, nil
		}
	}
	return wikimediaPage{}, false, nil
}

// searchWikidataItem finds the one Wikidata item whose label is exactly name
// (case and punctuation folded). A short acronym instead needs a label or alias
// in its own case: "ICE" is not "ice". Two such items, or none, answer no item:
// a picture of the wrong entity is worse than none.
func (c *wikimediaClient) searchWikidataItem(ctx context.Context, wikidataBase, name string) (string, bool, error) {
	norm := types.NormalizeEntityName(name)
	if norm == "" {
		return "", false, nil
	}
	q := url.Values{}
	q.Set("action", "wbsearchentities")
	q.Set("search", name)
	q.Set("language", "en")
	q.Set("uselang", "en")
	q.Set("type", "item")
	q.Set("limit", strconv.Itoa(wikidataSearchLimit))
	body, err := c.wikidataGet(ctx, wikidataBase, q)
	if err != nil {
		return "", false, err
	}
	var resp struct {
		Search []struct {
			ID    string `json:"id"`
			Label string `json:"label"`
			Match struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"match"`
		} `json:"search"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return "", false, fmt.Errorf("wikidata search response: %w", err)
	}
	acronym, isAcronym := acronymName(name)
	isAcronym = isAcronym && len(acronym) <= 5 && strings.Trim(acronym, "ABCDEFGHIJKLMNOPQRSTUVWXYZ") == ""
	found := ""
	for _, hit := range resp.Search {
		if isAcronym {
			if hit.Label != acronym && (hit.Match.Type != "alias" || hit.Match.Text != acronym) {
				continue
			}
		} else if types.NormalizeEntityName(hit.Label) != norm {
			continue
		}
		qid, ok := NormalizeWikidataID(hit.ID)
		if !ok {
			continue
		}
		if found != "" && found != qid {
			return "", false, nil
		}
		found = qid
	}
	return found, found != "", nil
}

// findEntityVisual returns the entity's best acceptable picture, or
// errEntityVisualNone. A refusal that asks clients to wait comes back as
// errWikimediaBackoff, never as "none".
func (c *wikimediaClient) findEntityVisual(ctx context.Context, wikidataBase string, subject EntityVisualSubject) (*entityVisualFound, error) {
	if c == nil {
		return nil, errEntityVisualNone
	}
	qid, ok := NormalizeWikidataID(subject.WikidataID)
	kind := "" // an item the caller identified needs no kind check
	if !ok {
		if strings.TrimSpace(subject.WikidataID) != "" {
			return nil, errEntityVisualNone
		}
		var err error
		if qid, ok, err = c.searchWikidataItem(ctx, wikidataBase, subject.Name); err != nil {
			return nil, err
		} else if !ok {
			return nil, errEntityVisualNone
		}
		kind = subject.EntityType
	}
	files, err := c.wikidataPictureFiles(ctx, wikidataBase, qid, kind)
	if err != nil {
		return nil, err
	}
	downloads := 0
	for _, prop := range entityVisualProperties {
		for _, name := range files[prop.ID] {
			if downloads >= wikimediaMaxDownloads {
				return nil, errEntityVisualNone
			}
			page, ok, err := c.commonsFile(ctx, name)
			if err != nil {
				return nil, err
			}
			if !ok {
				continue
			}
			cand, ok := acceptWikimediaCandidateOpts(page.Title, page.ImageInfo[0], nil, true, page.categoryTitles()...)
			if !ok {
				continue
			}
			downloads++
			data, err := c.download(ctx, cand.downloadURL)
			if err != nil {
				if errors.Is(err, errWikimediaBackoff) {
					return nil, err
				}
				continue
			}
			if mime := provider.SniffImageType(data); mime != "image/jpeg" && mime != "image/png" {
				continue
			}
			return &entityVisualFound{QID: qid, Property: prop.ID, Image: &wikimediaImage{
				Data: data, Rights: cand.rights, Title: cand.title, Description: cand.description, Alt: cand.alt}}, nil
		}
	}
	return nil, errEntityVisualNone
}

func (s *Service) wikidataBaseURL() string {
	if s.wikidataBase != "" {
		return s.wikidataBase
	}
	return wikidataAPIBase
}

// ReadEntityVisual is the entity's ready, non-AI attachment, empty when it has
// none.
func (s *Service) ReadEntityVisual(ctx context.Context, canonicalID string) ImageFields {
	return s.readImageAttachment(ctx, entityImageSubject, canonicalID)
}

// EnsureEntityVisual attaches a real picture to the entity when it has none,
// and returns what the entity has. It is idempotent and safe to call from many
// callers at once: the first claims the attachment and works, the rest see its
// pending or finished state. A lookup that finds nothing records that for
// entityVisualNoneTTL; a provider backoff or a transient failure releases the
// claim, so the next call tries again.
func (s *Service) EnsureEntityVisual(ctx context.Context, subject EntityVisualSubject) (res EntityVisual, err error) {
	id := strings.TrimSpace(subject.CanonicalID)
	if !strings.HasPrefix(id, "obj:"+string(ogKindEntity)+":") || len(id) > 512 {
		return res, errors.New("entity visual: a choir.entity canonical id is required")
	}
	res.Entity = id
	if s == nil || s.store == nil {
		return res, errors.New("entity visual: platform service unavailable")
	}
	if s.wikimedia == nil {
		return res, errors.New("entity visual: wikimedia client unavailable")
	}
	// A "none" answer records the Wikidata id it was asked about, if any.
	asked := "{}"
	if qid, ok := NormalizeWikidataID(subject.WikidataID); ok {
		asked = string(mustJSON(entityAttachmentProvenance{WikidataID: qid}))
	}
	claimed, err := s.claimEntityVisual(ctx, id, asked)
	if err != nil {
		return res, err
	}
	if !claimed {
		return s.entityVisualState(ctx, id), nil
	}
	failure, release := "", false
	defer func() {
		save, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		switch {
		case failure != "":
			if _, saveErr := s.store.corpus().ExecContext(save, `UPDATE image_attachments SET status='failed',error=?,provenance_json=?,updated_at=NOW()
				WHERE subject_kind=? AND subject_id=? AND status='pending'`, failure, asked, entityImageSubject, id); saveErr != nil {
				err = errors.Join(err, saveErr)
			}
		case err != nil || release:
			// A transient failure or a provider backoff leaves no claim behind.
			if _, relErr := s.store.corpus().ExecContext(save, `DELETE FROM image_attachments
				WHERE subject_kind=? AND subject_id=? AND status='pending'`, entityImageSubject, id); relErr != nil {
				err = errors.Join(err, relErr)
			}
		}
	}()
	found, err := s.wikimedia.findEntityVisual(ctx, s.wikidataBaseURL(), subject)
	switch {
	case errors.Is(err, errEntityVisualNone):
		failure, err = entityVisualNone, nil
		res.Status = EntityVisualNone
		return res, nil
	case errors.Is(err, errWikimediaBackoff):
		release, err = true, nil
		res.Status = EntityVisualBackoff
		if left := s.wikimedia.backoffLeft(); left > 0 {
			res.RetryAfterSeconds = int(left.Round(time.Second) / time.Second)
		}
		return res, nil
	case err != nil:
		logWikimediaFailure(err)
		return res, err
	}
	// The same rights gate the keyword search relies on, asserted again at the
	// point of attachment: nothing generated and no right but the three
	// Wikimedia sources can reach an entity.
	r := found.Image.Rights
	if r.AI || (r.Kind != "cc0" && r.Kind != "cc-by" && r.Kind != "source-licensed") {
		failure = entityVisualNone
		res.Status = EntityVisualNone
		return res, nil
	}
	name := strings.TrimSpace(subject.Name)
	item, err := s.registerCorpusImage(ctx, ImageRegistration{
		Rights: r, Data: found.Image.Data, Title: name,
		Description: imagecorpus.IndexText(name, found.Image.Title, found.Image.Description),
		Alt:         found.Image.Alt,
	})
	if err != nil {
		return res, err
	}
	source := "wikidata-" + strings.ToLower(found.Property)
	p := item.provenance(source, nil)
	result, err := s.store.corpus().ExecContext(ctx, `UPDATE image_attachments SET status='ready',image_id=?,alt_text=?,
		provenance_json=?,error='',updated_at=NOW() WHERE subject_kind=? AND subject_id=? AND status='pending'`,
		item.Asset.ID(), item.Alt, mustJSON(entityAttachmentProvenance{p, found.QID}), entityImageSubject, id)
	if err != nil {
		return res, err
	}
	if n, rerr := result.RowsAffected(); rerr != nil || n != 1 {
		return res, errors.New("entity visual: the claim was lost")
	}
	res.Status, res.Property, res.ImageID, res.WikidataID = EntityVisualReady, found.Property, item.Asset.ID(), found.QID
	res.ImageFields = s.imageFields(item.Asset.ID(), "web", item.Alt, p)
	return res, nil
}

// claimEntityVisual makes the entity's attachment pending. It reports false
// when another caller holds it, it is ready, or a recent "none" answer stands.
// A "none" does not stand against a Wikidata id (asked, "{}" when the caller has
// none) that it was not asked about.
func (s *Service) claimEntityVisual(ctx context.Context, id, asked string) (bool, error) {
	result, err := s.store.corpus().ExecContext(ctx, `INSERT INTO image_attachments (subject_kind,subject_id,status)
		VALUES (?,?,'pending') ON CONFLICT (subject_kind, subject_id) DO NOTHING`, entityImageSubject, id)
	if err != nil {
		return false, err
	}
	if n, err := result.RowsAffected(); err != nil || n == 1 {
		return err == nil, err
	}
	// A failed attachment is retried unless it is a recent "none".
	result, err = s.store.corpus().ExecContext(ctx, `UPDATE image_attachments SET status='pending',error='',updated_at=NOW()
		WHERE subject_kind=? AND subject_id=? AND status='failed'
		AND (error<>? OR updated_at < NOW() - make_interval(secs => ?) OR (?::text<>'{}' AND provenance_json<>?::text))`,
		entityImageSubject, id, entityVisualNone, entityVisualNoneTTL.Seconds(), asked, asked)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n == 1, err
}

// entityVisualState reads an existing attachment as an answer.
func (s *Service) entityVisualState(ctx context.Context, id string) EntityVisual {
	res := EntityVisual{Entity: id, Status: EntityVisualPending}
	var status, imageID, errText, provenance string
	err := s.store.corpus().QueryRowContext(ctx, `SELECT status,COALESCE(image_id,''),error,provenance_json FROM image_attachments
		WHERE subject_kind=? AND subject_id=?`, entityImageSubject, id).Scan(&status, &imageID, &errText, &provenance)
	if errors.Is(err, sql.ErrNoRows) || err != nil {
		return res
	}
	switch status {
	case "ready":
		fields := s.readImageAttachment(ctx, entityImageSubject, id)
		if fields.ImageProvenance == nil {
			res.Status = EntityVisualNone
			return res
		}
		res.Status, res.ImageID, res.ImageFields = EntityVisualReady, imageID, fields
		var kept entityAttachmentProvenance
		if json.Unmarshal([]byte(provenance), &kept) == nil {
			res.WikidataID = kept.WikidataID
		}
		res.Property = strings.ToUpper(strings.TrimPrefix(fields.ImageProvenance.SourceKind, "wikidata-"))
	case "failed":
		res.Status = EntityVisualNone
	}
	return res
}

// EnsureEntityVisuals enriches entities one after another and stops at the
// first provider backoff, returning what it finished and the backoff status.
// It is the host's call ahead of a research turn: no model, no AI image.
func (s *Service) EnsureEntityVisuals(ctx context.Context, subjects []EntityVisualSubject) ([]EntityVisual, error) {
	out := make([]EntityVisual, 0, len(subjects))
	for _, subject := range subjects {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		res, err := s.EnsureEntityVisual(ctx, subject)
		if err != nil {
			return out, err
		}
		out = append(out, res)
		if res.Status == EntityVisualBackoff {
			break
		}
	}
	return out, nil
}
