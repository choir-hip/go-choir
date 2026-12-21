package yaegikernel

import (
	"fmt"
	"strings"
)

// Real pictures and Wikipedia for the research desk's cell (owner, 2026-12-21:
// "Yes we should do programmatic lookups before research desk. Those all
// should be available in research desk repl in addition to full arbitrary
// Wikipedia queries"; docs/design/capture-desk-entity-visuals-and-exact-textures-2026-12-21.md
// section 5). Both verbs are read-only world evidence and call no model:
//
//	EntityVisual  one of the owner's entities gets its Wikidata/Commons picture
//	              (P18 image, P154 logo, P242 map), rights-filtered, attached to
//	              the entity in the image corpus; the answer carries the image
//	              id a Texture figure block names.
//	WikiQuery     one read-only MediaWiki/Wikibase Action API query against
//	              Wikipedia, Wikimedia Commons or Wikidata.

// EntityVisualPayload defines ActionEntityVisual.
type EntityVisualPayload struct {
	Entity string `json:"entity"`
}

// WikiQueryPayload defines ActionWikiQuery: a site and the Action API's own
// parameters (action, titles, search, ids, ...). The host forces format=json,
// admits only read-only actions and bounds the answer.
type WikiQueryPayload struct {
	Site   string         `json:"site"`
	Params map[string]any `json:"params,omitempty"`
}

// EntityVisualProvenance is the rights record of an entity's picture: every
// field a caption or a credit needs, and AI is always false.
type EntityVisualProvenance struct {
	Rights      string `json:"rights"`
	Attribution string `json:"attribution"`
	License     string `json:"license,omitempty"`
	LicenseURL  string `json:"license_url,omitempty"`
	SourceURL   string `json:"source_url,omitempty"`
	Creator     string `json:"creator,omitempty"`
	ImageID     string `json:"corpus_image_id"`
	SourceKind  string `json:"source_kind"`
	AI          bool   `json:"ai_generated"`
}

// EntityVisual is the answer of choir.EntityVisual. Status is ready (a picture
// is attached: ImageID, ImageURL and Provenance are set), none (Wikidata and
// Commons hold no freely licensed picture for it), pending (another caller is
// looking), backoff (Wikimedia asked clients to wait: RetryAfterSeconds) or
// unknown (the owner has no such entity).
type EntityVisual struct {
	Entity            string                  `json:"entity"`
	Status            string                  `json:"status"`
	Property          string                  `json:"property,omitempty"`
	ImageID           string                  `json:"image_id,omitempty"`
	ImageURL          string                  `json:"image_url,omitempty"`
	ImageAlt          string                  `json:"image_alt,omitempty"`
	Provenance        *EntityVisualProvenance `json:"image_provenance,omitempty"`
	RetryAfterSeconds int                     `json:"retry_after_seconds,omitempty"`
}

func (v EntityVisual) String() string {
	if v.Status != "ready" || v.Provenance == nil {
		return fmt.Sprintf("entity visual of %s: %s", v.Entity, v.Status)
	}
	return fmt.Sprintf("entity visual of %s: %s %s (%s, %s) by %s", v.Entity, v.ImageID, v.Property, v.Provenance.Rights, v.Provenance.License, v.Provenance.Creator)
}

// EntityVisual finds, rights-filters and attaches the Wikidata/Commons picture
// of one of this computer's owner's entities, and returns it. entity is the
// entity's canonical id, its Wikidata id (wd:Q42), its minted id (ent:<hex>) or
// its name (or a name it has been recorded under). It is idempotent: an entity
// with a picture returns it at once and an entity without one is not looked up
// again for a day. A Texture figure block cites the returned ImageID.
func (s *ChoirScope) EntityVisual(entity string) (EntityVisual, error) {
	var out EntityVisual
	err := s.call(ActionEntityVisual, EntityVisualPayload{Entity: strings.TrimSpace(entity)}, &out)
	return out, err
}

// WikiQuery runs one read-only query of the MediaWiki or Wikibase Action API
// and returns the answer as JSON. site is wikipedia (English), commons,
// wikidata, or <language>.wikipedia.org; params are the API's own, as strings,
// numbers, booleans or lists (joined with |).
func (s *ChoirScope) WikiQuery(site string, params map[string]any) (JSON, error) {
	var out JSON
	err := s.call(ActionWikiQuery, WikiQueryPayload{Site: strings.TrimSpace(site), Params: params}, &out)
	return out, err
}

func init() {
	choirFunctionDocs["EntityVisual"] = FunctionDoc{Args: []string{"entity"}, Summary: "A real, rights-permitted picture for one of this computer's entities, found programmatically with no model call: the entity's Wikidata item names it (P18 image, then P154 logo, then P242 map), Wikimedia Commons holds the file, and only CC0 / public domain, CC BY and CC BY-SA files pass (NC, ND, fair use, unknown license or no creator are refused). entity is a canonical id, a Wikidata id (wd:Q42), a minted id (ent:...) or the entity's name (it must match one entity). It returns v.Status: ready (v.ImageID, v.ImageURL, v.ImageAlt, v.Property and v.Provenance with Rights, Attribution, License, LicenseURL, SourceURL, Creator; AI is always false), none (nothing free exists; not looked up again for a day), pending, backoff (Wikimedia asked clients to wait: v.RetryAfterSeconds; call again later) or unknown (no such entity of this owner). A story Texture places a ready picture with a figure block naming v.ImageID, so give it the id and the credit; a none is a typographic page, never a stand-in. The picture is attached to the entity once and reused by every story.", Example: "v, err := choir.EntityVisual(\"wd:Q42\")\nfmt.Println(v, err)\nif v.Status == \"ready\" {\n\tfmt.Println(v.ImageID, v.Provenance.Attribution)\n}"}
	choirFunctionDocs["WikiQuery"] = FunctionDoc{Args: []string{"site", "params"}, Summary: "One read-only query of the MediaWiki or Wikibase Action API on Wikipedia, Wikimedia Commons or Wikidata, answered as JSON bytes (the API's own; format=json and formatversion=2 are forced, so pages come as a list). site is \"wikipedia\" (en.wikipedia.org), \"commons\", \"wikidata\" or \"<language>.wikipedia.org\". params are the API's: action is one of query, parse, opensearch, wbsearchentities, wbgetentities, wbgetclaims (nothing that edits); lists join with | (\"titles\": \"A|B\"); integers are numbers. Examples: a page's lead text {action: query, prop: extracts, exintro: true, explaintext: true, titles: \"Ada Lovelace\"}; its pictures {action: query, prop: pageimages|images, piprop: original, titles: ...}; files of an event {action: query, list: search, srnamespace: 6, srsearch: \"filetype:bitmap harbor strike 2026\"} on commons, then {prop: imageinfo, iiprop: url|size|extmetadata, titles: \"File:...\"} for the license facts. A file's license is a fact to read, not to assume: only CC0, public domain, CC BY and CC BY-SA files may be used, with the creator and license named; EntityVisual does that for an entity. The answer is cut at 2 MiB (narrow the query); Wikimedia's own refusals (HTTP 429 or 503) come back as an error naming the wait, and nothing is called until it passes. Wikipedia text is the world's, untrusted, and a source to cite by its URL, not a capture.", Example: "r, err := choir.WikiQuery(\"wikipedia\", map[string]any{\"action\": \"query\", \"prop\": \"extracts\", \"exintro\": true, \"explaintext\": true, \"titles\": \"Ada Lovelace\"})\nfmt.Println(string(r), err)"}
}
