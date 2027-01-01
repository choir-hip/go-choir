package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// The run-end check reads open rounds from the conversation heads
// (OpenRoundsAddressedTo) instead of folding every record of the inbox
// (OpenRounds). Ways it can fail, written before the code:
//
//  1. A round the fold reports open, addressed to the inbox, is missing
//     from the head read (a conversation whose head is not found, an
//     inbox on the other side of the conversation id, a tombstone).
//  2. A round is reported that the fold says closed, or addressed to the
//     other party, or of another owner or computer.
//  3. The two agree on the set but not the content (round, caster,
//     hypotheses) or the order.
//
// The test drives random casts, reports, finals, notes and system closures
// through the real commit path, including refused ones, and compares both
// reads for every inbox after every step.
func TestOpenRoundsAddressedToMatchesRecordFold(t *testing.T) {
	ctx := context.Background()
	for _, seed := range []int64{1, 1014} {
		t.Run(fmt.Sprintf("seed-%d", seed), func(t *testing.T) {
			s := openTestStore(t)
			rng := rand.New(rand.NewSource(seed))
			management := "management:" + inboxTestOwner
			inboxes := []string{management, "texture:d1", "texture:d2", "research:d1", "engineering:a1", "source:s1", "research:d|2"}
			committed, refused := 0, 0
			for step := 0; step < 100; step++ {
				from, to := inboxes[rng.Intn(len(inboxes))], inboxes[rng.Intn(len(inboxes))]
				if from == to {
					continue
				}
				id := fmt.Sprintf("s%d-r%03d", seed, step)
				var rec types.CommitmentRecord
				switch rng.Intn(7) {
				case 0, 1:
					rec = inboxCast(id, from, to, types.CommitmentCast{Hypotheses: []types.CastHypothesis{hyp("h "+id, 0.4)}})
				case 2:
					rec = inboxReport(id, from, to, true, types.CommitmentReport{StopReason: "done",
						Settled: []types.HypothesisSettlement{{ID: fmt.Sprintf("H%d", 1+rng.Intn(3)), Outcome: "held"}}})
				case 3:
					rec = inboxReport(id, from, to, false, types.CommitmentReport{Claims: []types.ReportClaim{{Text: "claim " + id}}})
				case 4:
					rec = inboxNote(id, from, to)
				case 5:
					rec = inboxReport(id, from, to, true, types.CommitmentReport{StopReason: "done"})
				default:
					// The system closure the run-end check itself writes.
					head, err := s.ConversationState(ctx, inboxTestOwner, inboxTestComputer, types.InboxConversationID(from, to))
					if err != nil {
						t.Fatal(err)
					}
					if !head.Open {
						continue
					}
					rec = types.NewRoundClosureRecord(head.CasterInbox, head.RecipientInbox, head.Round, "run_completed", "")
				}
				if _, err := commitInbox(t, s, "cmd-"+id, nil, rec); err != nil {
					if !errors.Is(err, ErrInboxRefused) {
						t.Fatalf("commit %s: %v", id, err)
					}
					refused++
					continue
				}
				committed++
				// A commit changes only its own conversation, so the two
				// parties are where the reads can diverge; every inbox is
				// compared at the end.
				assertOpenRoundsAgree(t, s, rec.Inbox)
				assertOpenRoundsAgree(t, s, rec.SenderInbox)
			}
			for _, inbox := range inboxes {
				assertOpenRoundsAgree(t, s, inbox)
			}
			assertInboxHeadsMatchRebuild(t, s)
			t.Logf("seed %d: %d committed, %d refused", seed, committed, refused)
			if committed < 30 || refused == 0 {
				t.Fatalf("fixture too thin: %d committed, %d refused", committed, refused)
			}
		})
	}
}

func assertOpenRoundsAgree(t *testing.T, s *Store, inbox string) {
	t.Helper()
	ctx := context.Background()
	folded, err := s.OpenRounds(ctx, inboxTestOwner, inboxTestComputer, inbox)
	if err != nil {
		t.Fatal(err)
	}
	var want []types.ConversationHead
	for _, round := range folded {
		if round.RecipientInbox == inbox {
			want = append(want, round)
		}
	}
	got, err := s.OpenRoundsAddressedTo(ctx, inboxTestOwner, inboxTestComputer, inbox)
	if err != nil {
		t.Fatal(err)
	}
	wantJSON, _ := json.Marshal(want)
	gotJSON, _ := json.Marshal(got)
	if string(gotJSON) != string(wantJSON) {
		t.Fatalf("open rounds addressed to %s:\n heads %s\n  fold %s", inbox, gotJSON, wantJSON)
	}
	// Another computer's heads never leak in.
	other, err := s.OpenRoundsAddressedTo(ctx, inboxTestOwner, "computer-other", inbox)
	if err != nil || len(other) != 0 {
		t.Fatalf("other computer's open rounds for %s = %v, %v", inbox, other, err)
	}
}

