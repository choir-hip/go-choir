package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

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
	if _, err := h.store.GetSystemPrompt(ctx, spOwner, h.computerID, spSHA(text)); err == nil || len(promptOps(t, h)) != before {
		t.Fatalf("a row that does not hash to its key was served (or overwritten): %v", err)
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

// Review round 1 (seat 1), items 2 and 4.
//
//  10. a prompt holding text the secret scan matches is stored as text: a
//     snapshot then blanks the column value, the body no longer hashes to
//     its key, and the secret sits durably on the tape as a new copy
//     (TestSystemPromptWithSecretIsWithheld...)
//  11. a snapshot of a store holding a recorded prompt restores a body that
//     does not hash to its key (TestSnapshotOfARecordedPromptHashesToItsKey)
//  12. two appends of one hash (two processes, the condition is not atomic
//     with the append) replay to one row, byte for byte
//     (TestSystemPromptTwoAppendsOfOneHashReplayToOneRow)
const secretPrompt = "You are a desk.\nUse api_key=abcdefgh12345678 when you call the vendor."

func TestSystemPromptWithSecretIsWithheldAndSaysSo(t *testing.T) {
	h := newTapeHarness(t)
	ctx := context.Background()
	created, err := h.store.RecordSystemPrompt(ctx, spOwner, h.computerID, spSHA(secretPrompt), secretPrompt)
	if err != nil || !created {
		t.Fatalf("a withheld record: created=%v err=%v", created, err)
	}
	got, err := h.store.GetSystemPrompt(ctx, spOwner, h.computerID, spSHA(secretPrompt))
	if err != nil || !got.Withheld || got.Text != "" || got.Reason == "" || got.SHA256 != spSHA(secretPrompt) {
		t.Fatalf("the join must say withheld, not a hole: %+v, %v", got, err)
	}
	for _, op := range promptOps(t, h) {
		if strings.Contains(string(op.Body), "abcdefgh12345678") {
			t.Fatalf("the secret reached the tape: %s", op.Body)
		}
	}
	if created, err := h.store.RecordSystemPrompt(ctx, spOwner, h.computerID, spSHA(secretPrompt), secretPrompt); err != nil || created {
		t.Fatalf("the second sight of a withheld text: created=%v err=%v, want found", created, err)
	}
	if n := len(promptOps(t, h)); n != 1 {
		t.Fatalf("%d ops, want 1", n)
	}
	// A clean text beside it is recorded whole.
	clean := "You are a desk with no credentials in it."
	if _, err := h.store.RecordSystemPrompt(ctx, spOwner, h.computerID, spSHA(clean), clean); err != nil {
		t.Fatal(err)
	}
	if g, _ := h.store.GetSystemPrompt(ctx, spOwner, h.computerID, spSHA(clean)); g.Withheld || g.Text != clean {
		t.Fatalf("a clean text was withheld: %+v", g)
	}
}

func TestSnapshotOfARecordedPromptHashesToItsKey(t *testing.T) {
	s, _ := compactTestStore(t, 3, 1, 0)
	ctx := context.Background()
	text := "You are the Texture desk.\n\nRole-specific instructions:\nwrite well; the token budget is a limit, not a secret.\n\nAvailable tools:\n- desk_go_eval"
	if _, err := s.RecordSystemPrompt(ctx, spOwner, compactTestComputer, spSHA(text), text); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if _, err := s.SnapshotTo(ctx, dir); err != nil {
		t.Fatal(err)
	}
	copyStore, err := Open(filepath.Join(dir, "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer copyStore.Close()
	got, err := copyStore.GetSystemPrompt(ctx, spOwner, compactTestComputer, spSHA(text))
	if err != nil || got.Text != text || spSHA(got.Text) != got.SHA256 {
		t.Fatalf("the snapshot's body does not hash to its key: %+v, %v", got, err)
	}
}

func TestSystemPromptTwoAppendsOfOneHashReplayToOneRow(t *testing.T) {
	h := newTapeHarness(t)
	ctx := context.Background()
	text := "prompt appended twice by two processes"
	if _, err := h.store.RecordSystemPrompt(ctx, spOwner, h.computerID, spSHA(text), text); err != nil {
		t.Fatal(err)
	}
	ops := promptOps(t, h)
	if len(ops) != 1 {
		t.Fatalf("premise: %d ops", len(ops))
	}
	// The second process's op: same id, same text, its own creation time.
	var obj objectgraph.Object
	if err := json.Unmarshal(ops[0].Body, &obj); err != nil {
		t.Fatal(err)
	}
	obj.CreatedAt, obj.UpdatedAt = obj.CreatedAt.Add(1e9), obj.UpdatedAt.Add(1e9)
	body, _ := json.Marshal(obj)
	second := ops[0]
	second.Body = body
	replay := openProjectStore(t)
	projectAt(t, replay, 1, ops[0])
	projectAt(t, replay, 2, second)
	var rows int
	if err := replay.db.QueryRow(`SELECT COUNT(*) FROM og_objects WHERE object_kind='choir.system_prompt'`).Scan(&rows); err != nil || rows != 1 {
		t.Fatalf("rows = %d, %v", rows, err)
	}
	got, err := replay.GetSystemPrompt(ctx, spOwner, h.computerID, spSHA(text))
	if err != nil || got.Text != text {
		t.Fatalf("read = %+v, %v", got, err)
	}
	// And a different text under the hash is refused by the writer (above,
	// TestSystemPromptRefusesWhatDoesNotMatch): the projector upserts what the
	// tape holds, which only a SHA-256 collision could make differ.
}

// Seat 2, finding 6: another process appends the row after this one's check.
// The condition on the write refuses the second append; nothing is doubled,
// and a failed append leaves no local row (the write goes through the
// projection tape, so the row exists only once the event is finalized).
func TestSystemPromptARowThatLandsAfterTheUnlockedCheckIsFoundByTheLockedOne(t *testing.T) {
	h := newTapeHarness(t)
	ctx := objectgraph.WithReader(objectgraph.WithWriter(context.Background(), objectgraph.WriterKernel), objectgraph.WriterKernel)
	text := "prompt two processes both see unseen"
	systemPromptBetweenCheckAndWrite = func() {
		systemPromptBetweenCheckAndWrite = nil
		now := time.Now().UTC()
		obj, err := lifecycleObject(ogKindSystemPrompt, spOwner, h.computerID, spSHA(text), SystemPrompt{SHA256: spSHA(text), Text: text}, map[string]any{"sha256": spSHA(text)}, now, now)
		if err != nil {
			t.Error(err)
			return
		}
		parts := []objectgraph.WriterBatch{{Writer: objectgraph.WriterKernel, Batch: objectgraph.Batch{Objects: []objectgraph.Object{obj}}}}
		if err := h.store.ogStore.PutBatchSegments(ctx, []objectgraph.ObjectCondition{{CanonicalID: obj.CanonicalID}}, parts); err != nil {
			t.Errorf("the other process's append: %v", err)
		}
	}
	defer func() { systemPromptBetweenCheckAndWrite = nil }()
	created, err := h.store.RecordSystemPrompt(ctx, spOwner, h.computerID, spSHA(text), text)
	if err != nil || created {
		t.Fatalf("created=%v err=%v; the second append must be refused and the row found", created, err)
	}
	if n := len(promptOps(t, h)); n != 1 {
		t.Fatalf("%d ops, want the other process's one", n)
	}
}

// Round 2, item 3: the racing row lands after the locked re-read and before
// the append, so only the append's condition can refuse the second write. Two
// ops on the tape would mean it did not.
func TestSystemPromptTheAppendConditionRefusesARowThatLandsAfterTheLockedCheck(t *testing.T) {
	h := newTapeHarness(t)
	ctx := objectgraph.WithReader(objectgraph.WithWriter(context.Background(), objectgraph.WriterKernel), objectgraph.WriterKernel)
	text := "prompt another process appends between the locked check and the append"
	fired := false
	systemPromptAfterLockedCheck = func() {
		systemPromptAfterLockedCheck = nil
		fired = true
		now := time.Now().UTC()
		obj, err := lifecycleObject(ogKindSystemPrompt, spOwner, h.computerID, spSHA(text), SystemPrompt{SHA256: spSHA(text), Text: text}, map[string]any{"sha256": spSHA(text)}, now, now)
		if err != nil {
			t.Error(err)
			return
		}
		parts := []objectgraph.WriterBatch{{Writer: objectgraph.WriterKernel, Batch: objectgraph.Batch{Objects: []objectgraph.Object{obj}}}}
		if err := h.store.ogStore.PutBatchSegments(ctx, []objectgraph.ObjectCondition{{CanonicalID: obj.CanonicalID}}, parts); err != nil {
			t.Errorf("the other process's append: %v", err)
		}
	}
	defer func() { systemPromptAfterLockedCheck = nil }()
	created, err := h.store.RecordSystemPrompt(ctx, spOwner, h.computerID, spSHA(text), text)
	if !fired {
		t.Fatal("the seam did not fire: the append was not reached after the locked check")
	}
	if err != nil || created {
		t.Fatalf("created=%v err=%v; the second append must be refused by its condition", created, err)
	}
	if n := len(promptOps(t, h)); n != 1 {
		t.Fatalf("%d ops on the tape: the condition did not refuse the second append", n)
	}
}

// Round 2, item 4: the withheld form replays from the tape.
func TestSystemPromptWithheldFormReplaysFromTheTape(t *testing.T) {
	h := newTapeHarness(t)
	ctx := context.Background()
	if _, err := h.store.RecordSystemPrompt(ctx, spOwner, h.computerID, spSHA(secretPrompt), secretPrompt); err != nil {
		t.Fatal(err)
	}
	live, err := h.store.GetSystemPrompt(ctx, spOwner, h.computerID, spSHA(secretPrompt))
	if err != nil || !live.Withheld {
		t.Fatalf("live = %+v, %v", live, err)
	}
	replay := openProjectStore(t)
	for i, op := range promptOps(t, h) {
		projectAt(t, replay, uint64(i+1), op)
	}
	got, err := replay.GetSystemPrompt(ctx, spOwner, h.computerID, spSHA(secretPrompt))
	if err != nil || got != live {
		t.Fatalf("rebuilt = %+v, %v; live = %+v", got, err, live)
	}
}

// Round 2, item 1c: what can never be recorded is a permanent refusal, so the
// runtime does not retry it for ever.
func TestSystemPromptPermanentRefusalsAreTyped(t *testing.T) {
	h := newTapeHarness(t)
	ctx := context.Background()
	bad := "invalid \xff utf-8"
	big := strings.Repeat("x", maxSystemPromptBytes+1)
	for name, c := range map[string][2]string{"invalid utf-8": {spSHA(bad), bad}, "over the bound": {spSHA(big), big}, "wrong hash": {spSHA("other"), "text"}, "empty": {spSHA(""), ""}} {
		if _, err := h.store.RecordSystemPrompt(ctx, spOwner, h.computerID, c[0], c[1]); !errors.Is(err, ErrSystemPromptPermanent) {
			t.Errorf("%s: %v is not a permanent refusal", name, err)
		}
	}
}

// Round 2, item 2 and round 3: GetSystemPrompt and RecordSystemPrompt declare
// the kernel as reader and writer over the caller's, so they are host code. This
// is a GUARD against a call (or a method value) appearing outside the host
// packages, over internal/ and cmd/; it is not an access control (the control
// is the reader gate, objectgraph/reader.go).
func TestSystemPromptStoreMethodsAreCalledFromHostCodeOnly(t *testing.T) {
	allowed := map[string]bool{"internal/store": true, "internal/agentcore/system_prompt_record.go": true}
	method := regexp.MustCompile(`\.(Get|Record)SystemPrompt\b`)
	root := "../.."
	for _, top := range []string{"internal", "cmd"} {
		err := filepath.Walk(filepath.Join(root, top), func(path string, info os.FileInfo, err error) error {
			if err != nil || info.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			rel, _ := filepath.Rel(root, path)
			if allowed[filepath.Dir(rel)] || allowed[rel] {
				return nil
			}
			b, rerr := os.ReadFile(path)
			if rerr != nil {
				return rerr
			}
			if method.Match(b) {
				t.Errorf("%s uses the kernel-declared system prompt methods", rel)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
