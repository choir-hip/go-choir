package platform

// Failure list for Wikimedia CirrusSearch resilience and the Wikidata P18
// editorial fallback (written first, 2026-12-23; live run 3301736e49d1 had
// 44 of 57 image_search calls fail with cirrussearch-too-busy-error and front
// image coverage stuck at 18%):
//
//  R1 A cirrussearch-too-busy-error on a long filetype:bitmap query is not
//     retried with a short query without filetype:bitmap, and a single busy
//     answer trips the provider-wide 429/503 backoff.
//  R2 When both Commons queries answer cirrussearch-too-busy-error, editorial
//     search does not fall back to Wikidata wbsearchentities -> P18 -> Commons
//     fileInfo, or an AI-generated / NC / ND / tiny P18 file slips through.
//  R3 A Wikidata P18 candidate duplicates a Commons candidate under the same
//     File: title (including underscore/case variants), or a unique P18 hit is
//     dropped.
//  R4 Repeated Commons CirrusSearch refusal hammers Commons instead of applying
//     a learned search backoff, or the busy backoff blocks Commons fileInfo
//     reads (needed by the Wikidata fallback).

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
)

type resilienceWMConfig struct {
	// busyMode is 0 (never busy), 1 (busy while gsrsearch carries
	// filetype:bitmap) or 2 (always busy).
	busyMode   int
	files      []editorialWMFile
	searchOnly []string // when set, generator=search returns only these names
	wdHits     map[string][]string
	wdLabels   map[string]string
	p18        map[string][]string
}

type resilienceWMServer struct {
	*httptest.Server
	cfg  resilienceWMConfig
	data []byte

	mu           sync.Mutex
	files        map[string]editorialWMFile
	order        []string
	searchOrder  []string
	searchQuerys []string
	searchCalls  int
	fileInfo     int
	wdSearch     int
	wdEntity     int
	downloads    int
}

func normalizeWikimediaTestName(name string) string {
	return strings.TrimSpace(strings.ReplaceAll(strings.TrimPrefix(strings.TrimSpace(name), "File:"), "_", " "))
}

func newResilienceWMServer(t *testing.T, cfg resilienceWMConfig) *resilienceWMServer {
	t.Helper()
	rs := &resilienceWMServer{cfg: cfg, data: wmJPEG(t), files: map[string]editorialWMFile{}}
	for _, f := range cfg.files {
		name := normalizeWikimediaTestName(f.Title)
		f.Title = name
		rs.files[name] = f
		rs.order = append(rs.order, name)
	}
	rs.searchOrder = rs.order
	if len(cfg.searchOnly) > 0 {
		rs.searchOrder = rs.searchOrder[:0]
		for _, name := range cfg.searchOnly {
			rs.searchOrder = append(rs.searchOrder, normalizeWikimediaTestName(name))
		}
	}
	page := func(host, name string, index int) map[string]any {
		f := rs.files[name]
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
		escaped := url.PathEscape(strings.ReplaceAll(name, " ", "_"))
		return map[string]any{"title": "File:" + name, "index": index, "imageinfo": []any{map[string]any{
			"url": "http://" + host + "/img/orig/" + escaped, "thumburl": "http://" + host + "/img/thumb/" + escaped,
			"width": f.Width, "height": f.Height, "size": 1_000_000, "mime": f.MIME,
			"descriptionurl": "https://commons.wikimedia.org/wiki/File:" + escaped, "extmetadata": meta}}}
	}
	rs.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/img/") {
			rs.mu.Lock()
			rs.downloads++
			rs.mu.Unlock()
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write(rs.data)
			return
		}
		if r.URL.Path == "/wd/api.php" {
			q := r.URL.Query()
			rs.mu.Lock()
			defer rs.mu.Unlock()
			switch q.Get("action") {
			case "wbsearchentities":
				rs.wdSearch++
				phrase := q.Get("search")
				var hits []any
				for _, qid := range cfg.wdHits[phrase] {
					label := cfg.wdLabels[qid]
					if label == "" {
						label = phrase
					}
					hits = append(hits, map[string]any{"id": qid, "label": label})
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"search": hits})
			case "wbgetentities":
				rs.wdEntity++
				entities := map[string]any{}
				for _, qid := range strings.Split(q.Get("ids"), "|") {
					var statements []any
					for _, name := range cfg.p18[qid] {
						statements = append(statements, map[string]any{"rank": "normal", "mainsnak": map[string]any{
							"snaktype": "value", "datavalue": map[string]any{"type": "string", "value": name}}})
					}
					claims := map[string]any{}
					if len(statements) > 0 {
						claims["P18"] = statements
					}
					entities[qid] = map[string]any{"id": qid, "claims": claims}
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"entities": entities})
			default:
				http.Error(w, "bad action", http.StatusBadRequest)
			}
			return
		}
		// /w/api.php: Commons Action API.
		q := r.URL.Query()
		if q.Get("generator") == "search" {
			rs.mu.Lock()
			rs.searchCalls++
			search := q.Get("gsrsearch")
			rs.searchQuerys = append(rs.searchQuerys, search)
			mode := cfg.busyMode
			rs.mu.Unlock()
			if mode == 2 || (mode == 1 && strings.Contains(search, "filetype:bitmap")) {
				_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{
					"code": "cirrussearch-too-busy-error", "info": "Search is too busy right now"}})
				return
			}
			rs.mu.Lock()
			var pages []any
			for i, name := range rs.searchOrder {
				pages = append(pages, page(r.Host, name, i+1))
			}
			rs.mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"query": map[string]any{"pages": pages}})
			return
		}
		if title := q.Get("titles"); title != "" {
			rs.mu.Lock()
			rs.fileInfo++
			name := normalizeWikimediaTestName(title)
			_, ok := rs.files[name]
			var pages []any
			if ok {
				pages = append(pages, page(r.Host, name, 1))
			} else {
				pages = append(pages, map[string]any{"title": title, "missing": true})
			}
			rs.mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"query": map[string]any{"pages": pages}})
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(rs.Close)
	return rs
}

