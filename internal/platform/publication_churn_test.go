package platform

// Story version-churn control at the platform publish/front layer. Failure
// list, written before the code:
//
//  1. A minor update to an already-published story bumps the publication's
//     front-page UpdatedAt and og_objects.updated_at, re-topping the front.
//  2. A minor update does not actually publish: no new version/permalink, no
//     changed content on the bare route, or no minor_update marker on the
//     version metadata/manifest.
//  3. A first version (even if it looks copy-edited) or a material update
//     fails to bump the front-page time.
//  4. Classification reads a local/unpublished revision parent instead of the
//     last version corpusd actually published (B1): a v3 material against the
//     published v1 after a skipped v2 must be material and re-top the front.
//  5. A citation-only correction with identical prose and the same cited
//     capture doc ids but citations moved to different sentences/anchors is
//     held or misclassified as material/not published (B2): it must publish
//     cleanly as its own /v2 permalink and keep the front time.
//  6. Classification is too broad: a changed headline, a new distinct cited
//     capture, a >=200-byte delta, or a >=5% delta; or it applies to owner or
//     opinion pieces or a first version.
//  7. Front-page cursor paging and in-page ordering disagree with the
//     og_objects.updated_at keyset after a minor update, repeating or skipping
//     a story.
//  8. A minor update's changed prose is not reflected in the derived BM25
//     piece search because og_objects.updated_at was preserved.
//  9. The host-internal merge/unmerge routes accept a caller without the host
//     credential.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/texturewrite"
	"github.com/yusefmosiah/go-choir/internal/types"
)

func churnBodyDoc(t *testing.T, headline, prose string) json.RawMessage {
	t.Helper()
	return testTextureBodyDoc(t, "doc-churn",
		testTextureHeading("h1", 1, testTextureText(headline)),
		testTextureParagraph("p1", testTextureText(prose)),
	)
}

func publishChurnStructured(t *testing.T, svc *Service, owner, mode, doc string, n int, title, prose string) *PublishTextureResponse {
	t.Helper()
	if mode == "" {
		mode = PublishModeAuto
	}
	resp, err := svc.PublishTexture(context.Background(), PublishTextureRequest{
		OwnerID:          owner,
		SourceDocID:      doc,
		SourceRevisionID: fmt.Sprintf("%s-rev-%d", doc, n),
		RevisionNumber:   n,
		Title:            title,
		BodyDoc:          churnBodyDoc(t, title, prose),
		SourceEntities:   json.RawMessage(`[]`),
		RequestedBy:      owner,
		PublishMode:      mode,
	})
	if err != nil {
		t.Fatalf("publish %s v%d: %v", doc, n, err)
	}
	return resp
}

func setPublicationFrontTime(t *testing.T, svc *Service, owner, doc string, at time.Time) {
	t.Helper()
	ident, err := publicationIdentityFor(owner, doc)
	if err != nil {
		t.Fatal(err)
	}
	og := svc.ogStore()
	obj, err := og.GetObject(context.Background(), ident.CanonicalID)
	if err != nil {
		t.Fatalf("get publication: %v", err)
	}
	var meta map[string]any
	if err := json.Unmarshal(obj.Metadata, &meta); err != nil {
		t.Fatalf("decode publication metadata: %v", err)
	}
	meta["front_updated_at"] = at.UTC().Format(time.RFC3339Nano)
	raw, err := json.Marshal(meta)
	if err != nil {
		t.Fatal(err)
	}
	obj.Metadata = json.RawMessage(raw)
	obj.UpdatedAt = at.UTC()
	if err := og.PutObject(context.Background(), obj); err != nil {
		t.Fatalf("set publication front time: %v", err)
	}
}

