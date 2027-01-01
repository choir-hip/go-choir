package agentcore

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/yaegikernel"
)

func TestAccountableInbox(t *testing.T) {
	for _, first := range []string{"host", "peer", "capture"} {
		t.Run(first, func(t *testing.T) {
			ctx := context.Background()
			rt, o, c := eventRuntime(t, nil)
			desk, host, peer := deskmanifest.ResearchSubbeatInbox("sports"), deskmanifest.AdmitterInbox(o), deskmanifest.ResearchSubbeatInbox("health")
			profile := deskmanifest.ResearcherName()
			now := time.Now().UTC().Add(-time.Hour)
			if first == "capture" {
				desk, host, profile = deskmanifest.CaptureInbox, deskmanifest.CaptureHostInbox, deskmanifest.Capture
				for i := range 2 {
					if err := rt.AssignCaptureLearning(ctx, o, c, types.CaptureOutcomeMetrics{Samples: 10 + i}, now.Add(time.Duration(i)*time.Minute)); err != nil {
						t.Fatal(err)
					}
				}
			} else {
				if _, err := rt.assignSubbeatResearchWithEvidence(ctx, o, c, subbeatAssignmentForTest(), nil, types.NewLabelSet(types.LabelWorldUntrusted)); err != nil {
					t.Fatal(err)
				}
				cast := unreadCastRecord("peer-question", peer, desk, now)
				cast.Provenance.Labels = []string{types.LabelWorldUntrusted}
				if _, err := commitUnreadCast(t, rt.store, o, c, "peer-cast", nil, cast); err != nil {
					t.Fatal(err)
				}
			}
			wakes := 0
			rt.SetDispatchActor(func(_ context.Context, _, _, to, kind, _, _, _ string) error {
				if to == desk && kind == "inbox_record" {
					wakes++
				}
				return nil
			})
			page, err := rt.loadCellRecords(ctx, o, c, desk, "first")
			if err != nil || len(page.view) != 2 {
				t.Fatal(page.view, err)
			}
			inputs := page.view
			submit := func(run string, i int, page cellRecords) error {
				to := inputs[i].From
				packet := subbeatReportPacket(nil)
				if to == host && first != "capture" {
					packet = subbeatReportPacket(map[string]any{"schema_version": types.ResearchSubbeatRecommendationSchemaV1, "assignment_id": "assign-1", "subbeat": "sports", "action": "new", "title": "Harbor strike ends", "main_point": "The harbor strike ended on Tuesday on terms.", "summary": "Open a new story."})
				}
				if first == "capture" {
					u := types.NormalizeCaptureLearningUpdate(types.CaptureLearningUpdate{
						ThresholdDeltas: []types.CaptureThresholdDelta{{Target: "merge", Threshold: .7}},
						ThreeCast: types.ThreeCast{
							Scale: types.ThreeCastScaleCapture, DeskID: desk,
							RevisionRef: inputs[i].RecordID, CutoffAt: now.Add(time.Duration(i) * time.Minute).Format(time.RFC3339Nano),
							Pastcast: &types.CastFactor{Summary: "Splits"}, Nowcast: &types.CastFactor{Summary: "Clusters"},
							Forecast: []types.ThreeCastForecastClaim{{Claim: "Fewer splits", HorizonHours: 24, Probability: .7, SettlementRule: "Count splits", Falsifier: "More splits"}},
						},
						Metrics: types.CaptureOutcomeMetrics{Samples: 10 + i},
					})
					packet = string(mustCanonicalJSON(map[string]any{"kind": "evidence_update", "summary": "aggregate", "work_disposition": "completed", "capture_learning_update": u}))
				}
				scope := ReductionScope{OwnerID: o, ComputerID: c, FromAgentID: desk, DeskAgentID: desk, FromRole: profile, RunID: run, CellID: "cell-" + run}
				if run == "unrelated" {
					scope.CellID = "cell-first"
				}
				red := rlmCallReduction{mb: rt, ledger: rt.store, scope: scope, records: page, rec: &types.RunRecord{RunID: run, OwnerID: o, ComputerID: c, AgentID: desk, AgentProfile: profile}}
				_, err := red.commitRecordsRoute(ctx, []yaegikernel.StagedIntent{{LocalID: "r", Kind: yaegikernel.IntentReport, ToDesk: to, Packet: packet}}, &ReductionReceipt{})
				return err
			}
			i := 1
			if first == "host" {
				i = 0
			}
			if first == "capture" {
				if err := submit("unread", i, page.capToShown(1)); err == nil {
					t.Fatal("unread measurement accepted")
				}
				if cur, err := rt.store.ReaderCursor(ctx, o, c, desk, desk); err != nil || cur != 0 {
					t.Fatal("rejection moved cursor", cur, err)
				}
			}
			if err := submit("first", i, page); err != nil {
				t.Fatal(err)
			}
			if _, ok := rt.recordsRunAnswered.Load("first"); !ok {
				t.Fatal("initial commit lost the answer")
			}
			same, err := rt.loadCellRecords(ctx, o, c, desk, "first")
			if err != nil || len(same.view) != 1 || same.view[0].RecordID != inputs[1-i].RecordID {
				t.Fatal("same-turn duplicate", same.view, err)
			}
			end := types.RunRecord{RunID: "first", OwnerID: o, ComputerID: c, AgentID: desk, AgentProfile: profile, State: types.RunCompleted, CreatedAt: time.Now().UTC()}
			// Park after the durable answer, before the turn completes.
			parked := end
			parked.State = types.RunPassivated
			parked.Metadata = map[string]any{"passivated_reason": "runtime_restarted"}
			rt.recheckRecordsInbox(ctx, &parked)
			if wakes != 0 {
				t.Errorf("restart dispatched %d premature wakes", wakes)
			}
			rt.recordsRunAnswered.Clear()
			if err := submit("unrelated", i, page); err == nil {
				t.Fatal("another run reused the original cell")
			}
			if _, ok := rt.recordsRunAnswered.Load("unrelated"); ok {
				t.Fatal("another run inherited the answer")
			}
			// Same command and original page, with no volatile answer state.
			if err := submit("first", i, page); err != nil {
				t.Fatal("replaying committed answer", err)
			}
			if _, ok := rt.recordsRunAnswered.Load("first"); !ok {
				t.Fatal("replay lost the answer")
			}
			if rows, err := rt.store.ListInboxRecords(ctx, o, c, inputs[i].From, 0, 0); err != nil || len(rows) != 1 || rows[0].Provenance.RunID != "first" || !rows[0].Final {
				t.Fatal("expected only the original final after replay", rows, err)
			}
			rt.recheckRecordsInbox(ctx, &end)
			next, err := rt.loadCellRecords(ctx, o, c, desk, "second")
			if err != nil || len(next.view) != 1 || next.view[0].RecordID != inputs[1-i].RecordID || len(next.labels) != 1 {
				t.Fatalf("pending=%+v err=%v", next.view, err)
			}
			if !slices.Equal(next.labelsThrough(), page.labels[1-i].set) || !next.labelsThrough().Untrusted() {
				t.Fatal("lost original labels", next.labelsThrough())
			}
			if next.after != 2 || next.cursorAdvance() != nil {
				t.Fatal("pending request moved cursor", next)
			}
			if first != "capture" {
				brief, _, err := rt.researchBriefRecords(ctx, &end, desk)
				if err != nil || len(brief) != 1 || brief[0].RecordID != inputs[1-i].RecordID {
					t.Fatal("brief lost request", brief, err)
				}
			}
			if wakes != 1 {
				t.Fatalf("progress wakes=%d", wakes)
			}
			if ok, err := rt.inboxUnread(ctx, o, c, desk); err != nil || !ok {
				t.Fatal("pending work cannot wake", err)
			}
			if problems, err := rt.store.VerifyInboxHeads(ctx, o, c); err != nil || len(problems) != 0 {
				t.Fatal(problems, err)
			}
			if err := submit("duplicate", i, next); err == nil {
				t.Fatal("duplicate accepted")
			}
			park := end
			park.RunID = "restart"
			park.State = types.RunPassivated
			park.Metadata = map[string]any{"passivated_reason": "runtime_restarted"}
			rt.recheckRecordsInbox(ctx, &park)
			if wakes != 1 {
				t.Fatal("restart park rearmed itself")
			}
			if err := submit("second", 1-i, next); err != nil {
				t.Fatal(err)
			}
			if first == "capture" {
				if err := rt.HandleCaptureHostInbox(ctx, o, c, host); err != nil {
					t.Fatal(err)
				}
				rows, err := rt.store.ListInboxRecords(ctx, o, c, host, 0, 0)
				if err != nil || len(rows) != 2 || rows[0].ParentID != inputs[i].RecordID || rows[1].ParentID != inputs[1-i].RecordID {
					t.Fatal("host outcomes", rows, err)
				}
			}
			end.RunID = "second"
			rt.recheckRecordsInbox(ctx, &end)
			if wakes != 1 {
				t.Fatal("settled turn scheduled a wake")
			}
			if ok, err := rt.inboxUnread(ctx, o, c, desk); err != nil || ok {
				t.Fatal("settled work still wakes", err)
			}
			if problems, err := rt.store.VerifyInboxHeads(ctx, o, c); err != nil || len(problems) != 0 {
				t.Fatal(problems, err)
			}
		})
	}
}

