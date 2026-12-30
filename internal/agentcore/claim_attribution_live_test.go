package agentcore

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/researchtools"
	"github.com/yusefmosiah/go-choir/internal/toolregistry"
	"github.com/yusefmosiah/go-choir/internal/types"
	wm "github.com/yusefmosiah/go-choir/internal/worldmachine"
	"github.com/yusefmosiah/go-choir/internal/yaegikernel"
)

// Failures: trusting guest IDs, poisoning story delivery, duplicate replay,
// lost verdicts, unbounded or private reads, missing IFC and unstable briefs.
func TestSubbeatResearchLiveClaims(t *testing.T) {
	ctx := t.Context()
	rt, o, c := eventRuntime(t, &eventJudge{})
	sink := newRouterCaptureSink()
	sink.publicFallback = false
	rt.researchDeps = &researchtools.Dependencies{Captures: sink}
	s := rt.store.WorldMachine(o, c)
	at := time.Now().UTC().Add(-time.Hour)
	for _, id := range []string{"speaker", "subject", "secret"} {
		e := wm.Entity{ID: id, Kind: wm.EntityOrg, CreatedAt: at}
		if id == "secret" {
			e.Metadata = map[string]string{"owner_private": "true"}
		}
		if err := s.PutEntity(wmKernelContext(ctx), e); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"d1", "private", "revoked", "missing"} {
		if id != "missing" {
			recoverySeedCapture(sink, id, "Harbor fire", "https://www.bbc.co.uk/news/1", "Fire reported")
		}
		if err := s.Arrive(wmKernelContext(ctx), wm.Source{ID: wm.CaptureSourceID(id), BodyRef: "ref:" + id, ArrivedAt: at, OriginPublisher: "bbc.co.uk"}); err != nil {
			t.Fatal(err)
		}
	}
	sink.labels["private"] = []string{"owner_private:mail"}
	sink.unverified["revoked"] = true
	brief := func() string { return rt.speakerDependabilityBriefSection(ctx, o, c) }
	if brief() != "" {
		t.Fatal("empty brief")
	}
	host := deskmanifest.ResearchSubbeatHostInbox("health")
	send := func(id string, extra types.SubbeatResearchReport) {
		t.Helper()
		if _, err := rt.AssignSubbeatResearch(ctx, o, c, types.ResearchSubbeatAssignment{AssignmentID: id, Subbeat: "health", Question: "Harbor fire?", CaptureIDs: []string{"d1"}}); err != nil {
			t.Fatal(err)
		}
		rec := types.ResearchSubbeatRecommendation{AssignmentID: id, Subbeat: "health", Action: types.ResearchSubbeatActionHold, Reason: "Monitoring.", ThreeCast: &types.ThreeCast{Nowcast: &types.CastFactor{Summary: "Fire reported."}}}
		if id == "first" {
			rec.Action = types.ResearchSubbeatActionNew
			rec.Title = "Harbor fire"
			rec.MainPoint = "Crews responded to a terminal fire."
		}
		rt.taintRun("run-subbeat-"+id, captureReadLabels)
		commitSubbeatFinalReportForTest(t, rt, o, c, "health", id, rec, extra)
		if err := rt.HandleSubbeatResearchHostInbox(ctx, o, c, host); err != nil {
			t.Fatal(err)
		}
		head, _ := rt.store.InboxHead(ctx, o, c, host)
		if cur, err := rt.store.ReaderCursor(ctx, o, c, host, host); err != nil || cur != head || head == 0 {
			t.Fatal(cur, head, err)
		}
	}
	base := types.SubbeatAttributedClaim{SpeakerEntityID: "speaker", SubjectEntityIDs: []string{"subject"}, SourceCaptureIDs: []string{"d1"}, Statement: "Fire contained", DomainTag: "ports", StatedAt: at}
	var p types.SubbeatResearchReport
	for _, bad := range []string{"private", "revoked", "missing", "owner_private:mail", "secret", "absent"} {
		x := base
		x.Statement += " " + bad
		if bad == "secret" || bad == "absent" {
			x.SubjectEntityIDs = []string{bad}
		} else {
			x.SourceCaptureIDs = []string{"d1", bad}
		}
		p.AttributedClaims = append(p.AttributedClaims, x)
	}
	for i := range 4 {
		x := base
		x.Statement += string(rune('A' + i))
		p.AttributedClaims = append(p.AttributedClaims, x)
	}
	send("first", p)
	docs, err := rt.store.ListStoryDocuments(ctx, o, c, time.Time{}, "", 0)
	if err != nil || len(docs) != 1 {
		t.Fatal(len(docs), err)
	}
	texture := &types.RunRecord{OwnerID: o, ComputerID: c, RunID: "texture-opening", AgentProfile: deskmanifest.DocumentCustodianName(), AgentID: deskmanifest.DocumentInbox(docs[0].DocID)}
	if got := rt.textureSpeakerOpening(ctx, texture); got == "" || got != brief() {
		t.Fatalf("texture opening %q", got)
	}
	exec := toolregistry.ExecutionContext{OwnerID: o, ComputerID: c}
	read := func(role, req string) (json.RawMessage, error) {
		return rt.deskEgressRead(ctx, role, exec, yaegikernel.ActionReadDeskCast, json.RawMessage(req))
	}
	const req = `{"entity_id":"speaker"}`
	for _, bad := range []string{`{"entity_id":"secret"}`, `{"entity_id":"owner_private:mail"}`, `{"entity_id":"speaker","extra":true}`, req + req} {
		if _, err := read("management", bad); err == nil {
			t.Fatal(bad)
		}
	}
	if _, err := read("engineering", req); err == nil {
		t.Fatal("unauthorized")
	}
	var view struct {
		Confirmed, Contradicted, Unresolved int
		Score                               float64 `json:"dependability_score"`
		N                                   int     `json:"sample_size"`
		Recent                              []struct {
			ID string `json:"claim_id"`
		} `json:"recent_claims"`
	}
	get := func(role string) {
		raw, err := read(role, req)
		if err != nil || len(raw) > 32768 || strings.Contains(string(raw), "owner_private:") || json.Unmarshal(raw, &view) != nil || len(view.Recent) != 4 {
			t.Fatal(err, string(raw))
		}
		if labels, _ := egressReadLabels(yaegikernel.ActionReadDeskCast, nil, raw); !labels.Has(types.LabelWorldUntrusted) {
			t.Fatal(labels)
		}
	}
	get("research")
	for i, out := range []string{"confirmed", "confirmed", "contradicted", "unresolved"} {
		st := types.SubbeatClaimSettlement{ClaimID: view.Recent[i].ID, Outcome: out, ObservedAt: at.Add(time.Minute), Rationale: "Update", EvidenceCaptureIDs: []string{"d1", "private"}}
		bad := st
		bad.Outcome = "contradicted"
		p.ClaimSettlements = append(p.ClaimSettlements, bad)
		st.EvidenceCaptureIDs = []string{"d1"}
		p.ClaimSettlements = append(p.ClaimSettlements, st)
	}
	send("second", p)
	send("replay", p)
	for _, role := range []string{"management", "research", "texture", "beat", "front"} {
		get(role)
		if view.Confirmed != 2 || view.Contradicted != 1 || view.Unresolved != 1 || view.Score != .6 || view.N != 3 {
			t.Fatal(view)
		}
	}
	if b := brief(); b != brief() || len(b) > 2048 || !strings.Contains(b, "speaker") || strings.Contains(b, "owner_private:") {
		t.Fatal(b)
	}
	if _, err := rt.AssignSubbeatResearch(ctx, o, c, types.ResearchSubbeatAssignment{AssignmentID: "more", Subbeat: "health", Question: "What changed?", CaptureIDs: []string{"d1"}}); err != nil {
		t.Fatal(err)
	}
	desk := deskmanifest.ResearchSubbeatInbox("health")
	rec := &types.RunRecord{OwnerID: o, ComputerID: c, RunID: "research-opening", AgentProfile: deskmanifest.ResearcherName(), AgentID: desk, ChannelID: desk, State: types.RunRunning}
	probe := &briefProbe{result: briefResult([]map[string]any{briefCapture(1, "harbor")}, 0)}
	rt.researchBriefSearch = probe.search
	// A cold opening must leave the cache cold and preserve the continuing cast.
	rt.store.ResetWorldMachineSnapshotCacheForTests()
	cold, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if got := rt.textureSpeakerOpening(cold, texture); got != "" {
		t.Fatalf("cold Texture opening %q", got)
	}
	const history = "Nowcast: Fire reported."
	b := rt.researchBriefOpeningCore(cold, rec)
	if cold.Err() != nil || b == nil || !strings.Contains(b.openingText(), history) || strings.Contains(b.openingText(), "Public speaker history") {
		t.Fatal("cold Research opening lost history, stalled or loaded speakers")
	}
	if _, release, ok := s.TryAcquireSharedSnapshot(); ok {
		release()
		t.Fatal("opening warmed the cache")
	}
	if _, err := rt.speakerDependabilityRead(ctx, " "+o, c+" ", "speaker"); err != nil {
		t.Fatal(err)
	}
	speakers := brief()
	if speakers == "" || rt.textureSpeakerOpening(ctx, texture) != speakers {
		t.Fatal("explicit read did not warm Texture opening")
	}
	if b := rt.researchBriefOpening(ctx, rec); b == nil || !strings.Contains(b.openingText(), speakers) || !b.res.labels.Has(types.LabelWorldUntrusted) {
		t.Fatal("missing labeled research opening")
	} else if before, _, _ := strings.Cut(b.openingText(), speakers); !strings.Contains(before, history) {
		t.Fatal("continuing cast must precede speaker history")
	}
	rt.researchDeps.Captures = &flakyReadRouterSink{routerCaptureSink: sink, failures: map[string]int{"d1": 1}}
	report := types.CommitmentRecord{Report: &types.CommitmentReport{SubbeatResearchReport: types.SubbeatResearchReport{AttributedClaims: []types.SubbeatAttributedClaim{base}}}}
	if err := rt.commitSubbeatClaims(ctx, o, c, &report); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("lost transient error", err)
	}
	report.Provenance.Labels = []string{"owner_private:mail"}
	if err := rt.commitSubbeatClaims(ctx, o, c, &report); err != nil {
		t.Fatal(err)
	}
	get("research")

	// Sorting must precede truncation, even with identical timestamps.
	report.Provenance.Labels = nil
	report.Report.AttributedClaims = nil
	for i := range 12 {
		a := base
		a.StatedAt = at.Add(time.Duration(i+1) * time.Minute)
		a.Statement = string(rune('A'+i)) + strings.Repeat("<", 1024)
		report.Report.AttributedClaims = append(report.Report.AttributedClaims, a)
	}
	if err := rt.commitSubbeatClaims(ctx, o, c, &report); err != nil {
		t.Fatal(err)
	}
	first, err := read("research", req)
	if err != nil {
		t.Fatal(err)
	}
	again, err := read("research", req)
	if err != nil || string(first) != string(again) || len(first) > 32768 || json.Unmarshal(first, &view) != nil || len(view.Recent) != 10 || view.Unresolved != 13 {
		t.Fatal(err, len(first), view)
	}
	// Simulate changed IFC on an isolated snapshot. Stored entities are immutable.
	snap, err := s.Snapshot(wmKernelContext(ctx))
	if err != nil {
		t.Fatal(err)
	}
	subject := snap.Entities["subject"]
	subject.Metadata = map[string]string{"owner_private": "true"}
	snap.Entities["subject"] = subject
	if len(wm.PublicSpeakerClaims(snap, "", time.Now())) != 0 {
		t.Fatal("private subject contributed to public history")
	}
}

func TestSubbeatClaimsNilInputs(t *testing.T) {
	rt, o, c := eventRuntime(t, &eventJudge{})
	for _, rec := range []*types.CommitmentRecord{nil, {}} {
		if err := rt.commitSubbeatClaims(t.Context(), o, c, rec); err != nil {
			t.Fatal(err)
		}
	}
	for _, runtime := range []*Runtime{nil, {}, rt} {
		if runtime.textureSpeakerOpening(t.Context(), nil) != "" {
			t.Fatal("unexpected opening")
		}
	}
}
