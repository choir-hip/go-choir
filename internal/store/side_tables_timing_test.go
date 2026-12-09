package store

import (
	"context"
	"fmt"
	"sort"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/types"
)

func median(d []time.Duration) time.Duration {
	sort.Slice(d, func(i, j int) bool { return d[i] < d[j] })
	return d[len(d)/2]
}

// The proof ST21 and ST5 name: a report's resolve lookup under the store lock,
// before (the scan of the newest 10,000 records) and after (the link table),
// on a store past the scan's window; an og_trust_sums update and a newest-Trust
// read under the lock. The numbers are logged (go test -v); the bounds only
// catch a scan that came back.
func TestSideTablesLockHoldTimings(t *testing.T) {
	if testing.Short() {
		t.Skip("populates 10,500 records")
	}
	s := openTestStore(t)
	ctx := context.Background()
	ask := inboxAsk("tm:ask", "texture:doc1", "research:doc1")
	mustCommitInbox(t, s, "tm-ask", nil, ask)
	reply := inboxReport("tm:reply", "research:doc1", "texture:doc1", false, types.CommitmentReport{})
	reply.RelatedIDs = []string{ask.RecordID}
	mustCommitInbox(t, s, "tm-reply", nil, reply)
	// The hook's cost on a commitment-record write: 1,000 appends with it, 1,000 without.
	appendN := func(tag string, n int) time.Duration {
		start := time.Now()
		for i := 0; i < n; i++ {
			rec := types.CommitmentRecord{SchemaID: types.CommitmentRecordSchemaV1, RecordID: fmt.Sprintf("tm:%s:%d", tag, i), Discrepancy: types.DiscrepancyUnresolved,
				Provenance: types.CommitmentProvenance{AgentID: "a", CommittedAt: time.Now().UTC().Format(time.RFC3339Nano)}}
			if _, err := s.AppendCommitmentRecord(ctx, inboxTestOwner, inboxTestComputer, rec); err != nil {
				t.Fatal(err)
			}
		}
		return time.Since(start) / time.Duration(n)
	}
	with := appendN("hw", 1000)
	s.derivedKeys().SetSideTables(nil)
	without := appendN("hn", 1000)
	s.derivedKeys().SetSideTables(s.side)
	t.Logf("AppendCommitmentRecord mean: %s with the side-table hook, %s without", with, without)
	// 10,500 more commitment records, so the scan reads a full window.
	populate := time.Now()
	for i := 0; i < 10500; i++ {
		rec := types.CommitmentRecord{SchemaID: types.CommitmentRecordSchemaV1, RecordID: fmt.Sprintf("tm:fill:%d", i), Discrepancy: types.DiscrepancyUnresolved,
			Provenance: types.CommitmentProvenance{AgentID: "a", CommittedAt: time.Now().UTC().Format(time.RFC3339Nano)}}
		if _, err := s.AppendCommitmentRecord(ctx, inboxTestOwner, inboxTestComputer, rec); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("populated 10,500 records in %s (each write also runs the side-table hook)", time.Since(populate).Round(time.Millisecond))
	stored, _ := s.GetCommitmentRecord(ctx, inboxTestOwner, inboxTestComputer, reply.RecordID)
	rb := mustRebuild(t, s)
	t.Logf("rebuild over %d commitment records: %s", rb.Records, rb.Duration.Round(time.Millisecond))

	measure := func(ready bool) time.Duration {
		var runs []time.Duration
		for i := 0; i < 5; i++ {
			s.trajectoryMu.Lock() // the lock a report commit holds
			if !ready {
				s.side.ready.Store(false)
			} else {
				s.side.ready.Store(true)
			}
			start := time.Now()
			mech, err := s.mechanicalResolveForReport(ctx, inboxTestOwner, inboxTestComputer, *stored, time.Now())
			runs = append(runs, time.Since(start))
			s.trajectoryMu.Unlock()
			if err != nil || mech == nil {
				t.Fatalf("mechanical resolve = %+v %v", mech, err)
			}
		}
		return median(runs)
	}
	before, after := measure(false), measure(true)
	t.Logf("mechanicalResolveForReport under trajectoryMu, median of 5: scan (before) %s, link table (after) %s", before, after)
	if after > 100*time.Millisecond {
		t.Fatalf("the link-table lookup took %s; the scan came back", after)
	}

	// og_trust_sums: an update, and a newest-Trust read, with 20,000 trust rows.
	tx, err := s.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 20000; i++ {
		if err := addTrustSum(ctx, tx, inboxTestOwner, inboxTestComputer, trustSliceTrust, fmt.Sprintf("capture:o%d", i%50), fmt.Sprintf("beat:b%d", i), "child", "", 0.5); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	mustCommitInbox(t, s, "tm-trust", nil, stNotice("tm:tn", "management:owner", "ledger:capture:o7", `{"kind":"trust","truster":"capture:o7","trustee":"beat:b7","claim_kind":"child","accuracy":0.4,"accuracy_n":3}`))
	var updates, reads []time.Duration
	for i := 0; i < 200; i++ {
		s.trajectoryMu.Lock()
		utx, _ := s.db.Begin()
		start := time.Now()
		if err := addTrustSum(ctx, utx, inboxTestOwner, inboxTestComputer, trustSliceTrust, "capture:o7", "beat:b7", "child", "", 0.5); err != nil {
			t.Fatal(err)
		}
		if err := utx.Commit(); err != nil {
			t.Fatal(err)
		}
		updates = append(updates, time.Since(start))
		start = time.Now()
		_, found, err := s.NewestTrust(ctx, inboxTestOwner, inboxTestComputer, "capture:o7", "beat:b7", "child", "")
		reads = append(reads, time.Since(start))
		s.trajectoryMu.Unlock()
		if err != nil || !found {
			t.Fatalf("newest trust: %v %v", found, err)
		}
	}
	t.Logf("og_trust_sums with 20,000 rows, under trajectoryMu, median of 200: one update+commit %s, one newest-Trust read %s", median(updates), median(reads))
	if median(reads) > 50*time.Millisecond {
		t.Fatalf("a newest-Trust read took %s", median(reads))
	}
}