func TestAccountableInboxClosure(t *testing.T) {
	ctx := context.Background()
	rt, o, c := eventRuntime(t, nil)
	desk, host := deskmanifest.CaptureInbox, deskmanifest.CaptureHostInbox
	for i := range 2 {
		if err := rt.AssignCaptureLearning(ctx, o, c, types.CaptureOutcomeMetrics{Samples: 10 + i}, time.Now().UTC()); err != nil {
			t.Fatal(err)
		}
	}
	closure := types.NewRoundClosureRecord(host, desk, 1, types.ClosureReasonInterruptedByRestart, "")
	closure.ComputerID = c
	if _, err := commitUnreadCast(t, rt.store, o, c, "crash", nil, closure); err != nil {
		t.Fatal(err)
	}
	if ok, err := rt.inboxUnread(ctx, o, c, desk); err != nil || ok {
		t.Fatal("closed work wakes", err)
	}
	page, err := rt.loadCellRecords(ctx, o, c, desk, "later")
	if err != nil || len(page.view) != 0 {
		t.Fatal("closed work returned", page.view, err)
	}
}

func TestAccountableInboxNonreply(t *testing.T) {
	for _, state := range []types.RunState{types.RunFailed, types.RunCompleted, types.RunPassivated} {
		t.Run(string(state), func(t *testing.T) {
			ctx := t.Context()
			rt, o, c := eventRuntime(t, nil)
			a := subbeatAssignmentForTest()
			r, err := rt.AssignSubbeatResearch(ctx, o, c, a)
			if err != nil {
				t.Fatal(err)
			}
			peer := deskmanifest.ResearchSubbeatInbox("health")
			if _, err := commitUnreadCast(t, rt.store, o, c, "peer", nil, unreadCastRecord("question", peer, r.Inbox, time.Now())); err != nil {
				t.Fatal(err)
			}
			if state != types.RunFailed {
				advanceSubbeatCursor(t, rt, o, c, r.Inbox, 0, 2, "read")
			}
			wakes := map[string]int{}
			rt.SetDispatchActor(func(_ context.Context, _, _, to, kind, _, _, _ string) error { wakes[to]++; return nil })
			run := types.RunRecord{RunID: "ended", OwnerID: o, ComputerID: c, AgentID: r.Inbox, AgentProfile: deskmanifest.ResearcherName(), State: state, CreatedAt: time.Now()}
			rt.recheckRecordsInbox(ctx, &run)
			for _, caster := range []string{r.RequesterInbox, peer} {
				rows, err := rt.store.ListInboxRecords(ctx, o, c, caster, 0, 0)
				if err != nil || len(rows) != 1 || !rows[0].Final || rows[0].EmitterKind != types.CommitmentEmitterSystem || rows[0].Report == nil || rows[0].Report.StopReason != "run_"+string(state) || wakes[caster] != 1 {
					t.Fatalf("caster %s rows=%v wakes=%v err=%v", caster, rows, wakes, err)
				}
			}
			if wakes[r.Inbox] != 0 {
				t.Fatal("self wake")
			}
			a.AssignmentID = "next"
			if next, err := rt.AssignSubbeatResearch(ctx, o, c, a); err != nil || next.Round != 2 {
				t.Fatal(next, err)
			}
		})
	}
}

