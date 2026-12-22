package platform

// WM12 Slice A, story media candidates and the fallback hero. Ways it can
// fail, written before the code:
//
//  1. An unlicensed or AI-generated image becomes a candidate or the hero.
//  2. A publisher og:image or any non-corpus, non-Commons URL is sent as
//     image_url.
//  3. An ambiguous or generic entity (no Wikidata id, not a person,
//     organization or place, or a Wikidata class) supplies the hero.
//  4. The fallback hero overwrites Texture's explicit choice or its explicit
//     "no image".
//  5. A new story version loses a valid prior hero, or keeps a withdrawn one.
//  6. A Wikimedia 429 or a slow lookup delays or fails publishing.
//  7. A withdrawn corpus image keeps appearing on the front or in Sources.
//  8. Stories published before the service started are never associated, or
//     the pass generates AI artwork or writes publication attachments.
//
// Slice A2, central entities without a Wikidata id looked up by name:
//
//  9. A headline-named person with no Wikidata id gets no picture, or the
//     picture loses its Wikidata id (also on a later story served from cache).
// 10. A generic or single-word label ("Woman", "Support", "Government") or a
//     body-only mention reaches Wikidata.
// 11. A name resolves to the wrong kind of item (film, disambiguation, a human
//     for an organization, a class) or to one of two same-named items.
// 12. A name-resolved entity outranks one that carries a Wikidata id, also
//     when the latter is attached after the former.
// 13. An organization or place name resolves to an item with no "instance of",
//     or of a kind that is neither (novel, taxon), or a real one is refused.
// 14. The acronym "WHO" or "ICE" is matched by the common word, in the story's
//     text or among Wikidata labels.
// 15. A two-letter acronym reaches Wikidata.
// 16. A name-only "none" blocks the lookup of a Wikidata id given later.

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/embedder"
	"github.com/yusefmosiah/go-choir/internal/imagecorpus"
	"github.com/yusefmosiah/go-choir/internal/types"
)

func startStoryMediaFixture(t *testing.T, f *vecFixture) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	f.svc.relationTier = func(string) (bool, error) { return true, nil }
	if err := f.svc.StartImageCorpus(ctx, ""); err != nil {
		t.Fatal(err)
	}
	f.svc.StartStoryMedia(ctx)
	t.Cleanup(func() {
		cancel()
		f.svc.stopStoryMedia()
	})
}

func newStoryMediaFixture(t *testing.T) (*vecFixture, *entityServer) {
	t.Helper()
	f := newVecFixture(t)
	es := newEntityServer(t)
	es.use(f)
	startStoryMediaFixture(t, f)
	return f, es
}

