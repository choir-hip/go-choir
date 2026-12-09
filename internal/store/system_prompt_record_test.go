package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
)

// Desk programs kept: the system prompt's text, once per distinct text
// (K7 lane k7-desk-programs). Ways it can fail, each with its test:
//
//  1. a second call with the same hash writes a second tape op
//     (growth per call, which the mission forbids)               TestSystemPromptIsWrittenOncePerHash
//  2. a restart forgets what was written and writes it again     ...AfterARestartWritesNothing
//  3. concurrent runs both see "unseen" and both write            ...ConcurrentRunsWriteOnce
//  4. a crash or refusal before the write leaves the hash
//     marked written, so the text is lost for ever                ...FailedWriteIsRetriedNotRemembered
//  5. a reply lost after the platform accepted writes it twice
//     in a way replay cannot take                                 ...LostReplyThenRetryReplaysToOneRow
//  6. replay from the tape does not rebuild the record            ...ReplaysFromTheTape
//  7. a record of a kind this binary does not know refuses a
//     replay (an older binary meeting the new kind)               ...UnknownKindProjectsOnReplay
//  8. a text is stored under a hash it does not have, or an
//     existing record under the hash is overwritten by other
//     text (a collision or a corrupt row is never papered over)   ...RefusesWhatDoesNotMatch
//  9. another owner's computer reads or shares the record         ...IsScopedToTheOwner
func spSHA(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

const spOwner = "owner-sp"

// promptOps are the tape ops of the system prompt kind the harness's tape
// holds, in order.
func promptOps(t *testing.T, h *tapeHarness) []computerevent.ProjectionOp {
	t.Helper()
	var out []computerevent.ProjectionOp
	for _, rec := range h.tape.snapshot() {
		for _, op := range h.tape.batchOps(t, rec) {
			if strings.Contains(op.CanonicalID, "choir.system_prompt") {
				out = append(out, op)
			}
		}
	}
	return out
}

func TestSystemPromptIsWrittenOncePerHash(t *testing.T) {
	h := newTapeHarness(t)
	ctx := context.Background()
	text := "You are the Texture desk.\n\nAvailable tools:\n- desk_go_eval"
	for i, want := range []bool{true, false, false} {
		created, err := h.store.RecordSystemPrompt(ctx, spOwner, h.computerID, spSHA(text), text)
		if err != nil || created != want {
			t.Fatalf("call %d: created=%v err=%v, want created=%v", i, created, err, want)
		}
	}
	if n := len(promptOps(t, h)); n != 1 {
		t.Fatalf("3 calls with one hash wrote %d tape ops, want 1", n)
	}
	other := text + " (edited)"
	if created, err := h.store.RecordSystemPrompt(ctx, spOwner, h.computerID, spSHA(other), other); err != nil || !created {
		t.Fatalf("a new text: created=%v err=%v", created, err)
	}
	if n := len(promptOps(t, h)); n != 2 {
		t.Fatalf("two distinct texts wrote %d ops, want 2", n)
	}
	got, err := h.store.GetSystemPrompt(ctx, spOwner, h.computerID, spSHA(text))
	if err != nil || got.Text != text || got.SHA256 != spSHA(text) {
		t.Fatalf("read back = %+v, %v", got, err)
	}
	if _, err := h.store.GetSystemPrompt(ctx, spOwner, h.computerID, spSHA("never written")); !errors.Is(err, ErrNotFound) {
		t.Fatalf("an unwritten hash read = %v, want ErrNotFound", err)
	}
}

func TestSystemPromptAfterARestartWritesNothing(t *testing.T) {
	h := newTapeHarness(t)
	ctx := context.Background()
	text := "prompt that survives a restart"
	if _, err := h.store.RecordSystemPrompt(ctx, spOwner, h.computerID, spSHA(text), text); err != nil {
		t.Fatal(err)
	}
	h.reopen()
	created, err := h.store.RecordSystemPrompt(ctx, spOwner, h.computerID, spSHA(text), text)
	if err != nil || created {
		t.Fatalf("after a restart: created=%v err=%v, want the existing record found", created, err)
	}
	if n := len(promptOps(t, h)); n != 1 {
		t.Fatalf("a restart wrote the record again: %d ops", n)
	}
}

func TestSystemPromptConcurrentRunsWriteOnce(t *testing.T) {
	h := newTapeHarness(t)
	ctx := context.Background()
	text := "prompt every run of the desk sends"
	const runs = 16
	var wg sync.WaitGroup
	var mu sync.Mutex
	createdCount := 0
	errs := make(chan error, runs)
	for i := 0; i < runs; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			created, err := h.store.RecordSystemPrompt(ctx, spOwner, h.computerID, spSHA(text), text)
			if created {
				mu.Lock()
				createdCount++
				mu.Unlock()
			}
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if createdCount != 1 || len(promptOps(t, h)) != 1 {
		t.Fatalf("%d concurrent runs: %d reported creating it, %d tape ops; want 1 and 1", runs, createdCount, len(promptOps(t, h)))
	}
}

func TestSystemPromptFailedWriteIsRetriedNotRemembered(t *testing.T) {
	h := newTapeHarness(t)
	ctx := context.Background()
	text := "prompt whose first write is refused by the platform"
	refuse := true
	h.tape.mu.Lock()
	h.tape.casErr = func(computerevent.CASRequest) error {
		if refuse {
			return errors.New("platform unavailable")
		}
		return nil
	}
	h.tape.mu.Unlock()
	if _, err := h.store.RecordSystemPrompt(ctx, spOwner, h.computerID, spSHA(text), text); err == nil {
		t.Fatal("a refused write reported success")
	}
	if n := len(promptOps(t, h)); n != 0 {
		t.Fatalf("a refused write left %d ops on the tape", n)
	}
	refuse = false
	created, err := h.store.RecordSystemPrompt(ctx, spOwner, h.computerID, spSHA(text), text)
	if err != nil || !created {
		t.Fatalf("the retry: created=%v err=%v; a failed write must not be remembered as written", created, err)
	}
	if n := len(promptOps(t, h)); n != 1 {
		t.Fatalf("after the retry: %d ops, want 1", n)
	}
}

func TestSystemPromptLostReplyThenRetryReplaysToOneRow(t *testing.T) {
	h := newTapeHarness(t)
	ctx := context.Background()
	text := "prompt whose acceptance reply is lost"
	lose := true
	h.tape.mu.Lock()
	h.tape.casAfter = func(computerevent.CASRequest) error {
		if lose {
			lose = false
			return errors.New("reply lost")
		}
		return nil
	}
	h.tape.mu.Unlock()
	_, firstErr := h.store.RecordSystemPrompt(ctx, spOwner, h.computerID, spSHA(text), text)
	// Whatever the first call reported, a retry must leave the text readable
	// and the tape replayable to one row.
	if _, err := h.store.RecordSystemPrompt(ctx, spOwner, h.computerID, spSHA(text), text); err != nil {
		t.Fatalf("retry after a lost reply (first: %v): %v", firstErr, err)
	}
	ops := promptOps(t, h)
	if len(ops) == 0 {
		t.Fatal("no op reached the tape")
	}
	replay := openProjectStore(t)
	for i, op := range ops {
		projectAt(t, replay, uint64(i+1), op)
	}
	got, err := replay.GetSystemPrompt(ctx, spOwner, h.computerID, spSHA(text))
	if err != nil || got.Text != text {
		t.Fatalf("replayed read = %+v, %v", got, err)
	}
	var rows int
	if err := replay.db.QueryRow(`SELECT COUNT(*) FROM og_objects WHERE object_kind='choir.system_prompt'`).Scan(&rows); err != nil || rows != 1 {
		t.Fatalf("replay holds %d rows (%v), want 1 (tape had %d ops)", rows, err, len(ops))
	}
}

func TestSystemPromptReplaysFromTheTape(t *testing.T) {
	h := newTapeHarness(t)
	ctx := context.Background()
	texts := []string{"first desk prompt", "second desk prompt", "third desk prompt"}
	for _, text := range texts {
		if _, err := h.store.RecordSystemPrompt(ctx, spOwner, h.computerID, spSHA(text), text); err != nil {
			t.Fatal(err)
		}
	}
	replay := openProjectStore(t)
	for i, op := range promptOps(t, h) {
		projectAt(t, replay, uint64(i+1), op)
	}
	for _, text := range texts {
		got, err := replay.GetSystemPrompt(ctx, spOwner, h.computerID, spSHA(text))
		if err != nil || got.Text != text {
			t.Fatalf("replayed %s = %+v, %v", spSHA(text)[:8], got, err)
		}
	}
}

// An older binary has no registration for the kind. The projector it shares
// with this one writes the row without consulting the registry, and the batch
// check accepts the op, so its replay is not refused (the same property the
// event table pinned for an unknown event kind, TestEventTableReplayEqualsLive).
func TestSystemPromptUnknownKindProjectsOnReplay(t *testing.T) {
	ctx := context.Background()
	s := openProjectStore(t)
	obj := objectgraph.Object{CanonicalID: "obj:choir.system_prompt_future:owner-sp:abc", ObjectKind: "choir.system_prompt_future",
		OwnerID: spOwner, Body: json.RawMessage(`{"sha256":"abc","text":"t"}`), Metadata: json.RawMessage(`{}`), ContentHash: "h"}
	body, err := json.Marshal(obj)
	if err != nil {
		t.Fatal(err)
	}
	op := computerevent.ProjectionOp{Kind: computerevent.ProjectionOpObject, CanonicalID: obj.CanonicalID, Body: body}
	batch := computerevent.ProjectionBatch{Version: computerevent.ProjectionBatchV2, ProjectorVersion: computerevent.ProjectorVersionV2,
		ComputerID: "computer-event-table", EventID: "event-future", Ops: []computerevent.ProjectionOp{op}}
	if err := batch.Validate(); err != nil {
		t.Fatalf("the batch check refuses an op of an unregistered kind: %v", err)
	}
	projectAt(t, s, 1, op)
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM og_objects WHERE object_kind='choir.system_prompt_future'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("projected rows = %d, %v", n, err)
	}
}

