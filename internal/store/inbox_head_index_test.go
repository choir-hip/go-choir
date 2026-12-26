package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// openConversationHeads answered by scanning every conversation head of the
// owner on every run end (21.78% of the live Paper VM's CPU, boot46). It is
// now answered from an in-memory index of open heads
// (conversation_head_index.go). Ways the index can fail, written before the
// code:
//
//  1. It differs from the scan: a head missing, extra, stale in content or
//     out of order, for the recipient and caster filters.
//  2. A transition after hydration is missed: open -> closed, closed ->
//     reopened (a new round), a new conversation.
//  3. A write path the index does not see leaves it stale: a direct
//     PutObject/PutBatch/DeleteObject (tombstone), a tape-bound write that
//     goes through the interceptor and finalizeBatch, a projection op
//     appended without the SQL store (AppendProjectionOps), a replayed
//     finalize, a vocabulary migration's raw SQL, a restore/Reopen onto a
//     different state file.
//  4. A refused (conflicting) write changes what the index answers.
//  5. conversation_id metadata that is missing or not a string skips a head
//     the scan read whole.
//  6. Owners or computers leak into each other.
//  7. A tombstoned head is still reported.
//  8. Two readers and a writer race: a torn or backwards answer, or a data
//     race.
//  9. A caller mutating a returned head changes the index.
// 10. A cached answer skips the object graph's read gate, or answers after
//     Close instead of failing.
// 11. A body that does not decode no longer fails the read.
// 12. A new writer of og_objects appears and nobody decides what the index
//     does about it.

// openConversationHeadsScan is openConversationHeads as it was before the
// index: the oracle.
func (s *Store) openConversationHeadsScan(ctx context.Context, ownerID, computerID string, wanted func(string) bool, keep func(types.ConversationHead) bool) ([]types.ConversationHead, error) {
	ownerID, computerID = strings.TrimSpace(ownerID), strings.TrimSpace(computerID)
	objs, err := s.ogReadStore.ListObjectsByKindOwnerWhere(ctx, string(ogKindConversationHead), ownerID, -1, func(ref objectgraph.HeaderRow) (bool, error) {
		if ref.Tombstone || ref.ComputerID != computerID {
			return false, nil
		}
		var meta struct {
			ConversationID string `json:"conversation_id"`
		}
		if wanted != nil && json.Unmarshal(ref.Metadata, &meta) == nil && meta.ConversationID != "" && !wanted(meta.ConversationID) {
			return false, nil
		}
		return true, nil
	})
	if err != nil {
		return nil, err
	}
	var open []types.ConversationHead
	for _, obj := range objs {
		if obj.Tombstone {
			continue
		}
		head, err := decodeLifecycleObject[types.ConversationHead](obj)
		if err != nil {
			return nil, fmt.Errorf("conversation head decode %s: %w", obj.CanonicalID, err)
		}
		if head.Open && (keep == nil || keep(head)) {
			open = append(open, head)
		}
	}
	sort.Slice(open, func(i, j int) bool { return open[i].ConversationID < open[j].ConversationID })
	return open, nil
}

func testHead(t *testing.T, owner, computer, key string, head types.ConversationHead, meta map[string]any) objectgraph.Object {
	t.Helper()
	now := time.Now().UTC()
	obj, err := lifecycleObject(ogKindConversationHead, owner, computer, key, head, meta, now, now)
	if err != nil {
		t.Fatal(err)
	}
	return obj
}

func simpleHead(t *testing.T, owner, computer, conv string, open bool) objectgraph.Object {
	t.Helper()
	return testHead(t, owner, computer, conv, types.ConversationHead{ConversationID: conv, Round: 1, Open: open, CasterInbox: "management:x", RecipientInbox: "texture:d1"},
		map[string]any{"conversation_id": conv})
}