func drainStoryMedia(t *testing.T, f *vecFixture) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for !f.svc.storyMediaIdle() {
		if time.Now().After(deadline) {
			t.Fatal("story media worker did not drain")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func personWithPicture(es *entityServer, qid, file string) {
	es.claims[qid] = map[string][]string{"P18": {file}}
	es.files[file] = ccBYSAFile()
}

func wikidataEntity(name, typ, qid string) types.StoryEntity {
	return types.StoryEntity{EntityID: types.WikidataEntityID(qid), Name: name, Type: typ, WikidataID: qid,
		New: true, Role: types.EntityRoleCentral}
}

func attachStoryEntities(t *testing.T, f *vecFixture, story *PublishTextureResponse, entities ...types.StoryEntity) {
	t.Helper()
	if _, err := f.svc.RecordStoryEntities(context.Background(), types.StoryEntitiesRequest{
		OwnerID: "paper-owner", ComputerID: "computer-paper", Story: story.PublicationID, Entities: entities,
	}); err != nil {
		t.Fatalf("attach entities: %v", err)
	}
	drainStoryMedia(t, f)
}

// storyReads answers what the front row and the story read show.
func storyReads(t *testing.T, f *vecFixture, route string) (FrontStory, *PublicationBundle) {
	t.Helper()
	ctx := context.Background()
	page, err := f.svc.ListFrontStories(ctx, 100, "")
	if err != nil {
		t.Fatal(err)
	}
	bundle, err := f.svc.GetPublicationBundleByRoute(ctx, route)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range page.Stories {
		if s.Route.Bare == route {
			return s, bundle
		}
	}
	t.Fatalf("story %s is not on the front", route)
	return FrontStory{}, nil
}

func registerStoryImage(t *testing.T, f *vecFixture, seed int, rights imagecorpus.Rights) corpusImage {
	t.Helper()
	item, err := f.svc.registerCorpusImage(context.Background(), ImageRegistration{
		Rights: rights, Data: corpusTestPNGSeed(t, seed), Title: "Harbor solar array", Alt: "Harbor solar array",
	})
	if err != nil {
		t.Fatal(err)
	}
	return item
}

func commonsRights(name string) imagecorpus.Rights {
	return imagecorpus.Rights{Kind: "cc-by", Attribution: "Jane / CC BY 4.0", Creator: "Jane", License: "CC BY 4.0",
		LicenseURL: "https://creativecommons.org/licenses/by/4.0/", SourceURL: "https://commons.wikimedia.org/wiki/File:" + name}
}

func publisherRights() imagecorpus.Rights {
	r := commonsRights("x.jpg")
	r.Kind, r.SourceURL = "source-licensed", "https://publisher.example/news/og-image.jpg"
	return r
}

func aiRights() imagecorpus.Rights {
	return imagecorpus.Rights{Kind: "generated", Attribution: "AI illustration generated by Choir", AI: true,
		Disclosure: imagecorpus.Disclosure, Provider: "p", Model: "m", PromptSHA: sha256Hex([]byte("prompt"))}
}

func matchEverything(f *vecFixture) {
	f.emb.Override = func(string) []float32 {
		v := make([]float32, embedder.Dim)
		v[0] = 1
		return v
	}
}

func forceCandidate(t *testing.T, f *vecFixture, versionID, imageID string) {
	t.Helper()
	if _, err := f.store.corpus().Exec(`INSERT INTO story_media_candidates
		(publication_version_id,image_id,rank,source_kind,label) VALUES (?,?,0,'corpus-match','File photo')`,
		versionID, imageID); err != nil {
		t.Fatal(err)
	}
}

func TestStoryMediaUnlicensedAndAIImagesNeverServe(t *testing.T) { // 1, 2
	f, _ := newStoryMediaFixture(t)
	matchEverything(f)
	ai := registerStoryImage(t, f, 41, aiRights())
	publisher := registerStoryImage(t, f, 42, publisherRights())
	pub := publishStoryRevision(t, f.svc, "doc-rights", 1, "Harbor solar array", "Harbor solar array.", nil)
	drainStoryMedia(t, f)
	// Even a row written around the association never serves.
	forceCandidate(t, f, pub.PublicationVersionID, ai.Asset.ID())
	forceCandidate(t, f, pub.PublicationVersionID, publisher.Asset.ID())
	row, bundle := storyReads(t, f, pub.RoutePath)
	if row.ImageURL != "" || bundle.ImageURL != "" || len(bundle.MediaCandidates) != 0 {
		t.Fatalf("refused image served: front %q story %q candidates %+v", row.ImageURL, bundle.ImageURL, bundle.MediaCandidates)
	}
}

func TestStoryMediaCommonsCorpusMatchIsAFilePhoto(t *testing.T) { // 1, 2
	f, _ := newStoryMediaFixture(t)
	matchEverything(f)
	registerStoryImage(t, f, 41, aiRights())
	registerStoryImage(t, f, 42, publisherRights())
	good := registerStoryImage(t, f, 43, commonsRights("Harbor.jpg"))
	pub := publishStoryRevision(t, f.svc, "doc-match", 1, "Harbor solar array", "Harbor solar array.", nil)
	drainStoryMedia(t, f)
	row, bundle := storyReads(t, f, pub.RoutePath)
	want := "/api/platform/images/" + good.Asset.ID() + "/web"
	if !strings.HasSuffix(row.ImageURL, want) || row.ImageURL != bundle.ImageURL {
		t.Fatalf("hero: front %q story %q, want %q", row.ImageURL, bundle.ImageURL, want)
	}
	p := row.ImageProvenance
	if p == nil || p.Label != "File photo" || p.Creator != "Jane" || p.License != "CC BY 4.0" || p.AI {
		t.Fatalf("hero provenance: %+v", p)
	}
	if len(bundle.MediaCandidates) != 1 {
		t.Fatalf("candidates: %+v", bundle.MediaCandidates)
	}
	c := bundle.MediaCandidates[0]
	if c.Label != "File photo" || c.License != "CC BY 4.0" || c.Creator != "Jane" || c.SourceKind != "corpus-match" ||
		c.Caption == "" || !strings.HasSuffix(c.ImageURL, want) {
		t.Fatalf("candidate: %+v", c)
	}
}

func TestStoryMediaOnlyVerifiedEntitiesSupplyPictures(t *testing.T) { // 3
	f, es := newStoryMediaFixture(t)
	personWithPicture(es, "Q100", "Support.jpg") // a product, not a person, organization or place
	personWithPicture(es, "Q101", "Right.jpg")
	es.claims["Q101"]["P279"] = []string{"Q1"} // a Wikidata class, not an individual
	es.labels["Woman"] = []string{"Q467"}      // never searched by name
	personWithPicture(es, "Q467", "Woman.jpg")
	pub := publishStoryRevision(t, f.svc, "doc-generic", 1, "Support for the right of a woman", "Support.", nil)
	drainStoryMedia(t, f)
	attachStoryEntities(t, f, pub,
		wikidataEntity("Support", types.EntityTypeProduct, "Q100"),
		wikidataEntity("Right", types.EntityTypeOrganization, "Q101"),
		newEntity("Woman", types.EntityTypePerson, types.EntityRoleCentral))
	row, bundle := storyReads(t, f, pub.RoutePath)
	if row.ImageURL != "" || bundle.ImageURL != "" || len(bundle.MediaCandidates) != 0 {
		t.Fatalf("generic entity supplied a picture: %q %+v", row.ImageURL, bundle.MediaCandidates)
	}
	if es.search.Load() != 0 {
		t.Fatalf("an entity was looked up by name")
	}

	personWithPicture(es, "Q42", "Adams.jpg")
	attachStoryEntities(t, f, pub, wikidataEntity("Douglas Adams", types.EntityTypePerson, "Q42"))
	row, bundle = storyReads(t, f, pub.RoutePath)
	if row.ImageURL == "" || len(bundle.MediaCandidates) != 1 {
		t.Fatalf("verified person supplied no picture: %q %+v", row.ImageURL, bundle.MediaCandidates)
	}
	c := bundle.MediaCandidates[0]
	if c.WikidataID != "Q42" || c.SourceKind != "wikidata-p18" || c.Caption != "Douglas Adams" || c.Label != "File photo" {
		t.Fatalf("candidate: %+v", c)
	}
}

func TestStoryMediaFallbackNeverOverwritesTexture(t *testing.T) { // 4
	ctx := context.Background()
	f, es := newStoryMediaFixture(t)
	personWithPicture(es, "Q42", "Adams.jpg")
	pub := publishStoryRevision(t, f.svc, "doc-choice", 1, "Adams", "Adams.", nil)
	attachStoryEntities(t, f, pub, wikidataEntity("Douglas Adams", types.EntityTypePerson, "Q42"))

	chosen := registerStoryImage(t, f, 44, commonsRights("Chosen.jpg"))
	if _, err := f.store.corpus().Exec(`INSERT INTO image_attachments
		(subject_kind,subject_id,image_id,alt_text,provenance_json,status) VALUES (?,?,?,'chosen',?,'ready')`,
		publicationImageSubject, pub.PublicationVersionID, chosen.Asset.ID(), mustJSON(chosen.provenance("texture-choice", nil))); err != nil {
		t.Fatal(err)
	}
	row, _ := storyReads(t, f, pub.RoutePath)
	if !strings.Contains(row.ImageURL, chosen.Asset.ID()) {
		t.Fatalf("the explicit choice was overwritten: %q", row.ImageURL)
	}

	if err := f.svc.RefusePublicationImage(ctx, pub.PublicationVersionID); err != nil {
		t.Fatal(err)
	}
	row, bundle := storyReads(t, f, pub.RoutePath)
	if row.ImageURL != "" || bundle.ImageURL != "" {
		t.Fatalf("the explicit no image was overwritten: %q %q", row.ImageURL, bundle.ImageURL)
	}
	if len(bundle.MediaCandidates) == 0 {
		t.Fatal("Sources lost the collection when Texture refused a hero")
	}

	v2 := publishStoryRevision(t, f.svc, "doc-choice", 2, "Adams", "Adams again.", nil)
	drainStoryMedia(t, f)
	row, bundle = storyReads(t, f, v2.RoutePath)
	if row.ImageURL != "" || bundle.ImageURL != "" {
		t.Fatalf("the refusal was lost at the next version: %q", row.ImageURL)
	}
}

func TestStoryMediaNewVersionKeepsAValidHeroOnly(t *testing.T) { // 5
	f, es := newStoryMediaFixture(t)
	personWithPicture(es, "Q42", "Adams.jpg")
	v1 := publishStoryRevision(t, f.svc, "doc-versions", 1, "Adams", "Adams.", nil)
	attachStoryEntities(t, f, v1, wikidataEntity("Douglas Adams", types.EntityTypePerson, "Q42"))
	before, _ := storyReads(t, f, v1.RoutePath)
	if before.ImageURL == "" {
		t.Fatal("fixture: v1 has no hero")
	}
	// A newer corpus match would outrank nothing: the prior hero stays first.
	matchEverything(f)
	registerStoryImage(t, f, 45, commonsRights("Other.jpg"))
	v2 := publishStoryRevision(t, f.svc, "doc-versions", 2, "Adams", "Adams again.", nil)
	drainStoryMedia(t, f)
	row, bundle := storyReads(t, f, v2.RoutePath)
	if row.ImageURL != before.ImageURL || bundle.ImageURL != before.ImageURL {
		t.Fatalf("v2 hero %q, want v1's %q", row.ImageURL, before.ImageURL)
	}

	heroID := before.ImageProvenance.ImageID
	if _, err := f.store.corpus().Exec(`UPDATE image_corpus_items SET tombstone=TRUE WHERE image_id=?`, heroID); err != nil {
		t.Fatal(err)
	}
	v3 := publishStoryRevision(t, f.svc, "doc-versions", 3, "Adams", "Adams once more.", nil)
	drainStoryMedia(t, f)
	row, bundle = storyReads(t, f, v3.RoutePath)
	if strings.Contains(row.ImageURL, heroID) || strings.Contains(bundle.ImageURL, heroID) {
		t.Fatalf("v3 kept the withdrawn hero %q", row.ImageURL)
	}
}

func TestStoryMediaSlowOrRefusingWikimediaNeverDelaysPublishing(t *testing.T) { // 6
	f, es := newStoryMediaFixture(t)
	release := make(chan struct{})
	var hits atomic.Int32
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		select {
		case <-release:
		case <-r.Context().Done():
		}
		w.Header().Set("Retry-After", "600")
		http.Error(w, "slow down", http.StatusTooManyRequests)
	}))
	t.Cleanup(slow.Close)
	f.svc.wikimedia = newWikimediaClientFor(slow.URL+"/w/api.php", nil)
	f.svc.wikidataBase = slow.URL + "/wd/api.php"
	personWithPicture(es, "Q42", "Adams.jpg")

	v1 := publishStoryRevision(t, f.svc, "doc-slow", 1, "Adams", "Adams.", nil)
	if _, err := f.svc.RecordStoryEntities(context.Background(), types.StoryEntitiesRequest{
		OwnerID: "paper-owner", ComputerID: "computer-paper", Story: v1.PublicationID,
		Entities: []types.StoryEntity{wikidataEntity("Douglas Adams", types.EntityTypePerson, "Q42")},
	}); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(10 * time.Second); hits.Load() == 0; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the lookup never started")
		}
	}
	started := time.Now()
	v2 := publishStoryRevision(t, f.svc, "doc-slow", 2, "Adams", "Adams again.", nil)
	if took := time.Since(started); took > 10*time.Second {
		t.Fatalf("publish waited %s on a blocked lookup", took)
	}
	close(release)
	drainStoryMedia(t, f)
	row, _ := storyReads(t, f, v2.RoutePath)
	if row.ImageURL != "" {
		t.Fatalf("a refused lookup served %q", row.ImageURL)
	}
	// The provider asked for a wait: the next pass makes no request.
	before := hits.Load()
	publishStoryRevision(t, f.svc, "doc-slow", 3, "Adams", "Adams once more.", nil)
	drainStoryMedia(t, f)
	if hits.Load() != before {
		t.Fatalf("a request was made during the provider's backoff")
	}
}

