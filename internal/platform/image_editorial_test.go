package platform

// Failure list for editorial image search and selection (written first):
//  1. Search misses rights-permitted corpus or Commons photographs, or returns
//     AI-generated, withdrawn or unlicensed images.
//  2. Commons search admits NC, ND, fair-use, NonFree, restricted, missing
//     license or missing-creator files, or accepts a license URL that
//     contradicts the named license.
//  3. A Wikimedia 429/503 refusal fails the search or is retried during the
//     learned backoff instead of returning corpus hits with a note.
//  4. Selecting a Commons candidate trusts earlier search metadata instead of
//     revalidating and downloading it through the rights filter.
//  5. Selection attaches an AI or ineligible corpus image, or writes to a
//     story that is not the owner's published public Autopaper story.
//  6. Selection loses honest alt/caption/label/provenance metadata, or the
//     selected image does not become the story's hero on front and story reads.
//  7. Refusal leaves an existing attachment or fallback hero visible, or does
//     not carry to a later published version.
//  8. Explicit selection or refusal breaks the automatic story-media fallback
//     for stories where Texture chose neither.
//  9. Story-media corpus reuse remains stuck at the identical-query 0.80
//     floor for story text, or admits a semantically loose unrelated image.
// 10. The corpus route admits an unbound caller.
//
// Rev2 review findings (Seat 2 blocking, B1-B3 and E1-E2):
// 11. Shared image_corpus_items rows receive guest alt/caption/label text, or
//     one owner's editorial text leaks into another owner's search/fallback
//     hero; a same-owner other-computer or cross-owner caller selects/refuses
//     another story's image.
// 12. Wikimedia Commons files marked AI-generated (PD-AI, AI-generated
//     categories/descriptions/generator names) pass search or revalidation.
// 13. A deep corpus result set crowds out fresh Wikimedia Commons hits.
// 14. Texture chooses/refuses a story image before first publication (or
//     while a publish is in flight) and loses it: 409, lost selection or
//     fallback hero after refusal.
// 15. Editorial fallback stopwords admit generic news words as distinctive
//     story/image overlap terms.

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/embedder"
)

type editorialWMFile struct {
	Title, MIME, License, LicenseURL, Artist, Description string
	Width, Height                                         int
	Extra                                                 map[string]string
}

type editorialWMServer struct {
	*httptest.Server
	mu        sync.Mutex
	files     map[string]editorialWMFile
	order     []string
	retry     string
	refuse    atomic.Bool
	calls     atomic.Int32
	search    atomic.Int32
	byTitle   atomic.Int32
	downloads atomic.Int32
	data      []byte
}

func newEditorialWMServer(t *testing.T, files []editorialWMFile) *editorialWMServer {
	t.Helper()
	ws := &editorialWMServer{files: map[string]editorialWMFile{}, data: wmJPEG(t)}
	for _, f := range files {
		ws.files[f.Title] = f
		ws.order = append(ws.order, f.Title)
	}
	ws.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/img/") {
			ws.downloads.Add(1)
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write(ws.data)
			return
		}
		ws.calls.Add(1)
		if ws.refuse.Load() {
			if ws.retry != "" {
				w.Header().Set("Retry-After", ws.retry)
			}
			http.Error(w, "slow down", http.StatusTooManyRequests)
			return
		}
		q := r.URL.Query()
		ws.mu.Lock()
		page := func(name string) map[string]any {
			f := ws.files[name]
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
			return map[string]any{"title": "File:" + name, "index": len(ws.order), "imageinfo": []any{map[string]any{
				"url": "http://" + r.Host + "/img/orig/" + escaped, "thumburl": "http://" + r.Host + "/img/thumb/" + escaped,
				"width": f.Width, "height": f.Height, "size": 1_000_000, "mime": f.MIME,
				"descriptionurl": "https://commons.wikimedia.org/wiki/File:" + escaped, "extmetadata": meta}}}
		}
		var pages []any
		if q.Get("generator") == "search" {
			ws.search.Add(1)
			for i, name := range ws.order {
				p := page(name)
				p["index"] = i + 1
				pages = append(pages, p)
			}
		} else if title := q.Get("titles"); title != "" {
			ws.byTitle.Add(1)
			name := strings.TrimPrefix(title, "File:")
			if _, ok := ws.files[name]; ok {
				p := page(name)
				p["index"] = 1
				pages = append(pages, p)
			} else {
				pages = append(pages, map[string]any{"title": title, "missing": true})
			}
		}
		ws.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"query": map[string]any{"pages": pages}})
	}))
	t.Cleanup(ws.Close)
	return ws
}

func (ws *editorialWMServer) accumulate(mutate func(*editorialWMFile)) {
	ws.mu.Lock()
	defer ws.mu.Unlock()
	for name, f := range ws.files {
		mutate(&f)
		ws.files[name] = f
	}
}

func (ws *editorialWMServer) client() *wikimediaClient {
	return newWikimediaClientFor(ws.URL+"/w/api.php", nil)
}

func goodEditorialWMFile() editorialWMFile {
	return editorialWMFile{Title: "Harbor solar array.jpg", MIME: "image/jpeg", License: "CC BY 4.0",
		LicenseURL: "https://creativecommons.org/licenses/by/4.0/", Artist: "<a href=\"x\">Jane Photographer</a>",
		Description: "The harbor solar array at dawn", Width: 1200, Height: 800}
}

const (
	editorialTestOwner    = "paper-owner"
	editorialTestComputer = "computer-paper"
)

func newEditorialFixture(t *testing.T) *vecFixture {
	t.Helper()
	f := newVecFixture(t)
	f.svc.relationTier = func(computerID string) (bool, error) {
		return computerID == editorialTestComputer, nil
	}
	// Editorial searches fall back to Wikidata; point every test at a local
	// empty server so no test reaches the live Wikidata API.
	wd := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"search": []any{}, "entities": map[string]any{}})
	}))
	t.Cleanup(wd.Close)
	f.svc.wikidataBase = wd.URL + "/wd/api.php"
	if err := f.svc.StartImageCorpus(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	return f
}

func publishEditorialStory(t *testing.T, svc *Service, owner, computer, doc string, n int, title, content string) *PublishTextureResponse {
	t.Helper()
	resp, err := svc.PublishTexture(context.Background(), PublishTextureRequest{
		OwnerID: owner, ComputerID: computer, SourceDocID: doc,
		SourceRevisionID: fmt.Sprintf("%s-rev-%d", doc, n), RevisionNumber: n,
		Title: title, Content: content, RequestedBy: owner, PublishMode: PublishModeAuto,
	})
	if err != nil {
		t.Fatalf("publish %s v%d as %s/%s: %v", doc, n, owner, computer, err)
	}
	return resp
}

