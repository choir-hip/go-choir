package texturewrite

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/yusefmosiah/go-choir/internal/texturedoc"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// ValidateWrite is the one Texture Write validator the reducer's commit and
// the cell's read-only choir.CheckWrite both run (K19 T2, design 1b). It
// calls Apply (grammar, handles, quote resolution, citation carry/drops),
// texturedoc.Project (document schema), the no-op guard, the empty-text
// guard and, for a publish-auto story, the raw-citation and accretion/story
// size guards. Check and commit must never grow separate copies of these
// checks (design 2.10 failure #12).
type ValidateInput struct {
	OwnerID      string
	DocID        string
	Seed         string
	BaseDoc      texturedoc.StructuredTextureDoc
	BaseEntities []texturedoc.SourceEntity
	BaseRevision types.Revision
	Script       string
	Handles      map[string]Source
	Resolver     CaptureSource
	Media        Media
	// StoryAuto is true when the document is a publish-auto story whose
	// writes carry the raw-citation and accretion/story-size guards.
	StoryAuto bool
}

// Validation is a candidate Write's verdict and metrics. Refusals are in
// commit order; the first is the refusal the commit reports.
type Validation struct {
	Result         Result
	Projection     texturedoc.Projection
	BodyDoc        []byte
	SourceEntities []byte
	Content        string
	Refusals       []string
	Dropped        []DroppedCitation
	BaseWords      int
	NextWords      int
	WordDelta      int
}

// Refused reports whether the commit would refuse the Write.
func (v Validation) Refused() bool { return len(v.Refusals) > 0 }

// Refusal is the refusal the commit would report, or "".
func (v Validation) Refusal() string {
	if len(v.Refusals) == 0 {
		return ""
	}
	return v.Refusals[0]
}

// ValidateWrite runs the exact validation the reducer's commit runs before
// it builds the revision. Nothing is persisted or staged.
func ValidateWrite(ctx context.Context, in ValidateInput) Validation {
	v := Validation{}
	if baseRaw, err := json.Marshal(in.BaseDoc); err == nil {
		v.BaseWords = BodyWords(texturedoc.TextBlocks(baseRaw))
	}
	result, err := Apply(ctx, Input{
		OwnerID: in.OwnerID, DocID: in.DocID, Seed: in.Seed,
		Base: in.BaseDoc, Entities: in.BaseEntities, Script: in.Script,
		Handles: in.Handles, Resolver: in.Resolver, Media: in.Media,
	})
	if err != nil {
		v.Refusals = append(v.Refusals, err.Error())
		return v
	}
	v.Result = result
	v.Dropped = append([]DroppedCitation(nil), result.Dropped...)
	projection, err := texturedoc.Project(result.Doc, result.Entities)
	if err != nil {
		v.Refusals = append(v.Refusals, "the result is not a valid document: "+err.Error())
		return v
	}
	v.Projection = projection
	bodyDoc, err := json.Marshal(result.Doc)
	if err != nil {
		v.Refusals = append(v.Refusals, "encode Texture body: "+err.Error())
		return v
	}
	entities, err := json.Marshal(result.Entities)
	if err != nil {
		v.Refusals = append(v.Refusals, "encode Texture source entities: "+err.Error())
		return v
	}
	v.BodyDoc, v.SourceEntities = bodyDoc, entities
	v.NextWords = BodyWords(texturedoc.TextBlocks(bodyDoc))
	v.WordDelta = v.NextWords - v.BaseWords
	prior, _ := json.Marshal(in.BaseDoc)
	if bytes.Equal(prior, bodyDoc) || ChangesNothing(in.BaseDoc, in.BaseEntities, result.Doc, result.Entities, in.DocID) {
		v.Refusals = append(v.Refusals, "the Write changes nothing (its text and citations equal the head's); use choir.Wait or choir.Done to close a turn without a revision")
	}
	content := strings.TrimSpace(projection.Text)
	v.Content = content
	if content == "" {
		v.Refusals = append(v.Refusals, "the document would have no text")
	}
	if in.StoryAuto {
		if refusal := StoryWriteRefusal(in.BaseRevision, bodyDoc); refusal != "" {
			v.Refusals = append(v.Refusals, refusal)
		}
	}
	return v
}

