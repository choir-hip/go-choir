package platform

import (
	"strings"
	"testing"
)

func TestRenderPublicationHTMLStoryWithImageEmitsOpenGraphTwitterAndCanonical(t *testing.T) {
	doc := PublicationDocument{
		ImageFields: ImageFields{
			ImageURL: "https://choir.news/api/platform/images/example/web",
			ImageAlt: `Harbor at "dawn"`,
		},
		Title:       "Harbor reopens",
		Description: "The harbor reopens Monday.",
		Manifest: publicationSourceManifest{
			RoutePath: "/pub/texture/harbor-pub1",
		},
	}
	got := renderPublicationHTML(doc, defaultPublicationExportProfile())
	for _, want := range []string{
		`<meta property="og:type" content="article">`,
		`<meta property="og:title" content="Harbor reopens">`,
		`<meta property="og:description" content="The harbor reopens Monday.">`,
		`<meta property="og:url" content="https://choir.news/pub/texture/harbor-pub1">`,
		`<link rel="canonical" href="https://choir.news/pub/texture/harbor-pub1">`,
		`<meta name="twitter:card" content="summary_large_image">`,
		`<meta name="twitter:title" content="Harbor reopens">`,
		`<meta name="twitter:description" content="The harbor reopens Monday.">`,
		`<meta property="og:image" content="https://choir.news/api/platform/images/example/web">`,
		`<meta property="og:image:alt" content="Harbor at &#34;dawn&#34;">`,
		`<meta name="twitter:image" content="https://choir.news/api/platform/images/example/web">`,
		`"url":"https://choir.news/pub/texture/harbor-pub1"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("rendered HTML missing %q\nHTML:\n%s", want, got)
		}
	}
}

func TestRenderPublicationHTMLStoryWithoutImageStillEmitsOpenGraphTwitterAndCanonical(t *testing.T) {
	doc := PublicationDocument{
		Title:       "The long tide",
		Description: "A magazine essay without artwork.",
		Manifest: publicationSourceManifest{
			RoutePath: "/pub/texture/long-tide-pub2",
		},
	}
	got := renderPublicationHTML(doc, defaultPublicationExportProfile())
	for _, want := range []string{
		`<meta property="og:type" content="article">`,
		`<meta property="og:title" content="The long tide">`,
		`<meta property="og:description" content="A magazine essay without artwork.">`,
		`<meta property="og:url" content="https://choir.news/pub/texture/long-tide-pub2">`,
		`<link rel="canonical" href="https://choir.news/pub/texture/long-tide-pub2">`,
		`<meta name="twitter:card" content="summary">`,
		`<meta name="twitter:title" content="The long tide">`,
		`<meta name="twitter:description" content="A magazine essay without artwork.">`,
		`"url":"https://choir.news/pub/texture/long-tide-pub2"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("rendered HTML missing %q\nHTML:\n%s", want, got)
		}
	}
	for _, forbidden := range []string{
		`property="og:image"`,
		`name="twitter:image"`,
		`content="summary_large_image"`,
		`"image":`,
	} {
		if strings.Contains(got, forbidden) {
			t.Errorf("image-less rendered HTML contains %q\nHTML:\n%s", forbidden, got)
		}
	}
}

