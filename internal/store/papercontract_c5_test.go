//go:build papercontract

package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/types"
)

// Paper contract C5 (Trust). Each test pushes a proposed record through the
// existing store path and asserts what happens TODAY.

func c5Trust(id, truster, trustee, claimKind, sourceKey string) (types.CommitmentRecord, types.C5TrustRecord) {
	rec := inboxRecord(id, truster, "ledger:"+truster) // Inbox ledger:<truster> <- truster
	rec.Kind = types.CommitmentKindDirective
	rec.Directive = &types.CommitmentDirective{Subtype: types.C5TrustSubtype}
	wire := types.C5TrustRecord{CommitmentRecord: rec, Trust: &types.C5CommitmentTrust{
		Truster: truster, Trustee: trustee, ClaimKind: claimKind, SourceKey: sourceKey,
		Accuracy: 0.35, AccuracyN: 120}}
	return rec, wire
}

// Record 1: a story's Trust about capture:<owner> with a source slice.
// Record 2: the front's Trust about a beat.
func TestPaperContractC5TrustSubtypeRefusedToday(t *testing.T) {
	cases := []struct{ name, id, truster, trustee, kind, slice string }{
		{"story-about-capture-with-slice", "cell-1:trust:a", "texture:doc1", "capture:o1", "collision", "src-1"},
		{"front-about-beat", "cell-2:trust:b", "front:o1", "beat:world", "prominence", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := openTestStore(t)
			rec, _ := c5Trust(c.id, c.truster, c.trustee, c.kind, c.slice)
			_, err := commitInbox(t, s, "cmd-"+c.id, nil, rec)
			if !errors.Is(err, ErrInboxRefused) {
				t.Fatalf("want ErrInboxRefused, got %v", err)
			}
			want := fmt.Sprintf("directive record %s requires a valid subtype", c.id)
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("refusal = %q, want it to contain %q", err, want)
			}
			t.Logf("REFUSE: %v", err)
		})
	}
}

// The typed body has nowhere to live: CommitmentRecord has no trust field, so
// the wire form decodes into the existing record with the body dropped.
func TestPaperContractC5TrustBodyDroppedByExistingRecord(t *testing.T) {
	_, wire := c5Trust("cell-1:trust:a", "texture:doc1", "capture:o1", "collision", "src-1")
	raw, err := json.Marshal(wire)
	if err != nil || !strings.Contains(string(raw), `"trust":{`) || !strings.Contains(string(raw), `"source_key":"src-1"`) {
		t.Fatalf("wire form lacks the trust body: %v %s", err, raw)
	}
	var back types.CommitmentRecord
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	again, _ := json.Marshal(back)
	if strings.Contains(string(again), "source_key") || strings.Contains(string(again), `"trust":{`) {
		t.Fatalf("existing record kept the trust body: %s", again)
	}
	if types.IsValidDirectiveSubtype(types.C5TrustSubtype) {
		t.Fatal("trust is a valid directive subtype today")
	}
}

// Smuggling the body in an existing field (notice + JSON in Directive.Body)
// is admitted by shape, but it is the wrong thing: a notice is a platform
// notice that "only system emitters write", and an agent record to ledger:
// wakes its reader today (design: never).
func TestPaperContractC5TrustAsNoticeBodyAdmitsButWakes(t *testing.T) {
	s := openTestStore(t)
	rec, wire := c5Trust("cell-1:trust:a", "texture:doc1", "capture:o1", "collision", "src-1")
	body, _ := json.Marshal(wire.Trust)
	rec.Directive = &types.CommitmentDirective{Subtype: types.CommitmentDirectiveNotice, Body: string(body)}
	receipt, err := commitInbox(t, s, "cmd-notice", nil, rec)
	if err != nil {
		t.Logf("REFUSE (notice carrier): %v", err)
		return
	}
	got := receipt.Records[0]
	t.Logf("ADMIT as notice; inbox %s seq %d wake_id %q", got.Inbox, got.InboxSeq, got.WakeID)
	if !RecordWakesReader(rec) {
		t.Fatal("expected RecordWakesReader true for an agent record to ledger: (documents the SPINE 3.1 gap)")
	}
	if got.WakeID == "" {
		t.Fatal("expected a wake row for the ledger: inbox today")
	}
}

// Self-score shape (not Trust, but its feed): the store itself refuses
// Inbox == SenderInbox, which is why SPINE sends a self score to ledger:.
func TestPaperContractC5LedgerInboxAdmittedByShape(t *testing.T) {
	s := openTestStore(t)
	rec := inboxRecord("cell-1:score:a", "texture:doc1", "ledger:texture:doc1")
	rec.Kind = types.CommitmentKindResolve
	rec.Resolve = &types.CommitmentResolve{Verdict: "adds"}
	if _, err := commitInbox(t, s, "cmd-ledger", nil, rec); err != nil {
		t.Fatalf("a ledger:<desk> inbox with sender <desk> refused: %v", err)
	}
	same := inboxRecord("cell-1:score:b", "texture:doc1", "texture:doc1")
	same.Kind = types.CommitmentKindResolve
	same.Resolve = &types.CommitmentResolve{Verdict: "adds"}
	_, err := commitInbox(t, s, "cmd-same", nil, same)
	if err == nil || !strings.Contains(err.Error(), "needs distinct desk:subject inbox and sender_inbox") {
		t.Fatalf("self inbox = %v", err)
	}
}

