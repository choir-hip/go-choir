package yaegikernel

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

// A frame over the transport bound must fail soft: the worker gets a cut,
// clearly marked frame and starts, instead of "frame: payload N bytes exceeds
// 4194304" killing every cell of the desk
// (docs/evidence/paper-token-budget-2026-11-09.md section 1.3).
//
// Ways this could fail, written first: the oversized write still happens and
// poisons the worker; the cut drops the oldest records instead of the newest,
// so the cursor skips unseen ones; the cut leaves a seq group half kept; a
// record bigger than the frame wedges the window; the doc alone being too big
// is reported as backlog instead of an error.

func bigRecords(n, size int) []InboxRecord {
	body := strings.Repeat("x", size)
	out := make([]InboxRecord, n)
	for i := range out {
		out[i] = InboxRecord{Seq: int64(i + 1), RecordID: fmt.Sprintf("r%03d", i), Kind: "notice", Body: body}
	}
	return out
}

func TestWindowRecordsKeepsOldestWholeSeqsAndStubsOversize(t *testing.T) {
	recs := bigRecords(50, 100<<10)
	// Seq 2 carries two records (a Cast and a delegated captures record).
	recs = append(recs[:2], append([]InboxRecord{{Seq: 2, RecordID: "twin", Kind: "captures", Body: strings.Repeat("y", 100<<10)}}, recs[2:]...)...)
	kept, cut := WindowRecords(recs, 450<<10)
	if !cut || len(kept) == 0 || kept[0].RecordID != "r000" {
		t.Fatalf("window must be cut and start at the oldest: cut=%v kept=%d", cut, len(kept))
	}
	for i := 1; i < len(kept); i++ {
		if kept[i].Seq < kept[i-1].Seq {
			t.Fatalf("window is not oldest-first at %d", i)
		}
	}
	last := kept[len(kept)-1].Seq
	for _, r := range recs {
		in := false
		for _, k := range kept {
			if k.RecordID == r.RecordID {
				in = true
			}
		}
		if r.Seq <= last && !in {
			t.Fatalf("record %s (seq %d) is below the window end %d but missing: a seq group was split", r.RecordID, r.Seq, last)
		}
	}
	huge := []InboxRecord{{Seq: 7, RecordID: "huge", Kind: "notice", From: "source:x", Body: strings.Repeat("z", 3<<20)}, {Seq: 8, RecordID: "after", Kind: "notice"}}
	kept, cut = WindowRecords(huge, FrameRecordsBudget)
	if len(kept) != 2 || cut || kept[0].Seq != 7 || kept[0].RecordID != "huge" || RecordSize(kept[0]) > FrameItemBudget || !strings.Contains(kept[0].Body, "record cut") {
		t.Fatalf("an oversize record must become a stub that keeps its seq and id: %+v", kept[0])
	}
}

func TestFitFrameCutsBacklogAndErrorsOnlyWhenTheRestCannotFit(t *testing.T) {
	frame := SessionFrame{ID: "f", Source: "1", Records: bigRecords(100, 100<<10)} // 10 MB
	for i := 0; i < 400; i++ {
		frame.Updates = append(frame.Updates, PendingUpdate{UpdateID: fmt.Sprintf("u%03d", i), HumanProjection: strings.Repeat("u", 20<<10)})
	}
	raw, _, err := fitFrame(frame)
	if err != nil {
		t.Fatalf("fitFrame: %v", err)
	}
	if len(raw) > MaxFramePayload {
		t.Fatalf("frame still %d bytes", len(raw))
	}
	var got SessionFrame
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got.Backlog == nil || !got.Backlog.Truncated || got.Backlog.RecordsRemaining == 0 {
		t.Fatalf("a cut frame must say so: %+v", got.Backlog)
	}
	if len(got.Records) == 0 || got.Records[0].RecordID != "r000" {
		t.Fatalf("the cut must keep the oldest records, got %d", len(got.Records))
	}
	// Whatever the cut kept is a prefix: the cursor follows the last kept.
	for i, r := range got.Records {
		if r.RecordID != fmt.Sprintf("r%03d", i) {
			t.Fatalf("kept records are not a prefix at %d: %s", i, r.RecordID)
		}
	}

	// A doc alone over the bound is not backlog: it is an error, and nothing
	// was written.
	big := SessionFrame{ID: "g", Doc: &DocSnapshot{Content: strings.Repeat("d", MaxFramePayload+1)}, Records: bigRecords(3, 1000)}
	if _, _, err := fitFrame(big); err == nil {
		t.Fatal("a frame whose document alone exceeds the bound must be refused")
	}
}