func TestAccountableInboxPeerWait(t *testing.T) {
	ctx := t.Context()
	rt, o, c := eventRuntime(t, nil)
	r, err := rt.AssignSubbeatResearch(ctx, o, c, subbeatAssignmentForTest())
	if err != nil {
		t.Fatal(err)
	}
	peer := deskmanifest.ResearchSubbeatInbox("health")
	q := unreadCastRecord("question", r.Inbox, peer, time.Now())
	q.ParentID = r.RecordID
	if _, err := commitUnreadCast(t, rt.store, o, c, "ask", nil, q); err != nil {
		t.Fatal(err)
	}
	wakes := 0
	rt.SetDispatchActor(func(_ context.Context, _, _, to, kind, _, _, _ string) error {
		if to == r.Inbox && kind == "inbox_record" {
			wakes++
		}
		return nil
	})
	run := types.RunRecord{RunID: "wait", OwnerID: o, ComputerID: c, AgentID: r.Inbox, AgentProfile: deskmanifest.ResearcherName(), State: types.RunCompleted, CreatedAt: time.Now()}
	rt.recheckRecordsInbox(ctx, &run)
	check := func(n int) {
		t.Helper()
		if heads, err := rt.store.OpenRoundsAddressedTo(ctx, o, c, r.Inbox); err != nil || len(heads) != n {
			t.Fatalf("expected %d rounds, got %v %v", n, heads, err)
		}
	}
	check(1)
	answer := types.NewRoundClosureRecord(r.Inbox, peer, 1, "run_failed", time.Now().UTC().Format(time.RFC3339Nano))
	if _, err := commitUnreadCast(t, rt.store, o, c, "peer-end", nil, answer); err != nil {
		t.Fatal(err)
	}
	rt.recheckRecordsInbox(ctx, &run)
	check(1)
	if wakes != 1 {
		t.Fatalf("late peer closure caused %d wakes", wakes)
	}
	run.CreatedAt = time.Now()
	run.RunID = "after-peer"
	rt.recheckRecordsInbox(ctx, &run)
	check(0)
}

