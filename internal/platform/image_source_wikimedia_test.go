package platform

// Failure list for rights-permitted Wikimedia Commons sourcing (2026-12-21):
//
//  W1 CC0 / public-domain images are not accepted, or are stored as AI.
//  W2 CC BY / CC BY-SA images keep HTML in the creator or lose attribution.
//  W3 Non-free, NC, ND, GFDL-only, missing-license, SVG or tiny images are used.
//  W4 EnsureImage (explicit API; automatic publication never calls it now)
//     generates paid artwork before trying corpus reuse or Wikimedia, or does
//     not fall back to generation when Wikimedia has no match or fails.
//  W5 Fixtures or unit tests reach the live Wikimedia network.
//  W6 The "instance of" guard on a name lookup changes what a caller gets who
//     states no entity type, or who states the item's Wikidata id.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/provider"
)

type wikimediaOfflineTransport struct{}

func (wikimediaOfflineTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("live Wikimedia is unreachable in tests")
}

// offlineWikimediaClient keeps fixtures off the network (W5).
func offlineWikimediaClient() *wikimediaClient {
	return newWikimediaClientFor("https://wikimedia.invalid/w/api.php", wikimediaOfflineTransport{})
}

func wmJPEG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 96, 64))
	for x := 0; x < 96; x++ {
		for y := 0; y < 64; y++ {
			img.Set(x, y, color.RGBA{R: uint8(x * 2), G: uint8(y * 3), B: 120, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, nil); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

type wmFile struct {
	Title, MIME, License, LicenseURL, Artist, Description string
	Width, Height                                         int
	Extra                                                 map[string]string
}

func goodWMFile(title, license, licenseURL, artist string) wmFile {
	return wmFile{Title: title, MIME: "image/jpeg", License: license, LicenseURL: licenseURL, Artist: artist,
		Description: title + " harbor solar array", Width: 2400, Height: 1600}
}

type wmServer struct {
	*httptest.Server
	search, downloads atomic.Int32
	lastQuery         atomic.Value // url.Values
	lastUA            atomic.Value // string
}

func newWMServer(t *testing.T, status int, files func(base string) []wmFile, data []byte) *wmServer {
	t.Helper()
	ws := &wmServer{}
	ws.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/img/") {
			ws.downloads.Add(1)
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write(data)
			return
		}
		ws.search.Add(1)
		ws.lastQuery.Store(r.URL.Query())
		ws.lastUA.Store(r.Header.Get("User-Agent"))
		if status != http.StatusOK {
			http.Error(w, "down", status)
			return
		}
		var pages []map[string]any
		for i, f := range files("http://" + r.Host) {
			meta := map[string]any{}
			put := func(k, v string) {
				if v != "" {
					meta[k] = map[string]any{"value": v}
				}
			}
			put("LicenseShortName", f.License)
			put("LicenseUrl", f.LicenseURL)
			put("Artist", f.Artist)
			put("ImageDescription", f.Description)
			for k, v := range f.Extra {
				put(k, v)
			}
			name := url.PathEscape(strings.ReplaceAll(f.Title, " ", "_"))
			pages = append(pages, map[string]any{"title": "File:" + f.Title + ".jpg", "index": i + 1, "imageinfo": []any{map[string]any{
				"url": "http://" + r.Host + "/img/orig/" + name, "thumburl": "http://" + r.Host + "/img/thumb/" + name,
				"width": f.Width, "height": f.Height, "size": 1_000_000, "mime": f.MIME,
				"descriptionurl": "https://commons.wikimedia.org/wiki/File:" + name, "extmetadata": meta}}})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"query": map[string]any{"pages": pages}})
	}))
	t.Cleanup(ws.Close)
	return ws
}

func (ws *wmServer) client() *wikimediaClient { return newWikimediaClientFor(ws.URL+"/w/api.php", nil) }

func wmGateway(t *testing.T, calls *atomic.Int32) *httptest.Server {
	t.Helper()
	g := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_ = json.NewEncoder(w).Encode(provider.ImageGenResult{Data: corpusTestPNG(t), MediaType: "image/png", Provider: "chatgpt", Model: "gpt-6-luna"})
	}))
	t.Cleanup(g.Close)
	return g
}

