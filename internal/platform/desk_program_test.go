package platform

import (
	"github.com/yusefmosiah/go-choir/internal/types"
	"math"
	"os"
	"strings"
	"testing"
	"time"
)

func TestFrontExactProgram(t *testing.T) {
	if os.Getenv("CHOIR_RANK_TEST_BIN") == "" {
		t.Skip("needs packaged choir-rank on PATH")
	}
	t.Setenv("CHOIR_RANK_BINARY", os.Getenv("CHOIR_RANK_TEST_BIN"))
	f, e := editionFixture(t)
	s, ctx := f.svc, t.Context()
	const owner = "paper-owner"
	e.Section = "world"
	e.Entries[0].Prominence = .7
	e.Entries[1].Prominence = .6
	publish := func() {
		t.Helper()
		if err := s.publishDesk(ctx, owner, "paper", e); err != nil {
			t.Fatal(err)
		}
	}
	publish()
	first, err := s.evaluateFront(ctx, owner, 100, nil)
	if err != nil || len(first.Entries) != 2 || first.Entries[0].PublicationID != e.Entries[0].PublicationID {
		t.Fatal(first, err)
	}
	e.Section = "technology"
	e.Entries[0], e.Entries[1] = e.Entries[1], e.Entries[0]
	e.Entries[0].Rank, e.Entries[1].Rank = 1, 2
	e.Entries[0].IsLead, e.Entries[1].IsLead = true, false
	e.Entries[0].Prominence = .95
	publish()
	next, err := s.evaluateFront(ctx, owner, 101, nil)
	if err != nil || len(next.Entries) != 2 || next.Entries[0].PublicationID != e.Entries[0].PublicationID || next.Entries[0].BeatSlug != "technology" || len(next.Inputs) != 4 || first.Cutoff == next.Cutoff || first.Program != next.Program {
		t.Fatal(next, err)
	}
	for _, row := range next.Inputs {
		if row.BeatVersionID == "" || row.DecisionID == "" || row.SourceRevision == "" {
			t.Fatal(row)
		}
	}
	if _, err := s.evaluateFront(ctx, "other", 101, nil); err == nil {
		t.Fatal("wrong owner")
	}
	if len(next.Entries) > types.MaxNewsroomEditorialEntries {
		t.Fatal("overflow")
	}
}

func TestProgramEvidenceWithoutCategory(t *testing.T) {
	f, _ := editionFixture(t)
	clock := time.Now().UTC().Truncate(time.Second)
	setPublicationUpdatedAt(t, f.store, "paper-owner", "doc-canal", clock.Add(-time.Second))
	rows, err := f.svc.programInputs(t.Context(), "paper-owner", clock.Unix())
	if err != nil {
		t.Fatal(err)
	}
	want := types.StoryPublicationID("paper-owner", "doc-canal")
	for _, row := range rows {
		if row.PublicationID == want && row.Rank == 0 && row.Prominence == -1 && row.BeatVersionID == "" && row.Entry.RevisionID == "doc-canal-rev-1" {
			return
		}
	}
	t.Fatal(rows)
}

func TestFrontProgramPublication(t *testing.T) {
	if os.Getenv("CHOIR_RANK_TEST_BIN") == "" {
		t.Skip("needs choir-rank on PATH")
	}
	t.Setenv("CHOIR_RANK_BINARY", os.Getenv("CHOIR_RANK_TEST_BIN"))
	f, e := editionFixture(t)
	ctx, s := t.Context(), f.svc
	const owner = "paper-owner"
	run := func(clock int64) {
		t.Helper()
		if err := s.refreshFrontProgram(ctx, owner, clock); err != nil {
			t.Fatal(err)
		}
	}
	run(100)
	e.Section = "world"
	if err := s.publishDesk(ctx, owner, "paper", e); err != nil {
		t.Fatal(err)
	}
	e.Section = ""
	omit := e.Entries[0].PublicationID
	e.Entries = e.Entries[1:]
	e.Entries[0].Rank = 1
	e.Entries[0].IsLead = true
	e.Omissions = []types.FrontEditionOmission{{PublicationID: omit, Reason: "private desk reason"}}
	if err := s.publishDesk(ctx, owner, "paper", e); err != nil {
		t.Fatal(err)
	}
	run(100)
	run(101)
	d, _, _, err := s.readDesk(ctx, "front", nil)
	if err != nil || d.Version != 2 || d.DecisionID != "a" || len(d.Entries) != 1 || d.Entries[0].PublicationID == omit {
		t.Fatal(d, err)
	}
	bundle, err := s.GetPublicationBundleByRoute(ctx, d.RoutePath+"/v2")
	if err != nil {
		t.Fatal(err)
	}
	raw := string(mustJSONRaw(bundle))
	for _, bad := range []string{"private desk reason", omit, "program_receipt", "omitted_ids"} {
		if strings.Contains(raw, bad) {
			t.Fatal(bad)
		}
	}
	if err := s.publishDesk(ctx, owner, "paper", e); err != nil {
		t.Fatal("replay", err)
	}
	e.EditionID, e.PredecessorEditionID, e.FrontRevisionID = "b", "a", "revision-b"
	if err := s.publishDesk(ctx, owner, "paper", e); err != nil {
		t.Fatal("next editor", err)
	}
}

