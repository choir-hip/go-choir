package platform

// Ways the Autopaper front list can fail (Cut 2 unit 2b, Reader W3a):
//
//  1. A story with several versions is listed once per version instead of
//     once, or its version count is wrong.
//  2. The order is the publications' creation order, not newest update
//     first: a story revised after another was opened must sort above it.
//  3. Paging repeats or drops a story across pages.
//  4. A hand-published Texture (publish_mode other than auto) is listed as
//     an Autopaper story; or a publication with no recorded mode is, since
//     only the guest story route records "auto".
//  7. With an owner allowlist set (CORPUSD_AUTOPAPER_OWNERS), another
//     owner's auto story is listed; or, unset, an allowed owner's story is
//     dropped.
//  8. publish_mode and owner_id are recorded on the first version only and
//     lost when a later version rewrites the publication's metadata, or a
//     later publish in another mode flips a story on or off the front.
//  5. The dek is the title, a heading or a citation marker instead of the
//     story's first paragraph.
//  6. Building the list calls a computer (a guest lookup or any outbound
//     HTTP), so the front page goes down with the paper computer.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/guestident"
	"github.com/yusefmosiah/go-choir/internal/vmctl"
)

type frontFixture struct {
	svc   *Service
	store *Store
	// stories by doc id: their bare routes.
	routes map[string]string
}

// publishStoryRevision publishes as the paper computer's story route does:
// publish_mode auto.
func publishStoryRevision(t *testing.T, svc *Service, doc string, n int, title, content string, bodyDoc json.RawMessage) *PublishTextureResponse {
	t.Helper()
	return publishAs(t, svc, "paper-owner", PublishModeAuto, doc, n, title, content, bodyDoc)
}

func publishAs(t *testing.T, svc *Service, owner, mode, doc string, n int, title, content string, bodyDoc json.RawMessage) *PublishTextureResponse {
	t.Helper()
	resp, err := svc.PublishTexture(context.Background(), PublishTextureRequest{
		OwnerID:          owner,
		SourceDocID:      doc,
		SourceRevisionID: fmt.Sprintf("%s-rev-%d", doc, n),
		RevisionNumber:   n,
		Title:            title,
		Content:          content,
		BodyDoc:          bodyDoc,
		RequestedBy:      owner,
		PublishMode:      mode,
	})
	if err != nil {
		t.Fatalf("publish %s v%d as %s/%s: %v", doc, n, owner, mode, err)
	}
	return resp
}

func frontTitles(t *testing.T, svc *Service) []string {
	t.Helper()
	page, err := svc.ListFrontStories(context.Background(), 0, "")
	if err != nil {
		t.Fatalf("front: %v", err)
	}
	return storyIDs(page)
}

func hasTitle(titles []string, title string) bool {
	for _, got := range titles {
		if got == title {
			return true
		}
	}
	return false
}

// setPublicationUpdatedAt spaces the fixture's publications a second apart.
// og_objects.updated_at is a DATETIME (seconds), so publishes inside one
// test second tie; the fixture sets the times instead of sleeping.
func setPublicationUpdatedAt(t *testing.T, store *Store, ownerID, doc string, at time.Time) {
	t.Helper()
	ident, err := publicationIdentityFor(ownerID, doc)
	if err != nil {
		t.Fatalf("identity: %v", err)
	}
	if _, err := store.corpus().Exec(`UPDATE og_objects SET updated_at = ? WHERE canonical_id = ?`, at.UTC(), ident.CanonicalID); err != nil {
		t.Fatalf("set updated_at: %v", err)
	}
}

