package agentcore

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/researchtools"
	"github.com/yusefmosiah/go-choir/internal/toolregistry"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/yaegikernel"
)

// Failure modes for choir.ReadDeskCast (individual 3-cast factor retrieval across desks):
//  1. Unauthorized desk (engineering, app:mail, unknown) reads another desk's 3-cast;
//  2. Unknown JSON field or invalid factor ("summary") is accepted;
//  3. Requesting "pastcast", "nowcast", or "forecast" leaks the other two factors;
//  4. Non-management desk reads a private notebook Texture's 3-cast (IFC breach);
//  5. Revision-pinned ReadDeskCast returns the wrong revision instead of the pinned one;
//  6. egressReadLabels fails to propagate provenance_labels and floor with world_untrusted.
func TestReadDeskCast_SingleFactorCrossDeskAndIFC(t *testing.T) {
	ctx := context.Background()
	rt, owner, computer := eventRuntime(t, &eventJudge{})
	sink := newRouterCaptureSink()
	rt.researchDeps = &researchtools.Dependencies{Captures: sink}

	// Commit two rounds of 3-cast on research:subbeat:india so we test both
	// latest retrieval and exact revision_ref pinning.
	if _, err := rt.AssignSubbeatResearch(ctx, owner, computer, types.ResearchSubbeatAssignment{
		AssignmentID: "asgn-india-v1", Subbeat: "india", Question: "Initial harbor directive", CaptureIDs: []string{"d1"},
	}); err != nil {
		t.Fatal(err)
	}
	commitSubbeatFinalReportForTest(t, rt, owner, computer, "india", "asgn-india-v1", types.ResearchSubbeatRecommendation{
		AssignmentID: "asgn-india-v1", Subbeat: "india", Action: types.ResearchSubbeatActionHold, Reason: "Early directive.",
		ThreeCast: &types.ThreeCast{
			Pastcast:        &types.CastFactor{Summary: "v1 pastcast baseline"},
			Nowcast:         &types.CastFactor{Summary: "v1 nowcast state"},
			ForecastSummary: "v1 forecast outlook",
			Forecast:        []types.ThreeCastForecastClaim{{ClaimID: "f1", Claim: "Circular issued within 24h", HorizonHours: 24, Probability: 0.72}},
		},
	})
	if err := rt.HandleSubbeatResearchHostInbox(ctx, owner, computer, deskmanifest.ResearchSubbeatHostInbox("india")); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.AssignSubbeatResearch(ctx, owner, computer, types.ResearchSubbeatAssignment{
		AssignmentID: "asgn-india-v2", Subbeat: "india", Question: "Updated harbor directive", CaptureIDs: []string{"d1"},
	}); err != nil {
		t.Fatal(err)
	}
	commitSubbeatFinalReportForTest(t, rt, owner, computer, "india", "asgn-india-v2", types.ResearchSubbeatRecommendation{
		AssignmentID: "asgn-india-v2", Subbeat: "india", Action: types.ResearchSubbeatActionHold, Reason: "Updated directive.",
		ThreeCast: &types.ThreeCast{
			// Attempt to spoof attribution fields (including hijacking v1's pin); host must ignore and overwrite all 4.
			DeskID:          "research:subbeat:spoofed",
			Scale:           types.ThreeCastScaleFront,
			RevisionRef:     "asgn-india-v1",
			CutoffAt:        "1999-01-01T00:00:00Z",
			Pastcast:        &types.CastFactor{Summary: "v2 pastcast baseline"},
			Nowcast:         &types.CastFactor{Summary: "v2 nowcast state"},
			ForecastSummary: "v2 forecast outlook",
			Forecast:        []types.ThreeCastForecastClaim{{ClaimID: "f2", Claim: "Emergency wards stay open", HorizonHours: 48, Probability: 0.85}},
		},
	})
	if err := rt.HandleSubbeatResearchHostInbox(ctx, owner, computer, deskmanifest.ResearchSubbeatHostInbox("india")); err != nil {
		t.Fatal(err)
	}

	exec := toolregistry.ExecutionContext{OwnerID: owner, ComputerID: computer, AgentID: "research:subbeat:health", RunID: "run-read-cast"}

	// (1) Unauthorized desks refused.
	for _, badRole := range []string{"engineering", "app:mail", "unknown"} {
		if _, err := rt.deskEgressRead(ctx, badRole, exec, yaegikernel.ActionReadDeskCast, json.RawMessage(`{"desk_id":"research:subbeat:india","factor":"forecast"}`)); err == nil {
			t.Errorf("(1) unauthorized role %q admitted by ReadDeskCast", badRole)
		}
	}

	// (2) Unknown fields and invalid factors refused.
	if _, err := rt.deskEgressRead(ctx, "research", exec, yaegikernel.ActionReadDeskCast, json.RawMessage(`{"desk_id":"research:subbeat:india","factor":"forecast","extra":true}`)); err == nil {
		t.Fatal("(2) ReadDeskCast accepted unknown field")
	}
	if _, err := rt.deskEgressRead(ctx, "research", exec, yaegikernel.ActionReadDeskCast, json.RawMessage(`{"desk_id":"research:subbeat:india","factor":"all"}`)); err == nil {
		t.Fatal("(2) ReadDeskCast accepted invalid factor")
	}

	// (3) Individual factor retrieval returns ONLY the requested factor.
	for _, tc := range []struct {
		factor       types.ThreeCastFactor
		wantPast     bool
		wantNow      bool
		wantForecast bool
	}{
		{types.ThreeCastFactorPastcast, true, false, false},
		{types.ThreeCastFactorNowcast, false, true, false},
		{types.ThreeCastFactorForecast, false, false, true},
	} {
		payload, _ := json.Marshal(yaegikernel.ReadDeskCastPayload{DeskID: "research:subbeat:india", Factor: string(tc.factor)})
		raw, err := rt.deskEgressRead(ctx, "research", exec, yaegikernel.ActionReadDeskCast, payload)
		if err != nil {
			t.Fatalf("(3) ReadDeskCast(%s): %v", tc.factor, err)
		}
		var view types.DeskCastView
		if err := json.Unmarshal(raw, &view); err != nil {
			t.Fatalf("unmarshal view: %v", err)
		}
		if view.Factor != tc.factor || view.DeskID != "research:subbeat:india" {
			t.Fatalf("unexpected view header: %+v", view)
		}
		if view.Scale != types.ThreeCastScaleResearch || view.RevisionRef == "asgn-india-v1" || view.CutoffAt == "1999-01-01T00:00:00Z" {
			t.Fatalf("host failed to overwrite guest-spoofed attribution: %+v", view)
		}
		if (view.Pastcast != nil) != tc.wantPast {
			t.Fatalf("factor=%s Pastcast present=%v want %v", tc.factor, view.Pastcast != nil, tc.wantPast)
		}
		if (view.Nowcast != nil) != tc.wantNow {
			t.Fatalf("factor=%s Nowcast present=%v want %v", tc.factor, view.Nowcast != nil, tc.wantNow)
		}
		if (len(view.Forecast) > 0 || view.ForecastSummary != "") != tc.wantForecast {
			t.Fatalf("factor=%s Forecast present=%v want %v", tc.factor, len(view.Forecast) > 0 || view.ForecastSummary != "", tc.wantForecast)
		}
		if tc.wantPast && view.Pastcast.Summary != "v2 pastcast baseline" {
			t.Fatalf("pastcast summary = %q, want v2", view.Pastcast.Summary)
		}
		if tc.wantNow && view.Nowcast.Summary != "v2 nowcast state" {
			t.Fatalf("nowcast summary = %q, want v2", view.Nowcast.Summary)
		}
		if tc.wantForecast && (len(view.Forecast) != 1 || view.Forecast[0].Claim != "Emergency wards stay open") {
			t.Fatalf("forecast = %+v, want v2 claim", view.Forecast)
		}
		// (6) IFC label propagation.
		labels, reads := egressReadLabels(yaegikernel.ActionReadDeskCast, payload, raw)
		if !reads || !labels.Has(types.LabelWorldUntrusted) {
			t.Fatalf("(6) egressReadLabels(%s) = (%v, %v), want world_untrusted", tc.factor, labels, reads)
		}
	}

	// (5) Revision-pinned retrieval returns v1 cleanly.
	pinPayload, _ := json.Marshal(yaegikernel.ReadDeskCastPayload{
		DeskID: "research:subbeat:india", Factor: "pastcast", RevisionRef: "asgn-india-v1",
	})
	rawPin, err := rt.deskEgressRead(ctx, "beat", exec, yaegikernel.ActionReadDeskCast, pinPayload)
	if err != nil {
		t.Fatalf("(5) pinned ReadDeskCast failed: %v", err)
	}
	var pinView types.DeskCastView
	if err := json.Unmarshal(rawPin, &pinView); err != nil {
		t.Fatal(err)
	}
	if pinView.Pastcast == nil || pinView.Pastcast.Summary != "v1 pastcast baseline" {
		t.Fatalf("(5) pinned view = %+v, want v1 pastcast baseline", pinView)
	}

	// (4) Private notebook Texture refused to non-management desks, allowed to management.
	now := time.Now().UTC()
	nbMeta, _ := json.Marshal(map[string]any{
		"three_cast": types.ThreeCast{
			SchemaVersion: types.ThreeCastSchemaV1,
			Nowcast:       &types.CastFactor{Summary: "Private owner notes"},
		},
	})
	if err := rt.store.CreateDocument(objectgraph.WithWriter(ctx, objectgraph.WriterTexture), types.Document{
		DocID: "doc-priv-nb", OwnerID: owner, ComputerID: computer,
		Title: "Private notebook", CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	if err := rt.store.CreateRevision(objectgraph.WithWriter(ctx, objectgraph.WriterTexture), types.Revision{
		RevisionID: "rev-priv-nb-1", DocID: "doc-priv-nb", OwnerID: owner, ComputerID: computer,
		AuthorKind: types.AuthorUser, AuthorLabel: owner, Content: "Secret notes", Metadata: nbMeta, CreatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	nbPayload, _ := json.Marshal(yaegikernel.ReadDeskCastPayload{DeskID: "texture:doc-priv-nb", Factor: "nowcast"})
	if _, err := rt.deskEgressRead(ctx, "research", exec, yaegikernel.ActionReadDeskCast, nbPayload); err == nil || !strings.Contains(err.Error(), "refused") {
		t.Fatalf("(4) research read private notebook Texture 3-cast: err=%v, want refusal", err)
	}
	if _, err := rt.deskEgressRead(ctx, "front", exec, yaegikernel.ActionReadDeskCast, nbPayload); err == nil || !strings.Contains(err.Error(), "refused") {
		t.Fatalf("(4) front read private notebook Texture 3-cast: err=%v, want refusal", err)
	}
	mgmtRaw, err := rt.deskEgressRead(ctx, "management", exec, yaegikernel.ActionReadDeskCast, nbPayload)
	if err != nil {
		t.Fatalf("(4) management ReadDeskCast on own computer notebook failed: %v", err)
	}
	var mgmtView types.DeskCastView
	if err := json.Unmarshal(mgmtRaw, &mgmtView); err != nil || mgmtView.Nowcast == nil || mgmtView.Nowcast.Summary != "Private owner notes" {
		t.Fatalf("(4) unexpected management view: %+v (err=%v)", mgmtView, err)
	}
	mgmtLabels, mgmtReads := egressReadLabels(yaegikernel.ActionReadDeskCast, nbPayload, mgmtRaw)
	if !mgmtReads || !mgmtLabels.Has(types.OwnerPrivateLabel("texture")) || !mgmtLabels.Has(types.LabelWorldUntrusted) {
		t.Fatalf("(4) management ReadDeskCast on private notebook lost owner_private:texture taint: %v (reads=%v)", mgmtLabels, mgmtReads)
	}

	// (7) Live Capture Router -> Subbeat Research assignment carries the
	// standard captureReadLabels floor (owner_private:capture + world_untrusted),
	// and peer desks can read the resulting 3-cast via choir.ReadDeskCast while
	// preserving provenance labels; non-capture owner_private:* (e.g. mail) is
	// strictly refused to non-management callers.
	rtLive, ownerLive, compLive := eventRuntime(t, &eventJudge{answers: map[string]eventAnswer{
		"Second report of Baltic cable cut": {target: "First report of Baltic cable cut"},
	}})
	if _, err := rtLive.resolveEvents(ctx, ownerLive, compLive, []eventInput{
		capItem("b1", "First report of Baltic cable cut", "https://www.bbc.co.uk/news/b1", ""),
		capItem("b2", "Second report of Baltic cable cut", "https://www.dw.com/en/b2", ""),
	}); err != nil {
		t.Fatal(err)
	}
	offbeatsDesk := deskmanifest.ResearchSubbeatInbox("offbeats")
	reqs, err := rtLive.store.ListInboxRecords(ctx, ownerLive, compLive, offbeatsDesk, 0, 0)
	if err != nil || len(reqs) != 1 {
		t.Fatalf("(7) list offbeats assignments = %d (%v)", len(reqs), err)
	}
	asgn, ok := researchSubbeatAssignmentOfRecord(reqs[0])
	if !ok {
		t.Fatal("(7) missing assignment")
	}
	// Taint the subbeat desk's report run with captureReadLabels (as a real
	// run woken from a capture-router assignment carries) and commit its 3-cast.
	rtLive.taintRun("run-subbeat-"+asgn.AssignmentID, captureReadLabels)
	commitSubbeatFinalReportForTest(t, rtLive, ownerLive, compLive, "offbeats", asgn.AssignmentID, types.ResearchSubbeatRecommendation{
		AssignmentID: asgn.AssignmentID, Subbeat: "offbeats", Action: types.ResearchSubbeatActionHold, Reason: "Monitoring.",
		ThreeCast: &types.ThreeCast{Nowcast: &types.CastFactor{Summary: "Baltic cable repair ships dispatched."}},
	})
	peerExec := toolregistry.ExecutionContext{OwnerID: ownerLive, ComputerID: compLive, AgentID: "research:subbeat:energy", RunID: "run-peer-read"}
	peerRaw, err := rtLive.deskEgressRead(ctx, "research", peerExec, yaegikernel.ActionReadDeskCast, json.RawMessage(`{"desk_id":"research:subbeat:offbeats","factor":"nowcast"}`))
	if err != nil {
		t.Fatalf("(7) peer ReadDeskCast on live capture-router subbeat failed: %v", err)
	}
	var peerView types.DeskCastView
	if err := json.Unmarshal(peerRaw, &peerView); err != nil || peerView.Nowcast == nil || peerView.Nowcast.Summary != "Baltic cable repair ships dispatched." {
		t.Fatalf("(7) unexpected peer view: %+v (err=%v)", peerView, err)
	}
	peerLabels, _ := egressReadLabels(yaegikernel.ActionReadDeskCast, nil, peerRaw)
	if !peerLabels.Has(types.OwnerPrivateLabel("capture")) || !peerLabels.Has(types.LabelWorldUntrusted) {
		t.Fatalf("(7) peer ReadDeskCast dropped captureReadLabels taint: %v", peerLabels)
	}
	// Non-capture owner_private label (e.g. owner_private:mail) must be refused to peer desks.
	if _, err := rtLive.AssignSubbeatResearch(ctx, ownerLive, compLive, types.ResearchSubbeatAssignment{
		AssignmentID: "asgn-mail-priv", Subbeat: "health", Question: "Private mail check", CaptureIDs: []string{"b1"},
	}); err != nil {
		t.Fatal(err)
	}
	rtLive.taintRun("run-subbeat-asgn-mail-priv", types.NewLabelSet(types.OwnerPrivateLabel("mail"), types.LabelWorldUntrusted))
	commitSubbeatFinalReportForTest(t, rtLive, ownerLive, compLive, "health", "asgn-mail-priv", types.ResearchSubbeatRecommendation{
		AssignmentID: "asgn-mail-priv", Subbeat: "health", Action: types.ResearchSubbeatActionHold, Reason: "Private.",
		ThreeCast: &types.ThreeCast{Nowcast: &types.CastFactor{Summary: "Private mail finding."}},
	})
	if _, err := rtLive.deskEgressRead(ctx, "research", peerExec, yaegikernel.ActionReadDeskCast, json.RawMessage(`{"desk_id":"research:subbeat:health","factor":"nowcast"}`)); err == nil || !strings.Contains(err.Error(), "refused") {
		t.Fatalf("(7) peer ReadDeskCast leaked owner_private:mail subbeat report: err=%v", err)
	}
}
