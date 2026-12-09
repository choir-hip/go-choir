//go:build papercontract

package store

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/sectionlist"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// Paper contract C4 (front order, bootstrap). Each test pushes a proposed
// record through the existing store path and asserts what happens today.

const c4Front = "front:" + inboxTestOwner
const c4FrontLedger = "ledger:front:" + inboxTestOwner

func c4OrderRecord(id, from, to string, subtype types.CommitmentDirectiveSubtype, o types.CommitmentOrder) types.CommitmentRecord {
	rec := inboxRecord(id, from, to)
	rec.Kind = types.CommitmentKindDirective
	rec.Directive = &types.CommitmentDirective{Subtype: subtype, Body: types.ProposedOrderBody(o)}
	return rec
}

// The order directive, as SPINE 1 names it: subtype `order`, front -> ledger.
func TestPaperContractC4OrderDirectiveSubtypeRefused(t *testing.T) {
	s := openTestStore(t)
	for name, o := range map[string]types.CommitmentOrder{
		"empty":     {},
		"non-empty": {Entries: []types.OrderEntry{{DocID: "doc-a"}, {DocID: "doc-b"}}},
	} {
		_, err := commitInbox(t, s, "c4-order-"+name, nil,
			c4OrderRecord("c4-order-"+name, c4Front, c4FrontLedger, types.CommitmentDirectiveOrderProposed, o))
		if !errors.Is(err, ErrInboxRefused) {
			t.Fatalf("%s order: want ErrInboxRefused, got %v", name, err)
		}
		if !strings.Contains(err.Error(), "requires a valid subtype") {
			t.Fatalf("%s order: refusal text %q", name, err)
		}
		t.Logf("REFUSE %s: %v", name, err)
	}
	if err := types.ValidateProposedOrder(types.CommitmentOrder{}); err != nil {
		t.Fatalf("an empty order must be admitted by the proposed validator: %v", err)
	}
}

// Inbox = SenderInbox is refused, so the ledger prefix is what makes the
// front's own order admissible; and nothing in the store checks that the
// sender is the front.
func TestPaperContractC4OrderCarriedOnNoticeAndWakesToday(t *testing.T) {
	s := openTestStore(t)
	self := c4OrderRecord("c4-self", c4Front, c4Front, types.CommitmentDirectiveNotice, types.CommitmentOrder{})
	_, err := commitInbox(t, s, "c4-self", nil, self)
	if !errors.Is(err, ErrInboxRefused) || !strings.Contains(err.Error(), "needs distinct desk:subject inbox and sender_inbox") {
		t.Fatalf("self order: %v", err)
	}
	t.Logf("REFUSE self inbox: %v", err)

	// The order rides in an existing subtype's Body. Empty and non-empty.
	empty := c4OrderRecord("c4-order-empty", c4Front, c4FrontLedger, types.CommitmentDirectiveNotice, types.CommitmentOrder{})
	full := c4OrderRecord("c4-order-full", c4Front, c4FrontLedger, types.CommitmentDirectiveNotice,
		types.CommitmentOrder{Entries: []types.OrderEntry{{DocID: "doc-a"}}})
	r1 := mustCommitInbox(t, s, "c4-order-1", nil, empty)
	r2 := mustCommitInbox(t, s, "c4-order-2", nil, full)
	if r1.Records[0].InboxSeq != 1 || r2.Records[0].InboxSeq != 2 {
		t.Fatalf("seqs %d %d", r1.Records[0].InboxSeq, r2.Records[0].InboxSeq)
	}
	// SPINE 3.1 DIFFERS: today an agent record to a ledger: inbox wakes.
	if r1.Records[0].WakeID == "" || !RecordWakesReader(empty) {
		t.Fatalf("today an agent record to %s wakes its reader (WakeID=%q); SPINE says never", c4FrontLedger, r1.Records[0].WakeID)
	}
	// Any sender is admitted by the store: sender trust is the resolver's job.
	forged := c4OrderRecord("c4-order-forged", "beat:world", c4FrontLedger, types.CommitmentDirectiveNotice, types.CommitmentOrder{})
	mustCommitInbox(t, s, "c4-order-3", nil, forged)
	assertInboxHeadsMatchRebuild(t, s)
}

// Beat casts: ten, front -> beat:new, one per house section.
func c4BeatCast(id, to, objective string) types.CommitmentRecord {
	return inboxCast(id, c4Front, to, types.CommitmentCast{})
}

