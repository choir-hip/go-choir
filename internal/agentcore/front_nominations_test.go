package agentcore

// Failure list in docs/problems/front-nomination-retrieval-2026-12-31.md.
import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/toolregistry"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/yaegikernel"
)

func TestFrontNominationsPrompt(t *testing.T) {
	if !strings.Contains(newsroomPrompt("front"), "choir.FrontNominations") || strings.Contains(newsroomPrompt("beat"), "choir.FrontNominations") {
		t.Fatal("nomination lookup must be offered to Front alone")
	}
}

func frontFixture(t *testing.T) (*Runtime, *store.Store, string, string, *newsroomPublisher, types.ThreeCast, func(string, int, ...string)) {
	ctx := t.Context()
	rt, s := testRuntime(t)
	o, c := "front-pages", rt.cfg.ComputerID
	rt.SetDispatchActor(func(context.Context, string, string, string, string, string, string, string) error { return nil })
	pub := &newsroomPublisher{}
	rt.SetStoryPublisher(pub)
	tc := types.ThreeCast{SchemaVersion: types.ThreeCastSchemaV1, Pastcast: &types.CastFactor{Summary: "Closed"}, Nowcast: &types.CastFactor{Summary: "Open"}, Forecast: []types.ThreeCastForecastClaim{{Claim: "Ships return", HorizonHours: 24, Probability: .72, Falsifier: "No ships", SettlementRule: "Port register"}}}
	// Each report reaches Front only through the normal host applier.
	beat := func(slug string, count int, withdraw ...string) {
		t.Helper()
		d := "beat:" + slug
		b := types.BeatDecision{SchemaVersion: types.BeatDecisionSchemaV1, BeatSlug: slug, ThreeCast: tc, Withdrawals: withdraw}
		if len(withdraw) > 0 {
			doc := seedStory(t, s, o, c, "world-new", "Recheck", "Port closed.", mustCanonicalJSON(map[string]any{"section": slug}))
			rt.publishStoryVersion(ctx, pub, StoryVersion{o, c, doc, "rev-" + doc, 1})
		}
		for i := 0; i < count; i++ {
			doc := seedStory(t, s, o, c, fmt.Sprintf("%s-%d", slug, i), "Port", "Public story.", mustCanonicalJSON(map[string]any{"section": slug, "autoradio": "private-signal"}))
			rt.publishStoryVersion(ctx, pub, StoryVersion{o, c, doc, "rev-" + doc, 1})
			id := types.StoryPublicationID(o, doc)
			b.OrderedEntries = append(b.OrderedEntries, types.NewsroomEntry{PublicationID: id, RevisionID: "rev-" + doc, VersionNumber: 1, Rank: i + 1, Prominence: .6})
			b.Nominations = append(b.Nominations, types.BeatNomination{PublicationID: id, Significance: "Trade", Uncertainty: "Weather", Falsifier: "Storm", Predictions: tc.Forecast})
		}
		run, err := rt.WakeRecordsInbox(ctx, o, c, d)
		if err != nil || run == nil {
			t.Fatal(d, err)
		}
		page, err := rt.loadCellRecords(ctx, o, c, d, run.RunID)
		if err != nil {
			t.Fatal(err)
		}
		packet := mustCanonicalJSON(map[string]any{"kind": "evidence_update", "summary": "Port", "work_disposition": "completed", "beat_decision": b})
		r := rlmCallReduction{mb: rt, ledger: s, records: page, scope: ReductionScope{OwnerID: o, ComputerID: c, FromAgentID: d, DeskAgentID: d, FromRole: "beat", RunID: run.RunID, CellID: "cell-" + run.RunID}, rec: run}
		if err := r.commitTray(ctx, []yaegikernel.StagedIntent{{Kind: yaegikernel.IntentReport, LocalID: "r1", ToDesk: newsHost(d), Packet: string(packet)}}, 0); err != nil {
			t.Fatal(err)
		}
		run.State = types.RunCompleted
		if err := s.UpdateRun(ctx, *run); err != nil {
			t.Fatal(err)
		}
		if err := rt.HandleNewsroomHostInbox(ctx, o, c, newsHost(d)); err != nil {
			t.Fatal(err)
		}
	}
	return rt, s, o, c, pub, tc, beat
}

