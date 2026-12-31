package texturedoc

import (
	"fmt"
	"strings"
)

// DeskPin is a previously verified public story or immediate child desk.
type DeskPin struct {
	PublicationID, RevisionID, Route, Quote string
	Version                                 int
}

func DeskDocument(id string, pins []DeskPin) (DocV2, []SourceEntity, error) {
	return deskDocument(id, pins, false)
}

// LiveStoryDocument binds each already verified selection to its publication.
// The revision is evidence for the selection, never a restriction on opening
// the story. Callers must check public access again when resolving the link.
func LiveStoryDocument(id string, stories []DeskPin) (DocV2, []SourceEntity, error) {
	return deskDocument(id, stories, true)
}

func deskDocument(id string, pins []DeskPin, live bool) (DocV2, []SourceEntity, error) {
	d := DocV2{Schema: SchemaV2, Doc: RootV2{Type: "doc", Attrs: RootAttrs{ID: id}}}
	var es []SourceEntity
	for i, p := range pins {
		slug, ok := strings.CutPrefix(p.Route, "/pub/texture/")
		if !ok || slug == "" || strings.ContainsAny(slug, "/?#") || p.Version < 1 || p.PublicationID == "" || p.RevisionID == "" {
			return DocV2{}, nil, fmt.Errorf("invalid desk pin %d", i)
		}
		ref := Ref{SourceEntityID: fmt.Sprintf("src_%d", i+1)}
		d.Doc.Content = append(d.Doc.Content, BlockV2{Transclusion: &Transclusion{Type: BlockTransclusion, ID: fmt.Sprintf("story%d", i+1), Ref: ref, Quote: p.Quote, DerivedFrom: []Ref{ref}}})
		target := SourceTarget{Kind: "web_url", URI: "https://choir.news" + p.Route, ID: p.PublicationID, Metadata: map[string]any{"publication_id": p.PublicationID}}
		if !live {
			target.URI += fmt.Sprintf("/v%d", p.Version)
			target.ID = p.RevisionID
			target.Metadata["revision_id"] = p.RevisionID
			target.Metadata["version_number"] = p.Version
		}
		es = append(es, SourceEntity{SourceEntityID: ref.SourceEntityID,
			Target:  target,
			Display: SourceDisplay{Mode: "numbered_ref", Title: p.PublicationID}, Evidence: SourceEvidence{State: "available", OpenSurface: "source"}, Provenance: SourceEntityProvenance{CreatedBy: "newsroom"}})
	}
	return d, es, ValidateV2(d, es)
}