// newFrontFixture publishes three stories: harbor (three versions, last
// revised), bridge and canal (one version each, canal opened after bridge).
func newFrontFixture(t *testing.T) frontFixture {
	t.Helper()
	store, root := openTestPlatformStore(t)
	svc := NewService(store, filepath.Join(root, "artifacts"), filepath.Join(root, "signing.key"))
	routes := map[string]string{}

	harborDoc := json.RawMessage(`{"schema":"choir.texture_doc.v1","doc":{"type":"doc","attrs":{"id":"doc-harbor"},"content":[
		{"type":"heading","attrs":{"id":"h1","level":1},"content":[{"type":"text","text":"Harbor reopens"}]},
		{"type":"paragraph","attrs":{"id":"p1"},"content":[{"type":"text","text":"The harbor reopened at dawn after a week of storms."}]},
		{"type":"paragraph","attrs":{"id":"p2"},"content":[{"type":"text","text":"Ferries resume Monday."}]}]}}`)

	routes["doc-harbor"] = publishStoryRevision(t, svc, "doc-harbor", 1, "Harbor reopens", "The harbor may reopen.", nil).RoutePath
	routes["doc-bridge"] = publishStoryRevision(t, svc, "doc-bridge", 1, "Bridge closes", "# Bridge closes\n\nThe old bridge closed for repairs.\n\nDetours run north.", nil).RoutePath
	routes["doc-canal"] = publishStoryRevision(t, svc, "doc-canal", 1, "Canal dredged", "Dredging began on the canal.", nil).RoutePath
	publishStoryRevision(t, svc, "doc-harbor", 2, "Harbor reopens", "The harbor reopens at dawn.", nil)
	publishStoryRevision(t, svc, "doc-harbor", 3, "Harbor reopens", "", harborDoc)

	base := time.Now().UTC().Truncate(time.Second).Add(-time.Hour)
	setPublicationUpdatedAt(t, store, "paper-owner", "doc-bridge", base)
	setPublicationUpdatedAt(t, store, "paper-owner", "doc-canal", base.Add(time.Second))
	setPublicationUpdatedAt(t, store, "paper-owner", "doc-harbor", base.Add(2*time.Second))
	return frontFixture{svc: svc, store: store, routes: routes}
}

func storyIDs(page *FrontPage) []string {
	out := make([]string, 0, len(page.Stories))
	for _, s := range page.Stories {
		out = append(out, s.Title)
	}
	return out
}

// Failure modes 1, 2 and 5.
func TestFrontListsEachStoryOnceNewestFirst(t *testing.T) {
	f := newFrontFixture(t)
	page, err := f.svc.ListFrontStories(context.Background(), 0, "")
	if err != nil {
		t.Fatalf("front: %v", err)
	}
	got := storyIDs(page)
	want := []string{"Harbor reopens", "Canal dredged", "Bridge closes"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("front order = %v, want %v", got, want)
	}
	if page.NextCursor != "" {
		t.Fatalf("one page holds every story, next cursor = %q", page.NextCursor)
	}
	harbor := page.Stories[0]
	if harbor.VersionCount != 3 || harbor.LatestRevision != 3 {
		t.Fatalf("harbor versions = %d latest = %d, want 3 and 3", harbor.VersionCount, harbor.LatestRevision)
	}
	if harbor.Route.Bare != f.routes["doc-harbor"] || harbor.Route.Permalink != f.routes["doc-harbor"]+"/v3" {
		t.Fatalf("harbor route = %+v, bare %q", harbor.Route, f.routes["doc-harbor"])
	}
	if harbor.Dek != "The harbor reopened at dawn after a week of storms." {
		t.Fatalf("harbor dek = %q, want its first paragraph", harbor.Dek)
	}
	if harbor.UpdatedAt.IsZero() || harbor.PublicationID == "" {
		t.Fatalf("harbor row = %+v", harbor)
	}
	bridge := page.Stories[2]
	if bridge.VersionCount != 1 || bridge.Route.Permalink != f.routes["doc-bridge"]+"/v1" {
		t.Fatalf("bridge row = %+v", bridge)
	}
	if bridge.Dek != "The old bridge closed for repairs." {
		t.Fatalf("bridge dek = %q, want its first paragraph after the heading", bridge.Dek)
	}

	// The latest version a row names is the one the bare link serves.
	bundle := readBundle(t, f.svc, harbor.Route.Bare)
	if bundle.Nav.Latest != harbor.LatestRevision || bundle.Payload.Revision != harbor.LatestRevision {
		t.Fatalf("bare link serves v%d (latest %d), row says v%d", bundle.Payload.Revision, bundle.Nav.Latest, harbor.LatestRevision)
	}
}

// Failure mode 3.
func TestFrontPagesWithoutRepeatsOrGaps(t *testing.T) {
	f := newFrontFixture(t)
	var titles []string
	cursor := ""
	for i := 0; i < 5; i++ {
		page, err := f.svc.ListFrontStories(context.Background(), 1, cursor)
		if err != nil {
			t.Fatalf("page %d: %v", i, err)
		}
		if len(page.Stories) != 1 {
			t.Fatalf("page %d has %d stories, want 1", i, len(page.Stories))
		}
		titles = append(titles, page.Stories[0].Title)
		cursor = page.NextCursor
		if cursor == "" {
			break
		}
	}
	want := []string{"Harbor reopens", "Canal dredged", "Bridge closes"}
	if fmt.Sprint(titles) != fmt.Sprint(want) {
		t.Fatalf("paged titles = %v, want %v", titles, want)
	}
	if _, err := f.svc.ListFrontStories(context.Background(), 1, "not-a-cursor"); err != ErrInvalidFrontCursor {
		t.Fatalf("bad cursor err = %v, want ErrInvalidFrontCursor", err)
	}
}