func TestEditorialImageSearchFindsRightsPermittedCorpusAndCommons(t *testing.T) { // 1, 2
	f := newEditorialFixture(t)
	good := goodEditorialWMFile()
	rejected := []editorialWMFile{
		{Title: "Harbor NC.jpg", MIME: "image/jpeg", License: "CC BY-NC 4.0", LicenseURL: "https://creativecommons.org/licenses/by-nc/4.0/", Artist: "Jane", Description: "Harbor solar array", Width: 1200, Height: 800},
		{Title: "Harbor ND.jpg", MIME: "image/jpeg", License: "CC BY-ND 4.0", LicenseURL: "https://creativecommons.org/licenses/by-nd/4.0/", Artist: "Jane", Description: "Harbor solar array", Width: 1200, Height: 800},
		{Title: "Harbor FairUse.jpg", MIME: "image/jpeg", License: "Fair use", Artist: "Jane", Description: "Harbor solar array", Width: 1200, Height: 800},
		{Title: "Harbor MissingLicense.jpg", MIME: "image/jpeg", License: "", Artist: "Jane", Description: "Harbor solar array", Width: 1200, Height: 800},
	}
	ws := newEditorialWMServer(t, append([]editorialWMFile{good}, rejected...))
	f.svc.wikimedia = ws.client()

	corpusGood := registerStoryImage(t, f, 71, commonsRights("Harbor solar array.jpg"))
	registerStoryImage(t, f, 72, aiRights())
	withdrawn := registerStoryImage(t, f, 73, commonsRights("Harbor withdrawn.jpg"))
	if _, err := f.store.corpus().Exec(`UPDATE image_corpus_items SET tombstone=TRUE WHERE image_id=?`, withdrawn.Asset.ID()); err != nil {
		t.Fatal(err)
	}

	res, err := f.svc.SearchEditorialImages(context.Background(), ImageSearchRequest{
		OwnerID: "paper-owner", ComputerID: "computer-paper", Query: "Harbor solar array",
		Entities: []string{"Harbor Authority"}, Limit: 8,
	})
	if err != nil {
		t.Fatalf("SearchEditorialImages: %v", err)
	}
	if res.CorpusHits != 1 || res.CommonsHits != 1 || len(res.Candidates) != 2 {
		t.Fatalf("hits corpus=%d commons=%d candidates=%+v", res.CorpusHits, res.CommonsHits, res.Candidates)
	}
	if res.RejectedRights != 4 {
		t.Fatalf("rejected rights = %d, want 4 (NC, ND, fair use, missing license)", res.RejectedRights)
	}
	byID := map[string]ImageSearchCandidate{}
	for _, c := range res.Candidates {
		byID[c.CandidateID] = c
	}
	cc := byID[corpusGood.Asset.ID()]
	if cc.Source != "corpus" || !cc.InCorpus || cc.Rights != "cc-by" || cc.License != "CC BY 4.0" ||
		cc.Creator != "Jane" || cc.SourceURL == "" || cc.Alt == "" {
		t.Fatalf("corpus candidate: %+v", cc)
	}
	commons := byID["commons:File:Harbor solar array.jpg"]
	if commons.Source != "commons" || commons.InCorpus || commons.CommonsTitle != "File:Harbor solar array.jpg" ||
		commons.Rights != "cc-by" || !strings.Contains(commons.Creator, "Jane") ||
		commons.License != "CC BY 4.0" || commons.Description == "" || commons.Width != 1200 || commons.Height != 800 {
		t.Fatalf("commons candidate: %+v", commons)
	}
	for id := range byID {
		for _, f := range rejected {
			if strings.Contains(id, f.Title) {
				t.Fatalf("rejected file %s was returned", f.Title)
			}
		}
		if strings.Contains(id, "img-") && id != corpusGood.Asset.ID() {
			t.Fatalf("AI or withdrawn corpus image %s was returned", id)
		}
	}
}