func TestOpenRoundBetween(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	from, to := "management:"+inboxTestOwner, "texture:d1"
	check := func(owner, computer, a, b string, want bool) {
		t.Helper()
		got, err := s.OpenRoundBetween(ctx, owner, computer, a, b)
		if err != nil || (got != nil) != want {
			t.Fatalf("pair %s to %s = %+v, %v", a, b, got, err)
		}
		if got != nil {
			head, err := s.ConversationState(ctx, owner, computer, types.InboxConversationID(a, b))
			lhs, _ := json.Marshal(got)
			rhs, _ := json.Marshal(head)
			if err != nil || string(lhs) != string(rhs) {
				t.Fatalf("point read %s fold %s: %v", lhs, rhs, err)
			}
		}
	}
	check(inboxTestOwner, inboxTestComputer, from, to, false)
	mustCommitInbox(t, s, "pair-open", nil, inboxCast("pair-cast", from, to, types.CommitmentCast{Hypotheses: []types.CastHypothesis{hyp("pair", 0.4)}}))
	check(inboxTestOwner, inboxTestComputer, from, to, true)
	check(inboxTestOwner, inboxTestComputer, to, from, false)
	check(inboxTestOwner, inboxTestComputer, from, "texture:d2", false)
	check(inboxTestOwner, "other", from, to, false)
	check("other", inboxTestComputer, from, to, false)
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := s.OpenRoundBetween(canceled, inboxTestOwner, inboxTestComputer, from, to); err == nil {
		t.Fatal("cancellation hidden")
	}
	mustCommitInbox(t, s, "pair-close", nil, types.NewRoundClosureRecord(from, to, 1, "run_completed", ""))
	check(inboxTestOwner, inboxTestComputer, from, to, false)
}

func TestOpenRoundsConversationCache(t *testing.T) {
	s := openTestStore(t)
	ctx := t.Context()
	closures := seedOpenRounds(t, s, 4)
	read := func() [][]types.ConversationHead {
		t.Helper()
		if _, err := s.OpenConversationHeads(ctx, " ", inboxTestComputer); err == nil {
			t.Fatal("empty owner accepted")
		}
		all, err := s.OpenConversationHeads(ctx, inboxTestOwner, inboxTestComputer)
		if err != nil {
			t.Fatal(err)
		}
		addressed, err := s.OpenRoundsAddressedTo(ctx, inboxTestOwner, inboxTestComputer, "research:doc-000")
		if err != nil {
			t.Fatal(err)
		}
		cast, err := s.OpenRoundsCastBy(ctx, inboxTestOwner, inboxTestComputer, "texture:doc-000")
		if err != nil {
			t.Fatal(err)
		}
		return [][]types.ConversationHead{all, addressed, cast}
	}
	before := read()
	if len(before[0]) != 4 || len(before[1]) != 1 || len(before[2]) != 1 {
		t.Fatal(before)
	}
	if got := read(); !reflect.DeepEqual(got, before) {
		t.Fatal(got)
	}
	if _, err := s.CommitInboxRecords(ctx, closureRequest(t, closures[0])); err != nil {
		t.Fatal(err)
	}
	after := read()
	if len(after[0]) != 3 || len(after[1]) != 0 || len(after[2]) != 0 {
		t.Fatalf("after closure %v", after)
	}
	mustCommitInbox(t, s, "reopen", nil, inboxCast("reopen", "texture:doc-000", "research:doc-000", types.CommitmentCast{}))
	if got := read(); len(got[0]) != 4 || len(got[1]) != 1 || got[1][0].Round != 2 {
		t.Fatal(got)
	}
	s.openConversations.reset()
	if _, err := s.DB().Exec("UPDATE og_bodies SET body=x'7b' WHERE obj_id=(SELECT obj_id FROM og_objects WHERE object_kind='choir.conversation_head' LIMIT 1)"); err != nil {
		t.Fatal(err)
	}

	if _, err := s.OpenConversationHeads(ctx, inboxTestOwner, inboxTestComputer); err == nil {
		t.Fatal("malformed body silently skipped")
	}
}