func versionMinorMarker(t *testing.T, svc *Service, owner, versionID string) (versionMetadata, bool) {
	t.Helper()
	ctx := context.Background()
	cid, err := publicationVersionCanonicalID(owner, versionID)
	if err != nil {
		t.Fatal(err)
	}
	obj, err := svc.ogStore().GetObject(ctx, cid)
	if err != nil {
		t.Fatalf("get version %s: %v", versionID, err)
	}
	meta, err := decodeVersionMetadata(obj)
	if err != nil {
		t.Fatalf("decode version metadata: %v", err)
	}
	edges, err := svc.ogStore().ListEdgesByKind(ctx, cid, "has_manifest")
	if err != nil || len(edges) == 0 {
		t.Fatalf("manifest edges of %s: %v (%d)", versionID, err, len(edges))
	}
	manifestObj, err := svc.ogStore().GetObject(ctx, edges[0].ToID)
	if err != nil {
		t.Fatalf("get manifest of %s: %v", versionID, err)
	}
	var manifest struct {
		MinorUpdate bool `json:"minor_update"`
	}
	if err := json.Unmarshal(manifestObj.Body, &manifest); err != nil {
		t.Fatalf("parse manifest: %v", err)
	}
	return meta, manifest.MinorUpdate
}

func frontRowByTitle(t *testing.T, svc *Service, title string) FrontStory {
	t.Helper()
	page, err := svc.ListFrontStories(context.Background(), 100, "")
	if err != nil {
		t.Fatalf("front: %v", err)
	}
	for _, s := range page.Stories {
		if s.Title == title {
			return s
		}
	}
	t.Fatalf("front has no story %q: %v", title, storyIDs(page))
	return FrontStory{}
}

func TestPublishMinorUpdateKeepsFrontTimeAndStillPublishesVersion(t *testing.T) {
	svc, _ := newMergeFixture(t)
	ctx := context.Background()
	base := time.Now().UTC().Truncate(time.Second).Add(-2 * time.Hour)
	prose1 := "The harbor reopened at dawn. " + strings.Repeat("Ferry crews cleared the pier. ", 40)

	// A first version is always material, even if its prose is near another.
	v1 := publishChurnStructured(t, svc, "paper-owner", PublishModeAuto, "doc-churn", 1, "Harbor reopens", prose1)
	meta1, obj1 := publicationMetaOf(t, svc, "paper-owner", "doc-churn")
	if meta1.FrontUpdatedAt == "" || obj1.UpdatedAt.IsZero() {
		t.Fatalf("v1 front_updated_at=%q updated_at=%v; want both set", meta1.FrontUpdatedAt, obj1.UpdatedAt)
	}
	if meta, manifestMinor := versionMinorMarker(t, svc, "paper-owner", v1.PublicationVersionID); meta.MinorUpdate || manifestMinor {
		t.Fatalf("v1 minor markers = meta %v manifest %v; want both false", meta.MinorUpdate, manifestMinor)
	}
	// Fix a deterministic front time for the comparison.
	setPublicationFrontTime(t, svc, "paper-owner", "doc-churn", base)
	metaBefore, objBefore := publicationMetaOf(t, svc, "paper-owner", "doc-churn")
	if metaBefore.FrontUpdatedAt != base.Format(time.RFC3339Nano) || !objBefore.UpdatedAt.Equal(base) {
		t.Fatalf("fixture front time = %q / %v, want %v", metaBefore.FrontUpdatedAt, objBefore.UpdatedAt, base)
	}

	// A small copy-edit publishes v2 with its own permalink and changed
	// content, but holds front_updated_at and og_objects.updated_at.
	prose2 := prose1 + " A final small copy-edit clarifies the tide."
	v2 := publishChurnStructured(t, svc, "paper-owner", PublishModeAuto, "doc-churn", 2, "Harbor reopens", prose2)
	metaAfter, objAfter := publicationMetaOf(t, svc, "paper-owner", "doc-churn")
	if metaAfter.FrontUpdatedAt != metaBefore.FrontUpdatedAt {
		t.Fatalf("minor update changed front_updated_at from %q to %q", metaBefore.FrontUpdatedAt, metaAfter.FrontUpdatedAt)
	}
	if !objAfter.UpdatedAt.Equal(objBefore.UpdatedAt) {
		t.Fatalf("minor update bumped og updated_at from %v to %v", objBefore.UpdatedAt, objAfter.UpdatedAt)
	}
	if v2.Revision != 2 || !strings.HasSuffix(v2.PermalinkPath, "/v2") || v2.RoutePath != v1.RoutePath {
		t.Fatalf("v2 response = %+v", v2)
	}
	row := frontRowByTitle(t, svc, "Harbor reopens")
	if row.VersionCount != 2 || row.LatestRevision != 2 || !row.UpdatedAt.Equal(base) {
		t.Fatalf("front row after minor v2 = %+v; want 2 versions, latest 2, UpdatedAt %v", row, base)
	}
	if row.Route.Permalink != row.Route.Bare+"/v2" {
		t.Fatalf("front row route after minor v2 = %+v", row.Route)
	}
	bundle, err := svc.GetPublicationBundleByRoute(ctx, v2.PermalinkPath)
	if err != nil || bundle.Payload.Revision != 2 || !strings.Contains(bundle.Artifact.Content, "final small copy-edit") {
		t.Fatalf("v2 permalink bundle = %+v err=%v", bundle, err)
	}
	versionMeta, manifestMinor := versionMinorMarker(t, svc, "paper-owner", v2.PublicationVersionID)
	if !versionMeta.MinorUpdate || !manifestMinor {
		t.Fatalf("v2 minor markers = meta %v manifest %v; want both true", versionMeta.MinorUpdate, manifestMinor)
	}

	// A material update bumps both again.
	prose3 := prose2 + strings.Repeat(" A completely new paragraph of reporting follows the ferry schedule.", 8)
	v3 := publishChurnStructured(t, svc, "paper-owner", PublishModeAuto, "doc-churn", 3, "Harbor reopens", prose3)
	metaV3, objV3 := publicationMetaOf(t, svc, "paper-owner", "doc-churn")
	if metaV3.FrontUpdatedAt == metaAfter.FrontUpdatedAt {
		t.Fatal("material v3 did not bump front_updated_at")
	}
	if !objV3.UpdatedAt.After(objAfter.UpdatedAt) {
		t.Fatalf("material v3 updated_at %v did not advance past %v", objV3.UpdatedAt, objAfter.UpdatedAt)
	}
	row = frontRowByTitle(t, svc, "Harbor reopens")
	if row.LatestRevision != 3 || !row.UpdatedAt.After(base) {
		t.Fatalf("front row after material v3 = %+v", row)
	}
	versionMeta, manifestMinor = versionMinorMarker(t, svc, "paper-owner", v3.PublicationVersionID)
	if versionMeta.MinorUpdate || manifestMinor {
		t.Fatalf("v3 minor markers = meta %v manifest %v; want both false", versionMeta.MinorUpdate, manifestMinor)
	}
}