func TestEditorialImageSearchBacksOffAfterWikimediaRefusalAndFallsBack(t *testing.T) { // 3
	f := newEditorialFixture(t)
	corpusGood := registerStoryImage(t, f, 74, commonsRights("Harbor solar array.jpg"))
	ws := newEditorialWMServer(t, []editorialWMFile{goodEditorialWMFile()})
	ws.retry = "120"
	ws.refuse.Store(true)
	f.svc.wikimedia = ws.client()
	req := ImageSearchRequest{OwnerID: "paper-owner", ComputerID: "computer-paper", Query: "Harbor solar array"}
	res, err := f.svc.SearchEditorialImages(context.Background(), req)
	if err != nil {
		t.Fatalf("search during Wikimedia refusal failed: %v", err)
	}
	if len(res.Candidates) != 1 || res.Candidates[0].CandidateID != corpusGood.Asset.ID() || res.CommonsNote == "" {
		t.Fatalf("search result: %+v", res)
	}
	if ws.calls.Load() != 1 {
		t.Fatalf("Wikimedia calls = %d, want 1", ws.calls.Load())
	}
	// The learned pacer makes no request during the provider's wait.
	if _, err := f.svc.SearchEditorialImages(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if ws.calls.Load() != 1 {
		t.Fatalf("a request was made during Wikimedia backoff: calls=%d", ws.calls.Load())
	}
	// An unavailable embedder degrades to lexical corpus search, not a failed search.
	f.emb.Down.Store(true)
	ws.refuse.Store(false)
	res, err = f.svc.SearchEditorialImages(context.Background(), req)
	if err != nil || len(res.Candidates) == 0 || res.Note == "" {
		t.Fatalf("embedder-down search: %+v, %v", res, err)
	}
}

func TestPublicationImageSelectCommonsRevalidatesAndBecomesHero(t *testing.T) { // 4, 5, 6
	f := newEditorialFixture(t)
	ws := newEditorialWMServer(t, []editorialWMFile{goodEditorialWMFile()})
	f.svc.wikimedia = ws.client()
	pub := publishStoryRevision(t, f.svc, "doc-editorial", 1, "Harbor solar array opens", "The harbor solar array began supplying power.", nil)
	res, err := f.svc.SearchEditorialImages(context.Background(), ImageSearchRequest{
		OwnerID: "paper-owner", ComputerID: "computer-paper", Query: "Harbor solar array",
	})
	if err != nil {
		t.Fatal(err)
	}
	var commons ImageSearchCandidate
	for _, c := range res.Candidates {
		if c.Source == "commons" {
			commons = c
		}
	}
	if commons.CandidateID == "" || ws.downloads.Load() != 0 {
		t.Fatalf("search candidate %+v, downloads %d", commons, ws.downloads.Load())
	}

	selected, err := f.svc.SelectPublicationImage(context.Background(), PublicationImageRequest{
		OwnerID: "paper-owner", ComputerID: "computer-paper", DocID: "doc-editorial", Action: "select",
		CandidateID: commons.CandidateID, AltText: "The harbor solar array at dawn", Caption: "The harbor solar array", Label: "File photo",
	})
	if err != nil {
		t.Fatalf("select Commons candidate: %v", err)
	}
	if selected.ImageID == "" || selected.Label != "File photo" || selected.AltText != "The harbor solar array at dawn" ||
		selected.Caption != "The harbor solar array" || selected.Provenance == nil || selected.Provenance.AI ||
		selected.Provenance.Rights != "cc-by" || selected.Provenance.License != "CC BY 4.0" || selected.Provenance.Label != "File photo" ||
		selected.Provenance.Caption != "The harbor solar array" || !strings.Contains(selected.Provenance.Creator, "Jane") ||
		!strings.HasPrefix(selected.Provenance.SourceURL, "https://commons.wikimedia.org/") {
		t.Fatalf("selected result: %+v provenance %+v", selected, selected.Provenance)
	}
	if ws.byTitle.Load() == 0 || ws.downloads.Load() != 1 {
		t.Fatalf("selection revalidation/download: byTitle=%d downloads=%d", ws.byTitle.Load(), ws.downloads.Load())
	}
	var rights string
	var ai bool
	var sourceURL string
	if err := f.store.corpus().QueryRow(`SELECT rights,ai_generated,source_url FROM image_corpus_items WHERE image_id=?`,
		selected.ImageID).Scan(&rights, &ai, &sourceURL); err != nil || ai || rights != "cc-by" || !strings.Contains(sourceURL, "commons.wikimedia.org") {
		t.Fatalf("stored Commons image: rights=%q ai=%v source=%q err=%v", rights, ai, sourceURL, err)
	}
	row, bundle := storyReads(t, f, pub.RoutePath)
	if row.ImageURL == "" || row.ImageURL != bundle.ImageURL || !strings.HasSuffix(row.ImageURL, "/api/platform/images/"+selected.ImageID+"/web") ||
		row.ImageAlt != "The harbor solar array at dawn" || row.ImageProvenance == nil || row.ImageProvenance.Label != "File photo" ||
		row.ImageProvenance.Caption != "The harbor solar array" || row.ImageProvenance.SourceKind != "editorial-choice" {
		t.Fatalf("hero: front=%+v story=%+v", row.ImageFields, bundle.ImageFields)
	}

	// A license change after the search is caught by revalidation on select.
	ws.accumulate(func(file *editorialWMFile) {
		file.License, file.LicenseURL = "CC BY-NC 4.0", "https://creativecommons.org/licenses/by-nc/4.0/"
	})
	v2 := publishStoryRevision(t, f.svc, "doc-editorial", 2, "Harbor solar array opens", "The harbor solar array began supplying power.", nil)
	beforeCalls := ws.byTitle.Load()
	_, err = f.svc.SelectPublicationImage(context.Background(), PublicationImageRequest{
		OwnerID: "paper-owner", ComputerID: "computer-paper", DocID: "doc-editorial", Action: "select",
		CandidateID: commons.CandidateID, AltText: "Replacement",
	})
	if !errors.Is(err, errImageNotEligible) {
		t.Fatalf("non-free revalidation error = %v, want errImageNotEligible", err)
	}
	if ws.byTitle.Load() == beforeCalls {
		t.Fatal("selection did not revalidate the Commons file")
	}
	// The prior selection carried to v2 and was not replaced by the refused pick.
	row, _ = storyReads(t, f, v2.RoutePath)
	if !strings.Contains(row.ImageURL, selected.ImageID) {
		t.Fatalf("v2 hero %q lost carried selection %s", row.ImageURL, selected.ImageID)
	}

	// An AI corpus item is never selectable.
	aiItem := registerStoryImage(t, f, 75, aiRights())
	_, err = f.svc.SelectPublicationImage(context.Background(), PublicationImageRequest{
		OwnerID: "paper-owner", ComputerID: "computer-paper", DocID: "doc-editorial", Action: "select",
		CandidateID: aiItem.Asset.ID(), AltText: "AI illustration",
	})
	if !errors.Is(err, errImageNotEligible) {
		t.Fatalf("AI selection error = %v, want errImageNotEligible", err)
	}
	// An unpublished document is accepted as a durable document-scoped
	// pending choice for that publisher; nothing is attached to a version yet.
	pending, err := f.svc.SelectPublicationImage(context.Background(), PublicationImageRequest{
		OwnerID: "paper-owner", ComputerID: "computer-paper", DocID: "doc-not-published-yet", Action: "select",
		CandidateID: selected.ImageID, AltText: "x",
	})
	if err != nil || !pending.Pending || pending.PublicationVersionID != "" {
		t.Fatalf("unpublished story selection = %+v, %v, want pending choice", pending, err)
	}
	var attached int
	if err := f.store.corpus().QueryRow(`SELECT COUNT(*) FROM image_attachments WHERE subject_kind=? AND subject_id=?`,
		publicationImageSubject, pending.PublicationVersionID).Scan(&attached); err != nil || attached != 0 {
		t.Fatalf("unpublished selection wrote %d publication attachments (%v)", attached, err)
	}
}

func TestPublicationImageRefusalAndFallbackPreservation(t *testing.T) { // 7, 8
	f := newEditorialFixture(t)
	fallback := registerStoryImage(t, f, 76, commonsRights("Harbor fallback.jpg"))
	pub := publishStoryRevision(t, f.svc, "doc-refuse", 1, "Harbor solar array opens", "The harbor solar array began supplying power.", nil)
	forceCandidate(t, f, pub.PublicationVersionID, fallback.Asset.ID())
	row, bundle := storyReads(t, f, pub.RoutePath)
	if !strings.Contains(row.ImageURL, fallback.Asset.ID()) || !strings.Contains(bundle.ImageURL, fallback.Asset.ID()) {
		t.Fatalf("automatic fallback missing before either editorial act: %q %q", row.ImageURL, bundle.ImageURL)
	}
	// Choosing neither preserves the automatic fallback; selecting a corpus
	// image replaces it; refusing clears it and carries the refusal.
	chosen := registerStoryImage(t, f, 77, commonsRights("Harbor chosen.jpg"))
	_, err := f.svc.SelectPublicationImage(context.Background(), PublicationImageRequest{
		OwnerID: "paper-owner", ComputerID: "computer-paper", DocID: "doc-refuse", Action: "select",
		CandidateID: chosen.Asset.ID(), AltText: "The harbor solar array chosen", Caption: "Harbor solar array",
	})
	if err != nil {
		t.Fatal(err)
	}
	row, bundle = storyReads(t, f, pub.RoutePath)
	if !strings.Contains(row.ImageURL, chosen.Asset.ID()) || row.ImageProvenance == nil || row.ImageProvenance.Label != "File photo" {
		t.Fatalf("explicit selection did not become hero: %+v", row.ImageFields)
	}
	refused, err := f.svc.RefuseStoryImage(context.Background(), PublicationImageRequest{
		OwnerID: "paper-owner", ComputerID: "computer-paper", DocID: "doc-refuse", Action: "refuse", Reason: "no candidate honestly fits",
	})
	if err != nil || !refused.Refused {
		t.Fatalf("refuse: %+v, %v", refused, err)
	}
	row, bundle = storyReads(t, f, pub.RoutePath)
	if row.ImageURL != "" || bundle.ImageURL != "" || row.ImageProvenance != nil {
		t.Fatalf("refusal left a hero: front=%+v story=%+v", row.ImageFields, bundle.ImageFields)
	}
	if isRefused, err := f.svc.publicationImageIsRefused(context.Background(), pub.PublicationVersionID); err != nil || !isRefused {
		t.Fatalf("refusal marker missing: %v %v", isRefused, err)
	}
	v2 := publishStoryRevision(t, f.svc, "doc-refuse", 2, "Harbor solar array opens", "The harbor solar array began supplying power.", nil)
	row, _ = storyReads(t, f, v2.RoutePath)
	if row.ImageURL != "" {
		t.Fatalf("refusal did not carry to v2: %q", row.ImageURL)
	}
	// Another story that chose neither still gets the automatic fallback.
	other := registerStoryImage(t, f, 78, commonsRights("Harbor other.jpg"))
	pubOther := publishStoryRevision(t, f.svc, "doc-fallback", 1, "Harbor solar array opens", "The harbor solar array began supplying power.", nil)
	forceCandidate(t, f, pubOther.PublicationVersionID, other.Asset.ID())
	row, _ = storyReads(t, f, pubOther.RoutePath)
	if !strings.Contains(row.ImageURL, other.Asset.ID()) {
		t.Fatalf("fallback stopped working for an unselected story: %q", row.ImageURL)
	}
}

func editorialQueryVector() []float32 {
	v := make([]float32, embedder.Dim)
	v[0] = 1
	return v
}

func editorialImageVector(cos float64) []float32 {
	v := make([]float32, embedder.Dim)
	v[0] = float32(cos)
	v[1] = float32(math.Sqrt(math.Max(0, 1-cos*cos)))
	return v
}

func TestStoryMediaCorpusReuseUsesStoryFloorWithLexicalAnchor(t *testing.T) { // 9
	f := newVecFixture(t)
	if err := f.svc.StartImageCorpus(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	f.emb.Override = func(input string) []float32 {
		switch {
		case strings.Contains(input, "query:"):
			return editorialQueryVector()
		case strings.Contains(strings.ToLower(input), "harbor solar array"):
			return editorialImageVector(0.72)
		case strings.Contains(strings.ToLower(input), "mountain goat"):
			return editorialImageVector(0.72)
		default:
			return editorialImageVector(0.82)
		}
	}
	anchored := registerStoryImage(t, f, 79, commonsRights("Harbor solar array.jpg"))
	loose := registerStoryImage(t, f, 80, commonsRights("Mountain goat.jpg"))
	high := registerStoryImage(t, f, 81, commonsRights("Canal dredged.jpg"))
	ai := registerStoryImage(t, f, 82, aiRights())
	if _, err := f.store.corpus().Exec(`UPDATE image_corpus_items SET alt_text='Mountain goat on a cliff', caption='Mountain goat',
		index_text='Mountain goat on a cliff' WHERE image_id=?`, loose.Asset.ID()); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.corpus().Exec(`UPDATE image_corpus_items SET alt_text='Canal dredged', caption='Canal dredged',
		index_text='Canal dredged' WHERE image_id=?`, high.Asset.ID()); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.corpus().Exec(`UPDATE image_corpus_items SET index_text='Harbor solar array AI' WHERE image_id=?`, ai.Asset.ID()); err != nil {
		t.Fatal(err)
	}
	// Re-index the amended catalog texts under the fake embedder.
	if _, err := f.store.corpus().Exec(`DELETE FROM vec_image_corpus WHERE image_id IN (?,?,?)`, loose.Asset.ID(), high.Asset.ID(), ai.Asset.ID()); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.RunVectorPass(context.Background()); err != nil {
		t.Fatal(err)
	}
	story := storyMediaStory{versionID: "editorial-reuse-v1", title: "Harbor solar array opens",
		dek: "The harbor solar array began supplying power."}
	if err := f.svc.addCorpusStoryMedia(context.Background(), story); err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	rows, err := f.store.corpus().Query(`SELECT image_id FROM story_media_candidates WHERE publication_version_id=?`, story.versionID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		got[id] = true
	}
	if !got[anchored.Asset.ID()] {
		t.Errorf("anchored 0.72 match was not linked: %v", got)
	}
	if !got[high.Asset.ID()] {
		t.Errorf("0.80 match without shared term was not linked: %v", got)
	}
	if got[loose.Asset.ID()] {
		t.Errorf("unrelated 0.72 match was linked: %v", got)
	}
	if got[ai.Asset.ID()] {
		t.Errorf("AI image was linked: %v", got)
	}
}

func TestEditorialImageSearchRouteRefusesUnboundCaller(t *testing.T) { // 10
	f := newVecFixture(t)
	h := NewObjectGraphHandler(nil, nil)
	h.ConfigureReadyList(f.svc)
	mux := http.NewServeMux()
	mux.HandleFunc(ImageSearchPath, h.HandleImageSearch)
	mux.HandleFunc(PublicationImagePath, h.HandlePublicationImage)
	for _, tc := range []struct {
		path, body string
	}{
		{ImageSearchPath, `{"owner_id":"paper-owner","computer_id":"computer-paper","query":"harbor"}`},
		{PublicationImagePath, `{"owner_id":"paper-owner","computer_id":"computer-paper","doc_id":"doc","action":"select","candidate_id":"img-x","alt_text":"x"}`},
	} {
		req := httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(tc.body))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("unbound %s = %d, want 403: %s", tc.path, rec.Code, rec.Body.String())
		}
	}
}