const (
	ccBYURL   = "https://creativecommons.org/licenses/by/4.0"
	ccBYSAURL = "https://creativecommons.org/licenses/by-sa/3.0/"
)

func TestWikimediaAcceptsPublicDomainAndCC0(t *testing.T) { // W1
	for _, license := range []string{"Public domain", "CC0", "PD-USGov-NASA"} {
		t.Run(license, func(t *testing.T) {
			f := newVecFixture(t)
			ws := newWMServer(t, 200, func(string) []wmFile {
				return []wmFile{goodWMFile("Harbor solar array", license, "", "<i>Unknown</i>")}
			}, wmJPEG(t))
			f.svc.wikimedia = ws.client()
			var gen atomic.Int32
			gateway := wmGateway(t, &gen)
			if err := f.svc.StartImageCorpus(t.Context(), gateway.URL); err != nil {
				t.Fatal(err)
			}
			got, err := f.svc.EnsureImage(context.Background(), ImageSubject{Kind: publicationImageSubject, ID: "pd-1",
				Title: "Harbor solar array opens", Description: "The harbor array begins supplying power."})
			if err != nil || got.ImageURL == "" || got.ImageProvenance == nil {
				t.Fatalf("EnsureImage: %+v, %v", got, err)
			}
			p := got.ImageProvenance
			if p.Rights != "cc0" || p.AI || p.SourceKind != "wikimedia-commons" || p.Disclosure != "" ||
				p.License != license || !strings.HasPrefix(p.SourceURL, "https://commons.wikimedia.org/wiki/File:") {
				t.Fatalf("provenance: %+v", p)
			}
			if gen.Load() != 0 || ws.downloads.Load() != 1 {
				t.Fatalf("gateway calls %d, downloads %d", gen.Load(), ws.downloads.Load())
			}
			var rights, sourceKind string
			var ai bool
			if err := f.store.corpus().QueryRow(`SELECT rights,source_kind,ai_generated FROM image_corpus_items WHERE image_id=?`,
				p.ImageID).Scan(&rights, &sourceKind, &ai); err != nil || rights != "cc0" || sourceKind != "source-licensed" || ai {
				t.Fatalf("stored row: %s %s %v %v", rights, sourceKind, ai, err)
			}
			q := ws.lastQuery.Load().(url.Values)
			for k, want := range map[string]string{"action": "query", "generator": "search", "gsrnamespace": "6", "gsrlimit": "8", "prop": "imageinfo"} {
				if q.Get(k) != want {
					t.Errorf("param %s = %q, want %q", k, q.Get(k), want)
				}
			}
			if !strings.Contains(q.Get("iiprop"), "extmetadata") || q.Get("iiurlwidth") != "1280" || !strings.Contains(q.Get("gsrsearch"), "Harbor") {
				t.Errorf("query params: %v", q)
			}
			if ua, _ := ws.lastUA.Load().(string); !strings.Contains(ua, "Choir") {
				t.Errorf("user agent = %q", ua)
			}
		})
	}
}