func TestAccountableInboxLegacyClosedCast(t *testing.T) {
	rt, o, c := eventRuntime(t, nil)
	desk, peer := deskmanifest.ResearchSubbeatInbox("sports"), deskmanifest.ResearchSubbeatInbox("health")
	at := time.Now().Add(-time.Minute)
	closed := finalReportRecord("closed", desk, peer, at.Add(time.Second))
	closed.ParentID = "stranded"
	if _, err := commitUnreadCast(t, rt.store, o, c, "legacy", nil,
		unreadCastRecord("stranded", peer, desk, at), closed); err != nil {
		t.Fatal(err)
	}
	var wakes []string
	rt.SetDispatchActor(func(_ context.Context, _, _, to, kind, _, _, _ string) error {
		if kind == "inbox_record" {
			wakes = append(wakes, to)
		}
		return nil
	})
	for _, id := range []string{"answered", "unanswered", "again"} {
		rt.recordsRunStart.Store(id, int64(0))
		if id == "answered" {
			rt.recordsRunAnswered.Store(id, true)
		}
		rt.closeRoundsOfEndedRun(t.Context(), &types.RunRecord{RunID: id, OwnerID: o, ComputerID: c, AgentID: desk,
			AgentProfile: deskmanifest.ResearcherName(), State: types.RunCompleted, CreatedAt: time.Now()})
		if id == "answered" && len(wakes) != 0 {
			t.Fatal("answered run sent legacy notice")
		}
	}
	rows, err := rt.store.ListInboxRecords(t.Context(), o, c, peer, 0, 0)
	if err != nil || !slices.Equal(wakes, []string{peer}) || len(rows) != 2 || rows[1].Report == nil || rows[1].Report.StopReason != types.ClosureReasonCastAfterRoundClosed {
		t.Fatalf("legacy notices %v wakes %v err %v", rows, wakes, err)
	}
}