func TestEditorialCommonsIngestNeverStoresGuestTextOrLeaksAcrossOwners(t *testing.T) { // 11 (a)
	f := newEditorialFixture(t)
	ws := newEditorialWMServer(t, []editorialWMFile{goodEditorialWMFile()})
	f.svc.wikimedia = ws.client()
	pub := publishEditorialStory(t, f.svc, editorialTestOwner, editorialTestComputer, "doc-guest-text", 1,
		"Harbor solar array opens", "The harbor solar array began supplying power.")
	const (
		poisonAlt     = "GUEST-ONLY-ALT-5d21"
		poisonCaption = "GUEST-ONLY-CAPTION-5d21"
		poisonLabel   = "Poisoned Label"
	)
	sel, err := f.svc.SelectPublicationImage(context.Background(), PublicationImageRequest{
		OwnerID: editorialTestOwner, ComputerID: editorialTestComputer, DocID: "doc-guest-text", Action: "select",
		CandidateID: "commons:File:Harbor solar array.jpg", AltText: poisonAlt, Caption: poisonCaption, Label: poisonLabel,
	})
	if err != nil {
		t.Fatalf("select Commons candidate: %v", err)
	}
	// The guest story keeps its own editorial copy on its attachment.
	row, _ := storyReads(t, f, pub.RoutePath)
	if row.ImageAlt != poisonAlt || row.ImageProvenance == nil || row.ImageProvenance.Caption != poisonCaption ||
		row.ImageProvenance.Label != poisonLabel {
		t.Fatalf("guest story hero lost its own editorial copy: %+v %+v", row.ImageFields, row.ImageProvenance)
	}
	// The shared corpus row carries only Commons before: no guest text.
	var alt, caption, indexText string
	if err := f.store.corpus().QueryRow(`SELECT alt_text,caption,index_text FROM image_corpus_items WHERE image_id=?`,
		sel.ImageID).Scan(&alt, &caption, &indexText); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{alt, caption, indexText} {
		for _, poison := range []string{"GUEST-ONLY", poisonLabel} {
			if strings.Contains(field, poison) {
				t.Fatalf("shared corpus row contains guest text %q: %q", poison, field)
			}
		}
	}
	if !strings.Contains(strings.ToLower(alt+" "+caption+" "+indexText), "harbor") {
		t.Fatalf("shared corpus row lost Commons metadata: alt=%q caption=%q index=%q", alt, caption, indexText)
	}
	// Another owner's search never sees the guest's text.
	other, err := f.svc.SearchEditorialImages(context.Background(), ImageSearchRequest{
		OwnerID: "other-owner", ComputerID: editorialTestComputer, Query: "Harbor solar array",
	})
	if err != nil {
		t.Fatalf("other owner search: %v", err)
	}
	raw, _ := json.Marshal(other)
	if strings.Contains(string(raw), "GUEST-ONLY") || strings.Contains(string(raw), poisonLabel) {
		t.Fatalf("guest text leaked to another owner's search: %s", raw)
	}
	found := false
	for _, c := range other.Candidates {
		if c.CandidateID == sel.ImageID {
			found = true
		}
	}
	if !found {
		t.Fatalf("other owner's search did not find the shared Commons image: %+v", other)
	}
	// Another owner's fallback hero uses the corpus row's Commons alt, never
	// the first guest's editorial text.
	otherPub := publishEditorialStory(t, f.svc, "other-owner", editorialTestComputer, "doc-other-owner", 1,
		"Another harbor story", "Another harbor story text.")
	forceCandidate(t, f, otherPub.PublicationVersionID, sel.ImageID)
	otherRow, _ := storyReads(t, f, otherPub.RoutePath)
	if otherRow.ImageAlt == "" || strings.Contains(otherRow.ImageAlt, "GUEST-ONLY") ||
		(otherRow.ImageProvenance != nil && (strings.Contains(otherRow.ImageProvenance.Caption, "GUEST-ONLY") ||
			otherRow.ImageProvenance.Label == poisonLabel)) {
		t.Fatalf("another owner's fallback hero leaked guest text: %+v %+v", otherRow.ImageFields, otherRow.ImageProvenance)
	}
}