// The cut keeps a record past the cursor: dropping the context the run
// already read first, so the cursor can still advance. An update is never cut
// short, only left out whole, and the frame says which it sent.
func TestFitFrameKeepsAnUnreadRecordAndWholeUpdates(t *testing.T) {
	frame := SessionFrame{ID: "f", Source: "1", RecordsAfter: 30, Records: bigRecords(100, 100<<10)}
	for i := 0; i < 5; i++ {
		frame.Updates = append(frame.Updates, PendingUpdate{UpdateID: fmt.Sprintf("u%d", i), HumanProjection: strings.Repeat("u", 900<<10)})
	}
	raw, sent, err := fitFrame(frame)
	if err != nil || len(raw) > MaxFramePayload {
		t.Fatalf("fitFrame: %d bytes, %v", len(raw), err)
	}
	if len(sent.Records) == 0 || sent.Records[len(sent.Records)-1].Seq <= 30 {
		t.Fatalf("no record past the cursor survived the cut: %d records", len(sent.Records))
	}
	for _, r := range sent.Records {
		if r.Seq <= 30 {
			t.Fatalf("context at or below the cursor survived while the cut was needed: seq %d", r.Seq)
		}
	}
	for _, u := range sent.Updates {
		if len(u.HumanProjection) != 900<<10 {
			t.Fatalf("update %s was cut to %d bytes", u.UpdateID, len(u.HumanProjection))
		}
	}
	if len(sent.Updates) == 0 || len(sent.Updates) == 5 {
		t.Fatalf("expected some, not all, of the updates: %d", len(sent.Updates))
	}
}

// TestDeskSessionWorkerStartsCellOnOversizedBacklog drives the real worker:
// before the cut, the 10 MB frame was refused at the write and the worker
// marked dead.
func TestDeskSessionWorkerStartsCellOnOversizedBacklog(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("desk session worker spawn requires unix socketpair")
	}
	w, err := SpawnDeskSessionWorker(deskWorkerConfig(t))
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}
	defer w.Close()
	res, err := w.EvalFrame(context.Background(), SessionFrame{Source: `rs := choir.Records()
fmt.Println(len(rs), rs[0].ID, choir.Context()["backlog_truncated"], choir.Context()["records_remaining"] != "", len(choir.Updates()))`, Records: bigRecords(100, 100<<10),
		Updates: []PendingUpdate{{UpdateID: "u0", HumanProjection: "small"}}})
	if err != nil || res.Error != "" {
		t.Fatalf("the cell did not start on an oversized backlog: err=%v res=%+v", err, res)
	}

	if w.Dead() {
		t.Fatal("the worker was marked dead")
	}
	if sent := w.LastUpdatesSent(); len(sent) != 1 || sent[0] != "u0" {
		t.Fatalf("LastUpdatesSent = %v, want [u0]", sent)
	}
	if !strings.Contains(res.Stdout, " r000 true true 1") {
		t.Fatalf("the cell must see the oldest record and the truncation marker: %q", res.Stdout)
	}
}