func TestAccountableInboxRestart(t *testing.T) {
	for _, planned := range []bool{false, true} {
		name := "crash"
		if planned {
			name = "planned"
		}
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			rt, o, c := eventRuntime(t, nil)
			t.Setenv("CHOIR_OWNER_ID", o)
			r, err := rt.AssignSubbeatResearch(ctx, o, c, subbeatAssignmentForTest())
			if err != nil {
				t.Fatal(err)
			}
			now := time.Now().UTC()
			for i := range 2 {
				if err := rt.AssignCaptureLearning(ctx, o, c, types.CaptureOutcomeMetrics{Samples: 10 + i}, now.Add(time.Duration(i)*time.Minute)); err != nil {
					t.Fatal(err)
				}
			}
			if !planned {
				// Remove the index from one real head to model a pre-N1a guest.
				res, err := rt.store.DB().ExecContext(ctx, `UPDATE og_bodies SET body=CAST(json_remove(CAST(body AS TEXT),'$.pending_casts') AS BLOB)
					WHERE obj_id IN (SELECT obj_id FROM og_objects WHERE object_kind='choir.conversation_head'
					AND json_extract(metadata,'$.conversation_id')=?)`, types.InboxConversationID(r.RequesterInbox, r.Inbox))
				if err != nil {
					t.Fatal(err)
				}
				if n, err := res.RowsAffected(); err != nil || n != 1 {
					t.Fatal(n, err)
				}
				heads, err := rt.store.OpenConversationHeads(ctx, o, c)
				if err != nil || len(heads) != 2 {
					t.Fatal(heads, err)
				}
				for _, h := range heads {
					if (h.RecipientInbox == r.Inbox) != (h.PendingCasts == nil) {
						t.Fatal("expected mixed heads", heads)
					}
				}
				rt.closeOpenObligationsAtBoot(ctx)
				if heads, err := rt.store.OpenConversationHeads(ctx, o, c); err != nil || len(heads) != 0 {
					t.Fatal(heads, err)
				}
				for _, host := range []string{r.RequesterInbox, deskmanifest.CaptureHostInbox} {
					rows, err := rt.store.ListInboxRecords(ctx, o, c, host, 0, 0)
					if err != nil || len(rows) != 1 || !rows[0].Final || rows[0].Report == nil || rows[0].Report.StopReason != types.ClosureReasonInterruptedByRestart {
						t.Fatal(rows, err)
					}
				}
				return
			}
			desks := map[string]string{r.Inbox: deskmanifest.ResearcherName(), deskmanifest.CaptureInbox: deskmanifest.Capture}
			for desk, profile := range desks {
				run := types.RunRecord{RunID: "resume-" + desk, OwnerID: o, ComputerID: c, AgentID: desk, AgentProfile: profile, AgentRole: profile, State: types.RunRunning, CreatedAt: now.Add(-time.Hour), UpdatedAt: now.Add(-time.Hour), Prompt: "resume"}
				if err := rt.store.CreateRun(ctx, run); err != nil {
					t.Fatal(err)
				}
			}
			if err := WritePlannedRestartMarker(rt.cfg.StorePath, PlannedRestart{Reason: "platform_update", Target: "test", RequestedAt: now}); err != nil {
				t.Fatal(err)
			}
			marker, ok := ConsumePlannedRestartMarker(rt.cfg.StorePath, time.Now())
			if !ok {
				t.Fatal("missing marker")
			}
			WithBootRestart(marker, ok)(rt)
			rt.passivateInterruptedActivations(ctx)
			if _, ok := ConsumePlannedRestartMarker(rt.cfg.StorePath, time.Now()); ok {
				t.Fatal("marker consumed twice")
			}
			for desk := range desks {
				run, err := rt.store.GetRun(ctx, "resume-"+desk)
				if err != nil || run.State != types.RunPassivated || metadataStringValue(run.Metadata, "passivated_reason") != "runtime_restarted" {
					t.Fatal(run, err)
				}
				run.State = types.RunRunning
				run.UpdatedAt = time.Now().UTC()
				run.Metadata["actor_reactivated_from_passivated"] = true
				if err := rt.ReactivateRunCanonical(ctx, &run, types.RunRunning, map[string]any{"actor_reactivated_from_passivated": true}); err != nil {
					t.Fatal(err)
				}
				got, err := rt.store.GetRun(ctx, run.RunID)
				if err != nil || got.State != types.RunRunning {
					t.Fatal(got, err)
				}
				want := 1
				if desk == deskmanifest.CaptureInbox {
					want = 2
				}
				heads, err := rt.store.OpenRoundsAddressedTo(ctx, o, c, desk)
				if err != nil || len(heads) != 1 || len(heads[0].PendingCasts) != want {
					t.Fatal(heads, err)
				}
				page, err := rt.loadCellRecords(ctx, o, c, desk, run.RunID)
				if err != nil || len(page.view) != want {
					t.Fatal(page.view, err)
				}
			}
		})
	}
}