func TestEditorialSelectionAuthorityBlocksCrossComputerAndCrossOwner(t *testing.T) { // 11 (b)
	f := newEditorialFixture(t)
	f.svc.relationTier = func(computerID string) (bool, error) {
		return computerID == editorialTestComputer || computerID == "computer-other", nil
	}
	img := registerStoryImage(t, f, 300, commonsRights("Harbor auth.jpg"))
	pub := publishEditorialStory(t, f.svc, editorialTestOwner, editorialTestComputer, "doc-bound", 1,
		"Harbor opens", "Harbor opens.")
	ctx := context.Background()
	// Same-owner other computer is refused even when tier allows both: the
	// published version is bound to the publishing computer.
	for _, act := range []string{"select", "refuse"} {
		req := PublicationImageRequest{OwnerID: editorialTestOwner, ComputerID: "computer-other", DocID: "doc-bound", Action: act}
		if act == "select" {
			req.CandidateID, req.AltText = img.Asset.ID(), "x"
			_, err := f.svc.SelectPublicationImage(ctx, req)
			if !errors.Is(err, errStoryImageForbidden) {
				t.Fatalf("cross-computer select error = %v, want forbidden", err)
			}
		} else {
			_, err := f.svc.RefuseStoryImage(ctx, req)
			if !errors.Is(err, errStoryImageForbidden) {
				t.Fatalf("cross-computer refuse error = %v, want forbidden", err)
			}
		}
	}
	// Cross-owner naming the same document id or version id is refused.
	for _, victim := range []struct{ name, doc, version string }{
		{"doc_id", "doc-bound", ""},
		{"publication_version_id", "", pub.PublicationVersionID},
	} {
		for _, act := range []string{"select", "refuse"} {
			req := PublicationImageRequest{OwnerID: "owner-intruder", ComputerID: editorialTestComputer,
				DocID: victim.doc, PublicationVersionID: victim.version, Action: act}
			if act == "select" {
				req.CandidateID, req.AltText = img.Asset.ID(), "x"
				_, err := f.svc.SelectPublicationImage(ctx, req)
				if err == nil || (!errors.Is(err, errStoryImageForbidden) && !errors.Is(err, errStoryImageNotPublished)) {
					t.Fatalf("cross-owner %s select via %s error = %v, want refused", victim.name, act, err)
				}
			} else {
				_, err := f.svc.RefuseStoryImage(ctx, req)
				if err == nil || (!errors.Is(err, errStoryImageForbidden) && !errors.Is(err, errStoryImageNotPublished)) {
					t.Fatalf("cross-owner %s refuse via %s error = %v, want refused", victim.name, act, err)
				}
			}
		}
	}
	// A non-platform computer is refused the search and publication routes.
	f.svc.relationTier = func(string) (bool, error) { return false, nil }
	if _, err := f.svc.SearchEditorialImages(ctx, ImageSearchRequest{
		OwnerID: editorialTestOwner, ComputerID: "computer-personal", Query: "Harbor",
	}); !errors.Is(err, errStoryImageForbidden) {
		t.Fatalf("non-platform search error = %v, want forbidden", err)
	}
	if _, err := f.svc.SelectPublicationImage(ctx, PublicationImageRequest{
		OwnerID: editorialTestOwner, ComputerID: "computer-personal", DocID: "doc-bound", Action: "select",
		CandidateID: img.Asset.ID(), AltText: "x",
	}); !errors.Is(err, errStoryImageForbidden) {
		t.Fatalf("non-platform select error = %v, want forbidden", err)
	}
	// The owner's own story still had no attachment from any refused call.
	row, _ := storyReads(t, f, pub.RoutePath)
	if row.ImageURL != "" {
		t.Fatalf("refused call attached an image: %q", row.ImageURL)
	}
}

func TestEditorialCommonsRejectsAIOnSearchAndRevalidation(t *testing.T) { // 12
	f := newEditorialFixture(t)
	good := goodEditorialWMFile()
	revalidate := editorialWMFile{Title: "Harbor revalidate.jpg", MIME: "image/jpeg", License: "CC BY 4.0",
		LicenseURL: "https://creativecommons.org/licenses/by/4.0/", Artist: "Jane", Description: "Harbor solar array at dawn",
		Width: 1200, Height: 800}
	aiFiles := []editorialWMFile{
		{Title: "Harbor PD-AI.jpg", MIME: "image/jpeg", License: "PD-AI", Artist: "Jane", Description: "Harbor solar array", Width: 1200, Height: 800},
		{Title: "Harbor Category AI.jpg", MIME: "image/jpeg", License: "CC BY 4.0", LicenseURL: "https://creativecommons.org/licenses/by/4.0/",
			Artist: "Jane", Description: "Harbor solar array", Extra: map[string]string{"Categories": "AI-generated images"}, Width: 1200, Height: 800},
		{Title: "Harbor Midjourney.jpg", MIME: "image/jpeg", License: "CC BY 4.0", LicenseURL: "https://creativecommons.org/licenses/by/4.0/",
			Artist: "Jane", Description: "Harbor solar array generated with Midjourney", Width: 1200, Height: 800},
		{Title: "Harbor Stable Diffusion.jpg", MIME: "image/jpeg", License: "CC0", Artist: "Jane",
			Description: "Harbor solar array", Extra: map[string]string{"UsageTerms": "Created with Stable Diffusion"}, Width: 1200, Height: 800},
	}
	ws := newEditorialWMServer(t, append([]editorialWMFile{good, revalidate}, aiFiles...))
	f.svc.wikimedia = ws.client()
	res, err := f.svc.SearchEditorialImages(context.Background(), ImageSearchRequest{
		OwnerID: editorialTestOwner, ComputerID: editorialTestComputer, Query: "Harbor solar array", Limit: 12,
	})
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if res.CommonsHits != 2 || res.RejectedRights != len(aiFiles) {
		t.Fatalf("commons_hits=%d rejected_rights=%d, want 2 and %d", res.CommonsHits, res.RejectedRights, len(aiFiles))
	}
	got := map[string]bool{}
	for _, c := range res.Candidates {
		got[c.CandidateID] = true
	}
	for _, f := range aiFiles {
		if got["commons:File:"+f.Title] {
			t.Fatalf("AI-marked Commons file %s passed search", f.Title)
		}
	}
	if !got["commons:File:"+revalidate.Title] || !got["commons:File:"+good.Title] {
		t.Fatalf("eligible Commons files missing from search: %+v", res.Candidates)
	}
	// Revalidation after a later AI tag is refused on selection too.
	ws.accumulate(func(file *editorialWMFile) {
		if file.Title == revalidate.Title {
			file.Extra = map[string]string{"Categories": "AI-generated images"}
		}
	})
	_, err = f.svc.SelectPublicationImage(context.Background(), PublicationImageRequest{
		OwnerID: editorialTestOwner, ComputerID: editorialTestComputer, DocID: "doc-ai-revalidate", Action: "select",
		CandidateID: "commons:File:" + revalidate.Title, AltText: "Harbor solar array",
	})
	if !errors.Is(err, errImageNotEligible) {
		t.Fatalf("AI-marked revalidation error = %v, want errImageNotEligible", err)
	}
	// A PD-AI file is also refused directly on selection revalidation.
	_, err = f.svc.SelectPublicationImage(context.Background(), PublicationImageRequest{
		OwnerID: editorialTestOwner, ComputerID: editorialTestComputer, DocID: "doc-ai-pd", Action: "select",
		CandidateID: "commons:File:Harbor PD-AI.jpg", AltText: "Harbor solar array",
	})
	if !errors.Is(err, errImageNotEligible) {
		t.Fatalf("PD-AI selection revalidation error = %v, want errImageNotEligible", err)
	}
}

func TestEditorialImageSearchKeepsCommonsHitsAlongsideDeepCorpus(t *testing.T) { // 13
	f := newEditorialFixture(t)
	for i := 0; i < 12; i++ {
		registerStoryImage(t, f, 600+i, commonsRights(fmt.Sprintf("Harbor solar array %d.jpg", i)))
	}
	files := make([]editorialWMFile, 0, 4)
	for i := 0; i < 4; i++ {
		file := goodEditorialWMFile()
		file.Title = fmt.Sprintf("Harbor solar array fresh %d.jpg", i)
		files = append(files, file)
	}
	ws := newEditorialWMServer(t, files)
	f.svc.wikimedia = ws.client()
	res, err := f.svc.SearchEditorialImages(context.Background(), ImageSearchRequest{
		OwnerID: editorialTestOwner, ComputerID: editorialTestComputer, Query: "Harbor solar array", Limit: 8,
	})
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if res.CorpusHits < 12 || res.CommonsHits != 4 || len(res.Candidates) != 8 {
		t.Fatalf("corpus_hits=%d commons_hits=%d returned=%d, want >=12, 4, 8",
			res.CorpusHits, res.CommonsHits, len(res.Candidates))
	}
	commons, corpus := 0, 0
	for _, c := range res.Candidates {
		switch c.Source {
		case "commons":
			commons++
		case "corpus":
			corpus++
		}
	}
	if commons < 4 || corpus < 4 {
		t.Fatalf("returned slots corpus=%d commons=%d, want at least half each: %+v", corpus, commons, res.Candidates)
	}
}