func (rs *resilienceWMServer) counts() (search, fileInfo, wdSearch, wdEntity int) {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	return rs.searchCalls, rs.fileInfo, rs.wdSearch, rs.wdEntity
}

func (rs *resilienceWMServer) queries() []string {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	return append([]string(nil), rs.searchQuerys...)
}

func (rs *resilienceWMServer) use(f *vecFixture) {
	f.svc.wikimedia = newWikimediaClientFor(rs.URL+"/w/api.php", nil)
	f.svc.wikidataBase = rs.URL + "/wd/api.php"
}

func TestWikimediaSearchBusyRetriesShortQueryWithoutFiletype(t *testing.T) { // R1
	rs := newResilienceWMServer(t, resilienceWMConfig{busyMode: 1, files: []editorialWMFile{goodEditorialWMFile()}})
	c := newWikimediaClientFor(rs.URL+"/w/api.php", nil)
	subject := ImageSubject{Kind: publicationImageSubject, ID: "busy-1",
		Title: "Harbor solar array Tehran Strait Hormuz naval blockade Gulf foreign ministry"}
	img, err := c.find(context.Background(), subject)
	if err != nil || img == nil || img.Title != "Harbor solar array.jpg" {
		t.Fatalf("find on busy CirrusSearch = %+v, %v", img, err)
	}
	queries := rs.queries()
	if len(queries) != 2 {
		t.Fatalf("search queries = %q, want one busy filetype query and one short retry", queries)
	}
	if !strings.Contains(queries[0], "filetype:bitmap") {
		t.Fatalf("first query did not use filetype:bitmap: %q", queries[0])
	}
	if strings.Contains(queries[1], "filetype:bitmap") {
		t.Fatalf("short retry still carried filetype:bitmap: %q", queries[1])
	}
	if got := len(strings.Fields(queries[1])); got > 3 {
		t.Fatalf("short retry has %d terms, want at most 3: %q", got, queries[1])
	}
	if left := c.backoffLeft(); left != 0 {
		t.Fatalf("a single busy query left a backoff of %s", left)
	}
	// A single busy query is not a refusal: the next lookup is attempted.
	if _, err := c.find(context.Background(), subject); err != nil {
		t.Fatalf("second lookup after a recovered busy query: %v", err)
	}
	if got := len(rs.queries()); got != 4 {
		t.Fatalf("search queries after second lookup = %d, want 4", got)
	}
}