func TestStoryMediaWithdrawnImageStopsImmediately(t *testing.T) { // 7
	f, es := newStoryMediaFixture(t)
	personWithPicture(es, "Q42", "Adams.jpg")
	pub := publishStoryRevision(t, f.svc, "doc-withdraw", 1, "Adams", "Adams.", nil)
	attachStoryEntities(t, f, pub, wikidataEntity("Douglas Adams", types.EntityTypePerson, "Q42"))
	row, bundle := storyReads(t, f, pub.RoutePath)
	if row.ImageURL == "" || len(bundle.MediaCandidates) != 1 {
		t.Fatalf("fixture: %q %+v", row.ImageURL, bundle.MediaCandidates)
	}
	if _, err := f.store.corpus().Exec(`UPDATE image_corpus_items SET tombstone=TRUE WHERE image_id=?`,
		row.ImageProvenance.ImageID); err != nil {
		t.Fatal(err)
	}
	row, bundle = storyReads(t, f, pub.RoutePath)
	if row.ImageURL != "" || bundle.ImageURL != "" || len(bundle.MediaCandidates) != 0 {
		t.Fatalf("withdrawn image still served: %q %q %+v", row.ImageURL, bundle.ImageURL, bundle.MediaCandidates)
	}
}

func TestStoryMediaStartupPassCoversCurrentStories(t *testing.T) { // 8
	f := newVecFixture(t)
	es := newEntityServer(t)
	es.use(f)
	matchEverything(f)
	if err := f.svc.StartImageCorpus(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	registerStoryImage(t, f, 46, commonsRights("Harbor.jpg"))
	pub := publishStoryRevision(t, f.svc, "doc-old", 1, "Harbor solar array", "Harbor solar array.", nil)
	if row, _ := storyReads(t, f, pub.RoutePath); row.ImageURL != "" {
		t.Fatalf("fixture: already has a hero")
	}
	startStoryMediaFixture(t, f)
	drainStoryMedia(t, f)
	if row, _ := storyReads(t, f, pub.RoutePath); row.ImageURL == "" {
		t.Fatal("the startup pass left a current story without a picture")
	}
	var attachments int
	if err := f.store.corpus().QueryRow(`SELECT COUNT(*) FROM image_attachments
		WHERE subject_kind=?`, publicationImageSubject).Scan(&attachments); err != nil || attachments != 0 {
		t.Fatalf("the pass wrote %d publication attachments (%v)", attachments, err)
	}
}

// namedOnWikidata is an item found only by its exact label, of the given
// "instance of" kinds, with a free picture.
func namedOnWikidata(es *entityServer, name, qid string, instanceOf ...string) {
	es.labels[name] = []string{qid}
	personWithPicture(es, qid, strings.ReplaceAll(name, " ", "_")+".jpg")
	es.claims[qid]["P31"] = instanceOf
}

func publishNamedStory(t *testing.T, f *vecFixture, doc, title, body string) *PublishTextureResponse {
	t.Helper()
	pub := publishStoryRevision(t, f.svc, doc, 1, title, body, nil)
	drainStoryMedia(t, f)
	return pub
}

func TestStoryMediaNameResolvedPersonSuppliesAFilePhoto(t *testing.T) { // 9
	f, es := newStoryMediaFixture(t)
	namedOnWikidata(es, "Gadi Eisenkot", "Q2915318", "Q5")
	pub := publishNamedStory(t, f, "doc-named", "Gadi Eisenkot quits the cabinet", "He left today.")
	attachStoryEntities(t, f, pub, newEntity("Gadi Eisenkot", types.EntityTypePerson, types.EntityRoleCentral))
	row, bundle := storyReads(t, f, pub.RoutePath)
	if row.ImageURL == "" || row.ImageProvenance == nil || row.ImageProvenance.Label != "File photo" || len(bundle.MediaCandidates) != 1 {
		t.Fatalf("no file photo: %q %+v", row.ImageURL, bundle.MediaCandidates)
	}
	if c := bundle.MediaCandidates[0]; c.WikidataID != "Q2915318" || c.SourceKind != "wikidata-p18" || c.Caption != "Gadi Eisenkot" {
		t.Fatalf("candidate: %+v", c)
	}
	// A second story of the same entity is served from the attachment cache
	// and keeps the provenance, with no second lookup.
	calls := es.wikidata.Load()
	other := publishNamedStory(t, f, "doc-named-2", "Gadi Eisenkot returns", "He is back.")
	attachStoryEntities(t, f, other, newEntity("Gadi Eisenkot", types.EntityTypePerson, types.EntityRoleCentral))
	_, bundle = storyReads(t, f, other.RoutePath)
	if len(bundle.MediaCandidates) != 1 || bundle.MediaCandidates[0].WikidataID != "Q2915318" || es.wikidata.Load() != calls {
		t.Fatalf("cached answer: %+v, calls %d -> %d", bundle.MediaCandidates, calls, es.wikidata.Load())
	}
}

func TestStoryMediaGenericAndBodyOnlyNamesNeverReachWikidata(t *testing.T) { // 10
	f, es := newStoryMediaFixture(t)
	for i, name := range []string{"Woman", "Support", "Government", "The Court", "Benjamin Netanyahu"} {
		namedOnWikidata(es, name, fmt.Sprintf("Q90%d", i), "Q5")
	}
	pub := publishNamedStory(t, f, "doc-common", "Woman says Support for the Government and The Court is up",
		"Nothing else.\n\nBenjamin Netanyahu is named far down.")
	attachStoryEntities(t, f, pub,
		newEntity("Woman", types.EntityTypePerson, types.EntityRoleCentral),
		newEntity("Support", types.EntityTypeOrganization, types.EntityRoleCentral),
		newEntity("Government", types.EntityTypeOrganization, types.EntityRoleCentral),
		newEntity("The Court", types.EntityTypePlace, types.EntityRoleCentral),
		newEntity("Benjamin Netanyahu", types.EntityTypePerson, types.EntityRoleCentral))
	_, bundle := storyReads(t, f, pub.RoutePath)
	if len(bundle.MediaCandidates) != 0 || es.wikidata.Load() != 0 {
		t.Fatalf("a refused name was looked up: %d calls, %+v", es.wikidata.Load(), bundle.MediaCandidates)
	}
}

func TestStoryMediaNameShape(t *testing.T) { // 10
	for _, c := range []struct {
		name, typ string
		want      bool
	}{
		{"Gadi Eisenkot", "person", true}, {"Ursula von der Leyen", "person", true},
		{"Abdel Fattah al-Sisi", "person", true}, {"Charles de Gaulle", "person", true},
		{"Netanyahu", "person", false}, {"the woman", "person", false}, {"A woman", "person", false},
		{"Serbia", "place", true}, {"Hamas", "organization", true}, {"European Union", "organization", true},
		{"police", "organization", false}, {"Police", "organization", false}, {"The Ministry", "organization", false},
		{"State", "place", false}, {"EU", "organization", false}, {"supreme court", "organization", false},
	} {
		if got := lookupableEntityName(c.name, c.typ); got != c.want {
			t.Errorf("%s %q: %v, want %v", c.typ, c.name, got, c.want)
		}
	}
}

func TestStoryMediaNameResolvedKindAndAmbiguityAreRefused(t *testing.T) { // 11
	cases := []struct {
		label, name, typ string
		instanceOf       []string
		subclass, twin   bool
	}{
		{"film", "Ada Stone", types.EntityTypePerson, []string{"Q11424"}, false, false},
		{"disambiguation", "Ada Brook", types.EntityTypePerson, []string{"Q4167410"}, false, false},
		{"person without instance of", "Ada Field", types.EntityTypePerson, nil, false, false},
		{"human as organization", "Acme Holdings", types.EntityTypeOrganization, []string{"Q5"}, false, false},
		{"class", "Harbor Union", types.EntityTypeOrganization, []string{"Q43229"}, true, false},
		{"album as place", "Amber Valley", types.EntityTypePlace, []string{"Q482994"}, false, false},
		{"two items of one name", "Ada Twin", types.EntityTypePerson, []string{"Q5"}, false, true},
	}
	for i, c := range cases {
		t.Run(c.label, func(t *testing.T) {
			f, es := newStoryMediaFixture(t)
			qid := fmt.Sprintf("Q80%d", i)
			namedOnWikidata(es, c.name, qid, c.instanceOf...)
			if c.subclass {
				es.claims[qid]["P279"] = []string{"Q1"}
			}
			if c.twin {
				es.labels[c.name] = append(es.labels[c.name], "Q999")
			}
			pub := publishNamedStory(t, f, "doc-kind", c.name+" in the news", "Today.")
			attachStoryEntities(t, f, pub, newEntity(c.name, c.typ, types.EntityRoleCentral))
			_, bundle := storyReads(t, f, pub.RoutePath)
			if es.search.Load() == 0 {
				t.Fatal("fixture: the name was never searched")
			}
			if len(bundle.MediaCandidates) != 0 || es.downloads.Load() != 0 {
				t.Fatalf("wrong item supplied a picture: %+v", bundle.MediaCandidates)
			}
		})
	}
}

func TestStoryMediaEntityWithWikidataIDRanksFirst(t *testing.T) { // 12
	f, es := newStoryMediaFixture(t)
	namedOnWikidata(es, "Gadi Eisenkot", "Q2915318", "Q5")
	personWithPicture(es, "Q42", "Adams.jpg")
	// The named entity is in the headline, the identified one only in the body.
	pub := publishNamedStory(t, f, "doc-order", "Gadi Eisenkot speaks", "A speech.")
	attachStoryEntities(t, f, pub, newEntity("Gadi Eisenkot", types.EntityTypePerson, types.EntityRoleCentral))
	es.data = corpusTestPNGSeed(t, 7) // the corpus keys a picture by its bytes
	attachStoryEntities(t, f, pub, wikidataEntity("Douglas Adams", types.EntityTypePerson, "Q42"))
	_, bundle := storyReads(t, f, pub.RoutePath)
	if len(bundle.MediaCandidates) != 2 || bundle.MediaCandidates[0].WikidataID != "Q42" ||
		bundle.MediaCandidates[1].WikidataID != "Q2915318" {
		t.Fatalf("order: %+v", bundle.MediaCandidates)
	}
}

func TestStoryMediaNameResolvedOrganizationAndPlaceKinds(t *testing.T) { // 13
	org, place := types.EntityTypeOrganization, types.EntityTypePlace
	cases := []struct {
		label, name, typ string
		instanceOf       []string
		want             bool
	}{
		{"organization with no instance of", "Acme Board", org, nil, false},
		{"place with no instance of", "Amber Vale", place, nil, false},
		{"novel as organization", "Bleak Works", org, []string{"Q8261"}, false},
		{"novel as place", "Bleak Hollow", place, []string{"Q8261"}, false},
		{"taxon as organization", "Acme Genus", org, []string{"Q16521"}, false},
		{"taxon as place", "Amber Genus", place, []string{"Q16521"}, false},
		{"place as organization", "Amber Strait", org, []string{"Q37901"}, false},
		{"government agency", "Harbor Agency", org, []string{"Q327333"}, true},
		{"company", "Acme Motors", org, []string{"Q4830453", "Q891723"}, true},
		{"international organization", "World Harbor Body", org, []string{"Q484652"}, true},
		{"city", "Amber City", place, []string{"Q515"}, true},
		{"country", "Amberland", place, []string{"Q6256"}, true},
		{"strait", "Strait of Amber", place, []string{"Q37901"}, true},
	}
	for i, c := range cases {
		t.Run(c.label, func(t *testing.T) {
			f, es := newStoryMediaFixture(t)
			namedOnWikidata(es, c.name, fmt.Sprintf("Q70%d", i), c.instanceOf...)
			pub := publishNamedStory(t, f, "doc-org", c.name+" in the news", "Today.")
			attachStoryEntities(t, f, pub, newEntity(c.name, c.typ, types.EntityRoleCentral))
			_, bundle := storyReads(t, f, pub.RoutePath)
			if es.search.Load() == 0 {
				t.Fatal("fixture: the name was never searched")
			}
			if got := len(bundle.MediaCandidates) == 1; got != c.want {
				t.Fatalf("picture %v, want %v: %+v", got, c.want, bundle.MediaCandidates)
			}
		})
	}
}

func TestStoryMediaAcronymIsNotTheCommonWord(t *testing.T) { // 14, 15
	f, es := newStoryMediaFixture(t)
	for i, name := range []string{"WHO", "ICE", "UN", "U.N."} {
		namedOnWikidata(es, name, fmt.Sprintf("Q60%d", i), "Q327333")
	}
	pub := publishNamedStory(t, f, "doc-words", "Those who skate on ice", "An un-named u.n. rink, who knows.")
	attachStoryEntities(t, f, pub,
		newEntity("WHO", types.EntityTypeOrganization, types.EntityRoleCentral),
		newEntity("ICE", types.EntityTypeOrganization, types.EntityRoleCentral))
	for i, name := range []string{"UN", "U.N."} {
		short := publishNamedStory(t, f, fmt.Sprintf("doc-two-letters-%d", i), name+" meets", "Today.")
		attachStoryEntities(t, f, short, newEntity(name, types.EntityTypeOrganization, types.EntityRoleCentral))
	}
	if es.search.Load() != 0 {
		t.Fatalf("a common word or a two-letter acronym was searched %d times", es.search.Load())
	}
	named := publishNamedStory(t, f, "doc-acronym", "ICE raids a warehouse", "Today.")
	attachStoryEntities(t, f, named, newEntity("ICE", types.EntityTypeOrganization, types.EntityRoleCentral))
	_, bundle := storyReads(t, f, named.RoutePath)
	if es.search.Load() == 0 || len(bundle.MediaCandidates) != 1 {
		t.Fatalf("the acronym itself got no picture: %+v", bundle.MediaCandidates)
	}
}

func TestEntityVisualAcronymNeedsItsOwnCase(t *testing.T) { // 14
	cases := []struct {
		label, hitLabel, alias string
		want                   string
	}{
		{"lowercase label", "ice", "", EntityVisualNone},
		{"capitalised label", "Ice", "", EntityVisualNone},
		{"lowercase alias", "frozen water", "ice", EntityVisualNone},
		{"exact label", "ICE", "", EntityVisualReady},
		{"exact alias", "Immigration and Customs Enforcement", "ICE", EntityVisualReady},
	}
	for _, c := range cases {
		t.Run(c.label, func(t *testing.T) {
			f := newVecFixture(t)
			es := newEntityServer(t)
			es.use(f)
			namedOnWikidata(es, "ICE", "Q500", "Q327333")
			es.hitLabels["Q500"], es.hitAlias["Q500"] = c.hitLabel, c.alias
			got, err := f.svc.EnsureEntityVisual(context.Background(), EntityVisualSubject{
				CanonicalID: testEntityID, Name: "ICE", EntityType: types.EntityTypeOrganization})
			if err != nil || got.Status != c.want {
				t.Fatalf("%+v, %v, want %s", got, err, c.want)
			}
		})
	}
}
