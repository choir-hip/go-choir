package platform

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestRenderPublicationHTMLSourceRefStoryAndSourceDataAttrs(t *testing.T) {
	doc := PublicationDocument{
		Title: "Follow-up story",
		Blocks: []publicationDocumentBlock{{
			Kind: "paragraph",
			Inlines: []publicationInline{
				{Kind: "text", Text: "Earlier ruling "},
				{Kind: "source_ref", Text: "earlier coverage", SourceID: "src-story"},
				{Kind: "text", Text: " and wire report "},
				{Kind: "source_ref", Text: "reuters", SourceID: "src-web"},
			},
		}},
		Manifest: publicationSourceManifest{
			Sources: []publicationSourceManifestItem{
				{
					SourceEntityID: "src-story",
					Title:          "Delhi High Court copyright ruling",
					URL:            "https://choir.news/pub/world/delhi-copyright-ruling",
					Entity:         json.RawMessage(`{"target":{"kind":"publication_version","uri":"https://choir.news/pub/world/delhi-copyright-ruling"}}`),
				},
				{
					SourceEntityID: "src-web",
					Title:          "Reuters",
					URL:            "https://www.reuters.com/world/india/example",
					Entity:         json.RawMessage(`{"target":{"kind":"web_url","uri":"https://www.reuters.com/world/india/example"}}`),
				},
			},
		},
	}

	got := renderPublicationHTML(doc, defaultPublicationExportProfile())
	for _, want := range []string{
		`data-source-id="src-story" data-kind="story" data-route="/pub/world/delhi-copyright-ruling"`,
		`data-source-id="src-web" data-kind="source"`,
		`<li id="source-src-story" data-kind="story" data-route="/pub/world/delhi-copyright-ruling">`,
		`<li id="source-src-web" data-kind="source">`,
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("rendered HTML missing %q\nHTML:\n%s", want, got)
		}
	}
	if strings.Contains(got, `data-source-id="src-web" data-kind="source" data-route=`) {
		t.Fatalf("external web source must not emit data-route:\n%s", got)
	}
}
