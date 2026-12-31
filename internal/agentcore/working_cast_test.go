package agentcore

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/texturedoc"
	"github.com/yusefmosiah/go-choir/internal/toolregistry"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
	"github.com/yusefmosiah/go-choir/internal/yaegikernel"
)

// Stage a new round through the record builder and real ledger. Bypass the
// preflight when exercising host rejection of a stale replay.
func stageNewsRound(t *testing.T, rt *Runtime, o, c, desk, key, field string, body any) string {
	t.Helper()
	ctx := context.Background()
	id := desk + "-" + key
	commit := func(r types.CommitmentRecord) {
		if err := rt.commitNews(ctx, types.CommitInboxRecordsRequest{OwnerID: o, ComputerID: c, CommandID: "test-" + r.RecordID, Records: []types.CommitmentRecord{r}}); err != nil {
			t.Fatal(err)
		}
	}
	_, slug, _ := strings.Cut(desk, ":")
	commit(newsAssignment(c, desk, id, map[string]string{"beat_slug": slug}, nil))
	raw := mustCanonicalJSON(map[string]any{"schema_version": types.CoagentSourcePacketSchemaV1, "kind": "evidence_update", "summary": "Update", "work_disposition": "completed", field: body})
	role, _, _ := strings.Cut(desk, ":")
	scope := ReductionScope{FromRole: role, OwnerID: o, ComputerID: c, DeskAgentID: desk, FromAgentID: desk, RunID: id, CellID: id}
	in := yaegikernel.StagedIntent{Kind: yaegikernel.IntentReport, ToDesk: newsHost(desk), LocalID: "report", Packet: string(raw)}
	page, err := rt.loadCellRecords(ctx, o, c, desk, id)
	if err != nil {
		t.Fatal(err)
	}
	rec, err := inboxRecordForIntent(scope, in, newsHost(desk), true)
	if err != nil {
		t.Fatal(err)
	}
	red := rlmCallReduction{mb: rt, ledger: rt.store, records: page, scope: scope, rec: &types.RunRecord{OwnerID: o, ComputerID: c, RunID: id, AgentID: desk, AgentProfile: role}}
	err = red.commitTray(ctx, []yaegikernel.StagedIntent{in}, 0)
	if key == "stale" {
		if err == nil || !strings.Contains(err.Error(), "stale prior_belief_ref") {
			t.Fatal("stale preflight", err)
		}
		err = rt.commitNews(ctx, types.CommitInboxRecordsRequest{OwnerID: o, ComputerID: c, CommandID: "test-" + rec.RecordID, Records: []types.CommitmentRecord{rec}, Cursor: page.cursorAdvance()})
	}
	if err != nil {
		t.Fatal(err)
	}
	return rec.RecordID
}