func TestWikimediaAcceptsCCBYAndStripsHTML(t *testing.T) { // W2
	cases := []struct {
		license, licenseURL, wantRights string
	}{
		{"CC BY 2.0", "https://creativecommons.org/licenses/by/2.0", "cc-by"},
		{"CC BY 4.0", ccBYURL, "cc-by"},
		{"CC BY-SA 3.0", ccBYSAURL, "source-licensed"},
		{"CC BY-SA 4.0 de", "https://creativecommons.org/licenses/by-sa/4.0/deed.de", "source-licensed"},
	}
	for _, c := range cases {
		t.Run(c.license, func(t *testing.T) {
			f := newVecFixture(t)
			artist := `<a href="//commons.wikimedia.org/wiki/User:Jane" title="User:Jane">Jane &amp; Co Photo</a> <span>(2020)</span>`
			ws := newWMServer(t, 200, func(string) []wmFile {
				return []wmFile{goodWMFile("Harbor solar array", c.license, c.licenseURL, artist)}
			}, wmJPEG(t))
			f.svc.wikimedia = ws.client()
			if err := f.svc.StartImageCorpus(t.Context(), ""); err != nil {
				t.Fatal(err)
			}
			got, err := f.svc.EnsureImage(context.Background(), ImageSubject{Kind: publicationImageSubject, ID: "by-1", Title: "Harbor solar array"})
			if err != nil || got.ImageProvenance == nil {
				t.Fatalf("EnsureImage: %+v, %v", got, err)
			}
			p := got.ImageProvenance
			if p.Rights != c.wantRights || p.AI || p.Creator != "Jane & Co Photo (2020)" || p.License != c.license ||
				p.LicenseURL != c.licenseURL || strings.ContainsAny(p.Creator+p.Attribution, "<>") ||
				p.Attribution != "Jane & Co Photo (2020) / Wikimedia Commons / "+c.license {
				t.Fatalf("provenance: %+v", p)
			}
			var sourceKind string
			if err := f.store.corpus().QueryRow(`SELECT source_kind FROM image_corpus_items WHERE image_id=?`, p.ImageID).Scan(&sourceKind); err != nil || sourceKind != "source-licensed" {
				t.Fatalf("source_kind = %q, %v", sourceKind, err)
			}
		})
	}
}

