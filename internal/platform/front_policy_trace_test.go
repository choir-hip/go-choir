package platform

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

// Disposable fixture traces for the current front-page policy:
//   - multi-section membership and primary selection (a sports story can be
//     in World and/or U.S. as well as the dedicated Sports section);
//   - fallback placement when no threshold is reached;
//   - legacy scores-file compatibility (only four legacy sections, no
//     dedicated sports list);
//   - same-event publication eligibility (distinct documents are independent
//     publications; only an explicit merge hides one).

func pinFrontPublicationTime(t *testing.T, store *Store, owner, doc string, at time.Time) {
	t.Helper()
	ident, err := publicationIdentityFor(owner, doc)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.corpus().Exec(`UPDATE og_objects SET updated_at=$1,
		metadata=jsonb_set(metadata::jsonb, '{front_updated_at}', to_jsonb($2::text))::text
		WHERE canonical_id=$3`, at.UTC(), at.UTC().Format(time.RFC3339Nano), ident.CanonicalID); err != nil {
		t.Fatalf("pin front time %s: %v", doc, err)
	}
}

func sectionTitles(t *testing.T, svc *Service, section string) []string {
	t.Helper()
	page, err := svc.ListFrontStoriesInSection(context.Background(), 100, "", section)
	if err != nil {
		t.Fatalf("section %q: %v", section, err)
	}
	return storyIDs(page)
}