func checkWorkingHistory(t *testing.T, rt *Runtime, pub *newsroomPublisher, o, c, desk, a string, tc types.ThreeCast, field string, successor any) {
	t.Helper()
	ctx := context.Background()
	role, _, _ := strings.Cut(desk, ":")
	read := func(agent, profile, ref, want string) {
		t.Helper()
		cold := &Runtime{store: rt.store}
		raw, err := cold.readDeskCastEgress(ctx, profile, toolregistry.ExecutionContext{OwnerID: o, ComputerID: c, AgentID: agent}, mustCanonicalJSON(map[string]string{"desk_id": desk, "factor": "forecast", "revision_ref": ref}))
		if want == "" {
			if err == nil {
				t.Fatalf("unexpected read %s", raw)
			}
			return
		}
		var v types.DeskCastView
		if err != nil || json.Unmarshal(raw, &v) != nil || v.RevisionRef != want || v.DeskID != desk || string(v.Scale) != role || v.CutoffAt == "" {
			t.Fatalf("want %q got %s %v", want, raw, err)
		}
		if v.Forecast[0].ClaimID == "private-B" && (agent != desk || v.Forecast[0].SettlementRule != "register B" || v.EvidenceRefs[0] != "basis-B") {
			t.Fatal(v)
		}
	}
	apply := func() {
		t.Helper()
		if err := rt.HandleNewsroomHostInbox(ctx, o, c, newsHost(desk)); err != nil {
			t.Fatal(err)
		}
	}
	tc.Forecast = []types.ThreeCastForecastClaim{{ClaimID: "private-B", Claim: "new outlook", Probability: .61, HorizonHours: 12, Falsifier: "storm", SettlementRule: "register B"}}
	tc.EvidenceRefs = []string{"basis-B"}
	w := types.WorkingCast{SchemaVersion: types.WorkingCastSchemaV1, PriorBeliefRef: a, ThreeCast: tc}
	n := len(pub.editions)
	_, slug, _ := strings.Cut(desk, ":")
	currentRevision := func() string {
		doc, err := rt.store.GetTextureDocumentOG(newsKernelReader(ctx), o, BeatIndexDocPrefix+slug)
		if err != nil && a != "" {
			t.Fatal(err)
		}
		return doc.CurrentRevisionID
	}
	before := currentRevision()
	b := stageNewsRound(t, rt, o, c, desk, "B", "working_cast", w)
	read(desk, role, b, "")
	read(desk, role, "", a)
	frontHead, err := rt.store.InboxHead(ctx, o, c, "front:front")
	if err != nil {
		t.Fatal(err)
	}
	apply()
	apply()
	read(desk, role, "", b)
	if currentRevision() != before {
		t.Fatal("working cast changed local revision")
	}
	if _, found, err := rt.store.WorldMachine(o, c).GetEvent(wmKernelContext(ctx), "news:"+b+":0"); err != nil || found {
		t.Fatal("working cast projected a public claim", err)
	}
	if a != "" {
		// Use a newly spawned worker with no REPL variables from the original desk.
		run, err := rt.latestActiveRunByAgent(ctx, o, desk)
		if err != nil {
			t.Fatal(err)
		}
		exec := toolregistry.WithExecutionContext(withDeskReader(ctx, role), toolregistry.ExecutionContext{OwnerID: o, ComputerID: c, AgentID: desk, ChannelID: run.ChannelID, RunID: run.RunID, RunRecord: &run, Profile: role, Role: role})
		workers := newDeskSessionWorkers()
		defer workers.closeAll()
		tool := newDeskGoEvalTool(rt, workers, role)
		src := fmt.Sprintf("import \"choir\"\nv, err := choir.ReadDeskCast(%q, \"forecast\")\nfmt.Println(v.String(),err)", desk)
		out, err := tool.Func(exec, mustCanonicalJSON(map[string]any{"timeout_ms": 15000, "source": src}))
		if err != nil || !strings.Contains(out, "private-B") || !strings.Contains(out, b) {
			t.Fatalf("cold worker %s %v %s", desk, err, out)
		}
	}
	read("beat:world", "beat", "", a)
	read("beat:world", "beat", b, "")
	read(desk, "research", b, "")
	bad := stageNewsRound(t, rt, o, c, desk, "stale", "working_cast", w)
	apply()
	read(desk, role, bad, "")
	read(desk, role, "", b)
	if rejected, err := rt.isNewsRejected(newsKernelReader(ctx), o, c, bad); err != nil || !rejected {
		t.Fatal("missing rejection", err)
	}
	if desk == "front:front" {
		frontHead++
	} // synthetic stale round assignment
	if head, err := rt.store.InboxHead(ctx, o, c, "front:front"); err != nil || head != frontHead || len(pub.editions) != n {
		t.Fatal("working cast changed publication or forwarded work", head, err)
	}
	if successor == nil {
		return
	}
	id := stageNewsRound(t, rt, o, c, desk, "C", field, successor)
	apply()
	read(desk, role, "", id)
	read(desk, role, b, b)
	read("beat:world", "beat", "", id)
	if len(pub.editions) != n+1 || strings.Contains(string(mustCanonicalJSON(pub.editions[n])), "private-B") {
		t.Fatal("publication C", pub.editions)
	}
}

func TestWorkingCastBeforeEdition(t *testing.T) {
	rt, _ := testRuntime(t)
	pub := &newsroomPublisher{}
	rt.SetStoryPublisher(pub)
	for _, desk := range []string{"front:front", "beat:technology"} {
		checkWorkingHistory(t, rt, pub, "first", rt.cfg.ComputerID, desk, "", types.ThreeCast{SchemaVersion: types.ThreeCastSchemaV1, Pastcast: &types.CastFactor{Summary: "past"}, Nowcast: &types.CastFactor{Summary: "now"}}, "", nil)
	}
}