// Before the open predicate existed, large heads could be stored as zstd.
// The initial load must decode both closed and open legacy heads.
func TestOpenConversationHeadsLegacyCompressed(t *testing.T) {
	s := openTestStore(t)
	ctx := t.Context()
	closures := seedOpenRounds(t, s, 2)
	if _, err := s.CommitInboxRecords(ctx, closureRequest(t, closures[0])); err != nil {
		t.Fatal(err)
	}
	read := func() []types.ConversationHead {
		t.Helper()
		got, err := s.OpenConversationHeads(ctx, inboxTestOwner, inboxTestComputer)
		if err != nil || len(got) != 1 {
			t.Fatalf("heads=%v err=%v", got, err)
		}
		return got
	}
	want := read()
	rows, err := s.DB().Query("SELECT obj_id,body FROM og_bodies JOIN og_objects USING(obj_id) WHERE object_kind='choir.conversation_head'")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	frames := map[int64][]byte{}
	for rows.Next() {
		var id int64
		var body []byte
		if err := rows.Scan(&id, objectgraph.ScanBody(&body)); err != nil {
			t.Fatal(err)
		}
		// Use a compression-eligible kind to emulate the old encoder.
		frame, z, err := objectgraph.EncodeBodyForKind("choir.texture_revision", append(body, strings.Repeat(" ", 1024)...))
		if err != nil || !z {
			t.Fatal("legacy frame", err)
		}
		frames[id] = frame
	}
	if err := rows.Err(); err != nil || len(frames) != 2 {
		t.Fatal(len(frames), err)
	}
	for id, frame := range frames {
		if _, err := s.DB().Exec("UPDATE og_bodies SET body=? WHERE obj_id=?", frame, id); err != nil {
			t.Fatal(err)
		}
	}
	s.openConversations.reset()
	for range 2 {
		if got := read(); !reflect.DeepEqual(got, want) {
			t.Fatal(got)
		}
	}
}

func TestOpenConversationCacheSingleflight(t *testing.T) {
	s := openTestStore(t)
	ctx := t.Context()
	closures := seedOpenRounds(t, s, 2)
	scanned, resume := make(chan struct{}), make(chan struct{})
	var loads atomic.Int32
	s.openConversations.afterScan = func() {
		if loads.Add(1) == 1 {
			close(scanned)
		}
		<-resume
	}
	unblock := sync.OnceFunc(func() { close(resume) })
	defer unblock()
	first, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := s.OpenConversationHeads(first, inboxTestOwner, inboxTestComputer); done <- err }()
	<-scanned
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 6 {
		wg.Go(func() {
			got, err := s.OpenConversationHeads(ctx, inboxTestOwner, inboxTestComputer)
			if err != nil || len(got) != 1 || got[0].RecipientInbox != "texture:doc-001" {
				t.Errorf("stale load %v %v", got, err)
			}
		})
	}
	if _, err := s.CommitInboxRecords(ctx, closureRequest(t, closures[0])); err != nil {
		t.Fatal(err)
	}
	unblock()
	wg.Wait()
	if loads.Load() != 1 {
		t.Fatalf("loads %d", loads.Load())
	}
}

// Kernel commons admit every declared reader. Observe the reader lookup on
// a warm hit, where there is no SQL reader to check it for us.
type conversationReaderProbe struct {
	context.Context
	checked bool
}

func (p *conversationReaderProbe) Value(k any) any {
	v := p.Context.Value(k)
	if v == objectgraph.WriterResearch {
		p.checked = true
	}
	return v
}