// checkHeadsMatchScan compares every read of the index with the scan.
func checkHeadsMatchScan(t *testing.T, s *Store, owner, computer string) []types.ConversationHead {
	t.Helper()
	ctx := context.Background()
	wantedTexture := func(id string) bool { return strings.Contains(id, "texture:") }
	keepRound := func(h types.ConversationHead) bool { return h.Round > 1 }
	filters := []struct {
		name   string
		wanted func(string) bool
		keep   func(types.ConversationHead) bool
	}{{"all", nil, nil}, {"wanted", wantedTexture, nil}, {"keep", nil, keepRound}, {"both", wantedTexture, keepRound}}
	var all []types.ConversationHead
	for _, f := range filters {
		want, wantErr := s.openConversationHeadsScan(ctx, owner, computer, f.wanted, f.keep)
		got, gotErr := s.openConversationHeads(ctx, owner, computer, f.wanted, f.keep)
		if (wantErr == nil) != (gotErr == nil) {
			t.Fatalf("%s %s/%s: scan err %v, index err %v", f.name, owner, computer, wantErr, gotErr)
		}
		wantJSON, _ := json.Marshal(want)
		gotJSON, _ := json.Marshal(got)
		if string(wantJSON) != string(gotJSON) {
			t.Fatalf("%s %s/%s:\n index %s\n  scan %s", f.name, owner, computer, gotJSON, wantJSON)
		}
		if f.name == "all" {
			all = got
		}
	}
	return all
}

func putHeads(t *testing.T, s *Store, objs ...objectgraph.Object) {
	t.Helper()
	if err := s.ogStore.PutBatch(context.Background(), objectgraph.Batch{Objects: objs}); err != nil {
		t.Fatal(err)
	}
}

func TestConversationHeadIndexSeesDirectWrites(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	const owner, computer = "owner-idx", "computer-idx"
	putHeads(t, s, simpleHead(t, owner, computer, "conv:a|texture:d1", true), simpleHead(t, owner, computer, "conv:b|texture:d1", false),
		simpleHead(t, owner, "computer-other", "conv:c|texture:d1", true), simpleHead(t, "owner-other", computer, "conv:d|texture:d1", true))
	if got := checkHeadsMatchScan(t, s, owner, computer); len(got) != 1 {
		t.Fatalf("open = %v", got)
	}
	checkHeadsMatchScan(t, s, owner, "computer-other")
	checkHeadsMatchScan(t, s, "owner-other", computer)

	// A new open head, a close, a reopen.
	putHeads(t, s, simpleHead(t, owner, computer, "conv:e|texture:d1", true))
	if got := checkHeadsMatchScan(t, s, owner, computer); len(got) != 2 {
		t.Fatalf("after new head: %v", got)
	}
	closed := simpleHead(t, owner, computer, "conv:a|texture:d1", false)
	if err := s.ogStore.PutObject(ctx, closed); err != nil {
		t.Fatal(err)
	}
	if got := checkHeadsMatchScan(t, s, owner, computer); len(got) != 1 {
		t.Fatalf("after close: %v", got)
	}
	reopened := testHead(t, owner, computer, "conv:a|texture:d1", types.ConversationHead{ConversationID: "conv:a|texture:d1", Round: 2, Open: true,
		Hypotheses: map[string]types.HypothesisState{"H1": {ID: "H1", Statement: "s"}}}, map[string]any{"conversation_id": "conv:a|texture:d1"})
	putHeads(t, s, reopened)
	got := checkHeadsMatchScan(t, s, owner, computer)
	if len(got) != 2 || got[0].Round != 2 {
		t.Fatalf("after reopen: %v", got)
	}
	// Mutating an answer does not reach the index.
	delete(got[0].Hypotheses, "H1")
	got[0].Open = false
	checkHeadsMatchScan(t, s, owner, computer)

	// Tombstone by upsert, then a delete.
	tomb := reopened
	tomb.Tombstone = true
	if err := s.ogStore.PutObject(ctx, tomb); err != nil {
		t.Fatal(err)
	}
	if got := checkHeadsMatchScan(t, s, owner, computer); len(got) != 1 {
		t.Fatalf("after tombstone: %v", got)
	}
	eObj := simpleHead(t, owner, computer, "conv:e|texture:d1", true)
	if err := s.ogStore.DeleteObject(ctx, eObj.CanonicalID); err != nil {
		t.Fatal(err)
	}
	if got := checkHeadsMatchScan(t, s, owner, computer); len(got) != 0 {
		t.Fatalf("after delete: %v", got)
	}

	// A refused write leaves the answer as it was.
	stale := simpleHead(t, owner, computer, "conv:b|texture:d1", true)
	err := s.ogStore.PutBatchConditional(ctx, []objectgraph.ObjectCondition{{CanonicalID: stale.CanonicalID, Exists: false}}, objectgraph.Batch{Objects: []objectgraph.Object{stale}})
	if !errors.Is(err, objectgraph.ErrConflict) {
		t.Fatalf("conflict = %v", err)
	}
	if got := checkHeadsMatchScan(t, s, owner, computer); len(got) != 0 {
		t.Fatalf("after refused write: %v", got)
	}
}