func TestWorkingCastAuthority(t *testing.T) {
	desk := "beat:technology"
	scope := ReductionScope{FromRole: "beat", DeskAgentID: desk, FromAgentID: desk, CellID: "cell"}
	var packet types.SourcePacket
	if err := json.Unmarshal([]byte(yaegikernel.DecisionPacketExample("working_cast")), &packet); err != nil {
		t.Fatal(err)
	}
	packet.SchemaVersion = types.CoagentSourcePacketSchemaV1
	in := yaegikernel.StagedIntent{Kind: yaegikernel.IntentReport, Packet: string(mustCanonicalJSON(packet))}
	for _, bad := range []struct {
		agent, role, to string
		open            bool
	}{
		{desk, "beat", "beat-host:world", true},
		{desk, "research", newsHost(desk), true},
		{desk, "beat", newsHost(desk), false},
		{"capture:capture", "capture", "capture-host:capture", true},
		{"research:subbeat:trade", "research", "research-host:subbeat:trade", true},
	} {
		s := scope
		s.DeskAgentID, s.FromAgentID, s.FromRole = bad.agent, bad.agent, bad.role
		if _, err := inboxRecordForIntent(s, in, bad.to, bad.open); err == nil {
			t.Fatal("accepted", bad)
		}
	}
	rec, err := inboxRecordForIntent(scope, in, newsHost(desk), true)
	if err != nil || !workingNewsReply(rec, desk) {
		t.Fatal("editor refused", err)
	}
	if newsSelfBeliefs.includes(rec, desk) {
		t.Fatal("unsequenced working report")
	}
	rec.Provenance.Labels = []string{types.OwnerPrivateLabel("mail")}
	if workingNewsReply(rec, desk) {
		t.Fatal("private provenance")
	}
	rec.Provenance.Labels = nil
	rec.Report.BeatDecision = &types.BeatDecision{}
	if workingNewsReply(rec, desk) || newsReply(rec, desk) {
		t.Fatal("mixed report")
	}
}

