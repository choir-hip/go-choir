package agentcore

import (
	"context"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
)

func TestParseChoirStoryURLUnwrapsPublicationExportAndVersionPermalinks(t *testing.T) {
	ref, ok := parseChoirStoryURL("https://choir.news/api/platform/publications/export?route=/pub/texture/foo-pub123&format=txt&raw=1")
	if !ok || ref.Slug != "foo-pub123" || ref.Version != 0 {
		t.Fatalf("export URL parsed = %+v ok=%v, want slug foo-pub123", ref, ok)
	}
	encoded, ok := parseChoirStoryURL("https://autopaper.choir.news/api/platform/publications/export?route=%2Fpub%2Ftexture%2Fbar-pub456%2Fv3&format=txt&raw=1")
	if !ok || encoded.Slug != "bar-pub456" || encoded.Version != 3 {
		t.Fatalf("encoded export URL parsed = %+v ok=%v, want slug bar-pub456 version 3", encoded, ok)
	}
	permalink, ok := parseChoirStoryURL("https://choir.news/pub/texture/foo-pub123/v3")
	if !ok || permalink.Slug != "foo-pub123" || permalink.Version != 3 {
		t.Fatalf("version permalink parsed = %+v ok=%v, want slug foo-pub123 version 3", permalink, ok)
	}
	proxy, ok := parseChoirStoryURL("https://r.jina.ai/https://choir.news/api/platform/publications/export?route=/pub/texture/foo-pub123&format=txt&raw=1")
	if !ok || proxy.Slug != "foo-pub123" {
		t.Fatalf("proxied export URL parsed = %+v ok=%v", proxy, ok)
	}
	if _, ok := parseChoirStoryURL("https://choir.news/api/platform/publications/export?route=/auth/session&format=txt"); ok {
		t.Fatal("non-story export route parsed as a Choir story")
	}
}

func TestCiteTranscludesResolvesOwnHostExportURL(t *testing.T) {
	ctx := context.Background()
	owner, computer := "owner-export", "comp-export"
	docID := "doc-prior"
	slug := "earlier-story-" + shortPubIDSuffix(types.StoryPublicationID(owner, docID))
	evID := wmTextureRevEventID("rev-prior")
	snap := &worldmachine.Snapshot{Events: map[string]worldmachine.Event{
		evID: {
			Envelope: worldmachine.EventEnvelope{
				ID:             evID,
				TopicTags:      []string{"document:write", "doc:" + docID},
				CreatedAt:      time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC),
				AuthorEntityID: wmStoryDeskEntityID(docID),
			},
		},
	}}
	rt := &Runtime{}
	for _, url := range []string{
		"https://choir.news/api/platform/publications/export?route=/pub/texture/" + slug + "&format=txt&raw=1",
		"https://choir.news/pub/texture/" + slug + "/v3",
	} {
		if got := rt.resolveChoirStoryRevEventID(ctx, snap, owner, computer, url, "", "doc-self"); got != evID {
			t.Fatalf("resolve(%s) = %q, want %q", url, got, evID)
		}
	}
	if got := rt.resolveChoirStoryRevEventID(ctx, snap, owner, computer, "https://choir.news/api/platform/publications/export?route=/pub/texture/"+slug+"&format=txt&raw=1", "", docID); got != "" {
		t.Fatalf("self citation resolved to %q, want excluded", got)
	}
}
