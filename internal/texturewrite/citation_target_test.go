package texturewrite

import (
	"context"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/quotematch"
)

func TestChoirStoryRouteAndCaptureTitleMetadata(t *testing.T) {
	for raw, want := range map[string]string{
		"https://choir.news/pub/texture/foo-pub123/v3":                                                                            "/pub/texture/foo-pub123",
		"https://choir.news/api/platform/publications/export?route=/pub/texture/foo-pub123&format=txt&raw=1":                      "/pub/texture/foo-pub123",
		"https://autopaper.choir.news/api/platform/publications/export?route=%2Fpub%2Ftexture%2Fbar-pub456%2Fv2&format=txt&raw=1": "/pub/texture/bar-pub456",
		"https://example.org/pub/texture/foo-pub123":                                                                              "",
		"https://autopaper.attacker.example/pub/texture/foo-pub123":                                                               "",
		"https://autopaper.attacker.example/api/platform/publications/export?route=/pub/texture/foo-pub123":                       "",
	} {
		if got := ChoirStoryRoute(raw); got != want {
			t.Errorf("ChoirStoryRoute(%q) = %q, want %q", raw, got, want)
		}
	}

	exportURL := "https://choir.news/api/platform/publications/export?route=/pub/texture/foo-pub123&format=txt&raw=1"
	resolver := &fakeCaptures{captures: map[string]Capture{
		exportURL: {
			Doc: "cap-foo", Version: "v1", URL: exportURL,
			Blocks: []quotematch.Block{{ID: "c1", Text: "Dockworkers voted to end the strike."}},
		},
	}}
	res, err := Apply(context.Background(), Input{
		OwnerID: "owner", DocID: "doc", Seed: "rev-route",
		Base:   baseDoc(paragraph("p1", "Old line.")),
		Script: "@replace b1\nDockworkers voted to end the strike {{cite r1.c1 \"Dockworkers voted to end the strike.\"}}.",
		Handles: map[string]Source{
			"r1.c1": {Handle: "r1.c1", URL: exportURL, Title: "Harbor strike ends"},
		},
		Resolver: resolver,
	})
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if len(res.Entities) != 1 {
		t.Fatalf("entities = %+v, want one", res.Entities)
	}
	entity := res.Entities[0]
	if entity.Display.Title != "Harbor strike ends" {
		t.Fatalf("empty capture title dropped the frame source title: %q", entity.Display.Title)
	}
	if got := entity.Target.Metadata["target_route"]; got != "/pub/texture/foo-pub123" {
		t.Fatalf("target metadata route = %v, want the Choir story route", got)
	}
}

func TestChoirStoryRouteMatchesOnlyChoirAndConfiguredPublicHost(t *testing.T) {
	t.Setenv("CORPUSD_PUBLIC_BASE_URL", "https://paper.example")
	for raw, want := range map[string]string{
		"https://paper.example/pub/texture/foo-pub123":                  "/pub/texture/foo-pub123",
		"https://choir.news/pub/texture/foo-pub123":                     "/pub/texture/foo-pub123",
		"https://autopaper.attacker.example/pub/texture/foo-pub123":     "",
		"https://paper.example.attacker.example/pub/texture/foo-pub123": "",
	} {
		if got := ChoirStoryRoute(raw); got != want {
			t.Errorf("ChoirStoryRoute(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestFrameRelatedCarriesCitableRouteAndReadURL(t *testing.T) {
	readURL := "https://choir.news/api/platform/publications/export?route=%2Fpub%2Ftexture%2Ffoo-pub123&format=txt&raw=1"
	kept, rendered := BoundFrameRelated(FrameRelatedHeader, []FrameRelated{{
		DocID: "doc-b", EventID: "wm:texture_rev:rev-b", AuthorDesk: "desk:texture", Relation: "overlap",
		Route: "/pub/texture/foo-pub123", ReadURL: readURL,
	}})
	if len(kept) != 1 {
		t.Fatalf("kept = %+v, want one", kept)
	}
	for _, want := range []string{"doc-b", "route=/pub/texture/foo-pub123", "read_url=" + readURL} {
		if !strings.Contains(rendered, want) {
			t.Errorf("rendered frame lacks %q:\n%s", want, rendered)
		}
	}
}