func TestFrontNominations(t *testing.T) {
	ctx := t.Context()
	const front = "front:front"
	rt, s, o, c, _, tc, beat := frontFixture(t)
	beat("world", 1)
	advanceSubbeatCursor(t, rt, o, c, front, 0, 1, "prior-frame")
	beat("technology", 6)
	run, err := rt.WakeRecordsInbox(ctx, o, c, front)
	if err != nil || run == nil {
		t.Fatal(err)
	}
	deskTestWorkerBin(t)
	workers := newDeskSessionWorkers()
	defer workers.closeAll()
	tool := newDeskGoEvalTool(rt, workers, "front")
	exec := toolExecutionContextForRun(run)
	cell := toolregistry.WithExecutionContext(withDeskReader(ctx, "front"), exec)
	type item struct {
		types.NewsroomEntry
		Ref string `json:"nomination_ref"`
	}
	read := func(cursor string) ([]item, string) {
		t.Helper()
		defer objectgraph.SetModeForTest(objectgraph.WriterGateEnforce)()
		objectgraph.ResetReaderGateCounts()
		defer requireNoReaderCrossings(t, "front")
		source := fmt.Sprintf("import \"choir\"\npage, err := choir.FrontNominations(%q)\nfmt.Println(err, \"PAGE\",string(page))", cursor)
		out, err := tool.Func(cell, mustCanonicalJSON(map[string]any{"source": source, "timeout_ms": 15000}))
		var result struct{ Stdout, Error string }
		if err != nil || json.Unmarshal([]byte(out), &result) != nil || result.Error != "" || strings.Contains(out, "private-signal") {
			t.Fatal(err, out)
		}
		_, raw, _ := strings.Cut(result.Stdout, "PAGE ")
		raw, _, _ = strings.Cut(raw, "\n")
		var page struct {
			Items []item `json:"items"`
			Next  string `json:"next_cursor"`
		}
		if json.Unmarshal([]byte(raw), &page) != nil || !strings.Contains(raw, "Trade") {
			t.Fatal(out)
		}
		return page.Items, page.Next
	}
	first, next := read("")
	if len(first) != 6 || next == "" {
		t.Fatal(first, next)
	}
	last, end := read(next)
	if len(last) != 1 || last[0].BeatSlug != "world" || end != "" {
		t.Fatal(last, end)
	}
	f := types.FrontDecision{SchemaVersion: types.FrontDecisionSchemaV1, EditionID: "edition-pages", ThreeCast: tc, Forecasts: tc.Forecast}
	for i, it := range []item{first[0], last[0]} {
		e := it.NewsroomEntry
		e.Lead, e.Rank, e.Prominence = i == 0, i+1, .8-float64(i)*.2
		f.Entries = append(f.Entries, e)
		f.NominationRefs = append(f.NominationRefs, it.Ref)
	}
	r := types.CommitmentRecord{SenderInbox: front, Inbox: newsHost(front), Final: true, Provenance: types.CommitmentProvenance{AgentID: front, Desk: front, Origin: types.OriginDeskRun}, Report: &types.CommitmentReport{FrontDecision: &f}}
	if err := rt.validateNewsReply(ctx, o, c, front, r); err != nil {
		t.Fatal(err)
	}
	// An older delivered prefix excludes later reports even in the same round.
	rows, err := s.ListInboxRecords(ctx, o, c, front, 0, 2)
	if err != nil || len(rows) != 2 {
		t.Fatal(rows, err)
	}
	prefix := yaegikernel.WithDeliveredRecords(cell, yaegikernel.SessionFrame{RunID: run.RunID, Records: []yaegikernel.InboxRecord{{Seq: 1, Round: rows[0].Round}}})
	payload := mustCanonicalJSON(yaegikernel.ReadDeskCastPayload{Factor: "FrontNominations"})
	raw, err := rt.readDeskCastEgress(prefix, "front", exec, payload)
	if err != nil || !strings.Contains(string(raw), types.LabelWorldUntrusted) || !strings.Contains(string(raw), last[0].Ref) || strings.Contains(string(raw), first[0].Ref) {
		t.Fatal(string(raw), err)
	}
	for _, role := range []string{"beat", "management"} {
		if _, err := rt.readDeskCastEgress(prefix, role, exec, payload); err == nil {
			t.Fatal(role)
		}
	}
	if _, err := rt.readDeskCastEgress(prefix, "front", exec, mustCanonicalJSON(yaegikernel.ReadDeskCastPayload{Factor: "FrontNominations", RevisionRef: next})); err == nil {
		t.Fatal("future cursor")
	}
	if _, err := rt.readDeskCastEgress(cell, "front", exec, payload); err == nil {
		t.Fatal("missing frame")
	}
	// The worker-spawn fallback must never authorize an unbound cell.
	noRun := yaegikernel.WithDeliveredRecords(ctx, yaegikernel.SessionFrame{RunID: run.RunID, Records: []yaegikernel.InboxRecord{{Seq: 1, Round: rows[0].Round}}})
	if _, err := rt.readDeskCastEgress(noRun, "front", exec, payload); err == nil {
		t.Fatal("spawn identity accepted")
	}
	for _, field := range []string{"owner", "computer", "agent", "role"} {
		bad := exec
		switch field {
		case "role":
			bad.Role = "beat"
		case "owner":
			bad.OwnerID = "other"
		case "computer":
			bad.ComputerID = "other"
		case "agent":
			bad.AgentID = "front:other"
		}
		if _, err := rt.readDeskCastEgress(prefix, "front", bad, payload); err == nil {
			t.Fatal(field)
		}
	}
	// A second report from World withdraws the quiet pin.
	beat("world", 0, last[0].PublicationID)
	after, more := read("")
	if len(after) != 6 || more != "" {
		t.Fatal(after, more)
	}
	if err := rt.validateNewsReply(ctx, o, c, front, r); err == nil {
		t.Fatal("withdrawn pin accepted")
	}
}