func TestSubbeatReplayPreservesSiblingPendingCastInSameBatch(t *testing.T) {
	ctx := context.Background()
	rt, o, c := eventRuntime(t, nil)
	rt.SetDispatchActor(func(context.Context, string, string, string, string, string, string, string) error { return nil })
	desk, host := deskmanifest.ResearchSubbeatInbox("sports"), deskmanifest.AdmitterInbox(o)
	profile := deskmanifest.ResearcherName()
	a1 := subbeatAssignmentForTest()
	a2 := subbeatAssignmentForTest()
	a2.AssignmentID = "assign-2"
	a2.Question = "Verify stadium roof repairs"
	if _, err := rt.assignSubbeatResearchWithEvidence(ctx, o, c, a1, nil, types.NewLabelSet(types.LabelWorldUntrusted)); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.assignSubbeatResearchWithEvidence(ctx, o, c, a2, nil, types.NewLabelSet(types.LabelWorldUntrusted)); err != nil {
		t.Fatal(err)
	}
	page, err := rt.loadCellRecords(ctx, o, c, desk, "r-batch")
	if err != nil || len(page.view) != 2 {
		t.Fatalf("page=%+v err=%v", page.view, err)
	}
	pkt := func(id, title string) string {
		return subbeatReportPacket(map[string]any{
			"schema_version": types.ResearchSubbeatRecommendationSchemaV1,
			"assignment_id":  id,
			"subbeat":        "sports",
			"action":         "new",
			"title":          title,
			"main_point":     title + " confirmed by independent reports.",
			"summary":        "Recommend opening a story for " + id,
		})
	}
	scope := ReductionScope{OwnerID: o, ComputerID: c, FromAgentID: desk, DeskAgentID: desk, FromRole: profile, RunID: "r-batch", CellID: "cell-batch"}
	runRec := &types.RunRecord{RunID: "r-batch", OwnerID: o, ComputerID: c, AgentID: desk, AgentProfile: profile}
	interim := subbeatReportPacket(nil)
	// Strip work_disposition completed so r2 is an interim report (non-final).
	interim = `{"kind":"evidence_update","summary":"still checking stadium roof","claims":[{"text":"Preliminary check","source_ids":["s1"]}],"sources":[{"source_id":"s1","kind":"web_capture","target":{"capture_id":"cap-1"}}]}`
	intents := []yaegikernel.StagedIntent{
		{LocalID: "r1", Kind: yaegikernel.IntentReport, ToDesk: host, Packet: pkt("assign-1", "Harbor strike ends")},
		{LocalID: "r2", Kind: yaegikernel.IntentReport, ToDesk: host, Packet: interim},
	}
	// Initial commit settles a1 while a2 remains pending and emits interim r2.
	red1 := rlmCallReduction{mb: rt, ledger: rt.store, scope: scope, records: page, rec: runRec}
	if _, err := red1.commitRecordsRoute(ctx, intents, &ReductionReceipt{}); err != nil {
		t.Fatalf("initial commit [a1 final, interim]: %v", err)
	}
	// Replay the exact same staged batch with volatile state cleared:
	// recovering a1's prior binding must preserve sibling a2 in PendingCasts so
	// head.Open stays true for r2 in the same batch.
	rt.recordsRunAnswered.Clear()
	red2 := rlmCallReduction{mb: rt, ledger: rt.store, scope: scope, records: page, rec: runRec}
	if _, err := red2.commitRecordsRoute(ctx, intents, &ReductionReceipt{}); err != nil {
		t.Fatalf("replay [a1 final, interim] with sibling a2 pending failed: %v", err)
	}
	conv := types.InboxConversationID(host, desk)
	st, err := rt.store.ConversationState(ctx, o, c, conv)
	a2ID := types.SubbeatResearchAssignmentRecordID("sports", "assign-2")
	if err != nil || !st.Open || len(st.PendingCasts) != 1 || st.PendingCasts[a2ID] == 0 {
		t.Fatalf("expected only a2 pending after replay, got open=%v pending=%v err=%v", st.Open, st.PendingCasts, err)
	}
}

