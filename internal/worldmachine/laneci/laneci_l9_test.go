package laneci_test

// K15 Track 3c-1 / Law L9 failure list (written before the code):
//  1. RecordQueuedRun and RecordCompletedRun emit lane-CI self-report sources
//     with OriginPublisher github.com/choir-hip/go-choir but an empty
//     SourceDeskID, so they look like independent external outlets.
//  2. The queued and completed sources must both carry a non-empty
//     SourceDeskID (laneci.SourceDeskID) and the completed outcome event must
//     have 0 underlying external outlets.

import (
	"context"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
	"github.com/yusefmosiah/go-choir/internal/worldmachine/laneci"
)

func TestLaneCISelfReportSourcesSetSourceDeskIDAndAreNotOutlets(t *testing.T) {
	ctx := context.Background()
	st := worldmachine.NewStore(objectgraph.NewMemoryStore(), worldmachine.Scope{OwnerID: "owner-l9", ComputerID: "comp-l9"})
	t0 := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	run := laneci.WorkflowRun{
		ID: 501, HeadBranch: "lane/k9-wm3", HeadSHA: "deadbeef", Status: "queued", CreatedAt: t0.Format(time.RFC3339),
	}
	queued, err := laneci.RecordQueuedRun(ctx, st, run, nil, t0)
	if err != nil {
		t.Fatalf("RecordQueuedRun: %v", err)
	}
	if queued.SourceDeskID == "" || queued.SourceDeskID != laneci.SourceDeskID {
		t.Fatalf("queued source SourceDeskID = %q, want %q", queued.SourceDeskID, laneci.SourceDeskID)
	}
	done := run
	done.Status, done.Conclusion, done.UpdatedAt = "completed", "success", t0.Add(5*time.Minute).Format(time.RFC3339)
	completed, err := laneci.RecordCompletedRun(ctx, st, done, nil, laneci.DeskChoirSoftwareID, t0.Add(5*time.Minute))
	if err != nil {
		t.Fatalf("RecordCompletedRun: %v", err)
	}
	if completed.Source.SourceDeskID == "" || completed.Source.SourceDeskID != laneci.SourceDeskID {
		t.Fatalf("completed source SourceDeskID = %q, want %q", completed.Source.SourceDeskID, laneci.SourceDeskID)
	}
	snap, err := st.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	uo := worldmachine.UnderlyingOutlets(snap, laneci.OutcomeEventID(501))
	if len(uo.Outlets) != 0 || uo.Corroborated(worldmachine.CorroborationMinOutlets) {
		t.Fatalf("lane-CI self-report counted as external outlet: %+v", uo)
	}
}
