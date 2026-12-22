package platform

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/imagecorpus"
)

// entityFile is one Commons file the fixture serves for a Wikidata statement.
type entityFile struct {
	MIME, License, LicenseURL, Artist string
	ThumbMIME                         string
	Extra                             map[string]string
}

// entityServer serves the Wikidata and Commons APIs and the image bytes: the
// network the entity visual lookup reads, with no live host involved.
type entityServer struct {
	*httptest.Server
	claims    map[string]map[string][]string // qid -> property -> file names
	ranks     map[string]string              // file name -> rank
	labels    map[string][]string            // search text -> item ids with that exact label
	hitLabels map[string]string              // item id -> label a search hit carries instead
	hitAlias  map[string]string              // item id -> the alias the search matched
	files     map[string]entityFile          // file name -> license facts
	status    int                            // non-zero: every API answer is this status
	retry     string
	wikidata  atomic.Int32
	commons   atomic.Int32
	downloads atomic.Int32
	search    atomic.Int32
	lastTitle atomic.Value
	data      []byte
}

func newEntityServer(t *testing.T) *entityServer {
	t.Helper()
	es := &entityServer{claims: map[string]map[string][]string{}, ranks: map[string]string{},
		labels: map[string][]string{}, files: map[string]entityFile{}, data: wmJPEG(t),
		hitLabels: map[string]string{}, hitAlias: map[string]string{}}
	es.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/img/"):
			es.downloads.Add(1)
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write(es.data)
		case r.URL.Path == "/wd/api.php":
			es.wikidata.Add(1)
			if es.status != 0 {
				if es.retry != "" {
					w.Header().Set("Retry-After", es.retry)
				}
				http.Error(w, "slow down", es.status)
				return
			}
			q := r.URL.Query()
			switch q.Get("action") {
			case "wbgetentities":
				qid := q.Get("ids")
				claims := map[string]any{}
				for prop, names := range es.claims[qid] {
					var statements []any
					for _, name := range names {
						rank := es.ranks[name]
						if rank == "" {
							rank = "normal"
						}
						datavalue := map[string]any{"value": name, "type": "string"}
						if prop == "P31" || prop == "P279" { // item-valued statements
							datavalue = map[string]any{"type": "wikibase-entityid",
								"value": map[string]any{"entity-type": "item", "id": name}}
						}
						statements = append(statements, map[string]any{"rank": rank, "mainsnak": map[string]any{
							"snaktype": "value", "datavalue": datavalue}})
					}
					claims[prop] = statements
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"entities": map[string]any{qid: map[string]any{"id": qid, "claims": claims}}})
			case "wbsearchentities":
				es.search.Add(1)
				var hits []any
				for _, id := range es.labels[q.Get("search")] {
					hit := map[string]any{"id": id, "label": q.Get("search")}
					if label := es.hitLabels[id]; label != "" {
						hit["label"] = label
					}
					if alias := es.hitAlias[id]; alias != "" {
						hit["match"] = map[string]any{"type": "alias", "text": alias}
					}
					hits = append(hits, hit)
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"search": hits})
			default:
				http.Error(w, "bad action", http.StatusBadRequest)
			}
		case r.URL.Path == "/w/api.php":
			es.commons.Add(1)
			if es.status != 0 {
				if es.retry != "" {
					w.Header().Set("Retry-After", es.retry)
				}
				http.Error(w, "slow down", es.status)
				return
			}
			title := r.URL.Query().Get("titles")
			es.lastTitle.Store(title)
			name := strings.TrimPrefix(title, "File:")
			f, ok := es.files[name]
			if !ok {
				_ = json.NewEncoder(w).Encode(map[string]any{"query": map[string]any{"pages": []any{map[string]any{"title": title, "missing": true}}}})
				return
			}
			meta := map[string]any{}
			put := func(k, v string) {
				if v != "" {
					meta[k] = map[string]any{"value": v}
				}
			}
			put("LicenseShortName", f.License)
			put("LicenseUrl", f.LicenseURL)
			put("Artist", f.Artist)
			put("ImageDescription", "A picture of the subject")
			for k, v := range f.Extra {
				put(k, v)
			}
			escaped := url.PathEscape(strings.ReplaceAll(name, " ", "_"))
			info := map[string]any{
				"url": "http://" + r.Host + "/img/orig/" + escaped, "thumburl": "http://" + r.Host + "/img/thumb/" + escaped,
				"width": 2400, "height": 1600, "size": 1_000_000, "mime": f.MIME,
				"descriptionurl": "https://commons.wikimedia.org/wiki/File:" + escaped, "extmetadata": meta,
			}
			if f.ThumbMIME != "" {
				info["thumbmime"], info["thumbwidth"], info["thumbheight"] = f.ThumbMIME, 1280, 800
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"query": map[string]any{"pages": []any{map[string]any{
				"title": title, "imageinfo": []any{info}}}}})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(es.Close)
	return es
}

