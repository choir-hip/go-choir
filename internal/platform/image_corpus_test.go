package platform

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/embedder"
	"github.com/yusefmosiah/go-choir/internal/hostauth"
	"github.com/yusefmosiah/go-choir/internal/imagecorpus"
	"github.com/yusefmosiah/go-choir/internal/provider"
	"github.com/yusefmosiah/go-choir/internal/server"
)

func TestImageCorpusLifecycle(t *testing.T) {
	ctx := context.Background()
	f := newVecFixture(t)
	data := corpusTestPNG(t)
	var calls atomic.Int32
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != provider.HostImageGenerationPath || r.Header.Get("X-Choir-Host-Caller") != provider.ImageCorpusCaller {
			t.Error("wrong gateway route or caller")
		}
		_ = json.NewEncoder(w).Encode(provider.ImageGenResult{Data: data, MediaType: "image/png", Provider: "openrouter", Model: "test"})
	}))
	t.Cleanup(gateway.Close)
	if err := f.svc.StartImageCorpus(t.Context(), gateway.URL); err != nil {
		t.Fatal(err)
	}
	request := ImageSubject{Kind: publicationImageSubject, ID: "first", Title: "Harbor solar array"}
	first, err := f.svc.EnsureImage(ctx, request)
	if err != nil || first.ImageProvenance == nil || !first.ImageProvenance.AI || first.ImageProvenance.SourceKind != "generated" {
		t.Fatalf("generated: %+v, %v", first, err)
	}
	for _, id := range []string{"second", "third"} {
		request.ID = id
		got, err := f.svc.EnsureImage(ctx, request)
		if err != nil || got.ImageURL != first.ImageURL || got.ImageProvenance.SourceKind != "corpus-reuse" {
			t.Fatalf("reuse %s: %+v, %v", id, got, err)
		}
	}
	// Re-reading the original AI attachment subject on publication_version is
	// suppressed (owner ruling, 2026-12-21).
	if got, err := f.svc.EnsureImage(ctx, ImageSubject{Kind: publicationImageSubject, ID: "first", Title: request.Title}); err != nil || got.ImageURL != "" {
		t.Fatalf("AI attachment subject surfaced: %+v, %v", got, err)
	}
	for i := 0; i < 2; i++ {
		duplicate, err := f.svc.registerCorpusImage(ctx, ImageRegistration{
			Rights: imagecorpus.Rights{Kind: "cc0", Attribution: "Test fixture"},
			Data:   data, Title: request.Title,
		})
		if err != nil || duplicate.Asset.ID() != first.ImageProvenance.ImageID ||
			duplicate.Rights.Kind != "generated" {
			t.Fatalf("dedup replaced canonical rights: %+v %v", duplicate, err)
		}
	}
	var corpusRows int
	if err := f.store.corpus().QueryRowContext(ctx, `SELECT count(*) FROM image_corpus_items`).Scan(&corpusRows); err != nil || corpusRows != 1 {
		t.Fatalf("dedup row count: %d, %v", corpusRows, err)
	}
	pub1 := publishStoryRevision(t, f.svc, "harbor-image-corpus", 1, request.Title, "Harbor solar array.", nil)
	// Publishing a story must not generate AI artwork or auto-attach any.
	if got := calls.Load(); got != 1 {
		t.Fatalf("publishing triggered AI image generation: gateway calls = %d, want 1", got)
	}
	if status, exists, err := f.svc.publicationImageAttachmentStatus(ctx, pub1.PublicationVersionID); err != nil || exists {
		t.Fatalf("publishing auto-attached artwork: status=%q exists=%v err=%v", status, exists, err)
	}
	// An existing AI attachment on a publication_version stays stored but is
	// hidden from public reads (bundle, front page, HTML export).
	firstItem, err := f.svc.readCorpusImage(ctx, first.ImageProvenance.ImageID)
	if err != nil {
		t.Fatal(err)
	}
	aiProv := firstItem.provenance("generated", nil)
	if _, err := f.store.corpus().ExecContext(ctx, `INSERT INTO image_attachments
		(subject_kind,subject_id,image_id,variant,alt_text,provenance_json,status) VALUES (?,?,?,?,?,?,'ready')`,
		publicationImageSubject, pub1.PublicationVersionID, first.ImageProvenance.ImageID, "web", "AI illustration", mustJSON(aiProv)); err != nil {
		t.Fatal(err)
	}
	bundle, err := f.svc.GetPublicationBundleByRoute(ctx, pub1.RoutePath)
	if err != nil {
		t.Fatal(err)
	}
	if bundle.ImageURL != "" || bundle.ImageProvenance != nil {
		t.Fatalf("AI image leaked into bundle: %+v", bundle.ImageFields)
	}
	page, err := f.svc.ListFrontStories(ctx, 0, "")
	if err != nil || len(page.Stories) != 1 || page.Stories[0].ImageURL != "" {
		t.Fatalf("front leaked AI image: %+v, %v", page, err)
	}
	export, err := f.svc.ExportPublicationByRoute(ctx, pub1.RoutePath, "html")
	if err != nil || strings.Contains(export.Content, first.ImageURL) {
		t.Fatalf("published HTML export leaked AI artwork: %v", err)
	}
	// Researched rights-permitted images remain visible once attached, and are
	// overlaid on the bundle, front page and HTML export.
	real, err := f.svc.registerCorpusImage(ctx, ImageRegistration{
		Rights: imagecorpus.Rights{Kind: "cc0", Attribution: "Test photo"},
		Data:   corpusTestPNGSeed(t, 47), Title: request.Title,
	})
	if err != nil {
		t.Fatal(err)
	}
	realProv := real.provenance("source-licensed", nil)
	if _, err := f.store.corpus().ExecContext(ctx, `UPDATE image_attachments SET image_id=?,variant='web',alt_text=?,provenance_json=?,status='ready'
		WHERE subject_kind=? AND subject_id=?`, real.Asset.ID(), "Harbor photo", mustJSON(realProv),
		publicationImageSubject, pub1.PublicationVersionID); err != nil {
		t.Fatal(err)
	}
	bundle, err = f.svc.GetPublicationBundleByRoute(ctx, pub1.RoutePath)
	if err != nil {
		t.Fatal(err)
	}
	if bundle.ImageURL == "" || bundle.ImageProvenance == nil || bundle.ImageProvenance.AI ||
		bundle.ImageProvenance.Rights != "cc0" || bundle.ImageURL == first.ImageURL ||
		bytes.Contains(bundle.Payload.Manifest, []byte(`"image_url"`)) {
		t.Fatalf("real image bundle overlay: %+v", bundle.ImageFields)
	}
	page, err = f.svc.ListFrontStories(ctx, 0, "")
	if err != nil || len(page.Stories) != 1 || page.Stories[0].ImageURL != bundle.ImageURL {
		t.Fatalf("real image front overlay: %+v, %v", page, err)
	}
	export, err = f.svc.ExportPublicationByRoute(ctx, pub1.RoutePath, "html")
	if err != nil || !strings.Contains(export.Content, bundle.ImageURL) {
		t.Fatalf("published HTML export is missing real artwork: %v", err)
	}
	for _, ns := range DefaultArtifactGCActiveNamespaces {
		if ns == imageCorpusNamespace {
			t.Fatal("image corpus was admitted for active GC")
		}
	}
	live := map[string]struct{}{}
	if err := f.svc.imageCorpusLiveSet(ctx, live); err != nil || len(live) != 8 {
		t.Fatalf("corpus GC live set has %d digests: %v", len(live), err)
	}
	if count := calls.Load(); count != 1 {
		t.Fatalf("gateway calls = %d", count)
	}
	if _, err := f.store.corpus().ExecContext(ctx, `INSERT INTO image_attachments(subject_kind,subject_id,status) VALUES (?,?,'pending')`, request.Kind, "crashed"); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.StartImageCorpus(t.Context(), gateway.URL); err != nil {
		t.Fatal(err)
	}
	var status, reason string
	if err := f.store.corpus().QueryRowContext(ctx, `SELECT status,error FROM image_attachments WHERE subject_id='crashed'`).Scan(&status, &reason); err != nil || status != "failed" || reason != "interrupted by a restart" {
		t.Fatalf("restart state = %s %q %v", status, reason, err)
	}
	request.ID = "crashed"
	got, err := f.svc.EnsureImage(ctx, request)
	if err != nil || got.ImageURL != "" || calls.Load() != 1 {
		t.Fatalf("crashed work was resumed: %+v %v", got, err)
	}
}