// Failure mode 4: a Texture the owner published by hand, or a publication
// with no recorded mode, never reaches the front.
func TestFrontSkipsHandPublishedTextures(t *testing.T) {
	f := newFrontFixture(t)
	publishAs(t, f.svc, "paper-owner", PublishModeOwner, "doc-essay", 1, "An essay", "Hand published.", nil)
	publishAs(t, f.svc, "paper-owner", "", "doc-unmarked", 1, "Unmarked", "No mode given.", nil)
	titles := frontTitles(t, f.svc)
	if hasTitle(titles, "An essay") || hasTitle(titles, "Unmarked") {
		t.Fatalf("a non-story publication is listed: %v", titles)
	}
	want := []string{"Harbor reopens", "Canal dredged", "Bridge closes"}
	if fmt.Sprint(titles) != fmt.Sprint(want) {
		t.Fatalf("front = %v, want %v", titles, want)
	}
	if _, err := f.svc.PublishTexture(context.Background(), PublishTextureRequest{OwnerID: "paper-owner", SourceDocID: "doc-odd",
		SourceRevisionID: "doc-odd-rev-1", RevisionNumber: 1, Title: "Odd", Content: "x", PublishMode: "manual"}); err == nil {
		t.Fatalf("an unknown publish_mode was accepted")
	}
}

// Failure mode 7: the owner allowlist.
func TestFrontOwnerAllowlist(t *testing.T) {
	f := newFrontFixture(t)
	publishAs(t, f.svc, "other-owner", PublishModeAuto, "doc-rival", 1, "Rival story", "Another computer's story.", nil)
	if titles := frontTitles(t, f.svc); !hasTitle(titles, "Rival story") || len(titles) != 4 {
		t.Fatalf("no allowlist: every auto story is listed, got %v", titles)
	}
	f.svc.SetAutopaperOwners(ParseAutopaperOwners(" paper-owner , ,"))
	titles := frontTitles(t, f.svc)
	if hasTitle(titles, "Rival story") {
		t.Fatalf("another owner's auto story is listed under the allowlist: %v", titles)
	}
	if want := []string{"Harbor reopens", "Canal dredged", "Bridge closes"}; fmt.Sprint(titles) != fmt.Sprint(want) {
		t.Fatalf("allowlisted front = %v, want %v", titles, want)
	}
	f.svc.SetAutopaperOwners(nil)
	if titles := frontTitles(t, f.svc); len(titles) != 4 {
		t.Fatalf("cleared allowlist: front = %v, want 4 stories", titles)
	}
}

func TestLoadConfigReadsAutopaperOwners(t *testing.T) {
	t.Setenv("CORPUSD_AUTOPAPER_OWNERS", "paper-owner, second-owner")
	cfg, err := LoadConfig()
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if got := ParseAutopaperOwners(cfg.AutopaperOwnersRaw); fmt.Sprint(got) != "[paper-owner second-owner]" {
		t.Fatalf("autopaper owners = %v", got)
	}
	if got := ParseAutopaperOwners(""); len(got) != 0 {
		t.Fatalf("unset allowlist parsed to %v", got)
	}
}

// Failure mode 8: the mode and owner set by the first version stay on the
// publication through later versions.
func TestPublishModeAndOwnerPersistAcrossVersions(t *testing.T) {
	f := newFrontFixture(t)
	publicationMeta := func(owner, doc string) frontPublicationMeta {
		t.Helper()
		ident, err := publicationIdentityFor(owner, doc)
		if err != nil {
			t.Fatalf("identity: %v", err)
		}
		obj, err := f.svc.ogStore().GetObject(context.Background(), ident.CanonicalID)
		if err != nil {
			t.Fatalf("get publication: %v", err)
		}
		var meta frontPublicationMeta
		if err := json.Unmarshal(obj.Metadata, &meta); err != nil {
			t.Fatalf("decode: %v", err)
		}
		return meta
	}
	// harbor has three auto versions.
	if meta := publicationMeta("paper-owner", "doc-harbor"); meta.PublishMode != PublishModeAuto || meta.OwnerID != "paper-owner" {
		t.Fatalf("harbor after v3: publish_mode %q owner_id %q", meta.PublishMode, meta.OwnerID)
	}
	// A later version in another mode does not change the story's mode.
	publishAs(t, f.svc, "paper-owner", PublishModeOwner, "doc-harbor", 4, "Harbor reopens", "The harbor is open.", nil)
	if meta := publicationMeta("paper-owner", "doc-harbor"); meta.PublishMode != PublishModeAuto || meta.OwnerID != "paper-owner" {
		t.Fatalf("harbor after an owner-mode v4: publish_mode %q owner_id %q", meta.PublishMode, meta.OwnerID)
	}
	publishAs(t, f.svc, "paper-owner", PublishModeOwner, "doc-essay", 1, "An essay", "Hand published.", nil)
	publishAs(t, f.svc, "paper-owner", PublishModeAuto, "doc-essay", 2, "An essay", "Hand published, revised.", nil)
	if meta := publicationMeta("paper-owner", "doc-essay"); meta.PublishMode != PublishModeOwner || meta.OwnerID != "paper-owner" {
		t.Fatalf("essay after an auto-mode v2: publish_mode %q owner_id %q", meta.PublishMode, meta.OwnerID)
	}
	titles := frontTitles(t, f.svc)
	if hasTitle(titles, "An essay") || !hasTitle(titles, "Harbor reopens") {
		t.Fatalf("front after mixed-mode versions = %v", titles)
	}
}

