package newsroom

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/types"
)

// Cluster #3: question identity was also serving as attempt identity, while
// casts froze only the first request set and evidence had no request boundary.
// Failure list: pending/insufficient swallow new material, repeated keys
// multiply reports, stale obligations survive, unrelated/future captures leak,
// and recovery loses requests or repeats work after a partial report.
type freshResearchProbe struct {
	pending bool
	inputs  []ResearchInput
}

func (p *freshResearchProbe) Execute(_ context.Context, in ResearchInput) (ResearchResult, error) {
	p.inputs = append(p.inputs, in)
	if len(p.inputs) == 1 && p.pending {
		return ResearchResult{Pending: true}, nil
	}
	return ResearchResult{Answer: "finding", Sufficient: len(p.inputs) > 1, EvidenceCaptureIDs: []string{in.Requests[len(in.Requests)-1].CaptureID}}, nil
}

func TestFreshResearchAttempt(t *testing.T) {
	const key = "arena-closure-cause"
	for _, mode := range []string{"pending", "insufficient", "partial crash"} {
		t.Run(mode, func(t *testing.T) {
			sc := mustScenario(t)
			sc.Batches[1].Deliveries[0].Questions = append(sc.Batches[1].Deliveries[0].Questions, "ARENA-CLOSURE-CAUSE")
			dir := t.TempDir()
			p := &freshResearchProbe{pending: mode == "pending"}
			var hooks *durableHooks
			if mode == "partial crash" {
				hooks = crashHooks("after_report", sc.Batches[7].ID, key)
			}
			e := openDurableWithHooks(t, sc, dir, true, p, hooks)
			for i := 0; i <= 7; i++ {
				err := e.ProcessBatch(context.Background(), i)
				if i == 7 && hooks != nil {
					if !errors.Is(err, errCrashInjected) {
						t.Fatalf("missing retry crash: %v", err)
					}
				} else if err != nil {
					t.Fatal(err)
				}
			}
			if hooks == nil {
				for _, req := range p.inputs[0].Requests {
					for _, q := range e.incidents[req.IncidentID].openQuestions {
						if q.QuestionKey == key && (q.ResearchRunID != e.latestDurableRun(key).ID || q.Status != "completed") {
							t.Errorf("stale incident question %s %s", q.ResearchRunID, q.Status)
						}
					}
				}
			}
			if err := e.Close(); err != nil {
				t.Fatal(err)
			}
			if len(p.inputs) != 2 {
				t.Fatalf("calls=%d want 2", len(p.inputs))
			}
			for range 2 {
				e = openDurableWithHooks(t, sc, dir, false, p, nil)
				runs := e.buildResearchRuns()
				if len(runs) != 2 || len(runs[0].Requests) != 2 || runs[0].ID == runs[1].ID || len(e.openObligations) != 0 {
					t.Fatal("lost or mutated attempt history")
				}
				r := runs[1]
				want := 3
				if hooks != nil {
					want = 1
					if r.Status != "interrupted_by_restart" {
						t.Fatal(r.Status)
					}
				} else if !r.Sufficient || r.Status != "completed" {
					t.Fatal(r.Status)
				}
				if len(r.Requests) != 3 || len(r.RequestedBy) != 2 || len(r.Reports) != want || len(r.Attributions) != want || len(p.inputs) != 2 {
					t.Fatalf("requests=%d desks=%d reports=%d calls=%d", len(r.Requests), len(r.RequestedBy), len(r.Reports), len(p.inputs))
				}
				if r.Casts[0].Observation.Excerpt != string(mustJSON(r.Requests)) {
					t.Fatal("cast lost requests")
				}
				for _, rep := range r.Reports {
					if rep.ParentID != r.Casts[0].RecordID {
						t.Fatal("wrong parent")
					}
					for _, old := range runs[0].Reports {
						if rep.RecordID == old.RecordID {
							t.Fatal("reused report ID")
						}
					}
				}
				if err := e.Close(); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestResearchEvidenceScope(t *testing.T) {
	now := time.Now().UTC()
	e := &Engine{captures: map[string]*captureState{}}
	r := &ResearchRun{StartedAt: now, QuestionKey: "arena"}
	for _, id := range []string{"ok", "late", "future", "other", "wrong", "unrelated"} {
		c := &captureState{captureID: id, beatID: "sports", incidentID: "arena", availableAt: now, deliveredAt: now}
		e.captures[id] = c
		switch id {
		case "late":
			c.deliveredAt = now.Add(time.Second)
		case "future":
			c.availableAt = now.Add(time.Second)
		case "other":
			c.beatID = "world"
		case "wrong":
			c.incidentID = "elsewhere"
		case "unrelated":
			c.incidentID = "other"
			continue
		}
		r.Requests = append(r.Requests, ResearchRequest{QuestionKey: "arena", CaptureID: id, DeskEntityID: "sports", IncidentID: "arena", At: now})
	}
	var got []string
	for _, ev := range e.durableResearchInput(r).Evidence {
		got = append(got, ev.CaptureID)
	}
	if !slices.Equal(got, []string{"ok"}) {
		t.Fatal(got)
	}
}

type unrelatedResearchProbe struct{}

func (unrelatedResearchProbe) Execute(context.Context, ResearchInput) (ResearchResult, error) {
	return ResearchResult{Answer: "wrong", Sufficient: true, EvidenceCaptureIDs: []string{"unrelated"}}, nil
}

func TestResearchRefusesUnscopedCitation(t *testing.T) {
	e := openDurableTest(t, mustScenario(t), t.TempDir(), true, unrelatedResearchProbe{})
	defer e.Close()
	if err := e.ProcessBatch(context.Background(), 0); err != nil {
		t.Fatal(err)
	}
	if err := e.ProcessBatch(context.Background(), 1); err == nil || len(e.latestDurableRun("arena-closure-cause").Reports) != 0 {
		t.Fatal("accepted unrelated evidence")
	}
}

func TestResearchRejectsForeignReport(t *testing.T) {
	at := time.Now().UTC()
	req := ResearchRequest{ID: "q1", DeskEntityID: "desk", QuestionKey: "q", CaptureID: "c"}
	r := &ResearchRun{ID: "r", QuestionKey: "q", Requests: []ResearchRequest{req}}
	cast := newDurableResearchCast(r, nil, at, "b")
	rep := newDurableResearchReport(req, r, ResearchResult{Answer: "yes", Sufficient: true, EvidenceCaptureIDs: []string{"c"}}, "other", at, "b")
	if recoverResearchReceipt(&ResearchRun{ID: "r", QuestionKey: "q"}, cast, []types.CommitmentRecord{rep}) == nil {
		t.Fatal("accepted foreign report")
	}
	rep.ParentID = cast.RecordID
	rep.EvidenceRefs = []string{"foreign"}
	if recoverResearchReceipt(&ResearchRun{ID: "r", QuestionKey: "q"}, cast, []types.CommitmentRecord{rep}) == nil {
		t.Fatal("accepted foreign citation")
	}
	rep.EvidenceRefs = []string{"c"}
	cast.SubjectRefs["desk_ids"] = "other"
	if recoverResearchReceipt(&ResearchRun{ID: "r", QuestionKey: "q"}, cast, []types.CommitmentRecord{rep}) == nil {
		t.Fatal("accepted foreign desk")
	}
}