func TestEditorialSearchCirrusBusyFallsBackToShortQuery(t *testing.T) { // R1
	f := newEditorialFixture(t)
	rs := newResilienceWMServer(t, resilienceWMConfig{busyMode: 1, files: []editorialWMFile{goodEditorialWMFile()}})
	rs.use(f)
	res, err := f.svc.SearchEditorialImages(context.Background(), ImageSearchRequest{
		OwnerID: editorialTestOwner, ComputerID: editorialTestComputer, Query: "Harbor solar array", Limit: 6,
	})
	if err != nil {
		t.Fatalf("SearchEditorialImages: %v", err)
	}
	if res.CommonsHits != 1 || len(res.Candidates) != 1 ||
		res.Candidates[0].CandidateID != "commons:File:Harbor solar array.jpg" {
		t.Fatalf("editorial fallback result = %+v", res)
	}
	if !res.CirrusBusy || !res.FallbackUsed {
		t.Fatalf("cirrus_busy=%v fallback_used=%v, want both true", res.CirrusBusy, res.FallbackUsed)
	}
	queries := rs.queries()
	if len(queries) != 2 || !strings.Contains(queries[0], "filetype:bitmap") ||
		strings.Contains(queries[1], "filetype:bitmap") || len(strings.Fields(queries[1])) > 3 {
		t.Fatalf("Commons queries = %q, want busy filetype query then short retry without filetype", queries)
	}
}

func TestEditorialSearchWikidataP18FallbackWhenCommonsBusy(t *testing.T) { // R2
	f := newEditorialFixture(t)
	good := goodEditorialWMFile()
	ai := editorialWMFile{Title: "Harbor AI.jpg", MIME: "image/jpeg", License: "CC BY 4.0",
		LicenseURL: "https://creativecommons.org/licenses/by/4.0/", Artist: "Jane", Description: "Harbor solar array",
		Extra: map[string]string{"Categories": "AI-generated images"}, Width: 1200, Height: 800}
	nc := editorialWMFile{Title: "Harbor NC.jpg", MIME: "image/jpeg", License: "CC BY-NC 4.0",
		LicenseURL: "https://creativecommons.org/licenses/by-nc/4.0/", Artist: "Jane", Description: "Harbor solar array",
		Width: 1200, Height: 800}
	nd := editorialWMFile{Title: "Harbor ND.jpg", MIME: "image/jpeg", License: "CC BY-ND 4.0",
		LicenseURL: "https://creativecommons.org/licenses/by-nd/4.0/", Artist: "Jane", Description: "Harbor solar array",
		Width: 1200, Height: 800}
	tiny := goodEditorialWMFile()
	tiny.Title, tiny.Width, tiny.Height = "Harbor tiny.jpg", 300, 200
	rs := newResilienceWMServer(t, resilienceWMConfig{
		busyMode: 2,
		files:    []editorialWMFile{good, ai, nc, nd, tiny},
		wdHits:   map[string][]string{"Harbor solar array": {"Q100"}},
		wdLabels: map[string]string{"Q100": "Harbor solar array"},
		p18: map[string][]string{"Q100": {
			"Harbor AI.jpg", "Harbor NC.jpg", "Harbor ND.jpg", "Harbor tiny.jpg", "Harbor solar array.jpg"}},
	})
	rs.use(f)
	res, err := f.svc.SearchEditorialImages(context.Background(), ImageSearchRequest{
		OwnerID: editorialTestOwner, ComputerID: editorialTestComputer, Query: "Harbor solar array", Limit: 6,
	})
	if err != nil {
		t.Fatalf("SearchEditorialImages: %v", err)
	}
	if res.CommonsHits != 0 || res.WikidataHits != 1 || res.RejectedRights != 3 ||
		!res.CirrusBusy || !res.FallbackUsed || len(res.Candidates) != 1 {
		t.Fatalf("result = %+v, want 0 commons, 1 wikidata, 3 rejected rights, busy and fallback", res)
	}
	cand := res.Candidates[0]
	if cand.CandidateID != "commons:File:Harbor solar array.jpg" || cand.Source != "commons" ||
		cand.CommonsTitle != "File:Harbor solar array.jpg" || cand.Rights != "cc-by" || cand.License != "CC BY 4.0" {
		t.Fatalf("Wikidata P18 candidate = %+v", cand)
	}
	searchCalls, fileInfo, wdSearch, wdEntity := rs.counts()
	if searchCalls != 2 || wdSearch == 0 || wdEntity != 1 || fileInfo != 5 {
		t.Fatalf("calls search=%d fileInfo=%d wdSearch=%d wdEntity=%d", searchCalls, fileInfo, wdSearch, wdEntity)
	}
	// The candidate is a normal Commons candidate that selection revalidates.
	selected, err := f.svc.SelectPublicationImage(context.Background(), PublicationImageRequest{
		OwnerID: editorialTestOwner, ComputerID: editorialTestComputer, DocID: "doc-wikidata-fallback",
		Action: "select", CandidateID: cand.CandidateID, AltText: "The harbor solar array at dawn",
	})
	if err != nil || selected.ImageID == "" || selected.Provenance == nil || selected.Provenance.AI ||
		selected.Provenance.Rights != "cc-by" {
		t.Fatalf("select Wikidata P18 candidate = %+v, %v", selected, err)
	}
}