func TestWikimediaRejectsUnsuitableCandidates(t *testing.T) { // W3
	good := func() wmFile { return goodWMFile("Harbor solar array", "CC BY 4.0", ccBYURL, "Jane") }
	mutate := func(fn func(*wmFile)) wmFile { f := good(); fn(&f); return f }
	cases := map[string]wmFile{
		"fair use":    mutate(func(f *wmFile) { f.License, f.LicenseURL = "Fair use", "" }),
		"copyrighted": mutate(func(f *wmFile) { f.License, f.LicenseURL = "Copyrighted free use", "" }),
		"cc by-nc": mutate(func(f *wmFile) {
			f.License, f.LicenseURL = "CC BY-NC 4.0", "https://creativecommons.org/licenses/by-nc/4.0"
		}),
		"cc by-nd": mutate(func(f *wmFile) {
			f.License, f.LicenseURL = "CC BY-ND 4.0", "https://creativecommons.org/licenses/by-nd/4.0"
		}),
		"cc by-nc-sa": mutate(func(f *wmFile) {
			f.License, f.LicenseURL = "CC BY-NC-SA 3.0", "https://creativecommons.org/licenses/by-nc-sa/3.0"
		}),
		"gfdl only": mutate(func(f *wmFile) { f.License, f.LicenseURL = "GFDL", "https://www.gnu.org/copyleft/fdl.html" }),
		"missing":   mutate(func(f *wmFile) { f.License, f.LicenseURL = "", "" }),
		"unknown":   mutate(func(f *wmFile) { f.License, f.LicenseURL = "Some custom terms", "" }),
		"license url nc": mutate(func(f *wmFile) {
			f.LicenseURL = "https://creativecommons.org/licenses/by-nc/4.0"
		}),
		"cc by 1.0":          mutate(func(f *wmFile) { f.License, f.LicenseURL = "CC BY 1.0", "https://creativecommons.org/licenses/by/1.0" }),
		"svg":                mutate(func(f *wmFile) { f.MIME = "image/svg+xml" }),
		"tiff":               mutate(func(f *wmFile) { f.MIME = "image/tiff" }),
		"pdf":                mutate(func(f *wmFile) { f.MIME = "application/pdf" }),
		"video":              mutate(func(f *wmFile) { f.MIME = "video/webm" }),
		"tiny":               mutate(func(f *wmFile) { f.Width, f.Height = 300, 200 }),
		"short":              mutate(func(f *wmFile) { f.Width, f.Height = 2000, 300 }),
		"banner":             mutate(func(f *wmFile) { f.Width, f.Height = 3000, 1000 }),
		"tall portrait":      mutate(func(f *wmFile) { f.Width, f.Height = 800, 2400 }),
		"no creator":         mutate(func(f *wmFile) { f.Artist = "" }),
		"unknown author":     mutate(func(f *wmFile) { f.Artist = "<i>Unknown</i>" }),
		"restricted":         mutate(func(f *wmFile) { f.Extra = map[string]string{"Restrictions": "personality"} }),
		"non-free":           mutate(func(f *wmFile) { f.Extra = map[string]string{"NonFree": "true"} }),
		"non-free 1":         mutate(func(f *wmFile) { f.Extra = map[string]string{"NonFree": "1"} }),
		"non-free yes":       mutate(func(f *wmFile) { f.Extra = map[string]string{"NonFree": "yes"} }),
		"cc by trailing nc":  mutate(func(f *wmFile) { f.License = "CC BY 4.0 NC" }),
		"cc by paren nc":     mutate(func(f *wmFile) { f.License = "CC BY 4.0 (NC)" }),
		"cc by dash nc":      mutate(func(f *wmFile) { f.License = "CC BY 4.0-NC" }),
		"cc by-sa nd":        mutate(func(f *wmFile) { f.License, f.LicenseURL = "CC BY-SA 4.0 ND", ccBYSAURL }),
		"cc by non":          mutate(func(f *wmFile) { f.License = "CC BY 4.0 non" }),
		"cc0 nc":             mutate(func(f *wmFile) { f.License, f.LicenseURL = "CC0 NC", "" }),
		"cc0 non-commercial": mutate(func(f *wmFile) { f.License, f.LicenseURL = "CC0 non-commercial", "" }),
		"pd non-commercial":  mutate(func(f *wmFile) { f.License, f.LicenseURL = "Public domain non-commercial", "" }),
		"pd-nc":              mutate(func(f *wmFile) { f.License, f.LicenseURL = "PD-NC", "" }),
		"cc0 fair use":       mutate(func(f *wmFile) { f.License, f.LicenseURL = "CC0 fair use", "" }),
		"cc0 nc dot":         mutate(func(f *wmFile) { f.License, f.LicenseURL = "CC0 NC.", "" }),
		"pd-nd dot":          mutate(func(f *wmFile) { f.License, f.LicenseURL = "PD-ND.", "" }),
		"cc0 fair use dot":   mutate(func(f *wmFile) { f.License, f.LicenseURL = "CC0 fair use.", "" }),
		"pd all rights dot":  mutate(func(f *wmFile) { f.License, f.LicenseURL = "Public domain all rights reserved.", "" }),
		"pd by license url":  mutate(func(f *wmFile) { f.License, f.LicenseURL = "Public domain", ccBYURL }),
		"pd foreign url":     mutate(func(f *wmFile) { f.License, f.LicenseURL = "Public domain", "https://example.com/all-rights-reserved" }),
		"cc by foreign url":  mutate(func(f *wmFile) { f.License, f.LicenseURL = "CC BY 4.0", "https://example.com/custom" }),
		"cc by bad scheme":   mutate(func(f *wmFile) { f.License, f.LicenseURL = "CC BY 4.0", "javascript:alert(1)" }),
		"irrelevant":         mutate(func(f *wmFile) { f.Title, f.Description = "Mountain goat", "A goat on a cliff" }),
	}
	for name, file := range cases {
		t.Run(name, func(t *testing.T) {
			ws := newWMServer(t, 200, func(string) []wmFile { return []wmFile{file} }, wmJPEG(t))
			_, err := ws.client().find(context.Background(), ImageSubject{Kind: publicationImageSubject, ID: "x", Title: "Harbor solar array"})
			if !errors.Is(err, errWikimediaNoMatch) {
				t.Fatalf("find = %v, want no match", err)
			}
			if ws.downloads.Load() != 0 {
				t.Fatalf("a rejected candidate was downloaded")
			}
		})
	}
}

