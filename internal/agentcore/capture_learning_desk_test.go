package agentcore

// Failure list: raw read authority, private context, spoofed aggregate pins,
// repeated or illegal transitions, lost retries, closure/rejection loops,
// and reading uncommitted or wrong-revision forecasts across desks.
import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/toolregistry"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
	"github.com/yusefmosiah/go-choir/internal/yaegikernel"
)

func TestCaptureLearningDesk(t *testing.T) {
	ctx := context.Background()
	rt, s := testRuntime(t)
	rt.SetDispatchActor(func(context.Context, string, string, string, string, string, string, string) error { return nil })
	o, c := "capture-test", rt.cfg.ComputerID
	const desk, host = deskmanifest.CaptureInbox, deskmanifest.CaptureHostInbox
	d, ok := deskmanifest.Lookup("capture")
	if !ok || !d.Prompt || !d.Profile {
		t.Fatal(d)
	}
	for _, g := range []string{"captures.read", "world.read", "texture.turn", "source.poll", "source.api", "desk.cast.read"} {
		if d.HasGrant(g) {
			t.Fatal(g)
		}
	}
	if _, err := rt.deskEgressRead(ctx, "capture", toolregistry.ExecutionContext{OwnerID: o, ComputerID: c}, yaegikernel.ActionReadCapture, json.RawMessage(`{"capture_id":"raw"}`)); err == nil {
		t.Fatal("raw read")
	}
	if _, err := ResolveAddress("research:x", o, desk); err == nil {
		t.Fatal("open capture inbox")
	}
	seedStory(t, s, o, c, "unrelated", "private", "raw-capture-sentinel", nil)
	now := time.Now().UTC().Add(-time.Hour)
	concept := types.NormalizeOntologyConcept(types.OntologyConcept{ConceptID: "energy", Kind: "subbeat", Slug: "energy", Label: "Energy", State: "candidate", ProposedByDesk: desk, CreatedAt: now, UpdatedAt: now, EvidenceRefs: []string{"metrics:1"}, Definition: types.OntologyDefinition{Description: "Energy policy", Question: "Energy?", Threshold: .6}})
	var first, rejected string
	for i, state := range []string{"closure", "candidate", "active", "retired", "active", "private", "forged", "invalid"} {
		m := types.CaptureOutcomeMetrics{Samples: 10 + i, FalseSplits: 2, JevBrier: .23}
		at := now.Add(time.Duration(i) * time.Minute)
		for range 2 {
			if err := rt.AssignCaptureLearning(ctx, o, c, m, at); err != nil {
				t.Fatal(err)
			}
		}
		rows, err := s.ListInboxRecords(ctx, o, c, desk, int64(i), int64(i+1))
		if err != nil || len(rows) != 1 {
			t.Fatal(rows, err)
		}
		a := rows[0]
		if a.Directive.Body != "" || a.Directive.Objective != captureObjective || a.Provenance.Origin != types.OriginSystem {
			t.Fatal(a)
		}
		if i == 0 {
			closure := types.NewRoundClosureRecord(host, desk, 1, "interrupted_by_restart", time.Now().UTC().Format(time.RFC3339Nano))
			closure.ComputerID = c
			if err := rt.commitNews(ctx, types.CommitInboxRecordsRequest{OwnerID: o, ComputerID: c, CommandID: "close", Records: []types.CommitmentRecord{closure}}); err != nil {
				t.Fatal(err)
			}
			if err := rt.HandleCaptureHostInbox(ctx, o, c, host); err != nil {
				t.Fatal(err)
			}
			continue
		}
		page, err := rt.loadCellRecords(ctx, o, c, desk, "run")
		if err != nil || len(page.view) == 0 {
			t.Fatal(err)
		}
		body := page.view[len(page.view)-1].Body
		if strings.Contains(body, "raw-capture-sentinel") || strings.Contains(body, "owner_private:") || !strings.Contains(body, `"jev_brier":0.23`) || strings.Contains(body, "Energy") != (i == 2 || i == 3) {
			t.Fatal(body)
		}
		concept.State = state
		concept.UpdatedAt = at
		if i >= 5 {
			concept.State = "retired"
		}
		u := types.NormalizeCaptureLearningUpdate(types.CaptureLearningUpdate{ThreeCast: types.ThreeCast{Scale: types.ThreeCastScaleCapture, DeskID: desk, RevisionRef: a.RecordID, CutoffAt: at.Format(time.RFC3339Nano), Pastcast: &types.CastFactor{Summary: "Splits"}, Nowcast: &types.CastFactor{Summary: "Clusters"}, Forecast: []types.ThreeCastForecastClaim{{Claim: "Fewer splits", HorizonHours: 24, Probability: .7, SettlementRule: "Count splits", Falsifier: "More splits"}}}, Metrics: m, ConceptDeltas: []types.OntologyConcept{concept}})
		if i == 6 {
			u.Metrics.Samples++
		}
		packet := string(mustCanonicalJSON(map[string]any{"kind": "evidence_update", "summary": "aggregate", "work_disposition": "completed", "capture_learning_update": u}))
		scope := ReductionScope{OwnerID: o, ComputerID: c, FromAgentID: desk, DeskAgentID: desk, FromRole: "capture", RunID: "run", CellID: fmt.Sprint("cell-", i)}
		intent := yaegikernel.StagedIntent{Kind: yaegikernel.IntentReport, LocalID: "r1", ToDesk: host, Packet: packet}
		if i == 1 {
			run, e := rt.WakeRecordsInbox(ctx, o, c, desk)
			if e != nil || run == nil {
				t.Fatal(e)
			}
			scope.RunID = run.RunID
			red := rlmCallReduction{mb: rt, ledger: s, records: page, scope: scope, rec: run}
			if err := red.commitTray(ctx, []yaegikernel.StagedIntent{intent}, 0); err != nil {
				t.Fatal(err)
			}
		} else {
			r, e := inboxRecordForIntent(scope, intent, host, true)
			if e != nil {
				t.Fatal(e)
			}
			if i == 7 {
				r.Report.CaptureLearningUpdate.ThreeCast.Scale = types.ThreeCastScaleFront
			}
			if i == 5 {
				r.Provenance.Labels = []string{"owner_private:mail"}
			}
			if err := rt.commitNews(ctx, types.CommitInboxRecordsRequest{OwnerID: o, ComputerID: c, CommandID: scope.CellID, Cursor: page.cursorAdvance(), Records: []types.CommitmentRecord{r}}); err != nil {
				t.Fatal(err)
			}
		}
		h, _ := s.InboxHead(ctx, o, c, host)
		rs, e := s.ListInboxRecords(ctx, o, c, host, h-1, h)
		if e != nil || len(rs) != 1 {
			t.Fatal(e)
		}
		id := rs[0].RecordID
		if i == 1 {
			if _, err := rt.captureCast(ctx, o, c, types.ThreeCastFactorPastcast, id); err == nil {
				t.Fatal("unapplied report visible")
			}
			mixed := rs[0]
			report := *mixed.Report
			mixed.Report = &report
			report.Recommendation = &types.ResearchSubbeatRecommendation{Action: types.ResearchSubbeatActionHold}
			if err := rt.validateCaptureReply(ctx, o, c, mixed); !isPermanentNewsError(err) {
				t.Fatalf("mixed capture and research report: %v", err)
			}
			// Simulate a retry after graph writes and before the host cursor CAS.
			if err := rt.applyCapture(ctx, o, c, rs[0]); err != nil {
				t.Fatal(err)
			}
			first = id
		}
		cancelled, cancel := context.WithCancel(ctx)
		cancel()
		if rt.HandleCaptureHostInbox(cancelled, o, c, host) == nil {
			t.Fatal("lost cancellation")
		}
		if cur, _ := s.ReaderCursor(ctx, o, c, host, host); cur != h-1 {
			t.Fatal(cur, h)
		}
		for range 2 {
			if err := rt.HandleCaptureHostInbox(ctx, o, c, host); err != nil {
				t.Fatal(err)
			}
		}
		if i == 1 {
			view, err := rt.captureCast(ctx, o, c, types.ThreeCastFactorPastcast, a.RecordID)
			if err != nil || view.RecordID != id {
				t.Fatalf("assignment reference resolved to %q, want %q (err %v)", view.RecordID, id, err)
			}
		}
		if i >= 4 {
			if i == 5 {
				rejected = id
			}
			h++
			reject, e := s.GetCommitmentRecord(ctx, o, c, "capture-rejected:"+id)
			if e != nil || reject.EmitterKind != types.CommitmentEmitterSystem {
				t.Fatal(id, e)
			}
		}
		if cur, _ := s.ReaderCursor(ctx, o, c, host, host); cur != h {
			t.Fatal(cur, h)
		}
		snap, e := s.WorldMachine(o, c).Snapshot(wmKernelContext(ctx))
		if e != nil {
			t.Fatal(e)
		}
		if (len(worldmachine.ActiveOntologyConcepts(snap, "")) == 1) != (i == 2) {
			t.Fatal(state)
		}
		if _, ok := snap.Events["capture:"+id+":0"]; ok != (i < 4) {
			t.Fatal("forecast", state)
		}
	}
	for _, role := range []string{"research", "texture", "beat", "front", "management"} {
		for _, factor := range []string{"pastcast", "nowcast", "forecast"} {
			for _, ref := range []string{first, rejected, "missing"} {
				raw, e := rt.deskEgressRead(ctx, role, toolregistry.ExecutionContext{OwnerID: o, ComputerID: c}, yaegikernel.ActionReadDeskCast, mustCanonicalJSON(map[string]string{"desk_id": desk, "factor": factor, "revision_ref": ref}))
				var view types.DeskCastView
				if ref == first {
					if e != nil || json.Unmarshal(raw, &view) != nil || view.DeskID != desk || view.RevisionRef != first || view.RecordID != first || string(view.Factor) != factor ||
						(view.Pastcast != nil) != (factor == "pastcast") || (view.Nowcast != nil) != (factor == "nowcast") || (len(view.Forecast) > 0) != (factor == "forecast") || strings.Contains(string(raw), "metrics") {
						t.Fatal(role, string(raw), e)
					}
				} else if e == nil {
					t.Fatal("pin ignored")
				}
			}
		}
	}
	// A growing catalog must leave the assignment frame bounded and ordered.
	var concepts []types.OntologyConcept
	for i := 64; i >= 0; i-- {
		x := concept
		x.State = "candidate"
		x.ConceptID = fmt.Sprintf("energy-%02d", i)
		x.Slug = x.ConceptID
		concepts = append(concepts, x)
	}
	if _, err := worldmachine.RecordOntologyConcepts(wmKernelContext(ctx), s.WorldMachine(o, c), concepts); err != nil {
		t.Fatal(err)
	}
	rows, err := s.ListInboxRecords(ctx, o, c, desk, 0, 1)
	if err != nil || len(rows) != 1 {
		t.Fatal(rows, err)
	}
	view, err := rt.captureAssignmentView(ctx, o, c, rows[0])
	if err != nil {
		t.Fatal(err)
	}
	var brief captureBrief
	if err := json.Unmarshal([]byte(view.Body), &brief); err != nil || brief.ConceptsTruncated != 1 || len(brief.Concepts) != 64 || brief.Concepts[0].Slug != "energy-00" || brief.Concepts[63].Slug != "energy-63" {
		t.Fatalf("unexpected projected concepts: count=%d err=%v", len(brief.Concepts), err)
	}
}