func (es *entityServer) use(f *vecFixture) {
	f.svc.wikimedia = newWikimediaClientFor(es.URL+"/w/api.php", nil)
	f.svc.wikidataBase = es.URL + "/wd/api.php"
}

func ccBYSAFile() entityFile {
	return entityFile{MIME: "image/jpeg", License: "CC BY-SA 3.0", LicenseURL: ccBYSAURL, Artist: "<a href=\"x\">Jane Photographer</a>"}
}

const testEntityID = "obj:choir.entity:paper-owner:abcdef0123456789"

func entityAttachmentRows(t *testing.T, f *vecFixture, id string) (status, errText, imageID string) {
	t.Helper()
	if err := f.store.corpus().QueryRow(`SELECT status,error,COALESCE(image_id,'') FROM image_attachments
		WHERE subject_kind='entity' AND subject_id=?`, id).Scan(&status, &errText, &imageID); err != nil {
		t.Fatalf("entity attachment row: %v", err)
	}
	return
}

func TestEntityVisualP18AttachesRightsCleanCommonsImage(t *testing.T) {
	f := newVecFixture(t)
	es := newEntityServer(t)
	es.use(f)
	es.claims["Q42"] = map[string][]string{"P18": {"Deprecated one.jpg", "Preferred one.jpg", "Normal one.jpg"}}
	es.ranks["Deprecated one.jpg"], es.ranks["Preferred one.jpg"] = "deprecated", "preferred"
	es.files["Deprecated one.jpg"], es.files["Preferred one.jpg"], es.files["Normal one.jpg"] = ccBYSAFile(), ccBYSAFile(), ccBYSAFile()
	ctx := context.Background()
	subject := EntityVisualSubject{CanonicalID: testEntityID, Name: "Douglas Adams", WikidataID: "wd:Q42"}

	got, err := f.svc.EnsureEntityVisual(ctx, subject)
	if err != nil || got.Status != EntityVisualReady || got.Property != "P18" || got.ImageID == "" || got.ImageProvenance == nil {
		t.Fatalf("EnsureEntityVisual: %+v, %v", got, err)
	}
	if title, _ := es.lastTitle.Load().(string); title != "File:Preferred one.jpg" {
		t.Fatalf("the preferred statement must be tried first, deprecated never; read %q", title)
	}
	p := got.ImageProvenance
	if p.Rights != "source-licensed" || p.AI || p.SourceKind != "wikidata-p18" || p.Disclosure != "" ||
		p.Creator != "Jane Photographer" || p.License != "CC BY-SA 3.0" || p.LicenseURL != ccBYSAURL ||
		!strings.HasPrefix(p.SourceURL, "https://commons.wikimedia.org/wiki/File:") ||
		!strings.Contains(p.Attribution, "Jane Photographer") || !strings.Contains(p.Attribution, "CC BY-SA 3.0") {
		t.Fatalf("provenance: %+v", p)
	}
	if want := "/api/platform/images/" + got.ImageID + "/web"; !strings.HasSuffix(got.ImageURL, want) {
		t.Fatalf("image url %q does not end in %q", got.ImageURL, want)
	}
	var rights string
	var ai bool
	var license, licenseURL, source, attribution string
	if err := f.store.corpus().QueryRow(`SELECT rights,ai_generated,license_name,license_url,source_url,attribution_text
		FROM image_corpus_items WHERE image_id=?`, got.ImageID).Scan(&rights, &ai, &license, &licenseURL, &source, &attribution); err != nil ||
		rights != "source-licensed" || ai || license == "" || licenseURL == "" || source == "" || attribution == "" {
		t.Fatalf("corpus row: %s %v %q %q %q %q %v", rights, ai, license, licenseURL, source, attribution, err)
	}
	if status, _, imageID := entityAttachmentRows(t, f, testEntityID); status != "ready" || imageID != got.ImageID {
		t.Fatalf("attachment: %s %s", status, imageID)
	}
	if read := f.svc.ReadEntityVisual(ctx, testEntityID); read.ImageURL != got.ImageURL {
		t.Fatalf("ReadEntityVisual: %+v", read)
	}

	// Idempotent: a second call returns the attachment and touches no network.
	before := es.wikidata.Load() + es.commons.Load() + es.downloads.Load()
	again, err := f.svc.EnsureEntityVisual(ctx, subject)
	if err != nil || again.Status != EntityVisualReady || again.ImageID != got.ImageID || again.Property != "P18" {
		t.Fatalf("second call: %+v, %v", again, err)
	}
	if after := es.wikidata.Load() + es.commons.Load() + es.downloads.Load(); after != before {
		t.Fatalf("second call reached the network: %d -> %d", before, after)
	}
	var rows int
	if err := f.store.corpus().QueryRow(`SELECT count(*) FROM image_attachments WHERE subject_kind='entity'`).Scan(&rows); err != nil || rows != 1 {
		t.Fatalf("attachment rows: %d, %v", rows, err)
	}
}