// B1: corpusd compares v3 against the last published version (v1), never a
// local revision parent v2 that never reached corpusd.
func TestPublishMinorUpdateComparesAgainstLastPublishedVersionNotSkippedRevision(t *testing.T) {
	svc, _ := newMergeFixture(t)
	base := time.Now().UTC().Truncate(time.Second).Add(-2 * time.Hour)
	prose1 := "The harbor reopened at dawn. " + strings.Repeat("Ferry crews cleared the pier. ", 30)
	publishChurnStructured(t, svc, "paper-owner", PublishModeAuto, "doc-gap", 1, "Harbor reopens", prose1)
	setPublicationFrontTime(t, svc, "paper-owner", "doc-gap", base)
	metaBefore, objBefore := publicationMetaOf(t, svc, "paper-owner", "doc-gap")

	// Revision 2 never reached corpusd (failed publish, hold, or loss).
	// Revision 3 is materially different from the published v1, even though
	// some unpublished local v2 could have been close to it.
	prose3 := prose1 + strings.Repeat(" The port authority added a full correction with new ferry timetables.", 4)
	v3 := publishChurnStructured(t, svc, "paper-owner", PublishModeAuto, "doc-gap", 3, "Harbor reopens", prose3)
	if v3.Revision != 3 || !strings.HasSuffix(v3.PermalinkPath, "/v3") {
		t.Fatalf("v3 response = %+v", v3)
	}
	metaAfter, objAfter := publicationMetaOf(t, svc, "paper-owner", "doc-gap")
	if metaAfter.FrontUpdatedAt == metaBefore.FrontUpdatedAt {
		t.Fatal("v3 material against published v1 did not bump front_updated_at")
	}
	if !objAfter.UpdatedAt.After(objBefore.UpdatedAt) {
		t.Fatalf("v3 updated_at %v did not advance past %v", objAfter.UpdatedAt, objBefore.UpdatedAt)
	}
	versionMeta, manifestMinor := versionMinorMarker(t, svc, "paper-owner", v3.PublicationVersionID)
	if versionMeta.MinorUpdate || manifestMinor {
		t.Fatalf("v3 minor markers = meta %v manifest %v; want both false (compared with last published v1)", versionMeta.MinorUpdate, manifestMinor)
	}
}

