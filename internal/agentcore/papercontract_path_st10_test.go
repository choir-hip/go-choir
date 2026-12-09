//go:build papercontract

package agentcore

import (
	"context"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// PATH ST10, agentcore steps (the store steps are in
// internal/store/papercontract_path_st10_test.go; see its failure list).
//
//	01: arrival address — today: capturesRecordRequest writes Inbox, Addressee
//	    management:<owner> (capture_arrival.go:66,72) — change: capture:<owner>.
//	04d: the source: class — today: accepts only management (the admitter) and
//	    management-task senders (address_resolver.go:157-163); a capture:
//	    sender is refused (F14) — change: accept capture:.
//	04e: the task reducer — today: a precommit staged by a task run is refused
//	    (inbox_records.go:~598, kernel exports only Cast/Feed/Decline/Done)
//	    (F15) — change: admit precommit and notice.
//	06: minting — today: withIntakeTask reads intakeLabelsEnabled
//	    (arrival_task.go:103), so a stored intake.labels=false with a source
//	    schedule mints nothing (F5) — change: mint by computerHasSourceSchedule.

const st10Owner = "owner-st10"

func st10Items(ids ...string) []types.CaptureArrival {
	var out []types.CaptureArrival
	for _, id := range ids {
		out = append(out, types.CaptureArrival{CaptureID: id, Title: "title " + id, URL: "https://x.example/" + id})
	}
	return out
}

func TestPaperPathST10_01_ArrivalRequestAddress(t *testing.T) {
	req, err := captureArrivalRequest(st10Owner, "computer-st10", "rss:st10", st10Items("cap-1"))
	if err != nil {
		t.Fatal(err)
	}
	rec := req.Records[0]
	if rec.Inbox != "management:"+st10Owner || rec.Addressee != "management:"+st10Owner {
		t.Fatalf("arrival inbox/addressee = %q/%q; today management:<owner> (capture_arrival.go:66,72)", rec.Inbox, rec.Addressee)
	}
	if rec.Inbox == "capture:"+st10Owner {
		t.Fatal("already capture:<owner>")
	}
}

func TestPaperPathST10_04d_SourceClassSenders(t *testing.T) {
	if _, err := ResolveAddress("management-task:ct-1", st10Owner, "source:rss:st10"); err != nil {
		t.Fatalf("control: a task cannot address a source: %v", err)
	}
	_, err := ResolveAddress("capture:"+st10Owner, st10Owner, "source:rss:st10")
	if err == nil {
		t.Fatal("a capture: sender reaches source: today; F14 premise changed")
	}
	t.Logf("REFUSAL: %v", err)
	// FINDING: ResolveAddress has no class for ledger: at all
	// (address_resolver.go:152-165), so a task or the capture desk addressing
	// ledger:capture:<owner> is refused too (ST7 adds the class).
	_, lerr := ResolveAddress("management-task:ct-1", st10Owner, "ledger:capture:"+st10Owner)
	if lerr == nil {
		t.Fatal("ledger: resolves today")
	}
	t.Logf("REFUSAL ledger: %v", lerr)
}

// 04e drives a real task run whose cell stages a precommit; the run must fail
// at the reducer or the kernel before anything commits.
func TestPaperPathST10_04e_TaskReducerRefusesPrecommit(t *testing.T) {
	f := newDelegationFixture(t, "owner-st10e")
	f.arrive("rss:st10", st10Items("cap-e1")...)
	queued := f.tasks(types.ManagementTaskQueued)
	if len(queued) != 1 {
		t.Fatalf("queued tasks = %d", len(queued))
	}
	task := queued[0]
	closed := f.runTask(task, `choir.Precommit(map[string]any{"question": "collision:cap-e1", "p": 0.6, "resolver": "consumer"})
choir.Done("x")`)
	// The task commits nothing to a ledger: no precommit exists in any inbox.
	recs, err := f.s.ListCommitmentRecords(context.Background(), f.owner, f.computer, "", 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range recs {
		if r.Precommit != nil {
			t.Fatalf("a precommit committed from a task run: %+v", r)
		}
	}
	rep := f.closingReport(closed)
	t.Logf("closure reason %q, error %q", closed.ClosureReason, taskErrText(&rep))
	if closed.ClosureReason == types.TaskClosureDone {
		t.Fatalf("task closed done with its precommit; F15 premise changed")
	}
}

func st10Runtime(t *testing.T, owner string, labels *bool, schedule bool) (*Runtime, string) {
	t.Helper()
	rt, s := testRuntime(t)
	computer := rt.cfg.ComputerID
	if labels != nil {
		if err := s.PutComputerSetting(context.Background(), store.ComputerSetting{OwnerID: owner, ComputerID: computer, Key: store.SettingIntakeLabels, Value: *labels}); err != nil {
			t.Fatal(err)
		}
	}
	if schedule {
		sched := store.SourceSchedule{OwnerID: owner, ComputerID: computer, SourceID: "rss:st10", IntervalSeconds: 900, State: store.SourceScheduleActive, Generation: 1, CreatedByOwnerAct: "req-owner-st10"}
		if err := s.PutSourceSchedule(objectgraph.WithWriter(context.Background(), objectgraph.WriterOwner), sched); err != nil {
			t.Fatal(err)
		}
	}
	return rt, computer
}

func st10Mint(t *testing.T, rt *Runtime, owner, computer string) (minted bool, tasks []types.ManagementTask) {
	t.Helper()
	req, err := captureArrivalRequest(owner, computer, "rss:st10", st10Items("cap-m1", "cap-m2"))
	if err != nil {
		t.Fatal(err)
	}
	out, started, err := rt.withIntakeTask(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	return started, out.Tasks
}

func TestPaperPathST10_06_MintReadsIntakeLabels(t *testing.T) {
	off, on := false, true
	// Schedule present, setting stored false: no task today (arrival_task.go:103).
	rt, c := st10Runtime(t, st10Owner, &off, true)
	if !rt.computerHasSourceSchedule(context.Background(), st10Owner, c) {
		t.Fatal("control: the schedule is not seen")
	}
	if minted, _ := st10Mint(t, rt, st10Owner, c); minted {
		t.Fatal("a stored intake.labels=false still mints; F5 premise changed")
	}
	// Schedule present, nothing stored: mints (the default rides on the schedule).
	rt, c = st10Runtime(t, st10Owner, nil, true)
	minted, tasks := st10Mint(t, rt, st10Owner, c)
	if !minted || len(tasks) != 1 {
		t.Fatalf("schedule, no setting: minted=%v tasks=%d", minted, len(tasks))
	}
	// Today's task is parented at management and addressed management-task:.
	if tasks[0].ParentInbox != "management:"+st10Owner || !strings.HasPrefix(tasks[0].TaskInbox, types.TaskInboxDesk+":") {
		t.Fatalf("task = %+v", tasks[0])
	}
	// Setting true, no schedule: mints today (the stored setting decides).
	rt, c = st10Runtime(t, st10Owner, &on, false)
	if minted, _ := st10Mint(t, rt, st10Owner, c); !minted {
		t.Fatal("stored true with no schedule does not mint")
	}
}