func TestWikimediaSkipsRejectedAndTakesNextAcceptable(t *testing.T) {
	ws := newWMServer(t, 200, func(string) []wmFile {
		bad := goodWMFile("Harbor solar array NC", "CC BY-NC 4.0", "https://creativecommons.org/licenses/by-nc/4.0", "Jane")
		ok := goodWMFile("Harbor solar array sunset", "CC BY-SA 4.0", "https://creativecommons.org/licenses/by-sa/4.0", "Joe")
		return []wmFile{bad, ok}
	}, wmJPEG(t))
	img, err := ws.client().find(context.Background(), ImageSubject{Kind: publicationImageSubject, ID: "x", Title: "Harbor solar array"})
	if err != nil || img.Rights.Kind != "source-licensed" || img.Rights.Creator != "Joe" {
		t.Fatalf("find: %+v, %v", img, err)
	}
}

func TestWikimediaRejectsBadBytesAndForeignHosts(t *testing.T) {
	ws := newWMServer(t, 200, func(string) []wmFile {
		return []wmFile{goodWMFile("Harbor solar array", "CC BY 4.0", ccBYURL, "Jane")}
	}, []byte("not an image"))
	if _, err := ws.client().find(context.Background(), ImageSubject{Kind: publicationImageSubject, ID: "x", Title: "Harbor solar array"}); !errors.Is(err, errWikimediaNoMatch) {
		t.Fatalf("undecodable bytes: %v", err)
	}
	c := ws.client()
	for _, bad := range []string{"https://evil.example/a.jpg", "http://upload.wikimedia.org/a.jpg", "https://user@upload.wikimedia.org/a.jpg"} {
		if _, err := c.download(context.Background(), bad); err == nil {
			t.Errorf("download allowed %s", bad)
		}
	}
	if len(wikimediaQueryTerms(ImageSubject{})) != 0 {
		t.Error("empty subject produced query terms")
	}
}

func TestWikimediaQueryTerms(t *testing.T) {
	got := wikimediaQueryTerms(ImageSubject{
		Title:       "The city's harbor, after the storm: solar array opens!",
		Description: "Officials say the array will power 4,000 homes.",
		Entities:    []string{"Port Authority", "Harbor"},
	})
	// Entities lead; "harbor" dedupes case-insensitively; stopwords, short
	// tokens and punctuation drop; the list is capped.
	if want := "Port Authority Harbor city storm solar array opens"; strings.Join(got, " ") != want {
		t.Fatalf("terms = %q, want %q", got, want)
	}
}