func TestEditorialSelectionBeforeFirstPublicationTravelsToFirstHero(t *testing.T) { // 14 (1)
	f := newEditorialFixture(t)
	chosen := registerStoryImage(t, f, 401, commonsRights("Harbor chosen first.jpg"))
	ctx := context.Background()
	sel, err := f.svc.SelectPublicationImage(ctx, PublicationImageRequest{
		OwnerID: editorialTestOwner, ComputerID: editorialTestComputer, DocID: "doc-first-pub", Action: "select",
		CandidateID: chosen.Asset.ID(), AltText: "Chosen alt first", Caption: "Chosen caption first", Label: "First pick",
	})
	if err != nil || !sel.Pending || sel.PublicationVersionID != "" {
		t.Fatalf("pre-publication selection = %+v, %v", sel, err)
	}
	pub := publishEditorialStory(t, f.svc, editorialTestOwner, editorialTestComputer, "doc-first-pub", 1,
		"Harbor first", "Harbor first content.")
	row, bundle := storyReads(t, f, pub.RoutePath)
	if !strings.Contains(row.ImageURL, chosen.Asset.ID()) || !strings.Contains(bundle.ImageURL, chosen.Asset.ID()) ||
		row.ImageAlt != "Chosen alt first" || row.ImageProvenance == nil || row.ImageProvenance.Caption != "Chosen caption first" ||
		row.ImageProvenance.Label != "First pick" {
		t.Fatalf("first-published hero did not apply pre-publication choice: front=%+v prov=%+v bundle=%q",
			row.ImageFields, row.ImageProvenance, bundle.ImageURL)
	}
}

func TestEditorialRefusalBeforeFirstPublicationBlocksFallbackHero(t *testing.T) { // 14 (2)
	f := newEditorialFixture(t)
	ctx := context.Background()
	refused, err := f.svc.RefuseStoryImage(ctx, PublicationImageRequest{
		OwnerID: editorialTestOwner, ComputerID: editorialTestComputer, DocID: "doc-first-refuse", Action: "refuse",
		Reason: "no honest photo fits",
	})
	if err != nil || !refused.Pending || !refused.Refused {
		t.Fatalf("pre-publication refusal = %+v, %v", refused, err)
	}
	pub := publishEditorialStory(t, f.svc, editorialTestOwner, editorialTestComputer, "doc-first-refuse", 1,
		"Harbor first refused", "Harbor first refused content.")
	fallback := registerStoryImage(t, f, 402, commonsRights("Harbor fallback first.jpg"))
	forceCandidate(t, f, pub.PublicationVersionID, fallback.Asset.ID())
	row, bundle := storyReads(t, f, pub.RoutePath)
	if row.ImageURL != "" || bundle.ImageURL != "" {
		t.Fatalf("pre-publication refusal left a fallback hero: front=%q bundle=%q", row.ImageURL, bundle.ImageURL)
	}
	if isRefused, err := f.svc.publicationImageIsRefused(ctx, pub.PublicationVersionID); err != nil || !isRefused {
		t.Fatalf("refusal marker missing on first version: %v %v", isRefused, err)
	}
}

func TestEditorialSelectionAndRefusalSurviveInFlightPublish(t *testing.T) { // 14 (3)
	f := newEditorialFixture(t)
	ctx := context.Background()
	for i := 0; i < 8; i++ {
		doc := fmt.Sprintf("doc-race-editorial-%d", i)
		img := registerStoryImage(t, f, 500+i, commonsRights(fmt.Sprintf("Harbor race %d.jpg", i)))
		publishEditorialStory(t, f.svc, editorialTestOwner, editorialTestComputer, doc, 1,
			"Race story", "Harbor race story.")
		refuse := i%2 == 1
		var wg sync.WaitGroup
		var pubResp *PublishTextureResponse
		var pubErr, editErr error
		var editRes PublicationImageResult
		wg.Add(2)
		go func() {
			defer wg.Done()
			pubResp, pubErr = f.svc.PublishTexture(ctx, PublishTextureRequest{
				OwnerID: editorialTestOwner, ComputerID: editorialTestComputer, SourceDocID: doc,
				SourceRevisionID: fmt.Sprintf("%s-rev-2", doc), RevisionNumber: 2,
				Title: "Race story updated", Content: "Harbor race story updated.",
				RequestedBy: editorialTestOwner, PublishMode: PublishModeAuto,
			})
		}()
		go func() {
			defer wg.Done()
			if refuse {
				editRes, editErr = f.svc.RefuseStoryImage(ctx, PublicationImageRequest{
					OwnerID: editorialTestOwner, ComputerID: editorialTestComputer, DocID: doc, Action: "refuse",
					Reason: "no honest race photo",
				})
			} else {
				editRes, editErr = f.svc.SelectPublicationImage(ctx, PublicationImageRequest{
					OwnerID: editorialTestOwner, ComputerID: editorialTestComputer, DocID: doc, Action: "select",
					CandidateID: img.Asset.ID(), AltText: "Race alt", Caption: "Race caption", Label: "Race label",
				})
			}
		}()
		wg.Wait()
		if pubErr != nil || editErr != nil || pubResp == nil || editRes.Action == "" {
			t.Fatalf("iteration %d: publish err=%v response=%+v; edit err=%v result=%+v", i, pubErr, pubResp, editErr, editRes)
		}
		row, _ := storyReads(t, f, pubResp.RoutePath)
		if refuse {
			if row.ImageURL != "" {
				t.Fatalf("iteration %d: in-flight refusal lost, hero=%q", i, row.ImageURL)
			}
			if isRefused, err := f.svc.publicationImageIsRefused(ctx, pubResp.PublicationVersionID); err != nil || !isRefused {
				t.Fatalf("iteration %d: refusal marker missing: %v %v", i, isRefused, err)
			}
			continue
		}
		if !strings.Contains(row.ImageURL, img.Asset.ID()) || row.ImageAlt != "Race alt" ||
			row.ImageProvenance == nil || row.ImageProvenance.Label != "Race label" {
			t.Fatalf("iteration %d: in-flight selection lost: hero=%+v prov=%+v", i, row.ImageFields, row.ImageProvenance)
		}
	}
}

func TestEditorialSearchTermsExcludeGenericNewsWords(t *testing.T) { // 15
	if got := editorialSearchTerms("New report says city officials plan talks after government year news today two three five"); len(got) != 0 {
		t.Fatalf("generic news words remained as editorial search terms: %v", got)
	}
	got := editorialSearchTerms("New report says city officials plan talks Harbor solar array")
	if len(got) != 3 || got[0] != "harbor" || got[1] != "solar" || got[2] != "array" {
		t.Fatalf("distinctive editorial terms = %v, want [harbor solar array]", got)
	}
}