func TestSystemPromptRefusesWhatDoesNotMatch(t *testing.T) {
	h := newTapeHarness(t)
	ctx := context.Background()
	text := "a prompt"
	if _, err := h.store.RecordSystemPrompt(ctx, spOwner, h.computerID, spSHA("another"), text); err == nil {
		t.Fatal("a text was stored under a hash it does not have")
	}
	if _, err := h.store.RecordSystemPrompt(ctx, "", h.computerID, spSHA(text), text); err == nil {
		t.Fatal("a record with no owner was accepted")
	}
	if _, err := h.store.RecordSystemPrompt(ctx, spOwner, h.computerID, spSHA(""), ""); err == nil {
		t.Fatal("an empty prompt was recorded")
	}
	big := strings.Repeat("x", maxSystemPromptBytes+1)
	if _, err := h.store.RecordSystemPrompt(ctx, spOwner, h.computerID, spSHA(big), big); err == nil {
		t.Fatal("a prompt over the bound was recorded")
	}
	if n := len(promptOps(t, h)); n != 0 {
		t.Fatalf("refusals wrote %d ops", n)
	}
	// A row already under the id with other text (a collision, or a corrupt
	// row) is reported and never overwritten.
	id, err := lifecycleCanonicalID(ogKindSystemPrompt, spOwner, h.computerID, spSHA(text))
	if err != nil {
		t.Fatal(err)
	}
	bad, _ := json.Marshal(SystemPrompt{SHA256: spSHA(text), Text: "different text"})
	if err := h.store.ogStore.PutObject(objectgraph.WithWriter(ctx, objectgraph.WriterKernel), objectgraph.Object{
		CanonicalID: id, ObjectKind: ogKindSystemPrompt, OwnerID: spOwner, ComputerID: h.computerID, Body: bad, Metadata: json.RawMessage(`{}`),
		ContentHash: objectgraph.ContentHash(ogKindSystemPrompt, bad, nil)}); err != nil {
		t.Fatal(err)
	}
	before := len(promptOps(t, h))
	if _, err := h.store.RecordSystemPrompt(ctx, spOwner, h.computerID, spSHA(text), text); err == nil {
		t.Fatal("a record under the hash with other text was accepted as the same")
	}
	if got, _ := h.store.GetSystemPrompt(ctx, spOwner, h.computerID, spSHA(text)); got.Text != "different text" || len(promptOps(t, h)) != before {
		t.Fatalf("the existing row was overwritten: %+v", got)
	}
}

func TestSystemPromptIsScopedToTheOwner(t *testing.T) {
	h := newTapeHarness(t)
	ctx := context.Background()
	text := "same text, two owners"
	if _, err := h.store.RecordSystemPrompt(ctx, "owner-a", h.computerID, spSHA(text), text); err != nil {
		t.Fatal(err)
	}
	if _, err := h.store.GetSystemPrompt(ctx, "owner-b", h.computerID, spSHA(text)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another owner read the record: %v", err)
	}
	if created, err := h.store.RecordSystemPrompt(ctx, "owner-b", h.computerID, spSHA(text), text); err != nil || !created {
		t.Fatalf("the second owner's record: created=%v err=%v", created, err)
	}
}
