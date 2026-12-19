package researchtools

import "testing"

func TestReadPlainTextPublicationExportKeepsATitle(t *testing.T) {
	cases := []struct {
		name, header, body, url, want string
	}{
		{"heading", "", "# Harbor strike ends\n\nDockworkers voted to end the strike on Tuesday.", "https://choir.news/api/platform/publications/export?route=/pub/texture/harbor-pub123&format=txt&raw=1", "Harbor strike ends"},
		{"first line", "", "Ferries resume after storm\n\nService returned on Monday.", "https://choir.news/api/platform/publications/export?route=/pub/texture/ferries-pub456&format=txt&raw=1", "Ferries resume after storm"},
		{"response header wins", "Header Headline", "Body text without a heading.", "https://choir.news/api/platform/publications/export?route=/pub/texture/header-pub789&format=txt&raw=1", "Header Headline"},
		{"route metadata", "", "   \n\n", "https://choir.news/api/platform/publications/export?route=/pub/texture/route-only-story-pub9abcdef01&format=txt&raw=1", "route only story"},
	}
	for _, tc := range cases {
		if got := publicationExportTitle(tc.header, tc.body, tc.url); got != tc.want {
			t.Errorf("%s: title = %q, want %q", tc.name, got, tc.want)
		}
	}
	if !isPublicationExportReadURL("https://choir.news/api/platform/publications/export?route=/pub/texture/x-pub123&format=txt&raw=1") {
		t.Error("publication export URL not recognized")
	}
	if isPublicationExportReadURL("https://choir.news/api/platform/publications/export?route=/auth/session") {
		t.Error("non-story export route recognized as a publication read URL")
	}
}