func TestEnsureImageOrderCorpusThenWikimediaThenGeneration(t *testing.T) { // W4
	ctx := context.Background()
	subject := func(id, title string) ImageSubject {
		return ImageSubject{Kind: publicationImageSubject, ID: id, Title: title}
	}
	t.Run("corpus reuse beats wikimedia", func(t *testing.T) {
		f := newVecFixture(t)
		ws := newWMServer(t, 200, func(string) []wmFile {
			return []wmFile{goodWMFile("Harbor solar array", "CC BY 4.0", ccBYURL, "Jane")}
		}, wmJPEG(t))
		f.svc.wikimedia = ws.client()
		var gen atomic.Int32
		if err := f.svc.StartImageCorpus(t.Context(), wmGateway(t, &gen).URL); err != nil {
			t.Fatal(err)
		}
		first, err := f.svc.EnsureImage(ctx, subject("one", "Harbor solar array"))
		if err != nil || first.ImageProvenance.SourceKind != "wikimedia-commons" {
			t.Fatalf("first: %+v, %v", first, err)
		}
		second, err := f.svc.EnsureImage(ctx, subject("two", "Harbor solar array"))
		if err != nil || second.ImageURL != first.ImageURL || second.ImageProvenance.SourceKind != "corpus-reuse" ||
			second.ImageProvenance.Creator != "Jane" || second.ImageProvenance.AI {
			t.Fatalf("second: %+v, %v", second, err)
		}
		if ws.search.Load() != 1 || gen.Load() != 0 {
			t.Fatalf("wikimedia searches %d, generations %d", ws.search.Load(), gen.Load())
		}
	})
	t.Run("wikimedia beats generation", func(t *testing.T) {
		f := newVecFixture(t)
		ws := newWMServer(t, 200, func(string) []wmFile {
			return []wmFile{goodWMFile("Harbor solar array", "Public domain", "", "")}
		}, wmJPEG(t))
		f.svc.wikimedia = ws.client()
		var gen atomic.Int32
		if err := f.svc.StartImageCorpus(t.Context(), wmGateway(t, &gen).URL); err != nil {
			t.Fatal(err)
		}
		got, err := f.svc.EnsureImage(ctx, subject("one", "Harbor solar array"))
		if err != nil || got.ImageProvenance.AI || gen.Load() != 0 {
			t.Fatalf("got %+v, %v, generations %d", got, err, gen.Load())
		}
	})
	for name, status := range map[string]int{"no match": 200, "wikimedia error": 503} {
		t.Run("generation fallback on "+name, func(t *testing.T) {
			f := newVecFixture(t)
			ws := newWMServer(t, status, func(string) []wmFile {
				return []wmFile{goodWMFile("Harbor solar array", "CC BY-NC 4.0", "https://creativecommons.org/licenses/by-nc/4.0", "Jane")}
			}, wmJPEG(t))
			f.svc.wikimedia = ws.client()
			var gen atomic.Int32
			if err := f.svc.StartImageCorpus(t.Context(), wmGateway(t, &gen).URL); err != nil {
				t.Fatal(err)
			}
			got, err := f.svc.EnsureImage(ctx, subject("one", "Harbor solar array"))
			if err != nil || got.ImageProvenance == nil || !got.ImageProvenance.AI || got.ImageProvenance.SourceKind != "generated" ||
				got.ImageProvenance.Disclosure == "" || gen.Load() != 1 || ws.search.Load() != 1 {
				t.Fatalf("got %+v, %v, generations %d, searches %d", got, err, gen.Load(), ws.search.Load())
			}
		})
	}
	t.Run("reuse-only call still takes a free real image", func(t *testing.T) {
		f := newVecFixture(t)
		ws := newWMServer(t, 200, func(string) []wmFile {
			return []wmFile{goodWMFile("Harbor solar array", "CC0", "", "")}
		}, wmJPEG(t))
		f.svc.wikimedia = ws.client()
		var gen atomic.Int32
		if err := f.svc.StartImageCorpus(t.Context(), wmGateway(t, &gen).URL); err != nil {
			t.Fatal(err)
		}
		got, err := f.svc.ensureImage(ctx, subject("one", "Harbor solar array"), false)
		if err != nil || got.ImageURL == "" || gen.Load() != 0 {
			t.Fatalf("got %+v, %v, generations %d", got, err, gen.Load())
		}
		ws2 := newWMServer(t, 200, func(string) []wmFile { return nil }, nil)
		f.svc.wikimedia = ws2.client()
		empty, err := f.svc.ensureImage(ctx, subject("two", "Unrelated tidal chart"), false)
		if err != nil || empty.ImageURL != "" || gen.Load() != 0 {
			t.Fatalf("reuse-only miss generated: %+v, %v, %d", empty, err, gen.Load())
		}
	})
}