func TestFrontSportsRoutingMultiMembershipFallbackAndLegacyPolicy(t *testing.T) {
	store, root := openTestPlatformStore(t)
	svc := NewService(store, filepath.Join(root, "artifacts"), filepath.Join(root, "signing.key"))
	base := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	clock := base.Add(time.Hour)
	svc.frontClock = func() time.Time { return clock }
	svc.SetAutopaperOwners([]string{"paper-owner"})

	publish := func(doc, title string, at time.Time) *PublishTextureResponse {
		res := publishStoryRevision(t, svc, doc, 1, title, title+" reported today.", nil)
		pinFrontPublicationTime(t, store, "paper-owner", doc, at)
		return res
	}
	league := publish("doc-league", "League final", base.Add(4*time.Second))
	cross := publish("doc-cross", "Cross-border cup", base.Add(3*time.Second))
	watch := publish("doc-watch", "Watch guide", base.Add(2*time.Second))
	stadium := publish("doc-stadium", "Stadium bill", base.Add(1*time.Second))

	raw := houseScoresBody(t, map[string]any{
		league.PublicationID: map[string]any{
			"revision": 1, "prominence": 0.5,
			"section_p": map[string]any{"sports": 0.93, "world": 0.55, "us": 0.20},
		},
		cross.PublicationID: map[string]any{
			"revision": 1, "prominence": 0.5,
			"section_p": map[string]any{"world": 0.81, "us": 0.73, "sports": 0.66},
		},
		watch.PublicationID: map[string]any{
			"revision": 1, "prominence": 0.5,
			"section_p": map[string]any{"sports": 0.44, "culture": 0.42, "us": 0.10},
		},
		stadium.PublicationID: map[string]any{
			"revision": 1, "prominence": 0.5,
			"section_p": map[string]any{"us": 0.82, "politics": 0.75, "sports": 0.62},
		},
	})
	scorePath, _ := writeImmutableScoreFile(t, t.TempDir(), "scores.json", raw, clock.Add(-time.Minute))
	svc.SetFrontImportancePath(scorePath)

	front, err := svc.ListFrontStories(context.Background(), 100, "")
	if err != nil {
		t.Fatal(err)
	}
	byTitle := map[string]FrontStory{}
	for _, s := range front.Stories {
		byTitle[s.Title] = s
	}
	resolved := map[string]struct {
		section  string
		sections []string
		fallback bool
	}{
		"League final":     {"sports", []string{"world", "sports"}, false},
		"Cross-border cup": {"world", []string{"world", "us", "sports"}, false},
		"Watch guide":      {"sports", []string{"sports"}, true},
		"Stadium bill":     {"us", []string{"us", "politics", "sports"}, false},
	}
	for title, want := range resolved {
		got := byTitle[title]
		if got.Section != want.section || !sameStringSlice(got.Sections, want.sections) || got.SectionFallback != want.fallback {
			t.Fatalf("%s resolved section=%q sections=%v fallback=%v, want %+v", title, got.Section, got.Sections, got.SectionFallback, want)
		}
	}
	if got, want := fmt.Sprint(sectionTitles(t, svc, "world")), "[League final Cross-border cup]"; got != want {
		t.Fatalf("world = %s, want %s", got, want)
	}
	if got, want := fmt.Sprint(sectionTitles(t, svc, "us")), "[Cross-border cup Stadium bill]"; got != want {
		t.Fatalf("us = %s, want %s", got, want)
	}
	if got, want := fmt.Sprint(sectionTitles(t, svc, "sports")), "[League final Cross-border cup Watch guide Stadium bill]"; got != want {
		t.Fatalf("sports = %s, want %s", got, want)
	}
	if got, want := fmt.Sprint(sectionTitles(t, svc, "politics")), "[Stadium bill]"; got != want {
		t.Fatalf("politics = %s, want %s", got, want)
	}
	if got := sectionTitles(t, svc, "culture"); len(got) != 0 {
		t.Fatalf("culture = %v, want empty", got)
	}
	// Evidence of current policy: a sports story can have World or U.S. as its
	// primary section and still be a member of the dedicated Sports section;
	// multi-membership is threshold policy, not a routing bug.
	if cross := byTitle["Cross-border cup"]; cross.Section != "world" || !sectionContains(cross.Sections, "sports") {
		t.Fatalf("cross-border sports story policy = %+v", cross)
	}
	if stadium := byTitle["Stadium bill"]; stadium.Section != "us" || !sectionContains(stadium.Sections, "sports") {
		t.Fatalf("political sports story policy = %+v", stadium)
	}

	// Legacy scores file (no section list) only resolves the four legacy
	// sections; a legacy "sports" label is dropped and the dedicated sports
	// filter is refused, as existing compatibility policy.
	legacyRaw, err := json.Marshal(map[string]any{
		"version": 1,
		"scores": map[string]any{
			league.PublicationID:  map[string]any{"revision": 1, "section": "sports"},
			cross.PublicationID:   map[string]any{"revision": 1, "section": "world"},
			watch.PublicationID:   map[string]any{"revision": 1, "section": "us_politics"},
			stadium.PublicationID: map[string]any{"revision": 1, "section": "sports"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	legacyPath, _ := writeImmutableScoreFile(t, t.TempDir(), "scores-legacy.json", legacyRaw, clock.Add(-time.Minute))
	svc.SetFrontImportancePath(legacyPath)
	legacyPage, err := svc.ListFrontStories(context.Background(), 100, "")
	if err != nil {
		t.Fatal(err)
	}
	legacyByTitle := map[string]FrontStory{}
	for _, s := range legacyPage.Stories {
		legacyByTitle[s.Title] = s
	}
	if got := legacyByTitle["League final"]; got.Section != "" || len(got.Sections) != 0 {
		t.Fatalf("legacy sports label = %+v, want dropped", got)
	}
	if got := legacyByTitle["Cross-border cup"]; got.Section != "world" || !sameStringSlice(got.Sections, []string{"world"}) {
		t.Fatalf("legacy world label = %+v", got)
	}
	if got := legacyByTitle["Watch guide"]; got.Section != "us_politics" || !sameStringSlice(got.Sections, []string{"us_politics"}) {
		t.Fatalf("legacy us_politics label = %+v", got)
	}
	if got, want := fmt.Sprint(sectionTitles(t, svc, "world")), "[Cross-border cup]"; got != want {
		t.Fatalf("legacy world section = %s, want %s", got, want)
	}
	if _, err := svc.ListFrontStoriesInSection(context.Background(), 100, "", "sports"); !errors.Is(err, ErrInvalidFrontSection) {
		t.Fatalf("legacy sports filter err = %v, want ErrInvalidFrontSection", err)
	}
}

func TestFrontSameEventDuplicateEligibilityPolicy(t *testing.T) {
	store, root := openTestPlatformStore(t)
	svc := NewService(store, filepath.Join(root, "artifacts"), filepath.Join(root, "signing.key"))
	base := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	clock := base.Add(time.Hour)
	svc.frontClock = func() time.Time { return clock }
	svc.SetAutopaperOwners([]string{"paper-owner"})

	// Two distinct publications from two source documents cover the same
	// event with the same title and body; a third publication is a newer
	// revision of the first, not a sibling.
	guardian := publishStoryRevision(t, svc, "doc-protest-guardian", 1, "Tel Aviv protest draws thousands", "Thousands gathered in Tel Aviv on Saturday.", nil)
	wire := publishStoryRevision(t, svc, "doc-protest-wire", 1, "Tel Aviv protest draws thousands", "Thousands gathered in Tel Aviv on Saturday.", nil)
	revised := publishStoryRevision(t, svc, "doc-protest-guardian", 2, "Tel Aviv protest draws thousands", "Thousands gathered in Tel Aviv on Saturday, organizers said.", nil)
	control := publishStoryRevision(t, svc, "doc-jerusalem-control", 1, "Jerusalem vigil held", "A smaller vigil was held in Jerusalem.", nil)
	pinFrontPublicationTime(t, store, "paper-owner", "doc-protest-guardian", base.Add(3*time.Second))
	pinFrontPublicationTime(t, store, "paper-owner", "doc-protest-wire", base.Add(2*time.Second))
	pinFrontPublicationTime(t, store, "paper-owner", "doc-jerusalem-control", base.Add(1*time.Second))
	if guardian.PublicationID != revised.PublicationID || guardian.PublicationID == wire.PublicationID {
		t.Fatalf("fixture identities: guardian=%s revised=%s wire=%s", guardian.PublicationID, revised.PublicationID, wire.PublicationID)
	}

	raw := houseScoresBody(t, map[string]any{
		guardian.PublicationID: map[string]any{"revision": 2, "prominence": 0.6, "section_p": map[string]any{"world": 0.9, "politics": 0.8}},
		wire.PublicationID:     map[string]any{"revision": 1, "prominence": 0.6, "section_p": map[string]any{"world": 0.9, "politics": 0.8}},
		control.PublicationID:  map[string]any{"revision": 1, "prominence": 0.4, "section_p": map[string]any{"world": 0.9}},
	})
	scorePath, _ := writeImmutableScoreFile(t, t.TempDir(), "scores.json", raw, clock.Add(-time.Minute))
	svc.SetFrontImportancePath(scorePath)

	frontTitles := func() []string {
		page, err := svc.ListFrontStoriesInSection(context.Background(), 100, "", "")
		if err != nil {
			t.Fatal(err)
		}
		return storyIDs(page)
	}
	worldTitles := func() []string {
		return sectionTitles(t, svc, "world")
	}
	if got := frontTitles(); fmt.Sprint(got) != "[Tel Aviv protest draws thousands Tel Aviv protest draws thousands Jerusalem vigil held]" {
		t.Fatalf("front before merge = %v", got)
	}
	if got := worldTitles(); fmt.Sprint(got) != "[Tel Aviv protest draws thousands Tel Aviv protest draws thousands Jerusalem vigil held]" {
		t.Fatalf("world before merge = %v", got)
	}
	page, err := svc.ListFrontStoriesInSection(context.Background(), 100, "", "world")
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	var sibling FrontStory
	for _, s := range page.Stories {
		counts[s.PublicationID]++
		if s.PublicationID == wire.PublicationID {
			sibling = s
		}
	}
	if counts[guardian.PublicationID] != 1 || counts[wire.PublicationID] != 1 || len(page.Stories) != 3 {
		t.Fatalf("same-event eligibility before merge counts=%v stories=%d", counts, len(page.Stories))
	}
	if sibling.LatestRevision != 1 || sibling.VersionCount != 1 {
		t.Fatalf("wire sibling = %+v", sibling)
	}
	for _, s := range page.Stories {
		if s.PublicationID == guardian.PublicationID && (s.LatestRevision != 2 || s.VersionCount != 2) {
			t.Fatalf("revised publication = %+v, want one publication v2", s)
		}
	}

	// Current policy: same-event siblings stay eligible until an explicit
	// operator merge marks one duplicate state=merged.
	if _, err := svc.MergeDuplicatePublication(context.Background(), MergeDuplicateRequest{
		DuplicatePublicationID: wire.PublicationID, SurvivorPublicationID: guardian.PublicationID,
		Reason: "same Tel Aviv protest", ActorID: "operator-policy-trace",
	}); err != nil {
		t.Fatalf("merge duplicate: %v", err)
	}
	if got := frontTitles(); fmt.Sprint(got) != "[Tel Aviv protest draws thousands Jerusalem vigil held]" {
		t.Fatalf("front after merge = %v", got)
	}
	if got := worldTitles(); fmt.Sprint(got) != "[Tel Aviv protest draws thousands Jerusalem vigil held]" {
		t.Fatalf("world after merge = %v", got)
	}
	if _, err := svc.UnmergeDuplicatePublication(context.Background(), UnmergeDuplicateRequest{DuplicatePublicationID: wire.PublicationID, ActorID: "operator-policy-trace"}); err != nil {
		t.Fatalf("unmerge duplicate: %v", err)
	}
	if got := worldTitles(); len(got) != 3 {
		t.Fatalf("world after unmerge = %v, want 3 stories", got)
	}
}