func TestFrontRefresh(t *testing.T) {
	for _, scenario := range []string{"normal", "retired", "crashed", "expired", "omitted"} {
		t.Run(scenario, func(t *testing.T) { checkFrontRefresh(t, scenario) })
	}
}

func checkFrontRefresh(t *testing.T, scenario string) {
	ctx := t.Context()
	const front = "front:front"
	rt, s, o, c, pub, tc, beat := frontFixture(t)
	rt.selfdevRouteOwnerID = o
	beat("world", 1)
	beat("technology", 1)
	rows, err := s.ListInboxRecords(ctx, o, c, front, 0, 2)
	if err != nil || len(rows) != 2 {
		t.Fatal(rows, err)
	}
	pin := types.NewsroomEntry{PublicationID: types.StoryPublicationID(o, "world-0"), RevisionID: "rev-world-0", VersionNumber: 1, BeatSlug: "world", Rank: 1, Lead: true, Prominence: .8}
	f := types.FrontDecision{SchemaVersion: types.FrontDecisionSchemaV1, EditionID: "old", Entries: []types.NewsroomEntry{pin}, NominationRefs: []string{rows[0].SubjectRefs["nomination_ref"]}, ThreeCast: tc, Forecasts: tc.Forecast}
	reply := func(run *types.RunRecord) {
		t.Helper()
		page, err := rt.loadCellRecords(ctx, o, c, front, run.RunID)
		if err != nil {
			t.Fatal(err)
		}
		packet := mustCanonicalJSON(map[string]any{"kind": "evidence_update", "summary": "Port", "work_disposition": "completed", "front_decision": f})
		r := rlmCallReduction{mb: rt, ledger: s, records: page, scope: ReductionScope{OwnerID: o, ComputerID: c, FromAgentID: front, DeskAgentID: front, FromRole: "front", RunID: run.RunID, CellID: "cell-" + run.RunID}, rec: run}
		if err := r.commitTray(ctx, []yaegikernel.StagedIntent{{Kind: yaegikernel.IntentReport, LocalID: "r1", ToDesk: newsHost(front), Packet: string(packet)}}, 0); err != nil {
			t.Fatal(err)
		}
		run.State = types.RunCompleted
		if err := s.UpdateRun(ctx, *run); err != nil {
			t.Fatal(err)
		}
	}
	wake := func() *types.RunRecord {
		t.Helper()
		run, err := rt.WakeRecordsInbox(ctx, o, c, front)
		if err != nil || run == nil || run.AgentID != front {
			t.Fatal(run, err)
		}
		return run
	}
	apply := func() {
		t.Helper()
		if err := rt.HandleNewsroomHostInbox(ctx, o, c, newsHost(front)); err != nil {
			t.Fatal(err)
		}
	}
	sweep := func(now time.Time, want int64) {
		t.Helper()
		if _, err := rt.runWMHorizonSweepPass(ctx, now); err != nil {
			t.Fatal(err)
		}
		if got, err := s.InboxHead(ctx, o, c, front); err != nil || got != want {
			t.Fatalf("Front head %d want %d: %v", got, want, err)
		}
	}
	if scenario == "omitted" {
		f.Omissions = []types.FrontEditionOmission{{PublicationID: types.StoryPublicationID(o, "technology-0"), Reason: "Already reviewed"}}
		f.NominationRefs = append(f.NominationRefs, rows[1].SubjectRefs["nomination_ref"])
	}
	reply(wake())
	apply()
	if len(pub.editions) != 3 {
		t.Fatal("initial Front edition was not accepted")
	}
	rev, err := s.GetLifecycleRevision(newsKernelReader(ctx), o, c, pin.RevisionID)
	if err != nil {
		t.Fatal(err)
	}
	boundary := rev.CreatedAt.Add(90 * time.Minute)
	stale := boundary.Add(time.Nanosecond)
	reason := func(now time.Time, want string) {
		t.Helper()
		got, err := rt.refreshStaleFront(ctx, o, c, now)
		if err != nil || got != want {
			t.Fatalf("refresh reason %q, want %q: %v", got, want, err)
		}
	}
	reason(boundary, "fresh")
	switch scenario {
	case "expired":
		sweep(stale.Add(time.Hour), 2)
		reason(stale.Add(time.Hour), "no_evidence")
		return
	case "omitted":
		sweep(stale, 2)
		reason(stale, "no_evidence")
		return
	case "retired":
		archiveSubbeatStoryForTest(t, rt, o, c, "world-0")
		sweep(stale, 3)
		reason(stale, "no_nomination_tail")
		sweep(stale, 3)
		return
	case "crashed":
		beat("science", 1)
		rt.closeOpenRoundsAfterCrash(ctx)
		apply()
		reason(stale, "unanswered")
		sweep(stale, 3)
		if open, err := s.OpenRoundsAddressedTo(ctx, o, c, front); err != nil || len(open) != 0 {
			t.Fatal(open, err)
		}
		return
	}
	sweep(boundary, 2)
	sweep(stale, 3)
	sweep(stale.Add(time.Minute), 3)
	if len(pub.editions) != 3 {
		t.Fatal("sweep exported", pub.editions)
	}
	records, err := s.ListInboxRecords(ctx, o, c, front, 2, 3)
	if err != nil || len(records) != 1 || !trustedNewsAssignment(records[0], front) || records[0].SubjectRefs["nomination_ref"] != "" || records[0].Round <= rows[1].Round {
		t.Fatal(records, err)
	}
	wakes, err := s.ListUnprojectedActorWakes(newsKernelReader(ctx))
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, w := range wakes {
		if w.TargetAgentID == front && w.Kind == store.InboxRecordWakeKind && strings.Contains(w.Content, records[0].RecordID) {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("got %d durable wakes for the refresh, want one", count)
	}
	run := wake()
	deskTestWorkerBin(t)
	workers := newDeskSessionWorkers()
	defer workers.closeAll()
	tool := newDeskGoEvalTool(rt, workers, "front")
	cell := toolregistry.WithExecutionContext(withDeskReader(ctx, "front"), toolExecutionContextForRun(run))
	out, err := tool.Func(cell, mustCanonicalJSON(map[string]any{"source": `import "choir"
page, err := choir.FrontNominations("")
fmt.Println(choir.Records()[0].Body,err,string(page))`, "timeout_ms": 15000}))
	if err != nil || !strings.Contains(out, "review_stale_edition") || !strings.Contains(out, "previous_edition") || !strings.Contains(out, rows[1].SubjectRefs["nomination_ref"]) || strings.Count(out, "nomination_ref\\\"") != 2 {
		t.Fatal(out, err)
	}
	f.PredecessorEditionID, f.EditionID = "old", "reconsidered"
	reply(run)
	sweep(stale, 3)
	apply()
	sweep(stale, 3)
	// A different real nomination permits one new review, even after a crash.
	beat("politics", 1)
	replyNext := wake()
	f.PredecessorEditionID, f.EditionID = "reconsidered", "still-old"
	reply(replyNext)
	reason(stale, "pending_export")
	sweep(stale, 4) // A newer decision is still awaiting export.
	apply()
	sweep(stale, 5)
	rt.closeOpenRoundsAfterCrash(ctx)
	apply()
	sweep(stale, 5)
	open, err := s.OpenRoundsAddressedTo(ctx, o, c, front)
	if err != nil || len(open) != 0 {
		t.Fatal(open, err)
	}
	beat("science", 1)
	latest, err := s.ListInboxRecords(ctx, o, c, front, 5, 6)
	if err != nil || len(latest) != 1 || latest[0].Round <= records[0].Round {
		t.Fatal(latest, err)
	}
	f.PredecessorEditionID, f.EditionID = "still-old", "newest"
	f.Entries[0].BeatSlug = "science"
	f.Entries[0].PublicationID = types.StoryPublicationID(o, "science-0")
	f.Entries[0].RevisionID = "rev-science-0"
	f.NominationRefs = []string{latest[0].SubjectRefs["nomination_ref"]}
	reply(wake())
	apply()
	sweep(stale.Add(time.Hour), 6) // No newer active pin, even when the whole edition ages out.
}