type failingGuestLookup struct{ t *testing.T }

func (g failingGuestLookup) LookupGuestContext(context.Context, guestident.Identity) (*vmctl.GuestOwnership, error) {
	g.t.Fatalf("front list looked up a guest computer")
	return nil, nil
}

type failingTransport struct{ t *testing.T }

func (f failingTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	f.t.Fatalf("front list made an outbound request to %s", r.URL)
	return nil, fmt.Errorf("no outbound requests")
}

// Failure mode 6: the corpusd route answers from Store B with no guest
// lookup and no outbound HTTP.
func TestFrontRouteNeverCallsAComputer(t *testing.T) {
	f := newFrontFixture(t)
	handler := NewHandler(f.svc)
	if err := handler.ConfigureGuestBinding(failingGuestLookup{t: t}); err != nil {
		t.Fatalf("configure guest binding: %v", err)
	}
	saved := http.DefaultTransport
	http.DefaultTransport = failingTransport{t: t}
	defer func() { http.DefaultTransport = saved }()

	denied := httptest.NewRecorder()
	handler.HandleInternalFrontStories(denied, httptest.NewRequest(http.MethodGet, "/internal/platform/publications/front", nil))
	if denied.Code != http.StatusForbidden {
		t.Fatalf("missing internal caller: got %d", denied.Code)
	}

	req := httptest.NewRequest(http.MethodGet, "/internal/platform/publications/front?limit=2", nil)
	req.Header.Set("X-Internal-Caller", "true")
	w := httptest.NewRecorder()
	handler.HandleInternalFrontStories(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("front status %d body %s", w.Code, w.Body.String())
	}
	var page FrontPage
	if err := json.NewDecoder(w.Body).Decode(&page); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(page.Stories) != 2 || page.NextCursor == "" || page.Stories[0].VersionCount != 3 {
		t.Fatalf("front page = %+v", page)
	}

	bad := httptest.NewRequest(http.MethodGet, "/internal/platform/publications/front?cursor=%21", nil)
	bad.Header.Set("X-Internal-Caller", "true")
	badW := httptest.NewRecorder()
	handler.HandleInternalFrontStories(badW, bad)
	if badW.Code != http.StatusBadRequest {
		t.Fatalf("bad cursor status %d", badW.Code)
	}
}

// The front list's updated_at is the latest version's published_at (the
// instant a version was published), not the publication row's og_objects
// updated_at. The row's column orders and pages the list and any write to the
// publication object may move it; the story's shown time does not move with
// it. The paper publication probe (a host script) reads this field as "when the paper last
// published", so a write that is not a publication must not move it.
func TestFrontUpdatedAtIsThePublishTimeNotTheRowsWriteTime(t *testing.T) {
	f := newFrontFixture(t)
	read := func() map[string]time.Time {
		page, err := f.svc.ListFrontStories(context.Background(), 0, "")
		if err != nil {
			t.Fatalf("front: %v", err)
		}
		out := map[string]time.Time{}
		for _, s := range page.Stories {
			out[s.Title] = s.UpdatedAt
		}
		return out
	}
	before := read()
	published := before["Bridge closes"]
	if published.IsZero() || time.Since(published) > time.Hour {
		t.Fatalf("bridge shows %v, want the instant it was published (just now), not the fixture's row time an hour back", published)
	}
	// A non-publication write: the publication row is touched a day ahead.
	setPublicationUpdatedAt(t, f.store, "paper-owner", "doc-bridge", time.Now().UTC().Add(24*time.Hour))
	after := read()
	if !after["Bridge closes"].Equal(published) {
		t.Fatalf("bridge updated_at moved from %v to %v on a write that published nothing", published, after["Bridge closes"])
	}
}