func TestEditorialImageRoutesRejectMalformedAndOversizedBodies(t *testing.T) { // 10, 11 (c)
	f := newEditorialFixture(t)
	h := NewObjectGraphHandler(nil, nil)
	h.ConfigureReadyList(f.svc)
	mux := http.NewServeMux()
	mux.HandleFunc(ImageSearchPath, h.HandleImageSearch)
	mux.HandleFunc(PublicationImagePath, h.HandlePublicationImage)
	call := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.RemoteAddr = "127.0.0.1:12345"
		req.Header.Set("X-Internal-Caller", "true")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}
	for _, tc := range []struct {
		name, method, path, body string
		want                     int
	}{
		{"method", http.MethodGet, ImageSearchPath, "", http.StatusMethodNotAllowed},
		{"empty", http.MethodPost, ImageSearchPath, "", http.StatusBadRequest},
		{"malformed JSON", http.MethodPost, ImageSearchPath, `{"owner_id":`, http.StatusBadRequest},
		{"unknown field", http.MethodPost, ImageSearchPath, `{"owner_id":"paper-owner","computer_id":"computer-paper","query":"harbor","bogus":1}`, http.StatusBadRequest},
		{"trailing JSON", http.MethodPost, ImageSearchPath, `{"owner_id":"paper-owner","computer_id":"computer-paper","query":"harbor"}{"x":1}`, http.StatusBadRequest},
		{"oversized body", http.MethodPost, ImageSearchPath, `{"owner_id":"paper-owner","computer_id":"computer-paper","query":"` + strings.Repeat("a", 70000) + `"}`, http.StatusRequestEntityTooLarge},
		{"query too long", http.MethodPost, ImageSearchPath, `{"owner_id":"paper-owner","computer_id":"computer-paper","query":"` + strings.Repeat("a", 2049) + `"}`, http.StatusBadRequest},
		{"limit over max", http.MethodPost, ImageSearchPath, `{"owner_id":"paper-owner","computer_id":"computer-paper","query":"harbor","limit":13}`, http.StatusBadRequest},
		{"missing owner", http.MethodPost, ImageSearchPath, `{"computer_id":"computer-paper","query":"harbor"}`, http.StatusBadRequest},
		{"select missing candidate", http.MethodPost, PublicationImagePath, `{"owner_id":"paper-owner","computer_id":"computer-paper","doc_id":"doc","action":"select"}`, http.StatusBadRequest},
		{"select unknown action", http.MethodPost, PublicationImagePath, `{"owner_id":"paper-owner","computer_id":"computer-paper","doc_id":"doc","action":"delete","candidate_id":"img-x"}`, http.StatusBadRequest},
		{"select alt too long", http.MethodPost, PublicationImagePath, `{"owner_id":"paper-owner","computer_id":"computer-paper","doc_id":"doc","action":"select","candidate_id":"img-x","alt_text":"` + strings.Repeat("a", 1001) + `"}`, http.StatusBadRequest},
		{"refuse reason too long", http.MethodPost, PublicationImagePath, `{"owner_id":"paper-owner","computer_id":"computer-paper","doc_id":"doc","action":"refuse","reason":"` + strings.Repeat("a", 1001) + `"}`, http.StatusBadRequest},
		{"select control char", http.MethodPost, PublicationImagePath, `{"owner_id":"paper-owner","computer_id":"computer-paper","doc_id":"bad\u0000id","action":"select","candidate_id":"img-x","alt_text":"x"}`, http.StatusBadRequest},
		{"publication unknown field", http.MethodPost, PublicationImagePath, `{"owner_id":"paper-owner","computer_id":"computer-paper","doc_id":"doc","action":"select","candidate_id":"img-x","extra":true}`, http.StatusBadRequest},
	} {
		rec := call(tc.method, tc.path, tc.body)
		if rec.Code != tc.want {
			t.Errorf("%s: status = %d, want %d: %s", tc.name, rec.Code, tc.want, rec.Body.String())
		}
	}
}

