package platform

// Failure list: unauthorized scope, Front or child leakage, stale category
// selection, lost cross-category duplicates, stale story versions, fallback
// after revocation, rank compression, or partial results on storage failure.
import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/types"
)

func TestFrontRankingInputs(t *testing.T) {
	f, e := editionFixture(t)
	s, ctx := f.svc, t.Context()
	const owner = "paper-owner"
	read := func(n int) []DeskRankingInput {
		t.Helper()
		got, err := s.FrontRankingInputs(ctx, owner)
		if err != nil || len(got) != n {
			t.Fatalf("want %d placements, got %+v, err %v", n, got, err)
		}
		t.Logf("%d placements", len(got))
		return got
	}
	publish := func(a types.FrontEdition) {
		t.Helper()
		if err := s.publishDesk(ctx, owner, "paper", a); err != nil {
			t.Fatal(err)
		}
	}
	// Put Harbor first so revoking its latest version leaves a rank gap.
	e.Entries[0], e.Entries[1] = e.Entries[1], e.Entries[0]
	e.Entries[0].Rank, e.Entries[1].Rank = 1, 2
	e.Entries[0].IsLead, e.Entries[1].IsLead = true, false
	publish(e)
	e.Section = "technology/ai"
	publish(e)
	read(0)
	e.Section = "technology"
	e.Entries[0].BeatSlug = "technology/ai"
	publish(e)
	e.Section = "world"
	publish(e)
	e.EditionID, e.PredecessorEditionID, e.FrontRevisionID = "b", "a", "rev2"
	e.Entries[1].Prominence = 0.83
	publish(e)
	for _, bad := range []string{"", "other", " paper-owner"} {
		if got, err := s.FrontRankingInputs(ctx, bad); err == nil || got != nil {
			t.Fatal(bad, got, err)
		}
	}
	got := read(4)
	for i, slug := range []string{"world", "technology"} {
		version := publicationVersionID(types.StoryPublicationID(owner, deskDocPrefix+slug), 2-i)
		for j, r := range e.Entries {
			if j == 0 {
				r.VersionNumber, r.RevisionID = 3, "doc-harbor-rev-3"
			}
			if i == 1 {
				r.Prominence = 0.6
			}
			want := DeskRankingInput{DecisionID: []string{"b", "a"}[i], SourceRevision: []string{"rev2", "rev"}[i], PublicationID: r.PublicationID, RevisionID: r.RevisionID, BeatSlug: slug, Rank: j + 1, Prominence: r.Prominence, BeatVersionID: version, Entry: r}
			if got[2*i+j] != want {
				t.Errorf("got %+v want %+v", got[2*i+j], want)
			}
		}
	}
	id, _ := publicationVersionCanonicalID(owner, publicationVersionID(e.Entries[0].PublicationID, 3))
	policy := "choir.publication_policy:paper-owner:private-head"
	if err := s.ogStore().PutBatch(ctx, objectgraph.Batch{
		Objects: []objectgraph.Object{{CanonicalID: policy, ObjectKind: "choir.publication_policy", OwnerID: owner, Body: json.RawMessage(`{}`), Metadata: json.RawMessage(`{"access_policy_json":"{\"visibility\":\"private\"}"}`)}},
		Edges:   []objectgraph.Edge{{FromID: id, ToID: policy, Kind: "has_policy", Metadata: json.RawMessage(`{}`)}},
	}); err != nil {
		t.Fatal(err)
	}
	for _, r := range read(2) {
		if r.PublicationID != e.Entries[1].PublicationID || r.Rank != 2 || r.Entry.Rank != 2 {
			t.Fatal(r)
		}
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if got, err := s.FrontRankingInputs(cancelled, owner); !errors.Is(err, context.Canceled) || got != nil {
		t.Fatal(got, err)
	}
	// Corrupt the second category after the first has valid results.
	deskID, _ := publicationVersionCanonicalID(owner, got[2].BeatVersionID)
	if _, err := f.store.corpus().Exec("UPDATE og_objects SET tombstone=true WHERE canonical_id=?", deskID); err != nil {
		t.Fatal(err)
	}
	if got, err := s.FrontRankingInputs(ctx, owner); err == nil || got != nil {
		t.Fatal(got, err)
	}
	s.SetAutopaperOwners(nil)
	if got, err := s.FrontRankingInputs(ctx, owner); err == nil || got != nil {
		t.Fatal(got, err)
	}
}
