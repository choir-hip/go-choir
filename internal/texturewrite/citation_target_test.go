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
		Title: "Harbor strike ends", Route: "/pub/texture/foo-pub123", ReadURL: readURL,
	}})
	if len(kept) != 1 {
		t.Fatalf("kept = %+v, want one", kept)
	}
	for _, want := range []string{"doc-b", `headline="Harbor strike ends"`, "route=/pub/texture/foo-pub123", "read_url=" + readURL, `choir.ReadCapture("/pub/texture/...", 0, 0)`} {
		if !strings.Contains(rendered, want) {
			t.Errorf("rendered frame lacks %q:\n%s", want, rendered)
		}
	}
}

func TestParsePublishedStoryRefAcceptsValidAndRejectsInvalid(t *testing.T) {
	valid := []struct {
		raw  string
		want PublishedStoryRef
	}{
		{"obj:choir.publication_version:owner1:abc123", PublishedStoryRef{VersionID: "obj:choir.publication_version:owner1:abc123"}},
		{"pub:/pub/texture/harbor-strike-pub123/v2", PublishedStoryRef{Route: "/pub/texture/harbor-strike-pub123", Revision: 2}},
		{"/pub/texture/harbor-strike-pub123", PublishedStoryRef{Route: "/pub/texture/harbor-strike-pub123"}},
		{"/pub/texture/harbor-strike-pub123/v12", PublishedStoryRef{Route: "/pub/texture/harbor-strike-pub123", Revision: 12}},
		{"pub-0123456789abcdef0123456789abcdef", PublishedStoryRef{PublicationID: "pub-0123456789abcdef0123456789abcdef"}},
		{"pub-0123456789abcdef0123456789abcdef-v3", PublishedStoryRef{PublicationID: "pub-0123456789abcdef0123456789abcdef", Revision: 3}},
		{"https://choir.news/pub/texture/harbor-pub123/v4", PublishedStoryRef{Route: "/pub/texture/harbor-pub123", Revision: 4}},
		{"https://choir.news/api/platform/publications/export?route=%2Fpub%2Ftexture%2Fharbor-pub123%2Fv5&format=txt&raw=1", PublishedStoryRef{Route: "/pub/texture/harbor-pub123", Revision: 5}},
	}
	for _, tc := range valid {
		got, ok := ParsePublishedStoryRef(tc.raw)
		if !ok || got != tc.want {
			t.Errorf("ParsePublishedStoryRef(%q) = (%+v, %v), want (%+v, true)", tc.raw, got, ok, tc.want)
		}
	}
	invalid := []string{
		"",
		"https://example.org/pub/texture/harbor-pub123",
		"https://choir.news.evil.example/pub/texture/harbor-pub123",
		"https://choir.news/api/platform/publications/export?route=/auth/session",
		"/pub/texture/../secret",
		"/pub/texture/harbor-pub123/v0",
		"/pub/texture/harbor-pub123/v-1",
		"/pub/texture/harbor-pub123/extra/v2",
		"/pub/texture/harbor\\bad",
		"/pub/texture/harbor\ninjected",
		"/pub/texture/harbor?x=1",
		"obj:choir.publication_version:onlyowner",
		"obj:choir.publication_version:owner:../bad",
		"pub-0123456789abcdef0123456789abcdef-v0",
		"pub-ZZZZ",
	}
	for _, raw := range invalid {
		if got, ok := ParsePublishedStoryRef(raw); ok {
			t.Errorf("ParsePublishedStoryRef(%q) unexpectedly accepted: %+v", raw, got)
		}
	}
}

func TestApplyPublishedStoryEmitsPublicationSpanEntityAndTailoredRefusal(t *testing.T) {
	versionID := "obj:choir.publication_version:owner:ver-abc"
	resolver := &fakeCaptures{captures: map[string]Capture{
		"/pub/texture/harbor-pub123": {
			Doc:                  versionID,
			Version:              "sha256:manifest-1",
			URL:                  "pub:/pub/texture/harbor-pub123/v2",
			Title:                "Harbor strike ends",
			PublicationID:        "pub-0123456789abcdef0123456789abcdef",
			PublicationVersionID: versionID,
			Route:                "/pub/texture/harbor-pub123",
			Permalink:            "/pub/texture/harbor-pub123/v2",
			Revision:             2,
			Blocks:               []quotematch.Block{{ID: "p1", Text: "Dockworkers voted to end the strike."}},
		},
	}}
	res, err := Apply(context.Background(), Input{
		OwnerID:  "owner",
		DocID:    "doc-b",
		Seed:     "rev-b",
		Base:     baseDoc(paragraph("p1", "Old line.")),
		Script:   `@replace b1` + "\n" + `Dockworkers voted to end the strike {{cite /pub/texture/harbor-pub123 "Dockworkers voted to end the strike."}}.`,
		Resolver: resolver,
	})
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if len(res.Entities) != 1 {
		t.Fatalf("entities = %+v, want 1", res.Entities)
	}
	e := res.Entities[0]
	if e.Target.Kind != "publication_span" {
		t.Fatalf("target.kind = %q, want publication_span", e.Target.Kind)
	}
	if e.Target.URI != "pub:/pub/texture/harbor-pub123/v2" {
		t.Fatalf("target.uri = %q", e.Target.URI)
	}
	if e.Target.ID != versionID {
		t.Fatalf("target.id = %q, want %q", e.Target.ID, versionID)
	}
	if e.Evidence.OpenSurface != "texture" {
		t.Fatalf("open_surface = %q, want texture", e.Evidence.OpenSurface)
	}
	if e.Target.Metadata["target_route"] != "/pub/texture/harbor-pub123" ||
		e.Target.Metadata["target_permalink"] != "/pub/texture/harbor-pub123/v2" ||
		e.Target.Metadata["target_kind"] != "story" ||
		e.Target.Metadata["publication_id"] != "pub-0123456789abcdef0123456789abcdef" ||
		e.Target.Metadata["publication_version_id"] != versionID ||
		e.Target.Metadata["publication_version_doc"] != versionID ||
		e.Target.Metadata["manifest_hash"] != "sha256:manifest-1" ||
		e.Target.Metadata["revision"] != 2 {
		t.Fatalf("unexpected target metadata: %+v", e.Target.Metadata)
	}

	// F4: unresolved own-story ref gives corpus-native hint instead of web-capture hint.
	_, err = Apply(context.Background(), Input{
		OwnerID:  "owner",
		DocID:    "doc-b",
		Seed:     "rev-b",
		Base:     baseDoc(paragraph("p1", "Old line.")),
		Script:   `@replace b1` + "\n" + `Line {{cite /pub/texture/missing-pub999 "missing quote"}}.`,
		Resolver: resolver,
	})
	if err == nil || !strings.Contains(err.Error(), `choir.ReadCapture("/pub/texture/missing-pub999", 0, 0)`) {
		t.Fatalf("expected corpus-native refusal hint, got: %v", err)
	}
}