func c5Row(forecast, author, kind, src string, p float64, self, governing bool) types.C5ScoreRow {
	return types.C5ScoreRow{RecordID: "s:" + forecast, ForecastID: forecast, TargetAuthorDesk: author, TargetKind: kind,
		TargetSourceKey: src, Self: self, Governing: governing, Probability: p}
}

func TestPaperContractC5TrustStatsPure(t *testing.T) {
	rows := []types.C5ScoreRow{
		c5Row("f1", "capture:o1", "collision", "src-1", 0.5, false, true),
		c5Row("f2", "capture:o1", "collision", "src-1", 0.25, false, true),
		c5Row("f3", "capture:o1", "collision", "src-2", 0.9, false, true),
		c5Row("f4", "capture:o1", "collision", "src-2", 0.9, false, false), // not governing
		{RecordID: "s:f5", ForecastID: "f5", TargetAuthorDesk: "capture:o1", TargetKind: "collision", Expired: true, Governing: true},
		c5Row("f6", "beat:world", "prominence", "", 0.8, false, true), // other trustee
		// self and external on the same forecast f1
		c5Row("f1", "capture:o1", "collision", "src-1", 0.75, true, false),
		c5Row("f0", "capture:o1", "collision", "src-1", 0.001, false, true), // floor 0.01
	}
	all := types.C5TrustStats(rows, "capture:o1", "collision", "")
	want := math.Exp((math.Log(0.5) + math.Log(0.25) + math.Log(0.9) + math.Log(0.01)) / 4)
	if all.AccuracyN != 4 || math.Abs(all.Accuracy-want) > 1e-9 {
		t.Fatalf("all = %+v want accuracy %v n 4", all, want)
	}
	if all.DifferenceN != 1 || math.Abs(all.Difference-0.25) > 1e-9 {
		t.Fatalf("difference = %+v want 0.25 over 1", all)
	}
	slice := types.C5TrustStats(rows, "capture:o1", "collision", "src-1")
	if slice.AccuracyN != 3 {
		t.Fatalf("slice src-1 n = %d, want 3", slice.AccuracyN)
	}
	// The bare trustee string "capture" matches nothing: the stored form must be the full address.
	if bare := types.C5TrustStats(rows, "capture", "collision", ""); bare.AccuracyN != 0 {
		t.Fatalf("bare trustee matched %d rows", bare.AccuracyN)
	}
	if k, ok := types.C5SourceKeyOfInbox("source:src-1"); !ok || k != "src-1" {
		t.Fatalf("source key = %q %v", k, ok)
	}
}

// The existing feed and its cost. Scores of collisions land in capture:<owner>
// (SPINE 1), so the only existing read is ListInboxRecords over that whole
// inbox (afterSeq 0): there is no query by (target author, kind) and no limit
// that does not change the all-time definition of Accuracy. The resolve body
// has no probability or target stamp today (types.CommitmentResolve holds only
// Verdict and EvidenceRefs), so each score would also need its target forecast
// loaded (N+1) until T4's stamps exist.
func TestPaperContractC5TrustStatsFeedCost(t *testing.T) {
	s := openTestStore(t)
	const n = 300
	var recs []types.CommitmentRecord
	for i := 0; i < n; i++ {
		rec := inboxRecord(fmt.Sprintf("cell-%d:score:a", i), fmt.Sprintf("texture:d%d", i), "capture:o1")
		rec.Kind = types.CommitmentKindResolve
		rec.Resolve = &types.CommitmentResolve{Verdict: "adds"}
		recs = append(recs, rec)
		if len(recs) == 100 {
			mustCommitInbox(t, s, fmt.Sprintf("cmd-seed-%d", i), nil, recs...)
			recs = nil
		}
	}
	start := time.Now()
	got, err := s.ListInboxRecords(context.Background(), inboxTestOwner, inboxTestComputer, "capture:o1", 0, 0)
	took := time.Since(start)
	if err != nil || len(got) != n {
		t.Fatalf("list = %d records, %v", len(got), err)
	}
	perRow := took / n
	t.Logf("read+decode %d score rows in %v (%v per row); 7,680 collisions/day is %d rows after one year, about %v per closing command",
		n, took, perRow, 7680*365, perRow*time.Duration(7680*365))
	for _, r := range got {
		if r.Resolve == nil || r.Resolve.Verdict == "" {
			t.Fatalf("score row without verdict: %+v", r)
		}
		// no probability, author or kind stamp to compute Accuracy from
	}
}