func TestPaperContractC4BeatCastChunk(t *testing.T) {
	s := openTestStore(t)
	house := sectionlist.House()
	var recs []types.CommitmentRecord
	for _, sec := range house.Sections {
		recs = append(recs, c4BeatCast("bootstrap-tree:c1:1:"+sec.ID, "beat:new", sec.ID))
	}
	if len(recs) != 10 {
		t.Fatalf("house sections: %d", len(recs))
	}
	receipt, err := commitInbox(t, s, "bootstrap-tree:c1:1", nil, recs...)
	if err != nil {
		t.Fatalf("ADMIT expected for ten casts to beat:new: %v", err)
	}
	// Admitted: every record sits in the one fixed inbox beat:new. Nothing
	// turns a beat:new cast into beat:<id>, and the cast has no Open body.
	if len(receipt.Records) != 10 {
		t.Fatalf("receipt has %d records", len(receipt.Records))
	}
	for i, r := range receipt.Records {
		if r.Inbox != "beat:new" || r.InboxSeq != int64(i+1) || r.WakeID == "" || r.OpenedStory {
			t.Fatalf("record %d = %+v; want beat:new seq %d with a wake, no story opened", i, r, i+1)
		}
	}
	for _, sec := range house.Sections {
		if seq, _ := s.InboxHead(context.Background(), inboxTestOwner, inboxTestComputer, "beat:"+sec.ID); seq != 0 {
			t.Fatalf("beat:%s has a head today", sec.ID)
		}
	}
	head, _ := s.InboxHead(context.Background(), inboxTestOwner, inboxTestComputer, "beat:new")
	t.Logf("ADMIT-AS-PLAIN-CAST: 10 casts, %d in the single inbox beat:new, 0 in any beat:<id>; wakes: %q", head, receipt.Records[0].WakeID)
}

func TestPaperContractC4BeatAddressTechAI(t *testing.T) {
	slug := regexp.MustCompile(`^[a-z0-9-]+$`)
	var bad []string
	for _, sec := range sectionlist.House().Sections {
		if !slug.MatchString(sec.ID) {
			bad = append(bad, sec.ID)
		}
	}
	if len(bad) != 1 || bad[0] != "tech_ai" {
		t.Fatalf("house ids outside [a-z0-9-]: %v", bad)
	}
	s := openTestStore(t)
	// The store checks only desk:subject; beat:tech_ai is a valid inbox today.
	rec := inboxCast("c4-tech", c4Front, "beat:tech_ai", types.CommitmentCast{})
	if _, err := commitInbox(t, s, "c4-tech", nil, rec); err != nil {
		t.Fatalf("beat:tech_ai refused by the store: %v", err)
	}
	t.Logf("ADMIT by the store; the slug charset [a-z0-9-] excludes %v, so the ruling is the design's, not the store's", bad)
}

// Chunk reruns.
func c4Chunk(prefix string, n int) []types.CommitmentRecord {
	var out []types.CommitmentRecord
	for i := 0; i < n; i++ {
		out = append(out, inboxNote(fmt.Sprintf("%s:%d", prefix, i), c4Front, fmt.Sprintf("texture:doc-%s-%d", prefix, i)))
	}
	return out
}