// A seq's records are shown whole or not at all. A Cast and the captures
// records it delegated share one seq; the cell marks that seq shown, so the
// cursor passes every record of it. Cutting inside the seq passed the dropped
// siblings unread.
func TestFitFrameNeverSplitsASeq(t *testing.T) {
	body := strings.Repeat("g", 200<<10)
	group := func(seq int64, n int) []InboxRecord {
		var out []InboxRecord
		for i := 0; i < n; i++ {
			out = append(out, InboxRecord{Seq: seq, RecordID: fmt.Sprintf("s%d-%d", seq, i), Kind: "captures", Body: body})
		}
		return out
	}
	perSeq := func(recs []InboxRecord) map[int64]int {
		m := map[int64]int{}
		for _, r := range recs {
			m[r.Seq]++
		}
		return m
	}

	// seq 5 (6 x 200 KiB) fits whole; seq 6 (20 x 200 KiB) cannot be added.
	frame := SessionFrame{ID: "f", Records: append(group(5, 6), group(6, 20)...)}
	_, sent, err := fitFrame(frame)
	if err != nil {
		t.Fatal(err)
	}
	if m := perSeq(sent.Records); m[5] != 6 || m[6] != 0 {
		t.Fatalf("seqs must be whole or absent: %v", m)
	}

	// One seq alone over the frame (25 x 200 KiB = 5 MB): every record still
	// reaches the desk, the largest as visible identity stubs until it fits,
	// so the cursor passes the seq and nothing behind it is unreachable.
	frame = SessionFrame{ID: "g", Records: group(5, 25)}
	raw, sent, err := fitFrame(frame)
	if err != nil || len(raw) > MaxFramePayload {
		t.Fatalf("fitFrame: %d bytes, %v", len(raw), err)
	}
	if len(sent.Records) != 25 {
		t.Fatalf("a lone over-frame seq must be shown, all 25 records: %d", len(sent.Records))
	}
	stubs := 0
	for _, r := range sent.Records {
		if r.Seq != 5 || r.RecordID == "" {
			t.Fatalf("a stub must keep its identity: %+v", r.RecordID)
		}
		if strings.Contains(r.Body, "record cut") {
			stubs++
		}
	}
	if stubs == 0 || stubs == 25 {
		t.Fatalf("expected some, not all, records stubbed (largest first, only until it fits): %d", stubs)
	}
}

func TestFrontNominationsDeliveredPrefix(t *testing.T) {
	for _, role := range []string{"front", "beat", "management", "research", "texture"} {
		b, issuer := newTestBroker(t)
		scope, err := NewChoirScope(b, issuer, "c1", "act1", 1, role, "")
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := scope.ChoirExports()["choir/choir"]["FrontNominations"]; ok != (role == "front") {
			t.Fatal(role, ok)
		}
	}
	frame := SessionFrame{RunID: "next", Records: bigRecords(100, 100<<10)}
	for i := range frame.Records {
		frame.Records[i].Round = i + 1
	}
	_, sent, err := fitFrame(frame)
	if err != nil {
		t.Fatal(err)
	}
	ctx := WithDeliveredRecords(t.Context(), sent)
	if len(sent.Records) == 0 || len(sent.Records) >= len(frame.Records) {
		t.Fatal("expected fitted prefix")
	}
	last := sent.Records[len(sent.Records)-1]
	if seq, round := DeliveredRecords(ctx, "next"); seq != last.Seq || round != last.Round {
		t.Fatal(seq, round)
	}
	if seq, _ := DeliveredRecords(ctx, "spawn"); seq != 0 {
		t.Fatal(seq)
	}
	if seq, _ := DeliveredRecords(WithDeliveredRecords(ctx, SessionFrame{RunID: "next"}), "next"); seq != 0 {
		t.Fatal(seq)
	}
}

func TestFrontNominationsOneCellExample(t *testing.T) {
	example := choirFunctionDocs["FrontNominations"].Example
	for _, part := range []string{`for cur := ""; ;`, "choir.FrontNominations(cur)", "json.Unmarshal", "items", "next_cursor", "break"} {
		if !strings.Contains(example, part) {
			t.Errorf("missing %q in %s", part, example)
		}
	}
	b, issuer := newTestBroker(t)
	scope, err := NewChoirScope(b, issuer, "c1", "act1", 1, "front", "")
	if err != nil {
		t.Fatal(err)
	}
	exports := scope.ChoirExports()
	calls := 0
	exports["choir/choir"]["FrontNominations"] = reflect.ValueOf(func(cur string) (JSON, error) {
		calls++
		if calls == 1 && cur == "" {
			return JSON(`{"items":[{"nomination_ref":"a"}],"next_cursor":"more"}`), nil
		}
		if calls == 2 && cur == "more" {
			return JSON(`{"items":[{"nomination_ref":"b"}],"next_cursor":""}`), nil
		}
		return nil, fmt.Errorf("unexpected cursor %q", cur)
	})
	sess, err := NewSession(NewAllowlist(DefaultSafeStdlibPackagesList()...), exports)
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	res, err := sess.Eval(t.Context(), "import \"choir\"\nimport \"encoding/json\"\n"+example+"\nfmt.Println(len(pins))")
	if err != nil || strings.TrimSpace(res.Stdout) != "2" || calls != 2 {
		t.Fatalf("calls=%d stdout=%q err=%v", calls, res.Stdout, err)
	}
}