// W6: a researched Wikimedia image attached to a publication_version is
// visible to publication reads, while an explicit AI-generated attachment on a
// publication_version is suppressed (owner ruling, 2026-12-21).
func TestWikimediaRealImageVisibleOnPublicationVersionWhileAIHidden(t *testing.T) {
	ctx := context.Background()
	f := newVecFixture(t)
	ws := newWMServer(t, 200, func(string) []wmFile {
		return []wmFile{goodWMFile("Harbor solar array", "CC BY 4.0", ccBYURL, "Jane")}
	}, wmJPEG(t))
	f.svc.wikimedia = ws.client()
	var gen atomic.Int32
	if err := f.svc.StartImageCorpus(t.Context(), wmGateway(t, &gen).URL); err != nil {
		t.Fatal(err)
	}
	real, err := f.svc.EnsureImage(ctx, ImageSubject{Kind: publicationImageSubject, ID: "real-1", Title: "Harbor solar array"})
	if err != nil || real.ImageURL == "" || real.ImageProvenance == nil || real.ImageProvenance.AI {
		t.Fatalf("real EnsureImage: %+v, %v", real, err)
	}
	got := f.svc.readImageAttachment(ctx, publicationImageSubject, "real-1")
	if got.ImageURL != real.ImageURL || got.ImageProvenance == nil || got.ImageProvenance.AI || got.ImageProvenance.Rights != "cc-by" {
		t.Fatalf("real publication read: %+v", got)
	}
	wsDown := newWMServer(t, 502, func(string) []wmFile { return nil }, nil)
	f.svc.wikimedia = wsDown.client()
	ai, err := f.svc.EnsureImage(ctx, ImageSubject{Kind: publicationImageSubject, ID: "ai-1", Title: "Unrelated tidal chart"})
	if err != nil || ai.ImageURL == "" || ai.ImageProvenance == nil || !ai.ImageProvenance.AI {
		t.Fatalf("explicit AI EnsureImage: %+v, %v", ai, err)
	}
	if hidden := f.svc.readImageAttachment(ctx, publicationImageSubject, "ai-1"); hidden.ImageURL != "" || hidden.ImageProvenance != nil {
		t.Fatalf("AI publication read leaked: %+v", hidden)
	}
	if gen.Load() != 1 {
		t.Fatalf("explicit generation calls = %d, want 1", gen.Load())
	}
}

func TestWikimediaOfflineFixtureNeverReachesNetwork(t *testing.T) { // W5
	f := newVecFixture(t)
	if err := f.svc.StartImageCorpus(t.Context(), ""); err != nil {
		t.Fatal(err)
	}
	if f.svc.wikimedia == nil || !strings.Contains(f.svc.wikimedia.baseURL, "invalid") {
		t.Fatal("fixture did not keep the offline Wikimedia client through StartImageCorpus")
	}
	_, err := f.svc.wikimedia.find(context.Background(), ImageSubject{Kind: publicationImageSubject, ID: "x", Title: "Harbor solar array"})
	if err == nil || errors.Is(err, errWikimediaNoMatch) {
		t.Fatalf("offline client should fail, got %v", err)
	}
	if strings.Contains(err.Error(), "Harbor") || strings.Contains(err.Error(), "gsrsearch") {
		t.Fatalf("transport error leaked query text: %v", err)
	}
	if got := wikimediaPlain(`&lt;script&gt;alert(1)&lt;/script&gt; Jane &amp; Co`); strings.ContainsAny(got, "<>") || got != "alert(1) Jane & Co" {
		t.Fatalf("wikimediaPlain entity-encoded tags = %q", got)
	}
	if kind, _, _, ok := wikimediaRights(wikimediaInfo{ExtMetadata: map[string]struct {
		Value any `json:"value"`
	}{"LicenseShortName": {Value: "Public domain."}}}); !ok || kind != "cc0" {
		t.Fatalf("Public domain. with trailing period: ok=%v kind=%q", ok, kind)
	}
	if fmt.Sprint(newWikimediaClient().baseURL) != wikimediaAPIBase {
		t.Fatal("production client must target Wikimedia Commons")
	}
}

func TestEntityVisualKindGuardAppliesOnlyToTypedNameLookups(t *testing.T) { // W6
	es := newEntityServer(t)
	namedOnWikidata(es, "Some Film", "Q700", "Q11424")
	run := func(subject EntityVisualSubject) EntityVisual {
		f := newVecFixture(t)
		es.use(f)
		subject.CanonicalID, subject.Name = testEntityID, "Some Film"
		got, err := f.svc.EnsureEntityVisual(context.Background(), subject)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	for label, subject := range map[string]EntityVisualSubject{
		"no type": {}, "explicit id": {WikidataID: "Q700", EntityType: "person"},
	} {
		if got := run(subject); got.Status != EntityVisualReady || got.WikidataID != "Q700" {
			t.Fatalf("%s: %+v", label, got)
		}
	}
	if got := run(EntityVisualSubject{EntityType: "person"}); got.Status != EntityVisualNone {
		t.Fatalf("typed name lookup: %+v", got)
	}
}