func TestImageSeamJSONAndHTML(t *testing.T) {
	fields := ImageFields{ImageURL: "https://choir.news/api/platform/images/example/web", ImageAlt: `An "illustration"`, ImageProvenance: &ImageProvenance{Rights: "generated", AI: true, Disclosure: "Illustration generated by AI"}}
	bundle := &PublicationBundle{ImageFields: fields}
	for _, row := range []any{FrontStory{ImageFields: fields}, bundle} {
		wire, err := json.Marshal(row)
		if err != nil {
			t.Fatal(err)
		}
		for _, key := range []string{`"image_url"`, `"image_alt"`, `"image_provenance"`} {
			if !bytes.Contains(wire, []byte(key)) {
				t.Errorf("missing %s in %s", key, wire)
			}
		}
	}
	html := renderPublicationHTML(buildPublicationDocument(bundle), publicationExportProfile{})
	for _, want := range []string{`property="og:image"`, `property="og:image:alt" content="An &#34;illustration&#34;"`, `content="summary_large_image"`, `"image":`, fields.ImageURL} {
		if !strings.Contains(html, want) {
			t.Errorf("missing %q from HTML", want)
		}
	}
}

// A vector can be absent, left NULL by an old attempt, or from an old model.
// The worker and a duplicate registration both use the original item's text.
func TestImageCorpusVectorRepair(t *testing.T) {
	ctx := context.Background()
	f := newVecFixture(t)
	f.store.SetEmbedder(nil)
	if err := f.svc.StartImageCorpus(ctx, ""); err != nil {
		t.Fatal(err)
	}
	req := ImageRegistration{
		Rights: imagecorpus.Rights{Kind: "cc0", Attribution: "Fixture"},
		Data:   corpusTestPNG(t), Title: "Harbor solar array",
	}
	item, err := f.svc.registerCorpusImage(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	id := item.Asset.ID()
	f.store.SetEmbedder(f.emb)
	checkReuse := func(subjectID string) {
		t.Helper()
		got, err := f.svc.EnsureImage(ctx, ImageSubject{Kind: publicationImageSubject, ID: subjectID, Title: req.Title})
		if err != nil || got.ImageProvenance == nil || got.ImageProvenance.ImageID != id || got.ImageProvenance.SourceKind != "corpus-reuse" {
			t.Fatalf("reuse %s: %+v, %v", subjectID, got, err)
		}
	}
	if _, err := f.svc.RunVectorPass(ctx); err != nil {
		t.Fatal(err)
	}
	checkReuse("backfill")
	vectors := f.emb.Inputs.Load()
	if _, err := f.svc.RunVectorPass(ctx); err != nil || f.emb.Inputs.Load() != vectors {
		t.Fatalf("worker re-embedded a current vector: %v", err)
	}
	if _, err := f.store.corpus().ExecContext(ctx, `UPDATE vec_image_corpus SET model='old-model' WHERE image_id=?`, id); err != nil {
		t.Fatal(err)
	}
	duplicate := req
	duplicate.Title = "Unrelated description supplied by a duplicate"
	if _, err := f.svc.registerCorpusImage(ctx, duplicate); err != nil {
		t.Fatal(err)
	}
	checkReuse("duplicate repair")
	if _, err := f.store.corpus().ExecContext(ctx, `UPDATE vec_image_corpus SET embedding=NULL WHERE image_id=?`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.RunVectorPass(ctx); err != nil {
		t.Fatal(err)
	}
	checkReuse("null vector repair")

	subject := ImageSubject{Kind: publicationImageSubject, ID: "lookup retry", Title: req.Title}
	f.emb.Down.Store(true)
	if _, err := f.svc.EnsureImage(ctx, subject); err == nil {
		t.Fatal("embedder failure should make lookup unavailable")
	}
	f.emb.Down.Store(false)
	checkReuse(subject.ID)

	if _, err := f.store.corpus().ExecContext(ctx, `UPDATE pg_index SET indisvalid=false WHERE indexrelid='idx_vic_hnsw'::regclass`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.RunVectorPass(ctx); err != nil {
		t.Fatal(err)
	}
	var valid bool
	if err := f.store.corpus().QueryRowContext(ctx, `SELECT indisvalid FROM pg_index WHERE indexrelid='idx_vic_hnsw'::regclass`).Scan(&valid); err != nil || !valid {
		t.Fatalf("worker did not repair invalid image index: valid=%v, err=%v", valid, err)
	}
}

func corpusTestPNG(t *testing.T) []byte {
	t.Helper()
	return corpusTestPNGSeed(t, 40)
}

func corpusTestPNGSeed(t *testing.T, width int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, width, 20))
	c := color.RGBA{R: uint8(width * 5), G: uint8(width), B: 120, A: 255}
	for x := 0; x < width; x++ {
		for y := 0; y < 20; y++ {
			img.SetRGBA(x, y, c)
		}
	}
	var data bytes.Buffer
	if err := png.Encode(&data, img); err != nil {
		t.Fatal(err)
	}
	return data.Bytes()
}

// A publication_version read returns researched rights-permitted images and
// suppresses AI-generated corpus items (owner ruling, 2026-12-21).
func TestPublicationImageAttachmentReturnsOnlyNonAI(t *testing.T) {
	ctx := context.Background()
	f := newVecFixture(t)
	if err := f.svc.StartImageCorpus(ctx, ""); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name   string
		rights imagecorpus.Rights
		want   bool
	}{
		{"cc0", imagecorpus.Rights{Kind: "cc0", Attribution: "Public domain photo"}, true},
		{"cc-by", imagecorpus.Rights{Kind: "cc-by", Attribution: "Jane / CC BY 4.0", Creator: "Jane",
			License: "CC BY 4.0", LicenseURL: "https://creativecommons.org/licenses/by/4.0/", SourceURL: "https://commons.wikimedia.org/wiki/File:Jane.jpg"}, true},
		{"owner-uploaded", imagecorpus.Rights{Kind: "owner-uploaded", Attribution: "Owner upload"}, true},
		{"source-licensed", imagecorpus.Rights{Kind: "source-licensed", Attribution: "Joe / CC BY-SA 4.0", Creator: "Joe",
			License: "CC BY-SA 4.0", LicenseURL: "https://creativecommons.org/licenses/by-sa/4.0/", SourceURL: "https://commons.wikimedia.org/wiki/File:Joe.jpg"}, true},
		{"generated", imagecorpus.Rights{Kind: "generated", Attribution: "AI illustration generated by Choir",
			AI: true, Disclosure: imagecorpus.Disclosure, Provider: "chatgpt", Model: "gpt-6-luna", PromptSHA: strings.Repeat("a", 64)}, false},
	}
	for i, tc := range cases {
		item, err := f.svc.registerCorpusImage(ctx, ImageRegistration{
			Rights: tc.rights, Data: corpusTestPNGSeed(t, 41+i), Title: "Harbor solar array " + tc.name,
		})
		if err != nil {
			t.Fatalf("%s register: %v", tc.name, err)
		}
		subjectID := "rights-" + tc.name
		p := item.provenance("source-licensed", nil)
		if _, err := f.store.corpus().ExecContext(ctx, `INSERT INTO image_attachments
			(subject_kind,subject_id,image_id,variant,alt_text,provenance_json,status) VALUES (?,?,?,?,?,?,'ready')`,
			publicationImageSubject, subjectID, item.Asset.ID(), "web", "alt-"+tc.name, mustJSON(p)); err != nil {
			t.Fatal(err)
		}
		fields := f.svc.readImageAttachment(ctx, publicationImageSubject, subjectID)
		if tc.want {
			if fields.ImageURL == "" || fields.ImageAlt != "alt-"+tc.name || fields.ImageProvenance == nil ||
				fields.ImageProvenance.AI || fields.ImageProvenance.ImageID != item.Asset.ID() ||
				fields.ImageProvenance.Rights != tc.rights.Kind {
				t.Fatalf("%s attachment read = %+v", tc.name, fields)
			}
		} else if fields.ImageURL != "" || fields.ImageProvenance != nil {
			t.Fatalf("AI attachment leaked for %s: %+v", tc.name, fields)
		}
	}
}