func TestConversationHeadIndexReadsHeadsWithBadConversationIDMetadata(t *testing.T) {
	s := openTestStore(t)
	const owner, computer = "owner-meta", "computer-meta"
	mk := func(key, conv string, meta map[string]any) objectgraph.Object {
		return testHead(t, owner, computer, key, types.ConversationHead{ConversationID: conv, Round: 1, Open: true}, meta)
	}
	putHeads(t, s,
		mk("k1", "conv:x|texture:d1", map[string]any{}),
		mk("k2", "conv:y|texture:d1", map[string]any{"conversation_id": 7}),
		mk("k3", "conv:z|texture:d1", map[string]any{"conversation_id": ""}),
		mk("k4", "conv:w|research:d1", map[string]any{"conversation_id": "conv:w|research:d1"}))
	got := checkHeadsMatchScan(t, s, owner, computer)
	if len(got) != 4 {
		t.Fatalf("open = %v", got)
	}
}

func TestConversationHeadIndexReportsUndecodableBodies(t *testing.T) {
	s := openTestStore(t)
	const owner, computer = "owner-bad", "computer-bad"
	bad := simpleHead(t, owner, computer, "conv:a|texture:d1", true)
	bad.Body = []byte(`{"round":"not a number"}`)
	bad.ContentHash = objectgraph.ContentHash(ogKindConversationHead, bad.Body, bad.Metadata)
	putHeads(t, s, bad, simpleHead(t, owner, computer, "conv:b|research:d1", true))
	checkHeadsMatchScan(t, s, owner, computer) // errors on both sides for "all", not for the wanted filter
}