// B2: identical prose and the same cited capture doc ids, but the citation
// moved to a different sentence (a real citation-only correction that
// texturewrite.ChangesNothing allows) must publish cleanly as v2 and be
// classified minor, preserving the front time.
func TestPublishMinorUpdateCitationOnlyCorrectionPublishesAndKeepsFrontTime(t *testing.T) {
	l := newRelatedLab(t)
	svc := l.svc
	ctx := context.Background()
	capID := l.capture("https://wire.example/harbor", "", "The harbor reopened at dawn")
	const quote = "The harbor reopened at dawn"
	apply := func(seed, script string) (json.RawMessage, json.RawMessage, texturewrite.Result) {
		t.Helper()
		res, err := texturewrite.Apply(ctx, texturewrite.Input{
			OwnerID: labOwner, DocID: "doc-cite-move", Seed: seed,
			Base:     texturewrite.PlainDoc("doc-cite-move", seed+"-base", "# Harbor reopens"),
			Script:   script,
			Resolver: l.captures,
		})
		if err != nil {
			t.Fatalf("apply %s: %v", seed, err)
		}
		body, _ := json.Marshal(res.Doc)
		entities, _ := json.Marshal(res.Entities)
		return body, entities, res
	}
	script1 := fmt.Sprintf("@insert end\nThe harbor reopened at dawn{{cite %s %q}}. A second sentence stays unchanged.", capID, quote)
	script2 := fmt.Sprintf("@insert end\nThe harbor reopened at dawn. A second sentence stays unchanged{{cite %s %q}}.", capID, quote)
	doc1, ent1, res1 := apply("rev-1", script1)
	doc2, ent2, res2 := apply("rev-2", script2)
	if got1, got2 := publicationNormalizedProse(doc1), publicationNormalizedProse(doc2); got1 != got2 {
		t.Fatalf("fixture prose differs:\nv1=%q\nv2=%q", got1, got2)
	}
	if texturewrite.ChangesNothing(res1.Doc, res1.Entities, res2.Doc, res2.Entities, "doc-cite-move") {
		t.Fatal("fixture: moved citation is classified as ChangesNothing; need a real citation correction")
	}
	publish := func(n int, title string, body, entities json.RawMessage) *PublishTextureResponse {
		t.Helper()
		resp, err := svc.PublishTexture(ctx, PublishTextureRequest{
			OwnerID: labOwner, SourceDocID: "doc-cite-move", SourceRevisionID: fmt.Sprintf("doc-cite-move-rev-%d", n),
			RevisionNumber: n, Title: title, BodyDoc: body, SourceEntities: entities,
			RequestedBy: labOwner, PublishMode: PublishModeAuto,
		})
		if err != nil {
			t.Fatalf("publish v%d: %v", n, err)
		}
		return resp
	}
	base := time.Now().UTC().Truncate(time.Second).Add(-2 * time.Hour)
	v1 := publish(1, "Harbor reopens", doc1, ent1)
	setPublicationFrontTime(t, svc, labOwner, "doc-cite-move", base)
	metaBefore, objBefore := publicationMetaOf(t, svc, labOwner, "doc-cite-move")

	v2 := publish(2, "Harbor reopens", doc2, ent2)
	if v2.Revision != 2 || !strings.HasSuffix(v2.PermalinkPath, "/v2") || v2.RoutePath != v1.RoutePath {
		t.Fatalf("v2 response = %+v; want its own /v2 permalink on the same route", v2)
	}
	metaAfter, objAfter := publicationMetaOf(t, svc, labOwner, "doc-cite-move")
	if metaAfter.FrontUpdatedAt != metaBefore.FrontUpdatedAt || !objAfter.UpdatedAt.Equal(objBefore.UpdatedAt) {
		t.Fatalf("citation-only minor update bumped front time: %q/%v -> %q/%v", metaBefore.FrontUpdatedAt, objBefore.UpdatedAt, metaAfter.FrontUpdatedAt, objAfter.UpdatedAt)
	}
	versionMeta, manifestMinor := versionMinorMarker(t, svc, labOwner, v2.PublicationVersionID)
	if !versionMeta.MinorUpdate || !manifestMinor {
		t.Fatalf("v2 minor markers = meta %v manifest %v; want both true", versionMeta.MinorUpdate, manifestMinor)
	}
	bundle, err := svc.GetPublicationBundleByRoute(ctx, v2.PermalinkPath)
	if err != nil || bundle.Payload.Revision != 2 || !strings.Contains(bundle.Artifact.Content, "second sentence") {
		t.Fatalf("v2 permalink bundle = %+v err=%v", bundle, err)
	}
}

