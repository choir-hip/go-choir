package store

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// Failure list for the forecast exclusion of the claim reads, written before
// the code (the paper redesign's guard, SPINE K17/D3/P7):
//
//	F1 a forecast precommit (any of the seven kinds) is read as a desk claim;
//	F2 an old precommit with no forecast_kind is dropped (plain NOT IN is
//	   NULL for a missing path; COALESCE keeps it);
//	F3 forecasts interleaved among claims shorten the limit window;
//	F4 a precommit sent to a ledger: inbox is counted as an outstanding dispatch;
//	F5 a store with no forecast records reads differently than before.

func claimPrecommit(id, kind string, at time.Time) types.CommitmentRecord {
	return types.CommitmentRecord{
		SchemaID: types.CommitmentRecordSchemaV1, RecordID: id, Kind: types.CommitmentKindPrecommit,
		Precommit:   &types.CommitmentPrecommit{Question: "q " + id, Distribution: map[string]float64{"yes": 0.5, "no": 0.5}, Resolver: "someone", ForecastKind: kind},
		EmitterKind: types.CommitmentEmitterAgent, Discrepancy: types.DiscrepancyUnresolved,
		Provenance: types.CommitmentProvenance{AgentID: "desk:o", CommittedAt: at.Format(time.RFC3339Nano)},
	}
}

func claimIDs(t *testing.T, s *Store, limit int) []string {
	t.Helper()
	recs, err := s.ListCommitmentClaimRecords(context.Background(), inboxTestOwner, inboxTestComputer, limit)
	if err != nil {
		t.Fatal(err)
	}
	ids := make([]string, len(recs))
	for i, r := range recs {
		ids[i] = r.RecordID
	}
	return ids
}

func appendClaimRecord(t *testing.T, s *Store, rec types.CommitmentRecord) {
	t.Helper()
	if _, err := s.AppendCommitmentRecord(context.Background(), inboxTestOwner, inboxTestComputer, rec); err != nil {
		t.Fatalf("append %s: %v", rec.RecordID, err)
	}
}

func TestClaimsExcludeEveryForecastKindAndKeepOldPrecommits(t *testing.T) {
	s := openTestStore(t)
	now := time.Now().UTC()
	appendClaimRecord(t, s, claimPrecommit("old-no-kind", "", now))
	for i, kind := range objectgraph.ForecastKindList() {
		appendClaimRecord(t, s, claimPrecommit("fc-"+kind, kind, now.Add(time.Duration(i+1)*time.Second)))
	}
	if got := claimIDs(t, s, 100); fmt.Sprint(got) != "[old-no-kind]" {
		t.Fatalf("indexed claims = %v, want only the old precommit with no forecast kind", got)
	}
	// The unindexed read (ListObjectsByOwnerAndBody with the same predicate).
	matches := []objectgraph.JSONFieldMatch{
		{JSONPath: "$.directive", Value: "", MissingMatchesEmpty: true},
		{JSONPath: "$.precommit.forecast_kind", MissingOrNotIn: objectgraph.ForecastKindList()},
	}
	objs, err := s.ogListByOwnerAndBody(context.Background(), ogKindCommitmentRecord, inboxTestOwner, matches, 100)
	if err != nil || len(objs) != 1 || objs[0].CanonicalID == "" {
		t.Fatalf("unindexed claims = %d, %v; want the one old precommit", len(objs), err)
	}
}

func TestClaimsLimitHasNoEmptyWindowWhenForecastsInterleave(t *testing.T) {
	s := openTestStore(t)
	now := time.Now().UTC().Add(-time.Hour)
	// Newest first: 30 forecasts, then 3 claims, older. A limit of 3 must
	// still return the 3 claims.
	for i := 0; i < 3; i++ {
		appendClaimRecord(t, s, claimPrecommit(fmt.Sprintf("claim-%d", i), "", now.Add(time.Duration(i)*time.Second)))
	}
	for i := 0; i < 30; i++ {
		appendClaimRecord(t, s, claimPrecommit(fmt.Sprintf("fc-%02d", i), objectgraph.ForecastKindList()[i%len(objectgraph.ForecastKindList())], now.Add(time.Minute+time.Duration(i)*time.Second)))
	}
	if got := claimIDs(t, s, 3); fmt.Sprint(got) != "[claim-2 claim-1 claim-0]" {
		t.Fatalf("claims at limit 3 = %v, want the 3 claims", got)
	}
	if got := claimIDs(t, s, 2); fmt.Sprint(got) != "[claim-2 claim-1]" {
		t.Fatalf("claims at limit 2 = %v, want 2 claims", got)
	}
}

func TestClaimsUnchangedWithNoForecastRecords(t *testing.T) {
	s := openTestStore(t)
	now := time.Now().UTC()
	appendClaimRecord(t, s, claimPrecommit("a", "", now))
	appendClaimRecord(t, s, claimPrecommit("b", "", now.Add(time.Second)))
	rep := claimPrecommit("c", "", now.Add(2*time.Second))
	rep.Kind, rep.Precommit = types.CommitmentKindReport, nil
	appendClaimRecord(t, s, rep)
	if got := claimIDs(t, s, 100); fmt.Sprint(got) != "[c b a]" {
		t.Fatalf("claims = %v, want [c b a] newest first", got)
	}
}

func TestOutstandingDispatchesSkipsLedgerInboxes(t *testing.T) {
	s := openTestStore(t)
	const sender = "texture:doc"
	for _, rec := range []types.CommitmentRecord{inboxAsk("ask-real", sender, "research:ch"), inboxAsk("ask-ledger", sender, "ledger:o")} {
		if _, err := commitTaskRequest(t, s, types.CommitInboxRecordsRequest{CommandID: "c-" + rec.RecordID, Records: []types.CommitmentRecord{rec}}); err != nil {
			t.Fatalf("commit %s: %v", rec.RecordID, err)
		}
	}
	out, err := s.OutstandingDispatches(context.Background(), inboxTestOwner, inboxTestComputer, sender)
	if err != nil || len(out) != 1 || out[0].RecordID != "ask-real" {
		ids := []string{}
		for _, r := range out {
			ids = append(ids, r.RecordID)
		}
		t.Fatalf("outstanding = %v, %v; want only ask-real", ids, err)
	}
}