func TestConversationHeadIndexReadGateAndClose(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	const owner, computer = "owner-gate", "computer-gate"
	putHeads(t, s, simpleHead(t, owner, computer, "conv:a|texture:d1", true))
	checkHeadsMatchScan(t, s, owner, computer) // hydrate
	refused := objectgraph.WithReader(ctx, objectgraph.Writer("desk:research"))
	_, wantErr := s.openConversationHeadsScan(refused, owner, computer, nil, nil)
	_, gotErr := s.openConversationHeads(refused, owner, computer, nil, nil)
	if (wantErr == nil) != (gotErr == nil) {
		t.Fatalf("read gate: scan %v, index %v", wantErr, gotErr)
	}
	if _, err := s.openConversationHeads(ctx, "", computer, nil, nil); err == nil {
		t.Fatal("empty owner must fail as the scan did")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.openConversationHeads(ctx, owner, computer, nil, nil); err == nil {
		t.Fatal("a closed store answered from its index")
	}
}

func TestConversationHeadIndexFollowsReopenOntoAnotherFile(t *testing.T) {
	s := openTestStore(t)
	const owner, computer = "owner-swap", "computer-swap"
	putHeads(t, s, simpleHead(t, owner, computer, "conv:a|texture:d1", true))
	checkHeadsMatchScan(t, s, owner, computer)

	// A restore or base install: a different state file under the same Store.
	otherPath := filepath.Join(t.TempDir(), "runtime.db")
	other, err := Open(otherPath)
	if err != nil {
		t.Fatal(err)
	}
	putHeads(t, other, simpleHead(t, owner, computer, "conv:b|texture:d1", true), simpleHead(t, owner, computer, "conv:c|texture:d1", true))
	if err := other.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.Reopen(otherPath); err != nil {
		t.Fatal(err)
	}
	got := checkHeadsMatchScan(t, s, owner, computer)
	if len(got) != 2 || got[0].ConversationID != "conv:b|texture:d1" {
		t.Fatalf("after reopen: %v", got)
	}
	putHeads(t, s, simpleHead(t, owner, computer, "conv:d|texture:d1", true))
	if got := checkHeadsMatchScan(t, s, owner, computer); len(got) != 3 {
		t.Fatalf("write after reopen: %v", got)
	}
}

func TestConversationHeadIndexAfterVocabularyMigrationSQL(t *testing.T) {
	s := openTestStore(t)
	const owner, computer = "owner-vocab", "computer-vocab"
	head := simpleHead(t, owner, computer, "conv:a|texture:d1", true)
	putHeads(t, s, head, simpleHead(t, owner, computer, "conv:b|texture:d1", true))
	checkHeadsMatchScan(t, s, owner, computer)
	row := &ogObjectRow{canonicalID: head.CanonicalID, kind: string(ogKindConversationHead), dropped: true}
	if err := s.applyOGMigration(context.Background(), []*ogObjectRow{row}, nil); err != nil {
		t.Fatal(err)
	}
	if got := checkHeadsMatchScan(t, s, owner, computer); len(got) != 1 {
		t.Fatalf("after the migration dropped a head: %v", got)
	}
}

// The tape-bound writer, and a projection appended without the SQL store:
// both reach the rows through finalizeBatch.
func TestConversationHeadIndexSeesTapeFinalizes(t *testing.T) {
	ctx := context.Background()
	s := openProjectStore(t)
	const computer, owner = "computer-heads-tape", "owner-inbox"
	prepareGenesis(t, s, computer, "genesis-heads-tape")
	if err := bindResidueTape(t, s, computer); err != nil {
		t.Fatal(err)
	}
	checkHeadsMatchScan(t, s, owner, computer) // hydrate while empty

	putHeads(t, s, simpleHead(t, owner, computer, "conv:a|texture:d1", true))
	if got := checkHeadsMatchScan(t, s, owner, computer); len(got) != 1 {
		t.Fatalf("after a bound write: %v", got)
	}

	obj := simpleHead(t, owner, computer, "conv:b|texture:d1", true)
	body, err := json.Marshal(obj)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AppendProjectionOps(ctx, []computerevent.ProjectionOp{{Kind: computerevent.ProjectionOpObject, CanonicalID: obj.CanonicalID, Body: body}}); err != nil {
		t.Fatal(err)
	}
	if got := checkHeadsMatchScan(t, s, owner, computer); len(got) != 2 {
		t.Fatalf("after a projected op: %v", got)
	}
}

// The real commit path: open, close by a final report, reopen by a new cast,
// and the record fold still agrees.
func TestConversationHeadIndexThroughInboxCommits(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	rng := rand.New(rand.NewSource(7))
	boxes := []string{"management:" + inboxTestOwner, "texture:d1", "research:d1"}
	checkHeadsMatchScan(t, s, inboxTestOwner, inboxTestComputer)
	for step := 0; step < 120; step++ {
		from, to := boxes[rng.Intn(len(boxes))], boxes[rng.Intn(len(boxes))]
		if from == to {
			continue
		}
		id := fmt.Sprintf("x%03d", step)
		var rec types.CommitmentRecord
		if rng.Intn(2) == 0 {
			rec = inboxCast(id, from, to, types.CommitmentCast{Hypotheses: []types.CastHypothesis{hyp("h "+id, 0.4)}})
		} else {
			rec = inboxReport(id, from, to, true, types.CommitmentReport{StopReason: "done"})
		}
		if _, err := commitInbox(t, s, "cmd-"+id, nil, rec); err != nil && !errors.Is(err, ErrInboxRefused) {
			t.Fatal(err)
		}
		checkHeadsMatchScan(t, s, inboxTestOwner, inboxTestComputer)
		assertOpenRoundsAgree(t, s, to)
	}
	problems, err := s.VerifyInboxHeads(ctx, inboxTestOwner, inboxTestComputer)
	if err != nil || len(problems) != 0 {
		t.Fatalf("verify heads: %v %v", problems, err)
	}
}

func TestConversationHeadIndexConcurrentReadersAndWriter(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	const owner, computer = "owner-race", "computer-race"
	const convs = 8
	name := func(i int) string { return fmt.Sprintf("conv:a%d|texture:d1", i) }
	mk := func(i, round int, open bool) objectgraph.Object {
		return testHead(t, owner, computer, name(i), types.ConversationHead{ConversationID: name(i), Round: round, Open: open},
			map[string]any{"conversation_id": name(i)})
	}
	var writes []objectgraph.Object
	for round := 1; round <= 25; round++ {
		for i := 0; i < convs; i++ {
			writes = append(writes, mk(i, round, true))
		}
	}
	done := make(chan struct{})
	var wg sync.WaitGroup
	for r := 0; r < 4; r++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			seen := map[string]int{}
			for {
				select {
				case <-done:
					return
				default:
				}
				got, err := s.OpenConversationHeads(ctx, owner, computer)
				if err != nil {
					t.Error(err)
					return
				}
				for _, h := range got {
					if h.Round < seen[h.ConversationID] {
						t.Errorf("%s went back from round %d to %d", h.ConversationID, seen[h.ConversationID], h.Round)
						return
					}
					seen[h.ConversationID] = h.Round
				}
			}
		}()
	}
	for _, obj := range writes {
		if err := s.ogStore.PutObject(ctx, obj); err != nil {
			t.Error(err)
			break
		}
	}
	close(done)
	wg.Wait()
	got := checkHeadsMatchScan(t, s, owner, computer)
	if len(got) != convs || got[0].Round != 25 {
		t.Fatalf("after the writer: %v", got)
	}
}