func TestEntityVisualRefusesEveryNonFreeLicense(t *testing.T) {
	cases := map[string]entityFile{
		"NC":              {MIME: "image/jpeg", License: "CC BY-NC 4.0", LicenseURL: ccBYURL, Artist: "A"},
		"ND":              {MIME: "image/jpeg", License: "CC BY-ND 4.0", LicenseURL: ccBYURL, Artist: "A"},
		"trailing-dot":    {MIME: "image/jpeg", License: "CC0 NC.", Artist: "A"},
		"fair use":        {MIME: "image/jpeg", License: "Fair use", Artist: "A"},
		"GFDL":            {MIME: "image/jpeg", License: "GFDL", Artist: "A"},
		"unknown":         {MIME: "image/jpeg", License: "", Artist: "A"},
		"nonfree flag":    {MIME: "image/jpeg", License: "CC BY 4.0", LicenseURL: ccBYURL, Artist: "A", Extra: map[string]string{"NonFree": "true"}},
		"restricted":      {MIME: "image/jpeg", License: "CC BY 4.0", LicenseURL: ccBYURL, Artist: "A", Extra: map[string]string{"Restrictions": "personality"}},
		"no creator":      {MIME: "image/jpeg", License: "CC BY 4.0", LicenseURL: ccBYURL},
		"bad license url": {MIME: "image/jpeg", License: "CC BY 4.0", LicenseURL: "https://evil.example/licenses/by/4.0", Artist: "A"},
		"webp":            {MIME: "image/webp", License: "CC BY 4.0", LicenseURL: ccBYURL, Artist: "A"},
		"svg no thumb":    {MIME: "image/svg+xml", License: "CC BY 4.0", LicenseURL: ccBYURL, Artist: "A"},
	}
	for name, file := range cases {
		t.Run(name, func(t *testing.T) {
			f := newVecFixture(t)
			es := newEntityServer(t)
			es.use(f)
			es.claims["Q9"] = map[string][]string{"P18": {"Refused.jpg"}}
			es.files["Refused.jpg"] = file
			got, err := f.svc.EnsureEntityVisual(context.Background(),
				EntityVisualSubject{CanonicalID: testEntityID, Name: "Refused", WikidataID: "Q9"})
			if err != nil || got.Status != EntityVisualNone || got.ImageID != "" {
				t.Fatalf("refused license attached: %+v, %v", got, err)
			}
			if es.downloads.Load() != 0 {
				t.Fatalf("a refused file was downloaded")
			}
			var items int
			if err := f.store.corpus().QueryRow(`SELECT count(*) FROM image_corpus_items`).Scan(&items); err != nil || items != 0 {
				t.Fatalf("a refused file was registered: %d, %v", items, err)
			}
			if status, errText, _ := entityAttachmentRows(t, f, testEntityID); status != "failed" || errText != entityVisualNone {
				t.Fatalf("none answer: %s %q", status, errText)
			}
			// The "none" answer is remembered: no second lookup within its TTL.
			calls := es.wikidata.Load()
			if again, err := f.svc.EnsureEntityVisual(context.Background(),
				EntityVisualSubject{CanonicalID: testEntityID, Name: "Refused", WikidataID: "Q9"}); err != nil || again.Status != EntityVisualNone {
				t.Fatalf("second call: %+v, %v", again, err)
			}
			if es.wikidata.Load() != calls {
				t.Fatalf("a cached none answer repeated the lookup")
			}
		})
	}
}