func TestRenderPublicationHTMLEscapesSEOMetadataAttributes(t *testing.T) {
	title := `Harbor <script>alert("x")</script> & tide`
	description := `Council's <vote> & "harbor" token`
	route := `/pub/texture/harbor&tide"<x>`
	doc := PublicationDocument{
		Title:       title,
		Description: description,
		Manifest: publicationSourceManifest{
			RoutePath: route,
		},
	}
	got := renderPublicationHTML(doc, defaultPublicationExportProfile())
	for _, want := range []string{
		`<meta property="og:title" content="Harbor &lt;script&gt;alert(&#34;x&#34;)&lt;/script&gt; &amp; tide">`,
		`<meta property="og:description" content="Council&#39;s &lt;vote&gt; &amp; &#34;harbor&#34; token">`,
		`<meta property="og:url" content="https://choir.news/pub/texture/harbor&amp;tide&#34;&lt;x&gt;">`,
		`<link rel="canonical" href="https://choir.news/pub/texture/harbor&amp;tide&#34;&lt;x&gt;">`,
		`<meta name="twitter:title" content="Harbor &lt;script&gt;alert(&#34;x&#34;)&lt;/script&gt; &amp; tide">`,
		`<meta name="twitter:description" content="Council&#39;s &lt;vote&gt; &amp; &#34;harbor&#34; token">`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("rendered HTML missing escaped metadata %q\nHTML:\n%s", want, got)
		}
	}
	for _, raw := range []string{title, description, route} {
		if strings.Contains(got, `content="`+raw) || strings.Contains(got, `href="`+raw) {
			t.Errorf("raw special HTML appeared in a metadata attribute: %q\nHTML:\n%s", raw, got)
		}
	}
	if strings.Contains(got, `content="Harbor <script>`) {
		t.Fatalf("unescaped script tag in title metadata:\n%s", got)
	}
}

func TestPublicationDocumentCanonicalURLUsesConfiguredPublicBaseAndAgreesInJSONLD(t *testing.T) {
	doc := buildPublicationDocumentWithBase(
		&PublicationBundle{Route: PublicationRoute{Path: "/pub/texture/harbor-pub1"}},
		"https://paper.example/",
	)
	if doc.CanonicalURL != "https://paper.example/pub/texture/harbor-pub1" {
		t.Fatalf("canonical URL = %q, want configured public base", doc.CanonicalURL)
	}
	got := renderPublicationHTML(doc, defaultPublicationExportProfile())
	for _, want := range []string{
		`<meta property="og:url" content="https://paper.example/pub/texture/harbor-pub1">`,
		`<link rel="canonical" href="https://paper.example/pub/texture/harbor-pub1">`,
		`"url":"https://paper.example/pub/texture/harbor-pub1"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("rendered HTML missing configured-base canonical %q\nHTML:\n%s", want, got)
		}
	}

	direct := PublicationDocument{
		CanonicalURL: "https://paper.example/pub/texture/direct",
		Title:        "Direct canonical",
		Manifest:     publicationSourceManifest{RoutePath: "/pub/texture/other-route"},
	}
	got = renderPublicationHTML(direct, defaultPublicationExportProfile())
	for _, want := range []string{
		`<meta property="og:url" content="https://paper.example/pub/texture/direct">`,
		`<link rel="canonical" href="https://paper.example/pub/texture/direct">`,
		`"url":"https://paper.example/pub/texture/direct"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("rendered HTML missing direct canonical %q\nHTML:\n%s", want, got)
		}
	}
	if publicationCanonicalURL(direct) != "https://paper.example/pub/texture/direct" {
		t.Errorf("canonical override fell back to %q", publicationCanonicalURL(direct))
	}
	for _, wrong := range []string{
		`og:url" content="https://choir.news/pub/texture/other-route`,
		`rel="canonical" href="https://choir.news/pub/texture/other-route`,
		`"url":"https://choir.news/pub/texture/other-route"`,
	} {
		if strings.Contains(got, wrong) {
			t.Errorf("canonical override emitted manifest-route metadata %q:\n%s", wrong, got)
		}
	}
}

func TestRenderPublicationHTMLOmitsCanonicalWhenRouteIsNotPublic(t *testing.T) {
	for _, route := range []string{"", "https://evil.example/private", "/private/secret", "/pub/../private?x=1"} {
		doc := PublicationDocument{
			Title:       "Private draft",
			Description: "Should not invent a canonical host.",
			Manifest: publicationSourceManifest{
				RoutePath: route,
			},
		}
		got := renderPublicationHTML(doc, defaultPublicationExportProfile())
		for _, forbidden := range []string{
			`property="og:url"`,
			`rel="canonical"`,
		} {
			if strings.Contains(got, forbidden) {
				t.Errorf("route %q emitted %s\nHTML:\n%s", route, forbidden, got)
			}
		}
		if strings.Contains(got, `"url":`) {
			t.Errorf("route %q emitted a JSON-LD url\nHTML:\n%s", route, got)
		}
	}
}