func TestFrontProgramControls(t *testing.T) {
	if os.Getenv("CHOIR_RANK_TEST_BIN") == "" {
		t.Skip("needs pinned Exact")
	}
	t.Setenv("CHOIR_RANK_BINARY", os.Getenv("CHOIR_RANK_TEST_BIN"))
	f, e := editionFixture(t)
	ctx, s := t.Context(), f.svc
	const owner = "paper-owner"
	publish := func() {
		t.Helper()
		if err := s.publishDesk(ctx, owner, "paper", e); err != nil {
			t.Fatal(err)
		}
	}
	e.Section = "world"
	publish()
	e.Section = "technology"
	e.Entries[0], e.Entries[1] = e.Entries[1], e.Entries[0]
	e.Entries[0].Rank, e.Entries[1].Rank = 1, 2
	e.Entries[0].IsLead, e.Entries[1].IsLead = true, false
	e.Entries[0].Prominence = .9
	publish()
	e.Section = ""
	e.Program = &types.FrontProgram{CategoryWeights: map[string]float64{"technology": .25}, LeadPublicationID: e.Entries[0].PublicationID, LeadUntil: 102}
	publish()
	check := func(clock int64, i int) {
		t.Helper()
		if err := s.refreshFrontProgram(ctx, owner, clock); err != nil {
			t.Fatal(err)
		}
		d, _, _, err := s.readDesk(ctx, "front", nil)
		if err != nil || len(d.Entries) != 2 || d.Entries[0].PublicationID != e.Entries[i].PublicationID {
			t.Fatal(d, err)
		}
	}
	check(101, 0)
	check(102, 1)
	e.EditionID, e.PredecessorEditionID, e.FrontRevisionID = "b", "a", "rev-b"
	e.Program = nil
	publish()
	check(103, 1)
	e.EditionID, e.PredecessorEditionID, e.FrontRevisionID = "c", "b", "rev-c"
	e.Program = &types.FrontProgram{}
	publish()
	check(104, 0)
}

func TestFrontProgramLegacy(t *testing.T) {
	f, e := editionFixture(t)
	s, ctx := f.svc, t.Context()
	const owner = "paper-owner"
	d := &DeskMetadata{DeskSlug: "front", Entries: e.Entries, DecisionID: e.EditionID, DecisionHash: sha256Hex(mustJSONRaw(e)), ThreeCast: e.ThreeCast}
	if err := s.publishDeskDocumentLocked(ctx, owner, "paper", "front", e.FrontRevisionID, 1, d); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CHOIR_RANK_BINARY", "")
	if err := s.refreshFrontProgram(ctx, owner, 100); err != nil {
		t.Fatal("legacy head reached evaluator", err)
	}
}

func TestFrontProgramUnknown(t *testing.T) {
	if os.Getenv("CHOIR_RANK_TEST_BIN") == "" {
		t.Skip("needs pinned Exact")
	}
	t.Setenv("CHOIR_RANK_BINARY", os.Getenv("CHOIR_RANK_TEST_BIN"))
	f, e := editionFixture(t)
	s, ctx := f.svc, t.Context()
	const owner = "paper-owner"
	if err := s.publishDesk(ctx, owner, "paper", e); err != nil {
		t.Fatal(err)
	}
	clock := time.Now().UTC().Truncate(time.Second)
	setPublicationUpdatedAt(t, f.store, owner, "doc-canal", clock.Add(-time.Second))
	if err := s.refreshFrontProgram(ctx, owner, clock.Unix()); err != nil {
		t.Fatal(err)
	}
	d, _, _, err := s.readDesk(ctx, "front", nil)
	if err != nil || d.Version != 2 {
		t.Fatal(d, err)
	}
	b, err := s.GetPublicationBundleByRoute(ctx, d.RoutePath+"/v2")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b.Payload.Manifest), `"unknown_prominence"`) || !d.UnknownProminence[types.StoryPublicationID(owner, "doc-canal")] {
		t.Fatal("missing evidence became measured zero")
	}
}

func TestProgramManifestProminenceBeforeScorer(t *testing.T) {
	f, _ := editionFixture(t)
	const owner = "paper-owner"
	ctx := t.Context()
	_, err := f.svc.PublishTexture(ctx, PublishTextureRequest{
		OwnerID: owner, SourceDocID: "fresh", SourceRevisionID: "fresh-rev", RevisionNumber: 1,
		Title: "Fresh story", Content: "Fresh report.", RequestedBy: owner, PublishMode: PublishModeAuto, Prominence: testFloatPtr(.7),
	})
	if err != nil {
		t.Fatal(err)
	}
	clock := time.Now().UTC().Truncate(time.Second)
	setPublicationUpdatedAt(t, f.store, owner, "fresh", clock.Add(-time.Second))
	rows, err := f.svc.programInputs(ctx, owner, clock.Unix())
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if r.PublicationID == types.StoryPublicationID(owner, "fresh") && r.Prominence == .7 && r.Entry.Prominence == .7 {
			return
		}
	}
	t.Fatalf("missing manifest prominence: %+v", rows)
}

func TestProgramProminenceSelection(t *testing.T) {
	for _, tc := range []struct {
		manifest, cached *float64
		revision         int
		want             float64
	}{
		{testFloatPtr(0), testFloatPtr(.8), 1, 0},
		{testFloatPtr(1), nil, 0, 1},
		{nil, testFloatPtr(.8), 2, -1},
		{nil, nil, 0, -1},
		{testFloatPtr(-.1), testFloatPtr(.8), 1, .8},
		{testFloatPtr(1.1), testFloatPtr(.8), 1, .8},
		{testFloatPtr(math.NaN()), testFloatPtr(.8), 1, .8},
		{testFloatPtr(math.Inf(1)), testFloatPtr(math.NaN()), 1, -1},
		{nil, testFloatPtr(1.1), 1, -1},
	} {
		if got := programProminence(tc.manifest, frontImportanceRow{Revision: tc.revision, Prominence: tc.cached}, 1); got != tc.want {
			t.Errorf("got %v want %v", got, tc.want)
		}
	}
}