// Fail if a warm or replacement worker loses the ordered pins, if changing
// only the nowcast changes those pins, or if a later edit leaves stale pins.
func TestWorkingCastTwentyPins(t *testing.T) {
	ctx := context.Background()
	rt, s := testRuntime(t)
	o, c := "twenty", rt.cfg.ComputerID
	pub := &newsroomPublisher{}
	rt.SetStoryPublisher(pub)
	rt.SetDispatchActor(func(context.Context, string, string, string, string, string, string, string) error { return nil })
	const beat, front = "beat:technology", "front:front"
	if _, err := rt.RegisterNewsroomBeat(ctx, o, c, worldmachine.NewsroomBeatSpec{Slug: "technology", Label: "Technology", BeatOrigin: worldmachine.BeatOriginOwnerSeed}, time.Now()); err != nil {
		t.Fatal(err)
	}
	var pins []types.NewsroomEntry
	for i := 1; i <= 21; i++ {
		id := fmt.Sprintf("technology-%d", i)
		doc := seedStory(t, s, o, c, id, id, "Report "+id, nil)
		if _, err := rt.RegisterNewsroomStory(ctx, o, c, doc, "technology", id, time.Now()); err != nil {
			t.Fatal(err)
		}
		if err := rt.assignPublication(ctx, pub, StoryVersion{o, c, doc, "rev-" + doc, 1}); err != nil {
			t.Fatal(err)
		}
		pins = append(pins, types.NewsroomEntry{PublicationID: types.StoryPublicationID(o, doc), RevisionID: "rev-" + doc, VersionNumber: 1, Rank: i, Prominence: .5, BeatSlug: "technology"})
	}
	var packet types.SourcePacket
	if err := json.Unmarshal([]byte(yaegikernel.DecisionPacketExample("working_cast")), &packet); err != nil {
		t.Fatal(err)
	}
	tc := packet.WorkingCast.ThreeCast
	apply := func(desk, key, field string, body any) string {
		t.Helper()
		ref := stageNewsRound(t, rt, o, c, desk, key, field, body)
		if err := rt.HandleNewsroomHostInbox(ctx, o, c, newsHost(desk)); err != nil {
			t.Fatal(err)
		}
		return ref
	}
	publish := func(key, prior string) (string, string) {
		t.Helper()
		b := types.BeatDecision{SchemaVersion: types.BeatDecisionSchemaV1, BeatSlug: "technology", OrderedEntries: pins[:20], ThreeCast: tc}
		for _, e := range b.OrderedEntries {
			b.Nominations = append(b.Nominations, types.BeatNomination{PublicationID: e.PublicationID, Significance: "trade", Uncertainty: "weather", Falsifier: "storm", Predictions: tc.Forecast})
		}
		br := apply(beat, key, "beat_decision", b)
		f := types.FrontDecision{SchemaVersion: types.FrontDecisionSchemaV1, EditionID: key, PredecessorEditionID: prior, NominationRefs: []string{br}, Entries: pins[:20], ThreeCast: tc, Forecasts: tc.Forecast}
		return br, apply(front, key, "front_decision", f)
	}
	ba, fa := publish("edition-a", "")
	deskTestWorkerBin(t)
	workers := newDeskSessionWorkers()
	defer func() { workers.closeAll() }()
	root := t.TempDir()
	check := func(desk, step, ref string, warm bool) {
		t.Helper()
		role, slug, _ := strings.Cut(desk, ":")
		did, err := BeatIndexDocID(slug)
		if err != nil {
			t.Fatal(err)
		}
		doc, err := s.GetTextureDocumentOG(newsKernelReader(ctx), o, did)
		if err != nil {
			t.Fatal(err)
		}
		rev, err := s.GetTextureRevisionOG(newsKernelReader(ctx), o, doc.CurrentRevisionID)
		if err != nil {
			t.Fatal(err)
		}
		var es []texturedoc.SourceEntity
		if err := json.Unmarshal(rev.SourceEntities, &es); err != nil || len(es) != 20 {
			t.Fatal(desk, step, len(es), err)
		}
		for i, e := range es {
			if e.Target.ID != pins[i].PublicationID {
				t.Fatal(desk, step, i)
			}
		}
		run := desk + "-" + step
		rec := &types.RunRecord{RunID: run, AgentID: desk, OwnerID: o, ComputerID: c, AgentProfile: role, AgentRole: role}
		ec := toolregistry.WithExecutionContext(withDeskReader(ctx, role), toolregistry.ExecutionContext{RunID: run, AgentID: desk, OwnerID: o, ComputerID: c, Profile: role, Role: role, WorkingDir: root, RunRecord: rec})
		src := "marker := 42; "
		if warm {
			src = ""
		}
		src += fmt.Sprintf("print(marker); print(choir.ReadDoc().RevisionID); print(choir.ReadDoc().SourceEntities == %q)", string(rev.SourceEntities))
		if ref != "" {
			src += fmt.Sprintf("\nv, err := choir.ReadDeskCast(%q, \"nowcast\")\nprint(v.String())", desk)
		}
		out := evalDeskCell(t, newDeskGoEvalTool(rt, workers, role), ec, src)
		if out.Error != "" || !strings.Contains(out.Stdout, "42"+doc.CurrentRevisionID+"true") || (ref != "" && (!strings.Contains(out.Stdout, ref) || !strings.Contains(out.Stdout, "contrary evidence"))) {
			t.Fatalf("%s %s failed worker read %s %.250s", desk, step, out.Error, out.Stdout)
		}
	}
	refs := map[string]string{}
	for desk, prior := range map[string]string{beat: ba, front: fa} {
		check(desk, "initial", "", false)
		w := *packet.WorkingCast
		w.PriorBeliefRef = prior
		w.ThreeCast.Nowcast = &types.CastFactor{Summary: "contrary evidence"}
		ref := apply(desk, "belief-b", "working_cast", w)
		refs[desk] = ref
		check(desk, "updated", ref, true)
		cold := &Runtime{store: s}
		got, err := cold.appliedNewsHistory(newsKernelReader(ctx), o, c, desk, "", newsSelfBeliefs)
		if err != nil || got == nil || got.RecordID != ref {
			t.Fatal(desk, err)
		}
	}
	if len(pub.editions) != 2 {
		t.Fatal("working update exported")
	}
	workers.closeAll()
	workers = newDeskSessionWorkers()
	for desk, ref := range refs {
		check(desk, "replacement", ref, false)
	}
	pins[9] = pins[20]
	pins[9].Rank = 10
	publish("edition-c", "edition-a")
	for desk := range refs {
		check(desk, "edited", "", true)
	}
	if len(pub.editions) != 4 {
		t.Fatal("missing editions")
	}
	for i := range 2 {
		a, next := pub.editions[i].Edition, pub.editions[i+2].Edition
		if next.PredecessorEditionID != a.EditionID || len(a.Entries) != 20 || len(next.Entries) != 20 {
			t.Fatal("edition continuity")
		}
		for j, e := range next.Entries {
			if e.RevisionID != pins[j].RevisionID || (a.Entries[j] == e) != (j != 9) {
				t.Fatal("pin mismatch", i, j)
			}
		}
	}
}

func TestWorkingCastAssignmentReplay(t *testing.T) {
	const old = "Reconcile the published revisions and return a pinned newsroom decision."
	for _, d := range []string{"front:front", "beat:technology", "capture:capture"} {
		r := newsAssignment("paper", d, "same-id", nil, nil)
		if r.Directive.Objective != old || r.Prediction.Hypothesis != old {
			t.Fatalf("changed durable assignment for %s", d)
		}
	}
}