func TestAdmitResearchReportMissingStoryIsPermanent(t *testing.T) {
	err := storyTargetError(store.ErrNotFound)
	if !errors.Is(err, errSubbeatInvalidStoryTarget) || !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("storyTargetError(ErrNotFound) = %v, want both errSubbeatInvalidStoryTarget and store.ErrNotFound", err)
	}
	ctx := context.Background()
	rt, o, c := eventRuntime(t, nil)
	rt.SetDispatchActor(func(context.Context, string, string, string, string, string, string, string) error { return nil })
	desk, host := deskmanifest.ResearchSubbeatInbox("sports"), deskmanifest.AdmitterInbox(o)
	if _, err := rt.AssignSubbeatResearch(ctx, o, c, subbeatAssignmentForTest()); err != nil {
		t.Fatal(err)
	}
	rec := types.ResearchSubbeatRecommendation{
		SchemaVersion: types.ResearchSubbeatRecommendationSchemaV1,
		AssignmentID:  "assign-1",
		Subbeat:       "sports",
		Action:        types.ResearchSubbeatActionExisting,
		StoryID:       "doc-deleted-before-admission",
		Summary:       "Update deleted story",
	}
	repReq := types.CommitInboxRecordsRequest{
		OwnerID: o, ComputerID: c, CommandID: "subbeat-missing-story-reply",
		Cursor: &types.InboxCursorAdvance{ReaderAgentID: desk, Inbox: desk, ExpectedSeq: 0, Seq: 1},
		Records: []types.CommitmentRecord{{
			SchemaID: types.CommitmentRecordSchemaV1,
			RecordID: "rep-missing-story", ParentID: types.SubbeatResearchAssignmentRecordID("sports", "assign-1"),
			Kind: types.CommitmentKindReport, Discrepancy: types.DiscrepancyUnresolved,
			Report: &types.CommitmentReport{
				Summary: rec.Summary, StopReason: "completed", Recommendation: &rec,
				Claims:  []types.ReportClaim{{Text: "Claim", Sources: []string{"s1"}}},
				Sources: []types.CoagentPacketSource{{SourceID: "s1", Kind: "web_capture", Target: types.CoagentPacketSourceTarget{CaptureID: "cap-1"}}},
			},
			Provenance:  types.CommitmentProvenance{AgentID: desk, Desk: desk, Origin: types.OriginDeskRun},
			EmitterKind: types.CommitmentEmitterAgent, ComputerID: c,
			Inbox: host, SenderInbox: desk, Addressee: host, Final: true,
		}},
	}
	var dErr error
	if repReq.CommandDigest, dErr = store.ComputeCommitInboxRecordsDigest(repReq); dErr != nil {
		t.Fatal(dErr)
	}
	if _, err := rt.store.CommitInboxRecords(ctx, repReq); err != nil {
		t.Fatal(err)
	}
	// Missing target story must fail closed permanently (nil), never defer forever.
	if err := rt.AdmitResearchReport(ctx, o, c, "rep-missing-story"); err != nil {
		t.Fatalf("AdmitResearchReport(missing story) = %v, want nil (permanent refusal)", err)
	}
}