// Only verified public story actions can settle a Jev story forecast. Missing
// probabilities must not be treated as zero. A host replay cannot resample.
func TestCaptureLearningResearchOutcomes(t *testing.T) {
	ctx := context.Background()
	rt, o, c := eventRuntime(t, &eventJudge{})
	for i, p := range []float64{.75, .25} {
		m := store.EventMembership{OwnerID: o, ComputerID: c, CaptureID: fmt.Sprint("d", i+1), EventID: "event", Title: "raw-capture-sentinel", NoStoryProbability: &p}
		if i == 1 {
			m.MatchedStoryDoc = "prior"
		}
		if _, _, err := rt.store.PutEventMembership(ctx, m); err != nil {
			t.Fatal(err)
		}
	}
	a := types.ResearchSubbeatAssignment{AssignmentID: "aggregate", EventID: "event", Subbeat: "offbeats", Question: "Check", CaptureIDs: []string{"d1", "d2"}}
	if _, err := rt.AssignSubbeatResearch(ctx, o, c, a); err != nil {
		t.Fatal(err)
	}
	commitSubbeatFinalReportForTest(t, rt, o, c, a.Subbeat, a.AssignmentID, types.ResearchSubbeatRecommendation{AssignmentID: a.AssignmentID, Subbeat: a.Subbeat, Action: types.ResearchSubbeatActionNew, Title: "Harbor fire", MainPoint: "Fire confirmed by two outlets.", Summary: "Two reports."})
	for range 2 {
		if err := admitLatestForTest(ctx, rt, o, c, deskmanifest.AdmitterInbox(o)); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := rt.store.ListInboxRecords(ctx, o, c, deskmanifest.CaptureInbox, 0, 0)
	if err != nil || len(rows) != 1 {
		t.Fatal(len(rows), err)
	}
	b, err := captureInput(rows[0])
	if err != nil || b.Metrics.Samples != 2 || b.Metrics.FalseMerges != 1 || b.Metrics.JevBrier != .3125 || strings.Contains(string(mustCanonicalJSON(rows)), "raw-capture-sentinel") {
		t.Fatal(b, err)
	}

	// A second proposed open on the same event feeds the survivor. The
	// observation follows the committed action, even on redelivery.
	a.AssignmentID = "redirect"
	if _, err := rt.AssignSubbeatResearch(ctx, o, c, a); err != nil {
		t.Fatal(err)
	}
	commitSubbeatFinalReportForTest(t, rt, o, c, a.Subbeat, a.AssignmentID, types.ResearchSubbeatRecommendation{AssignmentID: a.AssignmentID, Subbeat: a.Subbeat, Action: types.ResearchSubbeatActionNew, Title: "More on harbor fire", MainPoint: "More reporting.", Summary: "Latest reports."})
	for range 2 {
		if err := admitLatestForTest(ctx, rt, o, c, deskmanifest.AdmitterInbox(o)); err != nil {
			t.Fatal(err)
		}
	}
	rows, err = rt.store.ListInboxRecords(ctx, o, c, deskmanifest.CaptureInbox, 0, 0)
	if err != nil || len(rows) != 2 {
		t.Fatal(len(rows), err)
	}
	b, err = captureInput(rows[1])
	if err != nil || b.Metrics.Samples != 2 || b.Metrics.FalseSplits != 1 || b.Metrics.FalseMerges != 0 {
		t.Fatal(b, err)
	}
}

func TestCaptureAssignmentViewColdAndWarm(t *testing.T) {
	rt, s := testRuntime(t)
	o, c := "cold-capture", rt.TextureComputerID()
	ctx := wmKernelContext(t.Context())
	now := time.Now().UTC()
	wm := s.WorldMachine(o, c)
	concept := types.NormalizeOntologyConcept(types.OntologyConcept{ConceptID: "energy", Kind: "subbeat", Slug: "energy", Label: "Energy", State: "candidate", ProposedByDesk: deskmanifest.CaptureInbox, CreatedAt: now, UpdatedAt: now, EvidenceRefs: []string{"metrics:1"}, Definition: types.OntologyDefinition{Description: "Energy policy", Question: "Energy?", Threshold: .6}})
	if _, err := worldmachine.RecordOntologyConcept(ctx, wm, worldmachine.OntologyConceptEventInput{Concept: concept}); err != nil {
		t.Fatal(err)
	}
	a := captureAssignment(c, types.CaptureOutcomeMetrics{Samples: 10, JevBrier: .23}, now)
	s.ResetWorldMachineSnapshotCacheForTests()
	db := s.ReadDB()
	db.SetMaxOpenConns(1)
	conn, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	bounded, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	start := time.Now()
	cold, err := rt.captureAssignmentView(bounded, o, c, a)
	var b captureBrief
	if elapsed := time.Since(start); elapsed >= 1500*time.Millisecond || err != nil || cold.RecordID != a.RecordID || json.Unmarshal([]byte(cold.Body), &b) != nil || b.Metrics.Samples != 10 || b.Concepts != nil {
		t.Fatalf("cold after %v: %+v %v", elapsed, cold, err)
	}
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := wm.Snapshot(ctx); err != nil {
		t.Fatal(err)
	}
	warm, err := rt.captureAssignmentView(ctx, o, c, a)
	if err != nil || json.Unmarshal([]byte(warm.Body), &b) != nil || len(b.Concepts) != 1 || b.Concepts[0].ConceptID != "energy" {
		t.Fatalf("warm %+v %v", warm, err)
	}
}