func TestEditorialSelectionUpdatesSupersedeOlderChoiceOnLaterVersions(t *testing.T) { // 14
	f := newEditorialFixture(t)
	ctx := context.Background()
	first := registerStoryImage(t, f, 701, commonsRights("Harbor version first.jpg"))
	second := registerStoryImage(t, f, 702, commonsRights("Harbor version second.jpg"))
	third := registerStoryImage(t, f, 703, commonsRights("Harbor version third.jpg"))
	pub := publishEditorialStory(t, f.svc, editorialTestOwner, editorialTestComputer, "doc-editorial-versions", 1,
		"Harbor version story", "Harbor version story content.")
	// Choose a different image on v1; v2 carries/applies the latest choice.
	if _, err := f.svc.SelectPublicationImage(ctx, PublicationImageRequest{
		OwnerID: editorialTestOwner, ComputerID: editorialTestComputer, DocID: "doc-editorial-versions", Action: "select",
		CandidateID: first.Asset.ID(), AltText: "First alt", Caption: "First caption", Label: "First label",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.SelectPublicationImage(ctx, PublicationImageRequest{
		OwnerID: editorialTestOwner, ComputerID: editorialTestComputer, DocID: "doc-editorial-versions", Action: "select",
		CandidateID: second.Asset.ID(), AltText: "Second alt", Caption: "Second caption", Label: "Second label",
	}); err != nil {
		t.Fatal(err)
	}
	row, _ := storyReads(t, f, pub.RoutePath)
	if !strings.Contains(row.ImageURL, second.Asset.ID()) || row.ImageAlt != "Second alt" {
		t.Fatalf("v1 did not supersede older choice: %+v", row.ImageFields)
	}
	v2 := publishEditorialStory(t, f.svc, editorialTestOwner, editorialTestComputer, "doc-editorial-versions", 2,
		"Harbor version story update", "Harbor version story v2 content.")
	row, _ = storyReads(t, f, v2.RoutePath)
	if !strings.Contains(row.ImageURL, second.Asset.ID()) || row.ImageAlt != "Second alt" ||
		row.ImageProvenance == nil || row.ImageProvenance.Label != "Second label" {
		t.Fatalf("v2 did not apply latest selected choice: %+v %+v", row.ImageFields, row.ImageProvenance)
	}
	// Refusing on v2 clears v2 and applies to v3 (no fallback hero).
	if _, err := f.svc.RefuseStoryImage(ctx, PublicationImageRequest{
		OwnerID: editorialTestOwner, ComputerID: editorialTestComputer, DocID: "doc-editorial-versions", Action: "refuse",
		Reason: "later refusal",
	}); err != nil {
		t.Fatal(err)
	}
	v3 := publishEditorialStory(t, f.svc, editorialTestOwner, editorialTestComputer, "doc-editorial-versions", 3,
		"Harbor version story v3", "Harbor version story v3 content.")
	forceCandidate(t, f, v3.PublicationVersionID, third.Asset.ID())
	row, _ = storyReads(t, f, v3.RoutePath)
	if row.ImageURL != "" {
		t.Fatalf("v3 ignored later refusal: %q", row.ImageURL)
	}
	// Selecting again on v3 supersedes the refusal and applies to v4.
	if _, err := f.svc.SelectPublicationImage(ctx, PublicationImageRequest{
		OwnerID: editorialTestOwner, ComputerID: editorialTestComputer, DocID: "doc-editorial-versions", Action: "select",
		CandidateID: third.Asset.ID(), AltText: "Third alt", Caption: "Third caption", Label: "Third label",
	}); err != nil {
		t.Fatal(err)
	}
	v4 := publishEditorialStory(t, f.svc, editorialTestOwner, editorialTestComputer, "doc-editorial-versions", 4,
		"Harbor version story v4", "Harbor version story v4 content.")
	row, _ = storyReads(t, f, v4.RoutePath)
	if !strings.Contains(row.ImageURL, third.Asset.ID()) || row.ImageAlt != "Third alt" ||
		row.ImageProvenance == nil || row.ImageProvenance.Label != "Third label" {
		t.Fatalf("v4 did not supersede refusal with later selection: %+v %+v", row.ImageFields, row.ImageProvenance)
	}
}

func TestHandleImageViewAuthTierAndInputBounds(t *testing.T) {
	f := newEditorialFixture(t)
	ws := newEditorialWMServer(t, []editorialWMFile{goodEditorialWMFile()})
	f.svc.wikimedia = ws.client()
	corpusGood := registerStoryImage(t, f, 811, commonsRights("Harbor view.jpg"))

	h := NewObjectGraphHandler(nil, nil)
	h.ConfigureReadyList(f.svc)
	mux := http.NewServeMux()
	mux.HandleFunc(ImageViewPath, h.HandleImageView)

	call := func(method, body string, internal bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, ImageViewPath, strings.NewReader(body))
		if internal {
			req.RemoteAddr = "127.0.0.1:12345"
			req.Header.Set("X-Internal-Caller", "true")
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}

	for _, tc := range []struct {
		name     string
		method   string
		body     string
		internal bool
		want     int
	}{
		{"get refused", http.MethodGet, "", true, http.StatusMethodNotAllowed},
		{"unbound caller", http.MethodPost, `{"owner_id":"paper-owner","computer_id":"computer-paper","candidate_ids":["` + corpusGood.Asset.ID() + `"]}`, false, http.StatusForbidden},
		{"unknown field", http.MethodPost, `{"owner_id":"paper-owner","computer_id":"computer-paper","candidate_ids":["` + corpusGood.Asset.ID() + `"],"extra":true}`, true, http.StatusBadRequest},
		{"oversized body", http.MethodPost, `{"owner_id":"paper-owner","computer_id":"computer-paper","candidate_ids":["` + strings.Repeat("a", 70000) + `"]}`, true, http.StatusRequestEntityTooLarge},
		{"missing owner", http.MethodPost, `{"computer_id":"computer-paper","candidate_ids":["` + corpusGood.Asset.ID() + `"]}`, true, http.StatusBadRequest},
		{"missing computer", http.MethodPost, `{"owner_id":"paper-owner","candidate_ids":["` + corpusGood.Asset.ID() + `"]}`, true, http.StatusBadRequest},
		{"empty candidates", http.MethodPost, `{"owner_id":"paper-owner","computer_id":"computer-paper","candidate_ids":[]}`, true, http.StatusBadRequest},
		{"seven candidates", http.MethodPost, `{"owner_id":"paper-owner","computer_id":"computer-paper","candidate_ids":["img-1","img-2","img-3","img-4","img-5","img-6","img-7"]}`, true, http.StatusBadRequest},
		{"non-platform computer tier", http.MethodPost, `{"owner_id":"paper-owner","computer_id":"computer-other","candidate_ids":["commons:File:Harbor solar array.jpg"]}`, true, http.StatusForbidden},
		{"bound platform caller", http.MethodPost, `{"owner_id":"paper-owner","computer_id":"computer-paper","candidate_ids":["` + corpusGood.Asset.ID() + `"]}`, true, http.StatusOK},
	} {
		rec := call(tc.method, tc.body, tc.internal)
		if rec.Code != tc.want {
			t.Errorf("%s: status = %d, want %d: %s", tc.name, rec.Code, tc.want, rec.Body.String())
		}
	}
	if ws.calls.Load() != 0 || ws.downloads.Load() != 0 {
		t.Fatalf("non-platform or rejected requests reached Wikimedia: calls=%d downloads=%d", ws.calls.Load(), ws.downloads.Load())
	}
}

func TestViewEditorialImagesCorpusCommonsEligibilityDedupeAndCaps(t *testing.T) {
	f := newEditorialFixture(t)
	ctx := context.Background()
	good := goodEditorialWMFile()
	badNC := editorialWMFile{Title: "Harbor NC.jpg", MIME: "image/jpeg", License: "CC BY-NC 4.0", LicenseURL: "https://creativecommons.org/licenses/by-nc/4.0/", Artist: "Jane", Description: "Harbor solar array", Width: 1200, Height: 800}
	ws := newEditorialWMServer(t, []editorialWMFile{good, badNC})
	f.svc.wikimedia = ws.client()

	// Corpus image with distinct bytes from Wikimedia JPEG.
	corpusGood := registerStoryImage(t, f, 821, commonsRights("Harbor corpus.jpg"))
	aiImg := registerStoryImage(t, f, 822, aiRights())
	withdrawn := registerStoryImage(t, f, 823, commonsRights("Harbor withdrawn.jpg"))
	if _, err := f.store.corpus().Exec(`UPDATE image_corpus_items SET tombstone=TRUE WHERE image_id=?`, withdrawn.Asset.ID()); err != nil {
		t.Fatal(err)
	}

	// Eligible corpus + Commons return valid base64 matching CAS web variant and
	// register the Commons file into image_corpus_items.
	res, err := f.svc.ViewEditorialImages(ctx, ImageViewRequest{
		OwnerID: editorialTestOwner, ComputerID: editorialTestComputer,
		CandidateIDs: []string{
			corpusGood.Asset.ID(),
			"commons:File:Harbor solar array.jpg",
			aiImg.Asset.ID(),
			withdrawn.Asset.ID(),
			"commons:File:Harbor NC.jpg",
			"https://example.com/nope.jpg",
		},
	})
	if err != nil {
		t.Fatalf("ViewEditorialImages: %v", err)
	}
	if len(res.Items) != 2 {
		t.Fatalf("items = %d, want 2 (corpus + commons); errors=%+v", len(res.Items), res.Errors)
	}
	if len(res.Errors) != 4 {
		t.Fatalf("errors = %d, want 4 (AI, withdrawn, NC, invalid prefix); errors=%+v", len(res.Errors), res.Errors)
	}
	for _, item := range res.Items {
		decoded, err := base64.StdEncoding.DecodeString(item.DataBase64)
		if err != nil {
			t.Fatalf("%s: invalid base64: %v", item.CandidateID, err)
		}
		stored, err := f.svc.readCorpusImage(ctx, item.CorpusImageID)
		if err != nil {
			t.Fatalf("%s: corpus row missing for %s: %v", item.CandidateID, item.CorpusImageID, err)
		}
		v := stored.Asset.Variants["web"]
		casBytes, casMIME, err := f.svc.imageCAS().Get("artifact:sha256:" + v.Digest)
		if err != nil || !bytes.Equal(decoded, casBytes) || item.MIMEType != casMIME {
			t.Fatalf("%s: returned bytes/mime mismatch CAS (mime=%s casMIME=%s err=%v)", item.CandidateID, item.MIMEType, casMIME, err)
		}
		if item.Width != v.Width || item.Height != v.Height || item.Rights != "cc-by" || item.License == "" || item.Attribution == "" {
			t.Fatalf("%s: incomplete metadata: %+v", item.CandidateID, item)
		}
	}

	// Alias deduplication: passing both the registered img-<sha> and its
	// commons:File:... title returns only one item with zero duplicate bytes.
	commonsCorpusID := res.Items[1].CorpusImageID
	aliasRes, err := f.svc.ViewEditorialImages(ctx, ImageViewRequest{
		OwnerID: editorialTestOwner, ComputerID: editorialTestComputer,
		CandidateIDs: []string{commonsCorpusID, "commons:File:Harbor solar array.jpg", "commons:Harbor solar array.jpg"},
	})
	if err != nil {
		t.Fatalf("ViewEditorialImages alias dedupe: %v", err)
	}
	if len(aliasRes.Items) != 1 || len(aliasRes.Errors) != 0 {
		t.Fatalf("alias dedupe got %d items and %d errors, want 1 item and 0 errors: %+v", len(aliasRes.Items), len(aliasRes.Errors), aliasRes.Errors)
	}
}

func TestViewEditorialImagesWikimediaBackoffDegradesPerCandidate(t *testing.T) {
	f := newEditorialFixture(t)
	ws := newEditorialWMServer(t, []editorialWMFile{goodEditorialWMFile()})
	ws.retry = "120"
	ws.refuse.Store(true)
	f.svc.wikimedia = ws.client()
	corpusGood := registerStoryImage(t, f, 831, commonsRights("Harbor backoff.jpg"))

	h := NewObjectGraphHandler(nil, nil)
	h.ConfigureReadyList(f.svc)
	mux := http.NewServeMux()
	mux.HandleFunc(ImageViewPath, h.HandleImageView)

	body := `{"owner_id":"paper-owner","computer_id":"computer-paper","candidate_ids":["` + corpusGood.Asset.ID() + `","commons:File:Harbor solar array.jpg"]}`
	post := func() *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, ImageViewPath, strings.NewReader(body))
		req.RemoteAddr = "127.0.0.1:12345"
		req.Header.Set("X-Internal-Caller", "true")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}
	rec := post()
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 with per-candidate backoff error: %s", rec.Code, rec.Body.String())
	}
	var res ImageViewResult
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if len(res.Items) != 1 || res.Items[0].CorpusImageID != corpusGood.Asset.ID() {
		t.Fatalf("items = %+v, want corpusGood only", res.Items)
	}
	if len(res.Errors) != 1 || !strings.Contains(res.Errors[0].Error, "back off") {
		t.Fatalf("errors = %+v, want Wikimedia backoff error", res.Errors)
	}
	if ws.calls.Load() != 1 {
		t.Fatalf("Wikimedia calls = %d, want 1", ws.calls.Load())
	}
	// Learned backoff prevents a second HTTP call on retry.
	rec2 := post()
	if rec2.Code != http.StatusOK || ws.calls.Load() != 1 {
		t.Fatalf("retry bypassed learned backoff: status=%d calls=%d", rec2.Code, ws.calls.Load())
	}
}