// Every writer of og_objects (TestOnlyMaintainedWritersTouchOgObjects lists
// them) says here what the conversation head index does about it, so a new
// one cannot appear without the decision.
func TestConversationHeadIndexCoversEveryOgWriter(t *testing.T) {
	covered := map[string]string{
		"objectgraph/sql_store.go|<package>":                               "SQLStore.PutObject and putBatch note their objects",
		"objectgraph/sql_store.go|DeleteObject":                            "DeleteObject notes its id",
		"store/project.go|projectObject":                                   "finalizeBatch notes the batch's heads after commit",
		"store/object_retire.go|projectObjectRetire":                       "choir.event only (ObjectRetireProjection.Validate)",
		"store/actor_wake_retire.go|projectActorWakeRetire":                "actor wake outbox rows only",
		"store/texture_source_set_retire.go|projectTextureSourceSetRetire": "texture source graph rows only",
		"store/vocab_migrate_og.go|applyOGMigration":                       "invalidates the whole index",
		"store/vocab_migrate_og.go|revertOGMigration":                      "invalidates the whole index",
	}
	have := map[string]bool{}
	for file, fns := range maintainedOGWriters {
		for _, fn := range fns {
			have[file+"|"+fn] = true
			if covered[file+"|"+fn] == "" {
				t.Errorf("%s %s writes og_objects: decide what the conversation head index does about it", file, fn)
			}
		}
	}
	for key := range covered {
		if !have[key] {
			t.Errorf("%s is no longer a listed writer", key)
		}
	}
}