func TestEntityVisualNoneAnswerExpiresAndRetries(t *testing.T) {
	f := newVecFixture(t)
	es := newEntityServer(t)
	es.use(f)
	subject := EntityVisualSubject{CanonicalID: testEntityID, Name: "Later", WikidataID: "Q7"}
	if got, err := f.svc.EnsureEntityVisual(context.Background(), subject); err != nil || got.Status != EntityVisualNone {
		t.Fatalf("first: %+v, %v", got, err)
	}
	es.claims["Q7"] = map[string][]string{"P18": {"Late.jpg"}}
	es.files["Late.jpg"] = ccBYSAFile()
	if _, err := f.store.corpus().Exec(`UPDATE image_attachments SET updated_at=?  WHERE subject_kind='entity'`,
		time.Now().Add(-entityVisualNoneTTL-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if got, err := f.svc.EnsureEntityVisual(context.Background(), subject); err != nil || got.Status != EntityVisualReady {
		t.Fatalf("after the TTL: %+v, %v", got, err)
	}
}

func TestEntityVisualExplicitIDIsNotBlockedByANameOnlyNone(t *testing.T) { // 16
	f := newVecFixture(t)
	es := newEntityServer(t)
	es.use(f)
	ctx := context.Background()
	named := EntityVisualSubject{CanonicalID: testEntityID, Name: "Unfound"}
	if got, err := f.svc.EnsureEntityVisual(ctx, named); err != nil || got.Status != EntityVisualNone {
		t.Fatalf("name only: %+v, %v", got, err)
	}
	identified := named
	identified.WikidataID = "Q7"
	if got, err := f.svc.EnsureEntityVisual(ctx, identified); err != nil || got.Status != EntityVisualNone || es.wikidata.Load() < 2 {
		t.Fatalf("the id was not looked up: %+v, %v", got, err)
	}
	// The id's own "none" is remembered, also against a later name-only call.
	calls := es.wikidata.Load()
	for _, subject := range []EntityVisualSubject{identified, named} {
		if got, err := f.svc.EnsureEntityVisual(ctx, subject); err != nil || got.Status != EntityVisualNone {
			t.Fatalf("cached: %+v, %v", got, err)
		}
	}
	if es.wikidata.Load() != calls {
		t.Fatalf("a cached none answer repeated the lookup")
	}
	// Another id is another question.
	es.claims["Q8"] = map[string][]string{"P18": {"Eight.jpg"}}
	es.files["Eight.jpg"] = ccBYSAFile()
	identified.WikidataID = "Q8"
	if got, err := f.svc.EnsureEntityVisual(ctx, identified); err != nil || got.Status != EntityVisualReady {
		t.Fatalf("a new id: %+v, %v", got, err)
	}
}

func TestEntityVisualFallsThroughToLogoAndTakesSVGRendition(t *testing.T) {
	f := newVecFixture(t)
	es := newEntityServer(t)
	es.use(f)
	es.claims["Q1"] = map[string][]string{"P18": {"Photo nc.jpg"}, "P154": {"Logo.svg"}, "P242": {"Map.jpg"}}
	es.files["Photo nc.jpg"] = entityFile{MIME: "image/jpeg", License: "CC BY-NC 4.0", LicenseURL: ccBYURL, Artist: "A"}
	es.files["Logo.svg"] = entityFile{MIME: "image/svg+xml", ThumbMIME: "image/png", License: "CC0", Artist: "<i>Unknown</i>"}
	es.files["Map.jpg"] = ccBYSAFile()
	got, err := f.svc.EnsureEntityVisual(context.Background(), EntityVisualSubject{CanonicalID: testEntityID, Name: "Acme", WikidataID: "wd:Q1"})
	if err != nil || got.Status != EntityVisualReady || got.Property != "P154" || got.ImageProvenance.Rights != "cc0" {
		t.Fatalf("logo fallback: %+v, %v", got, err)
	}
}

func TestEntityVisualNameLookupNeedsOneExactLabel(t *testing.T) {
	es := newEntityServer(t)
	es.claims["Q5"] = map[string][]string{"P18": {"Five.jpg"}}
	es.files["Five.jpg"] = ccBYSAFile()
	es.labels["Unique Name"] = []string{"Q5"}
	es.labels["Twin Name"] = []string{"Q5", "Q6"}
	run := func(name string) EntityVisual {
		f := newVecFixture(t)
		es.use(f)
		got, err := f.svc.EnsureEntityVisual(context.Background(), EntityVisualSubject{CanonicalID: testEntityID, Name: name})
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if got := run("Unique Name"); got.Status != EntityVisualReady || got.ImageID == "" {
		t.Fatalf("exact label: %+v", got)
	}
	if got := run("Twin Name"); got.Status != EntityVisualNone {
		t.Fatalf("an ambiguous name must attach nothing: %+v", got)
	}
	if got := run("Unknown Name"); got.Status != EntityVisualNone {
		t.Fatalf("an unmatched name must attach nothing: %+v", got)
	}
}

func TestEntityVisualBacksOffOnProviderRefusalAndLeavesNoClaim(t *testing.T) {
	f := newVecFixture(t)
	es := newEntityServer(t)
	es.use(f)
	es.status, es.retry = http.StatusTooManyRequests, "120"
	subject := EntityVisualSubject{CanonicalID: testEntityID, Name: "Busy", WikidataID: "Q3"}
	got, err := f.svc.EnsureEntityVisual(context.Background(), subject)
	if err != nil || got.Status != EntityVisualBackoff || got.RetryAfterSeconds < 100 || got.RetryAfterSeconds > 120 {
		t.Fatalf("backoff: %+v, %v", got, err)
	}
	var rows int
	if err := f.store.corpus().QueryRow(`SELECT count(*) FROM image_attachments WHERE subject_kind='entity'`).Scan(&rows); err != nil || rows != 0 {
		t.Fatalf("a backoff left a claim: %d, %v", rows, err)
	}
	// While backed off no request is made at all.
	calls := es.wikidata.Load()
	if again, err := f.svc.EnsureEntityVisual(context.Background(), subject); err != nil || again.Status != EntityVisualBackoff {
		t.Fatalf("during backoff: %+v, %v", again, err)
	}
	if es.wikidata.Load() != calls {
		t.Fatalf("the client called Wikidata during its backoff")
	}
	// A batch stops at the first backoff.
	out, err := f.svc.EnsureEntityVisuals(context.Background(), []EntityVisualSubject{subject,
		{CanonicalID: "obj:choir.entity:paper-owner:b", Name: "Two", WikidataID: "Q4"}})
	if err != nil || len(out) != 1 || out[0].Status != EntityVisualBackoff {
		t.Fatalf("batch: %+v, %v", out, err)
	}
}

func TestEntityVisualRejectsNonEntitySubjectsAndHostileFileNames(t *testing.T) {
	f := newVecFixture(t)
	es := newEntityServer(t)
	es.use(f)
	for _, id := range []string{"", "obj:choir.web_capture:o:x", "publication_version", strings.Repeat("a", 600)} {
		if _, err := f.svc.EnsureEntityVisual(context.Background(), EntityVisualSubject{CanonicalID: id, Name: "X", WikidataID: "Q1"}); err == nil {
			t.Fatalf("subject %q was accepted", id)
		}
	}
	for _, bad := range []string{"a|b.jpg", "File:x.jpg", "a\nb.jpg", "", "x#y.jpg", "<x>.jpg"} {
		if validCommonsFileName(bad) {
			t.Errorf("file name %q was accepted", bad)
		}
	}
	// A statement naming a hostile file is skipped, not queried.
	es.claims["Q2"] = map[string][]string{"P18": {"x|y.jpg"}}
	got, err := f.svc.EnsureEntityVisual(context.Background(), EntityVisualSubject{CanonicalID: testEntityID, Name: "Hostile", WikidataID: "Q2"})
	if err != nil || got.Status != EntityVisualNone || es.commons.Load() != 0 {
		t.Fatalf("hostile name: %+v, %v, commons calls %d", got, err, es.commons.Load())
	}
}

func TestEntityVisualAIAttachmentIsHiddenOnRead(t *testing.T) {
	f := newVecFixture(t)
	ctx := context.Background()
	item, err := f.svc.registerCorpusImage(ctx, ImageRegistration{
		Rights: imagecorpus.Rights{Kind: "generated", Attribution: "AI illustration generated by Choir",
			AI: true, Disclosure: imagecorpus.Disclosure, Provider: "chatgpt", Model: "gpt-6-luna", PromptSHA: strings.Repeat("b", 64)},
		Data: corpusTestPNG(t), Title: "AI art"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.corpus().ExecContext(ctx, `INSERT INTO image_attachments
		(subject_kind,subject_id,image_id,variant,alt_text,provenance_json,status) VALUES ('entity',?,?,'web','AI',?,'ready')`,
		testEntityID, item.Asset.ID(), mustJSON(item.provenance("generated", nil))); err != nil {
		t.Fatal(err)
	}
	if got := f.svc.ReadEntityVisual(ctx, testEntityID); got.ImageURL != "" {
		t.Fatalf("an AI image surfaced on an entity: %+v", got)
	}
}

func TestNormalizeWikidataID(t *testing.T) {
	for in, want := range map[string]string{"wd:Q42": "Q42", "Q42": "Q42", "q42": "Q42", " wd:Q1 ": "Q1"} {
		if got, ok := NormalizeWikidataID(in); !ok || got != want {
			t.Errorf("%q -> %q %v", in, got, ok)
		}
	}
	for _, bad := range []string{"", "Q0", "Qx", "ent:abc", "wd:", "Q1;DROP", "Q1234567890123"} {
		if _, ok := NormalizeWikidataID(bad); ok {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestEntityVisualRouteResolvesOwnersEntityAndAdmitsOnlyItsGuest(t *testing.T) {
	f := newRankFixture(t)
	es := newEntityServer(t)
	f.svc.wikimedia = newWikimediaClientFor(es.URL+"/w/api.php", nil)
	f.svc.wikidataBase = es.URL + "/wd/api.php"
	es.claims["Q42"] = map[string][]string{"P18": {"Adams.jpg"}}
	es.files["Adams.jpg"] = ccBYSAFile()
	ctx := context.Background()
	og := NewObjectGraphStore(f.store)
	row := entityRow{EntityID: "wd:Q42", Name: "Douglas Adams", Type: "person", WikidataID: "Q42", Normalized: "douglas adams", ComputerID: "c1", Aliases: []string{"DNA"}}
	obj, err := checkObject(ogKindEntity, "o1", row.EntityID, row, map[string]any{
		"entity_id": row.EntityID, "name": row.Name, "type": row.Type, "normalized": row.Normalized, "wikidata_id": "Q42", "computer_id": "c1", "aliases": []string{"DNA"}}, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	obj.ComputerID = "c1"
	if _, err := og.InsertObjectIfAbsent(ctx, obj); err != nil {
		t.Fatal(err)
	}
	h := f.guestHandler(t)
	h.ConfigureReadyList(f.svc)
	post := func(from, owner, entity string) (int, EntityVisual) {
		raw, _ := json.Marshal(EntityVisualRequest{OwnerID: owner, ComputerID: "c1", Entity: entity})
		r := httptest.NewRequest(http.MethodPost, EntityVisualPath, bytes.NewReader(raw))
		r.RemoteAddr = from + ":40000"
		rec := httptest.NewRecorder()
		h.HandleEntityVisual(rec, r)
		var out EntityVisual
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}
	code, byQID := post("10.200.1.2", "o1", "wd:Q42")
	if code != http.StatusOK || byQID.Status != EntityVisualReady || byQID.Entity != obj.CanonicalID || byQID.ImageProvenance == nil {
		t.Fatalf("by wikidata id: %d %+v", code, byQID)
	}
	for _, key := range []string{"Douglas Adams", "dna", obj.CanonicalID} {
		if code, got := post("10.200.1.2", "o1", key); code != http.StatusOK || got.Status != EntityVisualReady || got.ImageID != byQID.ImageID {
			t.Fatalf("by %q: %d %+v", key, code, got)
		}
	}
	if code, got := post("10.200.1.2", "o1", "Somebody Else"); code != http.StatusOK || got.Status != "unknown" {
		t.Fatalf("unknown entity: %d %+v", code, got)
	}
	// Another owner's entity key is not resolvable by a guest of o1.
	if code, got := post("10.200.1.2", "o1", "obj:choir.entity:o2:abcdef"); code != http.StatusOK || got.Status != "unknown" {
		t.Fatalf("another owner's entity: %d %+v", code, got)
	}
	// A guest bound to another owner may not name o1.
	if code, _ := post("10.200.9.9", "o1", "wd:Q42"); code != http.StatusForbidden {
		t.Fatalf("an unbound guest reached the route: %d", code)
	}
	if es.downloads.Load() != 1 {
		t.Fatalf("one entity, one download; got %d", es.downloads.Load())
	}
}
