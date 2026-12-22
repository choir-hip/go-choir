package types

import (
	"sort"
	"strings"
	"testing"
)

// A new EventKind cannot ship without a retention decision, and the table
// cannot keep a decision for a kind that no longer exists. This is the
// enumeration the owner asked for (2026-12-08): anything that is, or could
// become, evidence for a do-say score is decided on purpose. It fails when a
// constant is added to task.go (or any file of this package) and nobody
// writes its line in event_retention.go.
func TestEveryEventKindHasARetentionDecision(t *testing.T) {
	consts := eventKindConstants(t)
	if len(consts) < 40 {
		t.Fatalf("parsed only %d EventKind constants; the parser test is not reading task.go", len(consts))
	}
	var missing, stale, noReason []string
	for value, name := range consts {
		d, ok := eventRetention[EventKind(value)]
		if !ok {
			missing = append(missing, name+" ("+value+")")
			continue
		}
		if strings.TrimSpace(d.Reason) == "" {
			noReason = append(noReason, value)
		}
		switch d.Class {
		case RetentionRetired, RetentionLearning, RetentionProduct, RetentionDeferred:
		default:
			t.Errorf("%s has the unknown retention class %q", value, d.Class)
		}
	}
	for kind := range eventRetention {
		if _, ok := consts[string(kind)]; !ok {
			stale = append(stale, string(kind))
		}
	}
	sort.Strings(missing)
	sort.Strings(stale)
	sort.Strings(noReason)
	if len(missing) > 0 {
		t.Fatalf("EventKind constants with no retention decision (decide each in event_retention.go: retired, learning, product or deferred, with a reason): %v", missing)
	}
	if len(stale) > 0 {
		t.Fatalf("eventRetention has entries with no EventKind constant: %v", stale)
	}
	if len(noReason) > 0 {
		t.Fatalf("retention decisions without a reason: %v", noReason)
	}
}

// A retired kind is a batched trace line: a kind that is acknowledged (a state
// transition, an act, evidence) is never retired. Retired is a subset of
// batched, not equal to it: batching is a write-loss property, and a batched
// kind with a reader that has no age bound (loop.retry, the compaction lines)
// is deferred.
func TestRetiredEventKindsAreBatchedTraceLines(t *testing.T) {
	for _, k := range EventKindsRetainedAs(RetentionRetired) {
		if !k.Batchable() {
			t.Errorf("%s is decided retired and is not a batched trace line", k)
		}
	}
	if len(EventKindsRetainedAs(RetentionRetired)) == 0 {
		t.Fatal("no kind is retired")
	}
}

// The learning kinds named by the owner's direction are never in the retired
// class. The list is written out so a table edit that moves one fails here,
// not only in review.
func TestLearningEvidenceKindsAreNeverRetired(t *testing.T) {
	for _, k := range []EventKind{
		EventModelServed, EventSearchServed, EventSystem1Judgment, EventDisclosure,
		EventTrustBreaker, EventStoryRelation, EventStoryEntities, EventCalibrationRead,
		EventTextureSearchQueried, EventTextureAgentRevisionStarted, EventTextureAgentRevisionCompleted,
		EventTextureAgentRevisionFailed, EventTextureDocumentRevisionCreated, EventTextureDecisionRecorded,
		EventEmailDraftApprovalRecorded, EventEmailDraftBlocked, EventEmailDraftSent,
		EventPlatformComputerModelPolicy, EventPlatformComputerSchedule, EventPlatformComputerRestart,
		EventKind("desk.cell.summary"),
	} {
		if got := RetentionOf(k).Class; got != RetentionLearning {
			t.Errorf("%s is %q, want learning", k, got)
		}
	}
	for _, k := range []EventKind{"", "unknown.kind", "loop.delta ", "LOOP.DELTA"} {
		if RetentionOf(k).Class == RetentionRetired {
			t.Errorf("an unnamed kind %q reads as retired", k)
		}
	}
}
