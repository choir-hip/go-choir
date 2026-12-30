package newsroom

import (
	"context"
	"os"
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
		ds[1].Title, ds[1].Body, ds[1].Kind = ds[0].Title, ds[0].Body, ds[0].Kind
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
		if other == nil || len(other.Casts) != 1 || other.Casts[0].Inbox != r.Casts[0].Inbox {
			t.Fatal("same category needs one inbox for distinct questions")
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
		if len(r.Casts) != 3 || len(r.Reports) != 3 {
			t.Fatal("missing cross-source investigation")
		}
		for i, c := range r.Casts {
			reply := r.Reports[i]
			if reply.SenderInbox != c.Inbox || reply.Inbox != c.Provenance.AgentID || reply.ParentID != c.RecordID || reply.Addressee != c.Provenance.AgentID {
				t.Fatal("report lost its requesting cast")
			}
		}
	})
	t.Run("new questions reuse evidence", func(t *testing.T) {
		sc := mustScenario(t)
		d := sc.Batches[1].Deliveries[0]
		for _, id := range []string{"alias", d.CaptureID} {
			copy := d
			copy.CaptureID = id
			copy.DeliveryID = "repeat-" + id
			copy.Questions = []string{"new-line", "NEW-LINE"}
			sc.Batches[1].Deliveries = append(sc.Batches[1].Deliveries, copy)
		}
		e := open(t, sc)
		for i := 0; i <= 1; i++ {
			if err := e.ProcessBatch(ctx, i); err != nil {
				t.Fatal(err)
			}
		}
		r := e.research["new-line"]
		if r == nil || len(r.Requests) != 1 || r.Requests[0].CaptureID != d.CaptureID || e.captures["alias"] != nil {
			t.Fatal("expected one investigation against existing evidence")
		}
	})
	t.Run("version", func(t *testing.T) {
		if ReceiptVersion != 6 || ReceiptSchema != "choir.newsroom-offline-replay-receipt.v6" {
			t.Fatal("changed receipt needs v6")
		}
	})
	t.Run("accepted beat judgment is immutable", func(t *testing.T) {
		sc := mustScenario(t)
		e := open(t, sc)
		for i, b := range sc.Batches {
			if b.Edition != nil && b.Edition.ID == "edition-2" {
				for _, id := range e.front.pending {
					n := e.nominationByID[id]
					if n.Kind == "publication_revision" {
						n.Significance = 0.12345
						e.nominationByID[id] = n
					}
				}
				if err := e.ProcessBatch(ctx, i); err != nil {
					t.Fatal(err)
				}
				if e.editions[1].LeadPublicationID == mustReceipt(t).Editions[1].LeadPublicationID {
					t.Fatal("witness ignored beat score")
				}
				before, err := e.editionCandidates(b.At)
				if err != nil {
					t.Fatal(err)
				}
				found := false
				for _, c := range before {
					found = found || c.rev.Prominence == 0.12345
				}
				if !found {
					t.Fatal("beat score lost")
				}
				for id, n := range e.nominationByID {
					n.Significance = 0
					e.nominationByID[id] = n
					e.front.nominationByID[id] = n
				}
				after, err := e.editionCandidates(b.At)
				if err != nil {
					t.Fatal(err)
				}
				_, a := e.buildScoreOverlay(before)
				_, z := e.buildScoreOverlay(after)
				if a != z || a != e.editions[1].ScoreOverlaySHA256 {
					t.Fatal("judgment drifted")
				}
				return
			}
			if err := e.ProcessBatch(ctx, i); err != nil {
				t.Fatal(err)
			}
		}
		t.Fatal("missing edition")
	})
	t.Run("invalid score cannot consume nominations", func(t *testing.T) {
		sc := mustScenario(t)
		e := open(t, sc)
		for i, b := range sc.Batches {
			if b.Edition != nil {
				for _, id := range e.front.pending {
					n := e.nominationByID[id]
					if n.Kind == "publication_revision" {
						n.Significance = 2
						e.nominationByID[id] = n
					}
				}
				if e.ProcessBatch(ctx, i) == nil || len(e.front.pending) == 0 || len(e.front.reconciliations) != 0 {
					t.Fatal("invalid score accepted or queue drained")
				}
				return
			}
			if err := e.ProcessBatch(ctx, i); err != nil {
				t.Fatal(err)
			}
		}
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
				if e.BuildReceipt().Digest != "" || e.Archive().Digest != "" {
					t.Fatal("failed batch sealed")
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

func TestResearchBuildsOnHistory(t *testing.T) {
	ctx := context.Background()
	sc := mustScenario(t)
	sc.Batches[10].Deliveries[0].Questions = []string{"verify-score"}
	e, err := Open(ctx, sc, RunOptions{ProjectionPath: filepath.Join(t.TempDir(), "db")})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	for i := 0; i <= 10; i++ {
		if err := e.ProcessBatch(ctx, i); err != nil {
			t.Fatal(err)
		}
	}
	r := e.research["verify-score"]
	if r == nil || len(r.Casts) != 1 {
		t.Fatal("missing correction cast")
	}
	for _, pub := range e.publications {
		if pub.IncidentID != r.Requests[0].IncidentID || len(pub.Revisions) != 2 {
			continue
		}
		v1, v2 := pub.Revisions[0], pub.Revisions[1]
		refs := r.Casts[0].EvidenceRefs
		if !containsString(refs, v1.RevisionID) || containsString(refs, v2.RevisionID) {
			t.Error("missing or future predecessor", refs)
		}
		if len(v1.ContextRevisionIDs) == 0 || !containsString(v2.ContextRevisionIDs, v1.ContextRevisionIDs[0]) {
			t.Error("correction dropped related reporting")
		}
		return
	}
	t.Fatal("missing updated publication")
}

func TestDeskSelectionSiblings(t *testing.T) {
	e := &Engine{front: newFrontState()}
	for _, n := range []NominationRecord{{PublicationID: "A", RevisionNumber: 1}, {PublicationID: "B", RevisionNumber: 1}, {PublicationID: "A", RevisionNumber: 2}} {
		n.IncidentID = "incident"
		n.Kind = "publication_revision"
		e.reconcileNomination(n, mustScenario(t).Batches[0].At)
	}
	if e.front.reconciliations[1].Action != "sibling_publication" || e.front.reconciliations[2].Action != "update_revision" {
		t.Fatal(e.front.reconciliations)
	}
}

func TestDeskDecisionClock(t *testing.T) {
	sc := mustScenario(t)
	sc.Batches[0].Deliveries[0].DeliveredAt = sc.Batches[1].At
	if _, err := normalizeScenario(sc); err == nil {
		t.Error("processed a future delivery")
	}
	r := mustReceipt(t)
	for _, p := range r.Predictions {
		if p.Kind == "front_lead_choice" {
			for _, ed := range r.Editions {
				if ed.ID == p.EditionID && p.CreatedAt.Before(ed.Clock) {
					t.Fatal("front forecast backdated before selection")
				}
			}
		}
	}
}

func TestReplayIdentityBoundaries(t *testing.T) {
	ctx := context.Background()
	sc := mustScenario(t)
	ds := sc.Batches[1].Deliveries
	ds[0].SourceID = "wire"
	ds[1].Questions = nil
	follow := ds[0]
	follow.DeliveryID = "follow"
	follow.SourceID = "metro"
	follow.Questions = []string{"new-question"}
	duplicate := follow
	duplicate.DeliveryID, duplicate.CaptureID = "syndicated", "another-capture"
	duplicate.Questions = []string{"syndicated-question"}
	sc.Research = append(sc.Research, ResearchFixture{QuestionKey: "syndicated-question", Question: "Which feed carried this report?", Answer: "The metro feed.", Sufficient: true, EvidenceCaptureIDs: []string{follow.CaptureID}})
	sc.Batches[1].Deliveries = append(ds, follow, duplicate)
	e, err := Open(ctx, sc, RunOptions{ProjectionPath: filepath.Join(t.TempDir(), "db")})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	for i := 0; i <= 9; i++ {
		if err := e.ProcessBatch(ctx, i); err != nil {
			t.Fatal(err)
		}
	}
	t.Run("feed provenance", func(t *testing.T) {
		dr := e.research["syndicated-question"]
		if dr == nil || len(dr.Requests) != 1 || len(dr.Casts) != 1 || dr.Requests[0].CaptureID != follow.CaptureID || dr.Requests[0].DeliveryID != "syndicated" || dr.Casts[0].SubjectRefs["delivery_id"] != "syndicated" {
			t.Fatal("duplicate source lost its own delivery or original capture")
		}
		if dr.Status != "completed" || len(dr.Reports) != 1 || len(dr.Attributions) != 1 {
			t.Fatal("missing completed duplicate-source reply")
		}
		req, reply, attr := dr.Requests[0], dr.Reports[0], dr.Attributions[0]
		if req.SourceID != "metro" || reply.SubjectRefs["delivery_id"] != duplicate.DeliveryID || reply.SubjectRefs["source_id"] != duplicate.SourceID || reply.ParentID != dr.Casts[0].RecordID || reply.Inbox != req.DeskID || attr.CaptureID != follow.CaptureID || attr.DeskID != req.DeskID || attr.RequestID != req.ID || attr.ResultID != dr.ResultID || dr.ResultID == "" || attr.ResultUse != "investigation" {
			t.Fatal("duplicate-source answer lost delivery, desk or result")
		}
		r := e.research["new-question"]
		if len(e.conflicts) > 0 || r == nil || r.Requests[0].SourceID != "metro" || r.Casts[0].SubjectRefs["delivery_id"] != "follow" || e.captures[follow.CaptureID].delivery.SourceID != "wire" {
			t.Fatal("feed redelivery lost provenance or changed content")
		}
	})
	t.Run("late requester", func(t *testing.T) {
		r := e.research["arena-closure-cause"]
		if len(r.RequestedBy) != 2 || len(r.Reuses) != 1 || len(r.Casts) != 2 || len(r.Reports) != 2 || len(r.Attributions) != 2 || r.Reports[1].ParentID != r.Casts[1].RecordID || r.Reports[1].Inbox != r.Requests[1].DeskID || r.Attributions[1].ResultID != r.ResultID || r.Reports[1].SubjectRefs["delivery_id"] == "" || !strings.Contains(r.Justification, r.Requests[1].Justification) {
			t.Fatal("second desk missing reply to reused question")
		}
	})
	t.Run("legacy archive", func(t *testing.T) {
		arc := e.Archive()
		if arc.Schema != "choir.newsroom-offline-replay-archive.v5" {
			t.Fatal(arc.Schema)
		}
		for _, schema := range []string{"choir.newsroom-offline-replay-archive.v2", "choir.newsroom-offline-replay-archive.v3", "choir.newsroom-offline-replay-archive.v4"} {
			arc.Schema = schema
			arc.Digest = ""
			arc.Digest = shaHex(mustJSON(arc))
			path := filepath.Join(t.TempDir(), "resumed")
			fresh, err := Resume(ctx, arc, RunOptions{ProjectionPath: path})
			if fresh != nil {
				fresh.Close()
				t.Fatal("legacy archive returned an engine")
			}
			if _, statErr := os.Stat(path); !os.IsNotExist(statErr) {
				t.Fatalf("legacy resume touched projection: %v", statErr)
			}
			if err == nil || !strings.Contains(err.Error(), "archive schema") {
				t.Fatalf("legacy resume %s: %v", schema, err)
			}
		}
	})
	t.Run("missing history", func(t *testing.T) {
		if _, err := e.editionCandidates(sc.Batches[9].At); err != nil {
			t.Fatal(err)
		}
		e.front.reconciliations = nil
		if _, err := e.editionCandidates(sc.Batches[9].At); err == nil {
			t.Fatal("selected from missing history")
		}
	})
}