func TestMinorUpdateClassificationBoundsAndModes(t *testing.T) {
	headline := "Harbor reopens"
	// normalized prose = headline (14) + newline (1) + paragraph (985) = 1000.
	baseBody := churnBodyDoc(t, headline, strings.Repeat("a", 985))
	if got := len(publicationNormalizedProse(baseBody)); got != 1000 {
		t.Fatalf("baseline normalized prose length = %d, want 1000", got)
	}
	prev := frontManifestFields{
		Title:   headline,
		BodyDoc: baseBody,
		Anchors: []PublicationAnchor{{Ref: types.Ref{Doc: "cap-a"}}, {Ref: types.Ref{Doc: "cap-b"}}},
	}
	check := func(name string, mode, title, prose string, anchors []PublicationAnchor, want bool) {
		t.Helper()
		got := publicationIsMinorUpdate(mode, title, churnBodyDoc(t, title, prose), anchors, prev)
		if got != want {
			t.Fatalf("%s: publicationIsMinorUpdate = %v, want %v", name, got, want)
		}
	}
	sameAnchors := prev.Anchors
	check("small copy-edit", PublishModeAuto, headline, strings.Repeat("a", 970)+strings.Repeat("b", 15), sameAnchors, true)
	check("case/whitespace title normalized", PublishModeAuto, "  HARBOR   reopens ", strings.Repeat("a", 980), sameAnchors, true)
	check("changed headline", PublishModeAuto, "Harbor stays shut", strings.Repeat("a", 985), sameAnchors, false)
	check("new distinct capture", PublishModeAuto, headline, strings.Repeat("a", 985), []PublicationAnchor{
		{Ref: types.Ref{Doc: "cap-a"}}, {Ref: types.Ref{Doc: "cap-b"}}, {Ref: types.Ref{Doc: "cap-c"}},
	}, false)
	check("owner mode", PublishModeOwner, headline, strings.Repeat("a", 985), sameAnchors, false)
	check("opinion mode", PublishModeOpinion, headline, strings.Repeat("a", 985), sameAnchors, false)
	// 49/1000 is <5% and <200 -> minor; 50/1000 is 5% -> material.
	check("49-byte delta", PublishModeAuto, headline, strings.Repeat("a", 985)+strings.Repeat("x", 49), sameAnchors, true)
	check("50-byte delta (5%)", PublishModeAuto, headline, strings.Repeat("a", 985)+strings.Repeat("x", 50), sameAnchors, false)
	// 200-byte delta is material even on a long baseline (<5% there).
	longBody := churnBodyDoc(t, headline, strings.Repeat("b", 5000))
	longPrev := prev
	longPrev.BodyDoc = longBody
	if publicationIsMinorUpdate(PublishModeAuto, headline, churnBodyDoc(t, headline, strings.Repeat("b", 5000)+strings.Repeat("y", 199)), sameAnchors, longPrev) != true {
		t.Fatal("199-byte delta on a long body classified as material")
	}
	if publicationIsMinorUpdate(PublishModeAuto, headline, churnBodyDoc(t, headline, strings.Repeat("b", 5000)+strings.Repeat("y", 200)), sameAnchors, longPrev) {
		t.Fatal("200-byte delta classified as minor")
	}
	// Missing headline/prose baselines are material, never minor.
	noTitle := prev
	noTitle.Title = ""
	if publicationIsMinorUpdate(PublishModeAuto, headline, baseBody, sameAnchors, noTitle) {
		t.Fatal("previous empty headline classified as minor baseline")
	}
	noProse := prev
	noProse.BodyDoc = nil
	if publicationIsMinorUpdate(PublishModeAuto, headline, baseBody, sameAnchors, noProse) {
		t.Fatal("previous empty prose classified as minor baseline")
	}
}