func TestPaperContractC4ChunkRerunsAndPartialTree(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	chunk1 := c4Chunk("adopt1", 200)
	r1, err := commitInbox(t, s, "bootstrap-tree:c1:1", nil, chunk1...)
	if err != nil {
		t.Fatalf("200-record chunk: %v", err)
	}
	// The same command again replays.
	again, err := commitInbox(t, s, "bootstrap-tree:c1:1", nil, chunk1...)
	if err != nil || !again.Replay || len(again.Records) != len(r1.Records) {
		t.Fatalf("rerun of the identical chunk: replay=%v err=%v", again.Replay, err)
	}
	// A rerun that rebuilds the records (fresh CommittedAt, same ids) is a
	// different digest: a conflict, not a replay.
	rebuilt := c4Chunk("adopt1", 200)
	for i := range rebuilt {
		rebuilt[i].Provenance.CommittedAt = time.Now().Add(time.Hour).UTC().Format(time.RFC3339Nano)
	}
	rr, err := commitInbox(t, s, "bootstrap-tree:c1:1", nil, rebuilt...)
	if err != nil || !rr.Replay {
		t.Fatalf("a rebuilt chunk (new CommittedAt, same ids and bodies) should replay: replay=%v err=%v", rr.Replay, err)
	}
	// A chunk whose content moved (one story added by a later boot) under the
	// same command id is a conflict: a rerun must name a new chunk or skip.
	grown := c4Chunk("adopt1", 201)
	_, err = commitInbox(t, s, "bootstrap-tree:c1:1", nil, grown...)
	t.Logf("grown chunk under the same command id: %v", err)
	if !errors.Is(err, ErrLifecycleCommandConflict) {
		t.Fatalf("want ErrLifecycleCommandConflict, got %v", err)
	}
	// The same record ids under a NEW command id (the skip-stored-ids rule
	// not applied): what does the store do?
	_, dupErr := commitInbox(t, s, "bootstrap-tree:c1:1b", nil, chunk1[0])
	wantDup := "inbox: record adopt1:0 is already committed: inbox record refused"
	if !errors.Is(dupErr, ErrInboxRefused) || dupErr.Error() != wantDup {
		t.Fatalf("stored record id in a second command: %v, want %q", dupErr, wantDup)
	}
	// Chunk 2 has one bad record: the whole chunk 2 is refused, chunk 1 stays.
	chunk2 := c4Chunk("adopt2", 5)
	chunk2[3].Directive.Body = ""
	_, err = commitInbox(t, s, "bootstrap-tree:c1:2", nil, chunk2...)
	if !errors.Is(err, ErrInboxRefused) {
		t.Fatalf("chunk 2: %v", err)
	}
	t.Logf("chunk 2 refused: %v", err)
	if seq, _ := s.InboxHead(ctx, inboxTestOwner, inboxTestComputer, "texture:doc-adopt1-0"); seq != 1 {
		t.Fatalf("chunk 1 is not committed after chunk 2 refused: head %d", seq)
	}
	for i := 0; i < 5; i++ {
		inbox := fmt.Sprintf("texture:doc-adopt2-%d", i)
		if seq, _ := s.InboxHead(ctx, inboxTestOwner, inboxTestComputer, inbox); seq != 0 {
			t.Fatalf("a refused chunk left a record in %s: head %d", inbox, seq)
		}
		if exists, err := s.CommitmentRecordExists(ctx, inboxTestOwner, inboxTestComputer, fmt.Sprintf("adopt2:%d", i)); err != nil || exists {
			t.Fatalf("record adopt2:%d exists after the refusal: %v %v", i, exists, err)
		}
	}
	// So a refused chunk k+1 leaves chunks 1..k committed: a partial tree.
	// A 201-record chunk: is there a store size limit?
	big, err := commitInbox(t, s, "bootstrap-tree:c1:big", nil, c4Chunk("big", 201)...)
	if err != nil || len(big.Records) != 201 {
		t.Fatalf("201 records: %v (%d); 200 is a design parameter, not a store limit", err, len(big.Records))
	}
}

// Revert: what today's code (the old code of a revert) does with the new
// forecast shapes the spine adds.
func TestPaperContractC4RevertOldViewsReadForecastsAsClaimsAndDispatches(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	const beat, ledger = "beat:world", "ledger:beat:world"
	fc := inboxRecord("c4-forecast", beat, ledger)
	fc.Kind = types.CommitmentKindPrecommit
	fc.Precommit = &types.CommitmentPrecommit{Question: "prominence of story x", Distribution: map[string]float64{"quiet": 0.5, "loud": 0.5}, Resolver: "host:settle", ForecastKind: "prominence"}
	mustCommitInbox(t, s, "c4-fc", nil, fc)

	claims, err := s.ListCommitmentClaimRecords(ctx, inboxTestOwner, inboxTestComputer, 50)
	if err != nil {
		t.Fatal(err)
	}
	isClaim := false
	for _, c := range claims {
		isClaim = isClaim || c.RecordID == "c4-forecast"
	}
	out, err := s.OutstandingDispatches(ctx, inboxTestOwner, inboxTestComputer, beat)
	if err != nil {
		t.Fatal(err)
	}
	isDispatch := false
	for _, d := range out {
		isDispatch = isDispatch || d.RecordID == "c4-forecast"
	}
	t.Logf("after ST4: forecast read as claim=%v, as outstanding dispatch=%v", isClaim, isDispatch)
	if isClaim || isDispatch {
		t.Fatalf("a forecast precommit to a ledger read as a claim or dispatch after ST4")
	}
	// The same shape with no forecast kind (what a reverted binary writes back
	// as) is still a claim, and a ledger: precommit is no dispatch either way.
	plain := inboxRecord("c4-plain", beat, ledger)
	plain.Kind = types.CommitmentKindPrecommit
	plain.Precommit = &types.CommitmentPrecommit{Question: "q", Distribution: map[string]float64{"a": 1}, Resolver: "host:settle"}
	mustCommitInbox(t, s, "c4-plain", nil, plain)
	claims, _ = s.ListCommitmentClaimRecords(ctx, inboxTestOwner, inboxTestComputer, 50)
	plainClaim := false
	for _, c := range claims {
		plainClaim = plainClaim || c.RecordID == "c4-plain"
	}
	if !plainClaim {
		t.Fatalf("a precommit with no forecast kind is no longer a claim")
	}
	// A directive of the other kinds is not a claim.
	mustCommitInbox(t, s, "c4-lesson", nil, inboxNote("c4-lesson", beat, ledger))
	claims, _ = s.ListCommitmentClaimRecords(ctx, inboxTestOwner, inboxTestComputer, 50)
	for _, c := range claims {
		if c.RecordID == "c4-lesson" {
			t.Fatalf("a directive was read as a claim")
		}
	}
}