func TestImageCorpusHTTP(t *testing.T) {
	ctx := context.Background()
	f := newVecFixture(t)
	// The fixture ignores editorial relevance here. This test exercises HTTP
	// admission, rights and bytes through the registered routes.
	f.emb.Override = func(string) []float32 {
		v := make([]float32, embedder.Dim)
		v[0] = 1
		return v
	}
	if err := f.svc.StartImageCorpus(ctx, ""); err != nil {
		t.Fatal(err)
	}
	token := strings.Repeat("c", 32)
	t.Cleanup(hostauth.SetForTesting(hostauth.ModeEnforce, token))
	srv := server.NewServer("platform-test", "0")
	RegisterRoutes(srv, NewHandler(f.svc))
	call := func(method, path string, body any, authorized bool, status int) *httptest.ResponseRecorder {
		t.Helper()
		var payload bytes.Buffer
		if body != nil {
			if err := json.NewEncoder(&payload).Encode(body); err != nil {
				t.Fatal(err)
			}
		}
		req := httptest.NewRequest(method, path, &payload)
		req.RemoteAddr = "127.0.0.1:1234"
		req.Header.Set("X-Internal-Caller", "true")
		if authorized {
			req.Header.Set(hostauth.Header, token)
		}
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != status {
			t.Fatalf("%s %s = %d, want %d: %s", method, path, rec.Code, status, rec.Body)
		}
		return rec
	}
	parseFields := func(rec *httptest.ResponseRecorder) ImageFields {
		t.Helper()
		var fields ImageFields
		if err := json.Unmarshal(rec.Body.Bytes(), &fields); err != nil || fields.ImageProvenance == nil {
			t.Fatalf("image fields: %+v, %v", fields, err)
		}
		return fields
	}
	reg := ImageRegistration{Data: corpusTestPNG(t), Title: "Harbor solar array"}
	call(http.MethodPost, ImageCorpusPath+"/register", reg, false, http.StatusForbidden)
	call(http.MethodPost, ImageCorpusPath+"/register", reg, true, http.StatusBadRequest)
	reg.Rights = imagecorpus.Rights{Kind: "cc-by", Attribution: "Fixture author", Creator: "Fixture author",
		License: "CC BY 4.0", LicenseURL: "https://creativecommons.org/licenses/by/4.0/", SourceURL: "https://example.com/photo"}
	registered := parseFields(call(http.MethodPost, ImageCorpusPath+"/register", reg, true, http.StatusOK))
	if registered.ImageProvenance.SourceKind != "source-licensed" {
		t.Fatalf("cc-by source kind: %+v", registered.ImageProvenance)
	}
	id := registered.ImageProvenance.ImageID
	subject := ImageSubject{Kind: publicationImageSubject, ID: "http", Title: reg.Title}
	ensured := parseFields(call(http.MethodPost, ImageCorpusPath+"/ensure", subject, true, http.StatusOK))
	if ensured.ImageURL != registered.ImageURL || ensured.ImageProvenance.SourceKind != "corpus-reuse" {
		t.Fatalf("ensured image: %+v", ensured)
	}
	path := ImageCorpusPath + "/" + id
	call(http.MethodGet, path+"/web", nil, false, http.StatusForbidden)
	call(http.MethodGet, path+"/unknown", nil, true, http.StatusNotFound)
	call(http.MethodGet, ImageCorpusPath+"/invalid/web", nil, true, http.StatusNotFound)
	rec := call(http.MethodGet, path+"/web", nil, true, http.StatusOK)
	digest := sha256Hex(rec.Body.Bytes())
	if _, err := jpeg.Decode(bytes.NewReader(rec.Body.Bytes())); err != nil || rec.Header().Get("Content-Type") != "image/jpeg" || rec.Header().Get("ETag") != `"`+digest+`"` {
		t.Fatalf("invalid JPEG or digest headers: %v, %v", rec.Header(), err)
	}
	if _, err := f.store.corpus().ExecContext(ctx, `UPDATE image_corpus_items SET source_url='' WHERE image_id=?`, id); err != nil {
		t.Fatal(err)
	}
	call(http.MethodGet, path+"/web", nil, true, http.StatusInternalServerError)
	if _, err := f.store.corpus().ExecContext(ctx, `UPDATE image_corpus_items SET source_url=? WHERE image_id=?`, reg.SourceURL, id); err != nil {
		t.Fatal(err)
	}
	blobPath := filepath.Join(f.svc.artifactsRoot, imageCorpusNamespace, "sha256", digest)
	corrupt := bytes.Clone(rec.Body.Bytes())
	corrupt[len(corrupt)-1] ^= 1
	if err := os.WriteFile(blobPath, corrupt, 0o600); err != nil {
		t.Fatal(err)
	}
	call(http.MethodGet, path+"/web", nil, true, http.StatusInternalServerError)
}