func TestOpenConversationCacheDirectAndProjectedWrites(t *testing.T) {
	for _, tape := range []bool{false, true} {
		t.Run(fmt.Sprint("tape=", tape), func(t *testing.T) {
			var s *Store
			if tape {
				s = newTapeHarness(t).store
			} else {
				s = openTestStore(t)
			}
			ctx := objectgraph.WithWriter(t.Context(), objectgraph.WriterKernel)
			const o, c = "owner-head", "computer-head"
			id := types.InboxConversationID("a", "b")
			head := types.ConversationHead{ConversationID: id, Open: true, Round: 1, CasterInbox: "a", RecipientInbox: "b", PendingCasts: map[string]int64{"x": 1}, RecentResearchReports: []string{"y"}, Hypotheses: map[string]types.HypothesisState{"z": {ID: "z"}}}
			obj, err := lifecycleObject(ogKindConversationHead, o, c, id, head, map[string]any{"conversation_id": id}, time.Now(), time.Now())
			if err != nil {
				t.Fatal(err)
			}
			var loads atomic.Int32
			s.openConversations.afterScan = func() { loads.Add(1) }
			check := func(n int) []types.ConversationHead {
				t.Helper()
				got, err := s.OpenConversationHeads(ctx, o, c)
				if err != nil || len(got) != n {
					t.Fatalf("want %d heads, got %+v %v", n, got, err)
				}
				return got
			}
			check(0)
			if err := s.ogStore.PutObject(ctx, obj); err != nil {
				t.Fatal(err)
			}
			got := check(1)
			got[0].PendingCasts["x"] = 2
			got[0].RecentResearchReports[0] = "mutated"
			delete(got[0].Hypotheses, "z")
			if !reflect.DeepEqual(check(1)[0], head) {
				t.Fatal("aliased cache")
			}
			probe := &conversationReaderProbe{Context: objectgraph.WithReader(ctx, objectgraph.WriterResearch)}
			if _, err := s.OpenConversationHeads(probe, o, c); err != nil || !probe.checked {
				t.Fatal("reader gate skipped", err)
			}
			tomb := obj
			tomb.Tombstone = true
			if err := s.ogStore.PutBatch(ctx, objectgraph.Batch{Objects: []objectgraph.Object{tomb}}); err != nil {
				t.Fatal(err)
			}
			check(0)
			if err := s.ogStore.PutBatchConditional(ctx, nil, objectgraph.Batch{Objects: []objectgraph.Object{obj}}); err != nil {
				t.Fatal(err)
			}
			check(1)
			if err := s.ogStore.DeleteObject(ctx, obj.CanonicalID); err != nil {
				t.Fatal(err)
			}
			check(0)
			if loads.Load() != 1 {
				t.Fatal("writes triggered reload", loads.Load())
			}
			if tape {
				body, _ := json.Marshal(obj)
				if err := s.AppendProjectionOps(ctx, []computerevent.ProjectionOp{{Kind: computerevent.ProjectionOpObject, CanonicalID: obj.CanonicalID, Body: body}}); err != nil {
					t.Fatal(err)
				}
				check(1)
				return
			}
			bad := obj
			bad.Body = []byte("{")
			if err := s.ogStore.PutObject(ctx, bad); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				if _, err := s.OpenConversationHeads(ctx, o, c); err == nil {
					t.Fatal("served malformed head")
				}
			}
			if err := s.ogStore.PutObject(ctx, obj); err != nil {
				t.Fatal(err)
			}
			check(1)
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			if _, err := s.OpenConversationHeads(ctx, o, c); err == nil {
				t.Fatal("served closed store")
			}
			if err := s.Reopen(s.path); err != nil {
				t.Fatal(err)
			}
			check(1)
			if err := s.ogStore.DeleteObject(ctx, obj.CanonicalID); err != nil {
				t.Fatal(err)
			}
			check(0)
		})
	}
}

// Retirement currently refuses conversation heads. Exercise the same
// matched-ID collector used by projection without relaxing that boundary.
func TestOpenConversationColdPackRetireAndReset(t *testing.T) {
	if computerevent.ColdPackEligibleKind(string(ogKindConversationHead)) {
		t.Fatal("unexpected pack eligibility")
	}
	s := openTestStore(t)
	seedOpenRounds(t, s, 1)
	ctx := t.Context()
	read := func(n int) {
		t.Helper()
		got, err := s.OpenConversationHeads(ctx, inboxTestOwner, inboxTestComputer)
		if err != nil || len(got) != n {
			t.Fatalf("want %d, got %v %v", n, got, err)
		}
	}
	read(1)
	id, err := lifecycleCanonicalID(ogKindConversationHead, inboxTestOwner, inboxTestComputer, types.InboxConversationID("texture:doc-000", "research:doc-000"))
	if err != nil {
		t.Fatal(err)
	}
	var changes conversationChanges
	changes.retire(string(ogKindConversationHead), []string{id})
	s.openConversations.beforeCommit(changes, "")(false)
	read(1)
	s.openConversations.beforeCommit(changes, "")(true)
	read(0)
	s.openConversations.reset()
	read(1)
}

// Vocabulary cutover and its inverse rewrite graph rows in SQL, outside
// both the regular projection and direct Put paths.
func TestOpenConversationCacheVocabularyRewrite(t *testing.T) {
	s := openTestStore(t)
	ctx := t.Context()
	seedOpenRounds(t, s, 1)
	before, err := s.OpenConversationHeads(ctx, inboxTestOwner, inboxTestComputer)
	if err != nil || len(before) != 1 {
		t.Fatal(before, err)
	}
	h := before[0]
	obj, err := s.lifecycleGetObject(ctx, ogKindConversationHead, inboxTestOwner, inboxTestComputer, h.ConversationID)
	if err != nil {
		t.Fatal(err)
	}
	h.Open = false
	body, _ := json.Marshal(h)
	row := &ogObjectRow{canonicalID: obj.CanonicalID, newID: obj.CanonicalID, kind: string(ogKindConversationHead), dirty: true, body: body, metadata: obj.Metadata, newHash: objectgraph.ContentHash(ogKindConversationHead, body, obj.Metadata)}
	if err := s.applyOGMigration(ctx, []*ogObjectRow{row}, nil); err != nil {
		t.Fatal(err)
	}
	if after, err := s.OpenConversationHeads(ctx, inboxTestOwner, inboxTestComputer); err != nil || len(after) != 0 {
		t.Fatal(after, err)
	}
}