func TestEditorialSearchDeduplicatesWikidataP18AgainstCommons(t *testing.T) { // R3
	f := newEditorialFixture(t)
	common := goodEditorialWMFile()
	extra := goodEditorialWMFile()
	extra.Title, extra.Description = "Harbor extra.jpg", "Harbor solar array extra view"
	rs := newResilienceWMServer(t, resilienceWMConfig{
		busyMode:   0,
		files:      []editorialWMFile{common, extra},
		searchOnly: []string{"Harbor solar array.jpg"},
		wdHits:     map[string][]string{"Harbor solar array": {"Q200"}},
		wdLabels:   map[string]string{"Q200": "Harbor solar array"},
		// The underscore variant is the same Commons file as the search hit.
		p18: map[string][]string{"Q200": {"Harbor_solar_array.jpg", "Harbor extra.jpg"}},
	})
	rs.use(f)
	res, err := f.svc.SearchEditorialImages(context.Background(), ImageSearchRequest{
		OwnerID: editorialTestOwner, ComputerID: editorialTestComputer, Query: "Harbor solar array", Limit: 6,
	})
	if err != nil {
		t.Fatalf("SearchEditorialImages: %v", err)
	}
	if res.CommonsHits != 1 || res.WikidataHits != 1 || len(res.Candidates) != 2 {
		t.Fatalf("dedupe result = %+v, want 1 commons, 1 unique wikidata, 2 candidates", res)
	}
	seen := map[string]bool{}
	for _, c := range res.Candidates {
		if seen[c.CandidateID] {
			t.Fatalf("duplicate candidate %q in %+v", c.CandidateID, res.Candidates)
		}
		seen[c.CandidateID] = true
	}
	if !seen["commons:File:Harbor solar array.jpg"] || !seen["commons:File:Harbor extra.jpg"] {
		t.Fatalf("candidate ids = %+v", res.Candidates)
	}
}

func TestWikimediaSearchBusyBackoffAfterRepeatedRefusal(t *testing.T) { // R4
	rs := newResilienceWMServer(t, resilienceWMConfig{busyMode: 2, files: []editorialWMFile{goodEditorialWMFile()}})
	c := newWikimediaClientFor(rs.URL+"/w/api.php", nil)
	subject := ImageSubject{Kind: publicationImageSubject, ID: "busy-2", Title: "Harbor solar array"}
	if _, err := c.find(context.Background(), subject); !errors.Is(err, errWikimediaSearchBusy) {
		t.Fatalf("first busy find error = %v, want errWikimediaSearchBusy", err)
	}
	if left := c.backoffLeft(); left <= 0 {
		t.Fatalf("backoffLeft() = %s after both queries refused, want > 0", left)
	}
	if search, _, _, _ := rs.counts(); search != 2 {
		t.Fatalf("search calls = %d, want 2 (initial + one short retry)", search)
	}
	if _, err := c.find(context.Background(), subject); !errors.Is(err, errWikimediaSearchBusy) {
		t.Fatalf("find during busy backoff error = %v, want errWikimediaSearchBusy", err)
	}
	if search, _, _, _ := rs.counts(); search != 2 {
		t.Fatalf("circussearch was hammered during busy backoff: search calls = %d, want 2", search)
	}
	// The busy search backoff never blocks Commons fileInfo, so Wikidata P18
	// fallback still validates its files.
	page, err := c.fileInfo(context.Background(), "File:Harbor solar array.jpg")
	if err != nil || page.Title != "File:Harbor solar array.jpg" || len(page.ImageInfo) == 0 {
		t.Fatalf("fileInfo during search busy backoff = %+v, %v", page, err)
	}
}
