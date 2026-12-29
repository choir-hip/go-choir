package newsroom

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

func TestDeskRouting(t *testing.T) {
	ctx := context.Background()
	open := func(t *testing.T, sc Scenario) *Engine {
		e, err := Open(ctx, sc, RunOptions{ProjectionPath: filepath.Join(t.TempDir(), "projection.db")})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { e.Close() })
		return e
	}
	t.Run("source spans verticals", func(t *testing.T) {
		sc := mustScenario(t)
		ds := sc.Batches[1].Deliveries
		ds[1].Publisher, ds[1].URL = ds[0].Publisher, ds[0].URL
		ds[0].SourceID, ds[1].SourceID = "city-feed", "city-feed"
		ds[0].Questions = append(ds[0].Questions, "ARENA-CLOSURE-CAUSE", "other-question")
		e := open(t, sc)
		for i := 0; i <= 1; i++ {
			if err := e.ProcessBatch(ctx, i); err != nil {
				t.Fatal(err)
			}
		}
		a, b := e.captures[ds[0].CaptureID], e.captures[ds[1].CaptureID]
		if a == nil || b == nil || a.beatID == b.beatID {
			t.Fatal("one source lost a vertical")
		}
		r := e.research["arena-closure-cause"]
		if r == nil || len(r.Casts) != 2 || len(r.RequestedBy) != 2 {
			t.Fatal("expected one cast per interested beat")
		}
		other := e.research["other-question"]
		if other == nil || len(other.Casts) != 1 || other.Casts[0].Inbox == r.Casts[0].Inbox {
			t.Fatal("distinct topic needs its own inbox")
		}
		if r.Casts[0].Inbox == "" || r.Casts[0].Inbox != r.Casts[1].Inbox {
			t.Fatal("shared topic inbox missing")
		}
		for _, c := range r.Casts {
			if c.SubjectRefs["source_id"] != "city-feed" {
				t.Fatal("missing source identity")
			}
		}
	})
	t.Run("reports answer exact casts", func(t *testing.T) {
		r := findResearch(t, mustReceipt(t), "arena-closure-cause")
		if len(r.Casts) != 2 || len(r.Reports) != 2 {
			t.Fatal("missing cross-source investigation")
		}
		for i, c := range r.Casts {
			reply := r.Reports[i]
			if reply.SenderInbox != c.Inbox || reply.Inbox != c.Provenance.AgentID || reply.ParentID != c.RecordID || reply.Addressee != c.Provenance.AgentID {
				t.Fatal("report lost its requesting cast")
			}
		}
	})
	t.Run("beat judgment drives the overlay", func(t *testing.T) {
		sc := mustScenario(t)
		e := open(t, sc)
		for i, b := range sc.Batches {
			if err := e.ProcessBatch(ctx, i); err != nil {
				t.Fatal(err)
			}
			if b.Edition == nil || b.Edition.ID != "edition-2" {
				continue
			}
			before, err := e.editionCandidates(b.At)
			if err != nil || len(before) < 2 {
				t.Fatalf("setup: %v", err)
			}
			first := before[0]
			id := first.pub.PublicationID
			for key, n := range e.front.nominationByID {
				if n.PublicationID == id && n.RevisionID == first.rev.RevisionID {
					n.Significance = 0
					e.front.nominationByID[key] = n
				}
			}
			after, err := e.editionCandidates(b.At)
			if err != nil || after[0].pub.PublicationID == id {
				t.Fatalf("beat judgment ignored: %v", err)
			}
			_, a := e.buildScoreOverlay(before)
			_, z := e.buildScoreOverlay(after)
			if a == z || first.pub.Revisions[len(first.pub.Revisions)-1].Prominence != first.rev.Prominence {
				t.Fatal("expected changed overlay with fixed publication")
			}
			return
		}
		t.Fatal("missing edition")
	})
	t.Run("unselected correction", func(t *testing.T) {
		sc := mustScenario(t)
		e := open(t, sc)
		for i, b := range sc.Batches {
			if b.Edition != nil && b.Edition.ID == "edition-3" {
				if len(e.front.pending) == 0 {
					t.Fatal("no correction to withhold")
				}
				e.front.pending = nil
				e.front.pendingSet = map[string]bool{}
				before := len(e.predictions)
				err := e.ProcessBatch(ctx, i)
				if err == nil || !strings.Contains(err.Error(), "beat selection") {
					t.Fatalf("expected missing beat selection refusal, got %v", err)
				}
				if len(e.editions) != 2 || len(e.predictions) != before {
					t.Fatal("unselected correction produced a front decision")
				}
				return
			}
			if err := e.ProcessBatch(ctx, i); err != nil {
				t.Fatal(err)
			}
		}
		t.Fatal("missing edition")
	})
}
