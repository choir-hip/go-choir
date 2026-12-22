package platform

import (
	"encoding/json"
	"strings"

	"github.com/yusefmosiah/go-choir/internal/texturedoc"
)

// Story version-churn control (Wave 4A, 2026-12-22).
//
// Live staging stories reached 90-202 published versions through tiny
// cosmetic or citation-only diffs (a 2-byte change or renumbered [n] refs),
// and every such publish bumped the front page's UpdatedAt. The classification
// compares against the last version corpusd actually published (PublishTexture's
// previous), not a local revision parent that may never have reached corpusd.
//
// An update to an already-published automatic story is minor when:
//   - its normalized headline is unchanged (case and whitespace); and
//   - it adds no distinct cited capture doc id (citation-only corrections and
//     re-anchors still publish cleanly, as their own version/permalink); and
//   - its normalized plain prose length delta is under 200 bytes and under 5%
//     of the previous published version's prose length.
//
// A minor update still publishes as its own version and permalink, but keeps
// the publication's front_updated_at and og_objects.updated_at. A first version,
// an owner/opinion piece, or any material change bumps both.

const (
	minorUpdateMaxByteDelta = 200
	minorUpdateMaxPercent   = 5
)

// publicationNormalizedTitle lowercases and collapses whitespace for headline
// comparison.
func publicationNormalizedTitle(title string) string {
	return strings.ToLower(strings.Join(strings.Fields(title), " "))
}

// publicationNormalizedProse is a body's extracted plain prose: every text
// block's text, whitespace collapsed, blocks joined by newline.
func publicationNormalizedProse(raw json.RawMessage) string {
	blocks := texturedoc.TextBlocks(raw)
	parts := make([]string, 0, len(blocks))
	for _, b := range blocks {
		if text := strings.TrimSpace(b.Text); text != "" {
			parts = append(parts, text)
		}
	}
	return strings.Join(parts, "\n")
}

// publicationCitedCaptureDocs is the distinct set of capture doc ids a set of
// resolved anchors cites.
func publicationCitedCaptureDocs(anchors []PublicationAnchor) map[string]bool {
	out := make(map[string]bool, len(anchors))
	for _, a := range anchors {
		if doc := strings.TrimSpace(a.Ref.Doc); doc != "" {
			out[doc] = true
		}
	}
	return out
}

// publicationIsMinorUpdate reports whether an update to an already-published
// automatic story is copy-editing only against the previous published
// version's manifest. Only PublishModeAuto (Autopaper stories) qualifies.
func publicationIsMinorUpdate(publishMode string, newTitle string, newBody json.RawMessage, newAnchors []PublicationAnchor, prev frontManifestFields) bool {
	if publishMode != PublishModeAuto {
		return false
	}
	prevTitle := publicationNormalizedTitle(prev.Title)
	newTitleNorm := publicationNormalizedTitle(newTitle)
	if prevTitle == "" || newTitleNorm == "" || prevTitle != newTitleNorm {
		return false
	}
	prevDocs := publicationCitedCaptureDocs(prev.Anchors)
	for doc := range publicationCitedCaptureDocs(newAnchors) {
		if !prevDocs[doc] {
			return false
		}
	}
	prevProse := publicationNormalizedProse(prev.BodyDoc)
	if len(prevProse) == 0 {
		return false
	}
	delta := len(publicationNormalizedProse(newBody)) - len(prevProse)
	if delta < 0 {
		delta = -delta
	}
	if delta >= minorUpdateMaxByteDelta {
		return false
	}
	// delta / len(prevProse) < 5%, in exact integers.
	if delta*100 >= len(prevProse)*minorUpdateMaxPercent {
		return false
	}
	return true
}