func TestPublishMinorUpdateKeepsFrontOrderAndCursorPagingConsistent(t *testing.T) {
	svc, _ := newMergeFixture(t)
	ctx := context.Background()
	base := time.Now().UTC().Truncate(time.Second).Add(-time.Hour)
	publishChurnStructured(t, svc, "paper-owner", PublishModeAuto, "doc-older", 1, "Older story", "The older story opened. "+strings.Repeat("Crews arrived. ", 40))
	publishChurnStructured(t, svc, "paper-owner", PublishModeAuto, "doc-newer", 1, "Newer story", "The newer story opened. "+strings.Repeat("Crews arrived. ", 40))
	setPublicationFrontTime(t, svc, "paper-owner", "doc-older", base)
	setPublicationFrontTime(t, svc, "paper-owner", "doc-newer", base.Add(time.Second))

	// A minor update to the older story must not move it above the newer one.
	publishChurnStructured(t, svc, "paper-owner", PublishModeAuto, "doc-older", 2, "Older story", "The older story opened. "+strings.Repeat("Crews arrived. ", 40)+" Small edit.")

	page, err := svc.ListFrontStories(ctx, 10, "")
	if err != nil {
		t.Fatalf("front: %v", err)
	}
	got := storyIDs(page)
	if len(got) != 2 || got[0] != "Newer story" || got[1] != "Older story" {
		t.Fatalf("front order after minor update = %v, want [Newer story Older story]", got)
	}
	for _, limit := range []int{1, 2} {
		var titles []string
		cursor := ""
		for i := 0; i < 6; i++ {
			p, err := svc.ListFrontStories(ctx, limit, cursor)
			if err != nil {
				t.Fatalf("limit %d page %d: %v", limit, i, err)
			}
			for _, s := range p.Stories {
				titles = append(titles, s.Title)
			}
			if cursor = p.NextCursor; cursor == "" {
				break
			}
		}
		if len(titles) != 2 || titles[0] != "Newer story" || titles[1] != "Older story" {
			t.Fatalf("paged front (limit %d) after minor update = %v", limit, titles)
		}
	}
}

func TestPublishMinorUpdateRefreshesPieceSearch(t *testing.T) {
	svc, _ := newMergeFixture(t)
	ctx := context.Background()
	prose1 := "The harbor reopened at dawn. " + strings.Repeat("Ferry crews cleared the pier. ", 30)
	publishChurnStructured(t, svc, "paper-owner", PublishModeAuto, "doc-search", 1, "Harbor reopens", prose1)
	if res, err := svc.SearchPublishedPieces(ctx, "zeppelin", 10); err != nil || len(res.Pieces) != 0 {
		t.Fatalf("search before minor update: %v %+v", err, res)
	}
	if res, err := svc.SearchPublishedPieces(ctx, "harbor", 10); err != nil || len(res.Pieces) != 1 {
		t.Fatalf("initial search: %v %+v", err, res)
	}
	// A small minor update adds one word without bumping updated_at.
	prose2 := prose1 + " A zeppelin circled the pier."
	publishChurnStructured(t, svc, "paper-owner", PublishModeAuto, "doc-search", 2, "Harbor reopens", prose2)
	if res, err := svc.SearchPublishedPieces(ctx, "zeppelin", 10); err != nil || len(res.Pieces) != 1 {
		t.Fatalf("minor update prose not searchable: %v %+v", err, res)
	}
}

func TestInternalMergeRoutesRequireHostCaller(t *testing.T) {
	svc, _ := newMergeFixture(t)
	h := NewHandler(svc)
	for name, call := range map[string]func(http.ResponseWriter, *http.Request){
		"merge":   h.HandleInternalMergePublication,
		"unmerge": h.HandleInternalUnmergePublication,
	} {
		req := httptest.NewRequest(http.MethodPost, "/internal/platform/publications/"+name, strings.NewReader(`{}`))
		w := httptest.NewRecorder()
		call(w, req)
		if w.Code != http.StatusForbidden {
			t.Fatalf("%s without host credential = %d %s, want 403", name, w.Code, w.Body.String())
		}
	}
}