func TestCloseLegacyResearchHostRoundsAtBootLeavesLiveRoundsOpen(t *testing.T) {
	ctx := context.Background()
	rt, o, c := eventRuntime(t, nil)
	rt.selfdevRouteOwnerID = o
	rt.SetDispatchActor(func(context.Context, string, string, string, string, string, string, string) error { return nil })
	desk := deskmanifest.ResearchSubbeatInbox("sports")
	legacy := deskmanifest.ResearchSubbeatHostInbox("sports")
	host := deskmanifest.AdmitterInbox(o)
	// Seed one live management assignment and one retired pre-cutover research-host assignment.
	if _, err := rt.AssignSubbeatResearch(ctx, o, c, subbeatAssignmentForTest()); err != nil {
		t.Fatal(err)
	}
	legacyAssign := types.ResearchSubbeatAssignment{
		SchemaVersion: types.ResearchSubbeatAssignmentSchemaV1,
		AssignmentID:  "assign-legacy-open",
		Subbeat:       "sports",
		Question:      "Pre-cutover open assignment",
		CaptureIDs:    []string{"cap-legacy"},
	}
	raw, _ := json.Marshal(legacyAssign)
	req := types.CommitInboxRecordsRequest{
		OwnerID: o, ComputerID: c, CommandID: "legacy-open-cast",
		Records: []types.CommitmentRecord{{
			SchemaID: types.CommitmentRecordSchemaV1,
			RecordID: types.SubbeatResearchAssignmentRecordID("sports", legacyAssign.AssignmentID),
			Kind:     types.CommitmentKindDirective, Discrepancy: types.DiscrepancyUnresolved,
			Directive:   &types.CommitmentDirective{Subtype: types.CommitmentDirectiveCast, Objective: legacyAssign.Question, Body: string(raw)},
			Cast:        &types.CommitmentCast{Captures: legacyAssign.CaptureIDs, ResearchSubbeat: &legacyAssign},
			Prediction:  types.CommitmentPrediction{Hypothesis: legacyAssign.Question},
			WeightZero:  types.ResearchSubbeatWeightZero,
			Provenance:  types.CommitmentProvenance{AgentID: legacyResearchSubbeatHostAgentID, Origin: types.OriginSystem},
			EmitterKind: types.CommitmentEmitterAgent, ComputerID: c,
			Inbox: desk, SenderInbox: legacy, Addressee: desk,
		}},
	}
	var err error
	if req.CommandDigest, err = store.ComputeCommitInboxRecordsDigest(req); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.store.CommitInboxRecords(ctx, req); err != nil {
		t.Fatal(err)
	}
	rt.closeLegacyResearchHostRoundsAtBoot(ctx)
	legacyHead, err := rt.store.ConversationState(ctx, o, c, types.InboxConversationID(legacy, desk))
	if err != nil || legacyHead.Open {
		t.Fatalf("legacy head after boot closure = open:%v err:%v, want closed", legacyHead.Open, err)
	}
	liveHead, err := rt.store.ConversationState(ctx, o, c, types.InboxConversationID(host, desk))
	if err != nil || !liveHead.Open {
		t.Fatalf("live management head after legacy closure = open:%v err:%v, want still open", liveHead.Open, err)
	}
}
