package platform

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/editorial"
	"github.com/yusefmosiah/go-choir/internal/frontrank"
	"github.com/yusefmosiah/go-choir/internal/sectionlist"
)

// Editorial replay against the real production section-filtered front list
// with the live scores-file overlay. The disposable production-schema fixture
// is mutated through PublishTexture; the same immutable scores file bytes and
// SHA-256 identity are supplied to production (sealed file path) and editorial
// replay (ScoreOverlay snapshot) at one fixed head and explicit clock.

func writeImmutableScoreFile(t *testing.T, dir, name string, raw []byte, modTime time.Time) (string, string) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, raw, 0o444); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, modTime, modTime); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return path, shaHex(got)
}

func houseScoresBody(t *testing.T, rows map[string]any) []byte {
	t.Helper()
	house := sectionlist.House()
	pub := house.Published()
	hashes := map[string]string{}
	for i, e := range pub.Entries {
		hashes[house.Sections[i].ID] = e.Hash
	}
	// Translate symbolic section ids in SectionP to question hashes.
	out := map[string]any{}
	for pubID, raw := range rows {
		row := raw.(map[string]any)
		if probs, ok := row["section_p"].(map[string]any); ok {
			byHash := map[string]any{}
			for id, v := range probs {
				h, ok := hashes[id]
				if !ok {
					t.Fatalf("unknown section id %q", id)
				}
				byHash[h] = v
			}
			row["section_p"] = byHash
		}
		out[pubID] = row
	}
	raw, err := json.Marshal(map[string]any{"version": 1, "section_list": pub, "scores": out})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func compareWitnessToProduction(t *testing.T, label string, w editorial.Witness, rows []FrontStory) {
	t.Helper()
	prod := map[string]FrontStory{}
	for _, st := range rows {
		if _, dup := prod[st.PublicationID]; dup {
			t.Fatalf("%s: duplicate production story %s", label, st.PublicationID)
		}
		prod[st.PublicationID] = st
	}
	if len(prod) != len(w.Stories) {
		t.Fatalf("%s: production %d stories, editorial %d\nproduction=%v\neditorial=%v", label, len(prod), len(w.Stories), prod, w.Stories)
	}
	rankRows := make([]frontrank.Row, 0, len(rows))
	for _, st := range rows {
		rankRows = append(rankRows, frontRowOf(st))
	}
	scored := frontrank.RankScored(rankRows)
	if len(scored) != len(w.Stories) {
		t.Fatalf("%s: ranked production %d != witness %d", label, len(scored), len(w.Stories))
	}
	for i, sc := range scored {
		ws := w.Stories[i]
		st, ok := prod[ws.PublicationID]
		if !ok {
			t.Fatalf("%s: witness story %s not in production set", label, ws.PublicationID)
		}
		if sc.Row.PublicationID != ws.PublicationID || ws.Rank != i+1 {
			t.Fatalf("%s: rank %d editorial=%s production=%s", label, i+1, ws.PublicationID, sc.Row.PublicationID)
		}
		if ws.Title != st.Title || ws.Route.Bare != st.Route.Bare || ws.Route.Permalink != st.Route.Permalink {
			t.Fatalf("%s/%s title/route editorial=%q/%+v production=%q/%+v", label, ws.PublicationID, ws.Title, ws.Route, st.Title, st.Route)
		}
		if !ws.UpdatedAt.Equal(st.UpdatedAt) || ws.VersionCount != st.VersionCount || ws.LatestRevision != st.LatestRevision {
			t.Fatalf("%s/%s time/version editorial=%s/%d/%d production=%s/%d/%d", label, ws.PublicationID, ws.UpdatedAt, ws.VersionCount, ws.LatestRevision, st.UpdatedAt, st.VersionCount, st.LatestRevision)
		}
		if ws.RevisionID != publicationVersionID(st.PublicationID, st.LatestRevision) || ws.RevisionCanonicalID != st.latestVersionID {
			t.Fatalf("%s/%s revision identity editorial=%s/%s production=%s/%s", label, ws.PublicationID, ws.RevisionID, ws.RevisionCanonicalID, publicationVersionID(st.PublicationID, st.LatestRevision), st.latestVersionID)
		}
		if (ws.Prominence == nil) != (st.Prominence == nil) || (ws.Prominence != nil && *ws.Prominence != *st.Prominence) ||
			ws.ProminencePresent != (st.Prominence != nil) {
			t.Fatalf("%s/%s prominence editorial=%v/%v production=%v", label, ws.PublicationID, showFloat(ws.Prominence), ws.ProminencePresent, showFloat(st.Prominence))
		}
		if ws.Promo != st.Promo || ws.Section != st.Section || !sameStringSlice(ws.Sections, st.Sections) || ws.SectionFallback != st.SectionFallback {
			t.Fatalf("%s/%s overlay editorial promo=%v section=%q sections=%v fallback=%v production promo=%v section=%q sections=%v fallback=%v",
				label, ws.PublicationID, ws.Promo, ws.Section, ws.Sections, ws.SectionFallback, st.Promo, st.Section, st.Sections, st.SectionFallback)
		}
		if !intPtrEqual(ws.SourceCount, st.SourceCount) || !intPtrEqual(ws.Words, st.Words) {
			t.Fatalf("%s/%s depth editorial=%v/%v production=%v/%v", label, ws.PublicationID, ws.SourceCount, ws.Words, st.SourceCount, st.Words)
		}
		if math.Float64bits(ws.Score) != math.Float64bits(sc.Score) || ws.ScoreKnown != sc.Known || ws.Demoted != sc.Demoted || ws.ByProminence != sc.ByProminence {
			t.Fatalf("%s/%s score editorial=%v/%v/%v/%v production=%v/%v/%v/%v", label, ws.PublicationID, ws.Score, ws.ScoreKnown, ws.Demoted, ws.ByProminence, sc.Score, sc.Known, sc.Demoted, sc.ByProminence)
		}
		if ws.Lead != (i == 0 && sc.Row.CanLead()) || ws.LeadEligible != sc.Row.CanLead() {
			t.Fatalf("%s/%s lead editorial=%v/%v production=%v", label, ws.PublicationID, ws.Lead, ws.LeadEligible, sc.Row.CanLead())
		}
	}
}

func sameStringSlice(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func fetchAllSectionPages(t *testing.T, svc *Service, limit int, section string) []FrontStory {
	t.Helper()
	var all []FrontStory
	seen := map[string]bool{}
	cursor := ""
	lastUpdated := time.Time{}
	for i := 0; i < 100; i++ {
		page, err := svc.ListFrontStoriesInSection(context.Background(), limit, cursor, section)
		if err != nil {
			t.Fatalf("section %q page %d: %v", section, i, err)
		}
		for _, st := range page.Stories {
			if seen[st.PublicationID] {
				t.Fatalf("section %q page %d repeated %s", section, i, st.PublicationID)
			}
			seen[st.PublicationID] = true
			if !sectionContains(st.Sections, section) {
				t.Fatalf("section %q returned non-member %s sections=%v", section, st.PublicationID, st.Sections)
			}
			if i > 0 && st.UpdatedAt.After(lastUpdated) {
				t.Fatalf("section %q page %d order regressed: %s after %s", section, i, st.UpdatedAt, lastUpdated)
			}
			lastUpdated = st.UpdatedAt
			all = append(all, st)
		}
		cursor = page.NextCursor
		if cursor == "" {
			return all
		}
	}
	t.Fatalf("section %q pagination did not terminate", section)
	return nil
}

func sectionContains(sections []string, want string) bool {
	for _, s := range sections {
		if s == want {
			return true
		}
	}
	return false
}

func TestEditorialReplayMatchesProductionSectionOverlayPaginationAndIdentity(t *testing.T) {
	f := newEditorialReplayFixture(t)
	base := f.base
	clock := base.Add(3 * time.Hour)

	bodyStory := json.RawMessage(`{"schema":"choir.texture_doc.v1","doc":{"type":"doc","attrs":{"id":"doc-harbor"},"content":[
		{"type":"heading","attrs":{"id":"h1","level":1},"content":[{"type":"text","text":"Harbor reopens"}]},
		{"type":"paragraph","attrs":{"id":"p1"},"content":[{"type":"text","text":"Dredging and ferries resumed after storms."}]}]}}`)

	pubHarbor := f.publish(PublishTextureRequest{
		OwnerID: "paper-owner", SourceDocID: "doc-harbor", SourceRevisionID: "doc-harbor-rev-1", RevisionNumber: 1,
		Title: "Harbor reopens", Content: "The harbor reopened after storms.", PublishMode: PublishModeAuto,
		Prominence: testFloatPtr(0.8),
	}, base.Add(1*time.Second))
	f.publish(PublishTextureRequest{
		OwnerID: "paper-owner", SourceDocID: "doc-harbor", SourceRevisionID: "doc-harbor-rev-2", RevisionNumber: 2,
		Title: "Harbor reopens", BodyDoc: bodyStory, PublishMode: PublishModeAuto,
		Prominence: testFloatPtr(0.2),
	}, base.Add(2*time.Second))
	pubBridge := f.publish(PublishTextureRequest{
		OwnerID: "paper-owner", SourceDocID: "doc-bridge", SourceRevisionID: "doc-bridge-rev-1", RevisionNumber: 1,
		Title: "Bridge closes", Content: "The bridge closed for repairs and detours run north.", PublishMode: PublishModeAuto,
		Prominence: testFloatPtr(0.7),
	}, base.Add(3*time.Second))
	pubCanal := f.publish(PublishTextureRequest{
		OwnerID: "paper-owner", SourceDocID: "doc-canal", SourceRevisionID: "doc-canal-rev-1", RevisionNumber: 1,
		Title: "Canal dredged", Content: "Dredging began on the canal early today.", PublishMode: PublishModeAuto,
		Prominence: testFloatPtr(0),
	}, base.Add(4*time.Second))
	pubSports := f.publish(PublishTextureRequest{
		OwnerID: "paper-owner", SourceDocID: "doc-sports", SourceRevisionID: "doc-sports-rev-1", RevisionNumber: 1,
		Title: "League final", Content: "The league final ended after extra time.", PublishMode: PublishModeAuto,
		// no manifest prominence; overlay supplies 0.65
	}, base.Add(5*time.Second))
	pubCross := f.publish(PublishTextureRequest{
		OwnerID: "paper-owner", SourceDocID: "doc-cross", SourceRevisionID: "doc-cross-rev-1", RevisionNumber: 1,
		Title: "Cross-border cup", Content: "Two countries met in the cross-border cup final.", PublishMode: PublishModeAuto,
		Prominence: testFloatPtr(0.5),
	}, base.Add(6*time.Second))
	pubWatch := f.publish(PublishTextureRequest{
		OwnerID: "paper-owner", SourceDocID: "doc-watch", SourceRevisionID: "doc-watch-rev-1", RevisionNumber: 1,
		Title: "Watch guide", Content: "Where to watch this weekend's matches.", PublishMode: PublishModeAuto,
		Prominence: testFloatPtr(0.4),
	}, base.Add(7*time.Second))
	// Two distinct source documents covering the same event: both are
	// eligible publications until an explicit merge marks the duplicate.
	pubProtestA := f.publish(PublishTextureRequest{
		OwnerID: "paper-owner", SourceDocID: "doc-protest-a", SourceRevisionID: "doc-protest-a-rev-1", RevisionNumber: 1,
		Title: "Tel Aviv protest draws thousands", Content: "Thousands gathered in Tel Aviv on Saturday.", PublishMode: PublishModeAuto,
		Prominence: testFloatPtr(0.6),
	}, base.Add(8*time.Second))
	pubProtestB := f.publish(PublishTextureRequest{
		OwnerID: "paper-owner", SourceDocID: "doc-protest-b", SourceRevisionID: "doc-protest-b-rev-1", RevisionNumber: 1,
		Title: "Tel Aviv protest draws thousands", Content: "Thousands gathered in Tel Aviv on Saturday.", PublishMode: PublishModeAuto,
		Prominence: testFloatPtr(0.6),
	}, base.Add(9*time.Second))
	if _, err := f.svc.MergeDuplicatePublication(f.ctx, MergeDuplicateRequest{
		DuplicatePublicationID: pubProtestB.PublicationID, SurvivorPublicationID: pubProtestA.PublicationID,
		Reason: "same Tel Aviv protest", ActorID: "operator-integration",
	}); err != nil {
		t.Fatalf("merge same-event duplicate: %v", err)
	}
	f.recordProjectionEvent(base.Add(10 * time.Second))

	overlayRaw := houseScoresBody(t, map[string]any{
		pubHarbor.PublicationID: map[string]any{
			"revision": 1, "prominence": 0.85, // old revision row applies to latest v2
			"section_p": map[string]any{"world": 0.90, "us": 0.70, "sports": 0.85},
		},
		pubBridge.PublicationID: map[string]any{
			"revision": 1, "prominence": 0, "promo": true,
			"section_p": map[string]any{"us": 0.80, "business": 0.60},
		},
		pubCanal.PublicationID: map[string]any{
			"revision":  1, // no prominence: manifest explicit zero stays
			"section_p": map[string]any{"culture": 0.90, "business": 0.55},
		},
		pubSports.PublicationID: map[string]any{
			"revision": 1, "prominence": 0.65,
			"section_p": map[string]any{"sports": 0.95, "world": 0.52, "us": 0.55},
		},
		pubCross.PublicationID: map[string]any{
			"revision": 1, "prominence": 0.35,
			"section_p": map[string]any{"world": 0.81, "us": 0.73, "sports": 0.66},
		},
		pubWatch.PublicationID: map[string]any{
			"revision":  1, // keeps manifest 0.4
			"section_p": map[string]any{"sports": 0.44, "culture": 0.42, "us": 0.10},
		},
		pubProtestA.PublicationID: map[string]any{
			"revision": 1, "prominence": 0.6,
			"section_p": map[string]any{"world": 0.90, "politics": 0.80},
		},
		pubProtestB.PublicationID: map[string]any{
			"revision": 1, "prominence": 0.6,
			"section_p": map[string]any{"world": 0.90, "politics": 0.80},
		},
	})
	scoreDir := t.TempDir()
	scorePath, scoreSHA := writeImmutableScoreFile(t, scoreDir, "scores-fresh.json", overlayRaw, clock.Add(-5*time.Minute))
	overlay, err := editorial.LoadScoreOverlay(scorePath)
	if err != nil {
		t.Fatal(err)
	}
	if overlay.SHA256 != scoreSHA {
		t.Fatalf("loaded overlay sha %s != file %s", overlay.SHA256, scoreSHA)
	}

	projPath := filepath.Join(t.TempDir(), "editorial.db")
	proj, err := editorial.Open(projPath)
	if err != nil {
		t.Fatal(err)
	}
	defer proj.Close()
	cur, err := proj.ApplyWithExpectation(f.ctx, f.epoch, nil, f.events)
	if err != nil {
		t.Fatal(err)
	}
	opts := editorial.WitnessOptions{
		Head: cur.HeadSequence, HeadDigest: cur.HeadDigest, Epoch: f.epoch, Clock: clock,
		Calibration: "cal-1", Eligibility: "news", AutopaperOwners: []string{"paper-owner"},
		ScoreOverlay: overlay,
	}

	// Pin the production service to the same explicit clock, owner allowlist
	// and immutable score file.
	f.svc.SetAutopaperOwners([]string{"paper-owner"})
	f.svc.frontClock = func() time.Time { return clock }
	f.svc.SetFrontImportancePath(scorePath)

	w, err := proj.Witness(f.ctx, opts)
	if err != nil {
		t.Fatal(err)
	}
	if w.ScoreFileStatus != "applied" || w.ScoreFileSHA256 != scoreSHA || w.ScoreFileModTime == "" {
		t.Fatalf("witness score identity = %+v", w)
	}
	for _, s := range w.Stories {
		switch s.PublicationID {
		case pubHarbor.PublicationID:
			if s.LatestRevision != 2 || s.ProminenceSource != "score_file" || s.Prominence == nil || *s.Prominence != 0.85 {
				t.Fatalf("harbor witness = %+v", s)
			}
			if !hasEditorialHistoryRef(s.Historical, "revision:"+pubHarbor.PublicationID+"-v1:superseded_by:"+pubHarbor.PublicationID+"-v2") {
				t.Fatalf("harbor supersession historical ref missing: %+v", s.Historical)
			}
		case pubBridge.PublicationID:
			if s.ProminenceSource != "score_file" || !s.ProminencePresent || s.Prominence == nil || *s.Prominence != 0 || !s.Promo || !s.Demoted {
				t.Fatalf("bridge explicit zero/promo witness = %+v", s)
			}
		case pubCanal.PublicationID:
			if s.ProminenceSource != "manifest" || !s.ProminencePresent || s.Prominence == nil || *s.Prominence != 0 {
				t.Fatalf("canal manifest zero witness = %+v", s)
			}
		case pubSports.PublicationID:
			if s.ProminenceSource != "score_file" || s.Prominence == nil || *s.Prominence != 0.65 || s.Section != "sports" || s.SectionFallback {
				t.Fatalf("sports witness = %+v", s)
			}
		case pubCross.PublicationID:
			if s.Section != "world" || !sameStringSlice(s.Sections, []string{"world", "us", "sports"}) {
				t.Fatalf("cross-border sports witness = %+v", s)
			}
		case pubWatch.PublicationID:
			if s.ProminenceSource != "manifest" || s.Prominence == nil || *s.Prominence != 0.4 || s.Section != "sports" || !s.SectionFallback || !sameStringSlice(s.Sections, []string{"sports"}) {
				t.Fatalf("watch fallback witness = %+v", s)
			}
		}
		if !basisContains(s.ScoreBasis, "score_file_sha256="+scoreSHA) || !basisContains(s.ScoreBasis, "score_file_status=applied") {
			t.Fatalf("witness score basis lacks immutable identity: %q", s.ScoreBasis)
		}
	}
	// Same-event duplicate eligibility: the survivor is included and the
	// explicitly merged duplicate has an explicit state_merged exclusion, as
	// production's ListFrontStoriesInSection omits it.
	mergedExclusion := ""
	for _, ex := range w.Exclusions {
		if ex.PublicationID == pubProtestB.PublicationID {
			mergedExclusion = ex.Reason
		}
	}
	if mergedExclusion != "state_merged" {
		t.Fatalf("merged duplicate exclusion = %q, exclusions=%+v", mergedExclusion, w.Exclusions)
	}
	foundSurvivor := false
	for _, s := range w.Stories {
		if s.PublicationID == pubProtestA.PublicationID {
			foundSurvivor = true
		}
		if s.PublicationID == pubProtestB.PublicationID {
			t.Fatalf("merged duplicate appeared in witness stories: %+v", s)
		}
	}
	if !foundSurvivor {
		t.Fatalf("same-event survivor missing from witness stories")
	}

	// Unfiltered production path through ListFrontStoriesInSection matches
	// witness scoring/order and every row field.
	fullPage, err := f.svc.ListFrontStoriesInSection(f.ctx, 100, "", "")
	if err != nil {
		t.Fatal(err)
	}
	compareWitnessToProduction(t, "unfiltered", w, fullPage.Stories)

	// Section-filtered production pagination matches witness section filtering
	// and ranking. Small batches/pages force cursor scans across batches.
	savedBatch := frontSectionBatchSize
	frontSectionBatchSize = 2
	defer func() { frontSectionBatchSize = savedBatch }()
	for _, section := range []string{"world", "us", "sports", "business", "culture", "health"} {
		rows := fetchAllSectionPages(t, f.svc, 2, section)
		secOpts := opts
		secOpts.Section = section
		sw, err := proj.Witness(f.ctx, secOpts)
		if err != nil {
			t.Fatalf("section %s witness: %v", section, err)
		}
		if sw.SectionFilter != section {
			t.Fatalf("section witness filter = %q", sw.SectionFilter)
		}
		compareWitnessToProduction(t, "section="+section, sw, rows)
		if section == "world" || section == "sports" || section == "us" {
			if len(rows) == 0 {
				t.Fatalf("section %s unexpectedly empty", section)
			}
		}
	}
	// Verify a full page's Sections list is the published house list.
	firstPage, err := f.svc.ListFrontStoriesInSection(f.ctx, 100, "", "sports")
	if err != nil {
		t.Fatal(err)
	}
	if len(firstPage.Sections) != len(sectionlist.House().Sections) || firstPage.Sections[0].ID != "world" || firstPage.Sections[len(firstPage.Sections)-1].Label != "Sports" {
		t.Fatalf("production section list = %+v", firstPage.Sections)
	}

	// Sealed score file bytes and SHA identity did not change across reads.
	if got, _ := fileSHA256Test(scorePath); got != scoreSHA {
		t.Fatalf("immutable score file changed: %s != %s", got, scoreSHA)
	}

	// Stale overlay at the same clock is ignored by both paths.
	stalePath, staleSHA := writeImmutableScoreFile(t, scoreDir, "scores-stale.json", overlayRaw, clock.Add(-25*time.Hour))
	staleOverlay, err := editorial.LoadScoreOverlay(stalePath)
	if err != nil {
		t.Fatal(err)
	}
	f.svc.SetFrontImportancePath(stalePath)
	staleOpts := opts
	staleOpts.ScoreOverlay = staleOverlay
	sw, err := proj.Witness(f.ctx, staleOpts)
	if err != nil {
		t.Fatal(err)
	}
	if sw.ScoreFileStatus != "stale" || sw.ScoreFileSHA256 != staleSHA {
		t.Fatalf("stale witness identity = %+v", sw)
	}
	stalePage, err := f.svc.ListFrontStoriesInSection(f.ctx, 100, "", "")
	if err != nil {
		t.Fatal(err)
	}
	compareWitnessToProduction(t, "stale-overlay", sw, stalePage.Stories)
	for _, st := range stalePage.Stories {
		if st.Promo || st.Section != "" || len(st.Sections) != 0 || st.SectionFallback {
			t.Fatalf("stale overlay leaked fields: %+v", st)
		}
	}
	// Stale overlay: legacy filter is accepted but empty; new-list filter is
	// invalid in both paths.
	if page, err := f.svc.ListFrontStoriesInSection(f.ctx, 100, "", "world"); err != nil || len(page.Stories) != 0 {
		t.Fatalf("stale world section = %v err=%v", storyIDs(page), err)
	}
	if _, err := f.svc.ListFrontStoriesInSection(f.ctx, 100, "", "sports"); !errors.Is(err, ErrInvalidFrontSection) {
		t.Fatalf("stale sports section err = %v, want ErrInvalidFrontSection", err)
	}
	staleWorld := staleOpts
	staleWorld.Section = "world"
	sww, err := proj.Witness(f.ctx, staleWorld)
	if err != nil || len(sww.Stories) != 0 {
		t.Fatalf("stale world witness stories=%d err=%v", len(sww.Stories), err)
	}
	staleSports := staleOpts
	staleSports.Section = "sports"
	if _, err := proj.Witness(f.ctx, staleSports); !errors.Is(err, editorial.ErrInvalidSection) {
		t.Fatalf("stale sports witness err = %v, want ErrInvalidSection", err)
	}

	// Missing overlay at the same head and clock leaves manifest values only.
	f.svc.SetFrontImportancePath("")
	missingOpts := opts
	missingOpts.ScoreOverlay = nil
	mw, err := proj.Witness(f.ctx, missingOpts)
	if err != nil {
		t.Fatal(err)
	}
	if mw.ScoreFileStatus != "missing" {
		t.Fatalf("missing witness status = %q", mw.ScoreFileStatus)
	}
	missingPage, err := f.svc.ListFrontStoriesInSection(f.ctx, 100, "", "")
	if err != nil {
		t.Fatal(err)
	}
	compareWitnessToProduction(t, "missing-overlay", mw, missingPage.Stories)
	if page, err := f.svc.ListFrontStoriesInSection(f.ctx, 100, "", "world"); err != nil || len(page.Stories) != 0 {
		t.Fatalf("missing world section = %v err=%v", storyIDs(page), err)
	}
	if _, err := f.svc.ListFrontStoriesInSection(f.ctx, 100, "", "sports"); !errors.Is(err, ErrInvalidFrontSection) {
		t.Fatalf("missing sports section err = %v, want ErrInvalidFrontSection", err)
	}

	// Full reconstruction with the same immutable overlay agrees with the
	// incremental witness.
	full, err := editorial.FullWitness(f.events, opts)
	if err != nil {
		t.Fatal(err)
	}
	if full.Digest != w.Digest {
		t.Fatalf("full witness digest %s != incremental %s", full.Digest, w.Digest)
	}
}

func basisContains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

func hasEditorialHistoryRef(refs []editorial.HistoricalRef, want string) bool {
	for _, r := range refs {
		if r.Ref == want {
			return true
		}
	}
	return false
}