// ChangesNothing reports a Write whose result reads and cites exactly as
// its base: the same projected text (whitespace aside), the same citations
// and the same embedded assets. Bytes of the body differ for reasons that are
// no change to a reader (node ids, ref offsets), and such a Write used to
// commit and publish identical text as a new version, 8% of the revision steps
// of the stories most revised (docs/problems/unsupported-cites-duplicates-and-
// churn-2026-11-10.md, Q3). One function, used by the commit and CheckWrite.
func ChangesNothing(base texturedoc.StructuredTextureDoc, baseEntities []texturedoc.SourceEntity, next texturedoc.StructuredTextureDoc, nextEntities []texturedoc.SourceEntity, docID string) bool {
	before, err := texturedoc.Project(base, baseEntities)
	if err != nil {
		return false
	}
	after, err := texturedoc.Project(next, nextEntities)
	if err != nil {
		return false
	}
	if strings.Join(strings.Fields(before.Text), " ") != strings.Join(strings.Fields(after.Text), " ") {
		return false
	}
	citeSet := func(doc texturedoc.StructuredTextureDoc) string {
		checks, pairs := Checks(doc, docID, "")
		keys := make([]string, 0, len(pairs)+len(checks))
		for _, p := range pairs {
			keys = append(keys, p.Key)
		}
		for _, c := range checks {
			// The outcome of every anchor, in order: a cite moved from one
			// sentence to another or a cite dropped is a change.
			keys = append(keys, string(c.Outcome)+"|"+c.Pair)
		}
		sort.Strings(keys)
		return strings.Join(keys, "\n")
	}
	if citeSet(base) != citeSet(next) {
		return false
	}
	assets := func(doc texturedoc.StructuredTextureDoc) string {
		d := texturedoc.EmbeddedDigests(doc)
		sort.Strings(d)
		return strings.Join(d, ",")
	}
	return assets(base) == assets(next)
}

// StoryWriteRefusal is the commit-path guard for a publish-auto story's
// Write (docs/problems/autopaper-stories-accrete-without-bound-2026-12-19.md),
// shared by the commit and CheckWrite. It refuses, before anything commits,
// the revision that:
//
//   - carries an unresolved {{cite}} / {{ref}} in its text;
//   - adds a run-on paragraph (over 350 words), or grows one already large;
//   - adds words to a story already over 1,600 words;
//   - adds only sentences that restate ones it keeps.
//
// A revision that does not add words is never refused for accretion, so a
// bloated story can be condensed. The seed (nothing published yet) is refused
// only for a run-on. The thresholds and checks are AccretionRefusals here.
func StoryWriteRefusal(baseRev types.Revision, nextBody json.RawMessage) string {
	next := texturedoc.TextBlocks(nextBody)
	var reasons []string
	if marker := RawCiteMarker(next); marker != "" {
		reasons = append(reasons, fmt.Sprintf("the text carries an unresolved citation token (%q): a citation is {{cite <handle> \"quote\"}} written outside any backticks, and a LaTeX-style ``quote'' (two backticks) must not be used, because its backticks can pair into a code span that prints the token instead of resolving it; rewrite that sentence with the cite after the words it supports", marker))
	}
	firstVersion := revisionMetadataRole(baseRev.Metadata) == types.StorySeedRole
	reasons = append(reasons, AccretionRefusals(texturedoc.TextBlocks(baseRev.BodyDoc), next, firstVersion)...)
	if len(reasons) == 0 {
		return ""
	}
	return strings.Join(reasons, "; also ")
}

// revisionMetadataRole reads the revision_role field from revision metadata.
func revisionMetadataRole(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var meta struct {
		Role string `json:"revision_role"`
	}
	if json.Unmarshal(raw, &meta) != nil {
		return ""
	}
	return strings.TrimSpace(meta.Role)
}
