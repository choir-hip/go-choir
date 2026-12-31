package agentcore

// Failure list before implementation. Duplicate or failed publication wakes,
// shared Beat identity, private context in Front, forged sender or revision,
// premature cursor advancement, lost predecessor on export retry, missing
// transclusions and cross-desk factors all break the publication contract.
import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/toolregistry"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
	"github.com/yusefmosiah/go-choir/internal/yaegikernel"
)

type newsroomPublisher struct {
	failed   bool
	frontErr error
	editions []types.FrontEditionRequest
}

func (p *newsroomPublisher) PublishVersion(context.Context, StoryVersion) (bool, error) {
	if p.failed {
		return false, errors.New("publication refused")
	}
	return true, nil
}
func (p *newsroomPublisher) PublishVerdicts(context.Context, types.StoryVerdictsRequest) error {
	return nil
}
func (p *newsroomPublisher) PublishedRoute(_, _, doc string) (string, bool) {
	return "/pub/texture/" + doc, true
}
func (p *newsroomPublisher) PublishFrontEdition(_ context.Context, r types.FrontEditionRequest) error {
	p.editions = append(p.editions, r)
	if p.frontErr != nil {
		return p.frontErr
	}
	if p.failed {
		return errors.New("retry export")
	}
	return types.ValidateFrontEdition(r.Edition)
}

func TestLiveNewsroom(t *testing.T) {
	ctx := context.Background()
	rt, s := testRuntime(t)
	o, c := "newsroom-test", rt.cfg.ComputerID
	rt.SetDispatchActor(func(context.Context, string, string, string, string, string, string, string) error { return nil })
	pub := &newsroomPublisher{failed: true}
	rt.SetStoryPublisher(pub)
	head := func(d string) int64 {
		n, e := s.InboxHead(ctx, o, c, d)
		if e != nil {
			t.Fatal(e)
		}
		return n
	}
	claim := types.ThreeCastForecastClaim{Claim: "Ships return", HorizonHours: 24, Probability: .72, Falsifier: "No ships", SettlementRule: "Port register"}
	claims := []types.ThreeCastForecastClaim{claim}
	tc := types.ThreeCast{SchemaVersion: types.ThreeCastSchemaV1, Pastcast: &types.CastFactor{Summary: "Closed"}, Nowcast: &types.CastFactor{Summary: "Open"}, Forecast: claims}
	for _, slug := range []string{"technology", "world"} {
		desk := "beat:" + slug
		if _, err := rt.RegisterNewsroomBeat(ctx, o, c, worldmachine.NewsroomBeatSpec{Slug: slug, Label: slug, BeatOrigin: worldmachine.BeatOriginOwnerSeed}, time.Now()); err != nil {
			t.Fatal(err)
		}
		doc := seedStory(t, s, o, c, slug, "Harbor", "Harbor opens today.", mustCanonicalJSON(map[string]any{"three_cast": tc, "autoradio": "private-signal", "clicks": 999}))
		if _, e := rt.RegisterNewsroomStory(ctx, o, c, doc, slug, "Harbor", time.Now()); e != nil {
			t.Fatal(e)
		}
		v := StoryVersion{o, c, doc, "rev-" + doc, 1}
		pub.failed = true
		rt.publishStoryVersion(ctx, pub, v)
		if head(desk) != 0 {
			t.Fatal("failed publication woke Beat")
		}
		pub.failed = false
		rt.publishStoryVersion(ctx, pub, v)
		rt.publishStoryVersion(ctx, pub, v)
		if head(desk) != 1 {
			t.Fatalf("%s head %d", desk, head(desk))
		}
		if wmAuthorEntityID(&types.RunRecord{AgentID: desk, AgentProfile: "beat"}, "", "") != "desk:newsroom:"+desk || wmTargetEntityID(desk) != "desk:newsroom:"+desk {
			t.Fatal("shared identity")
		}
	}
	// Two acknowledged publications before the first technology decision. Rank
	// the older story first so the export cannot pass by sorting by recency.
	second := seedStory(t, s, o, c, "second", "Freight", "Freight resumes.", mustCanonicalJSON(map[string]any{"three_cast": tc}))
	if _, err := rt.RegisterNewsroomStory(ctx, o, c, second, "technology", "Freight", time.Now()); err != nil {
		t.Fatal(err)
	}
	rt.publishStoryVersion(ctx, pub, StoryVersion{o, c, second, "rev-" + second, 1})
	reply := func(desk, host, key string, decision any) string {
		run, e := rt.WakeRecordsInbox(ctx, o, c, desk)
		if e != nil || run == nil || run.AgentID != desk {
			t.Fatalf("wake %s %+v %v", desk, run, e)
		}
		if second, e := rt.WakeRecordsInbox(ctx, o, c, desk); e != nil || second != nil {
			t.Fatal("active run not coalesced", e)
		}
		if desk == "front:front" {
			body := checkNewsroomCell(t, rt, run, "front", 1)
			checkNewsroomStories(t, o, body, map[string]string{"technology": "Harbor opens today.", second: "Freight resumes."})
		}
		page, err := rt.loadCellRecords(ctx, o, c, desk, run.RunID)
		want := 1
		if desk == "beat:technology" {
			want = 2
		}
		if err != nil || len(page.view) != want || strings.Contains(page.view[want-1].Body, "private-signal") {
			t.Fatal("unexpected newsroom context", desk, err)
		}
		wantStories := 2
		if desk == "beat:world" {
			wantStories = 1
		}
		var brief newsBrief
		if err := json.Unmarshal([]byte(page.view[want-1].Body), &brief); err != nil || len(brief.Stories) != wantStories {
			t.Fatalf("%s brief: %d stories, %v", desk, len(brief.Stories), err)
		}
		packet, _ := json.Marshal(map[string]any{"kind": "evidence_update", "summary": "Port update", "work_disposition": "completed", key: decision})
		r := rlmCallReduction{mb: rt, ledger: s, records: page, scope: ReductionScope{OwnerID: o, ComputerID: c, FromAgentID: desk, DeskAgentID: desk, FromRole: run.AgentProfile, RunID: run.RunID, CellID: "cell-" + desk}, rec: run}
		if e := r.commitTray(ctx, []yaegikernel.StagedIntent{{Kind: yaegikernel.IntentReport, LocalID: "r1", ToDesk: host, Packet: string(packet)}}, 0); e != nil {
			t.Fatal(e)
		}
		rs, e := s.ListInboxRecords(ctx, o, c, host, 0, 1)
		if e != nil || len(rs) != 1 {
			t.Fatal("missing reply", e)
		}
		return rs[0].RecordID
	}
	pin := types.NewsroomEntry{PublicationID: types.StoryPublicationID(o, "technology"), RevisionID: "rev-technology", VersionNumber: 1, Rank: 1, Prominence: .8}
	beat := types.BeatDecision{SchemaVersion: types.BeatDecisionSchemaV1, BeatSlug: "technology", OrderedEntries: []types.NewsroomEntry{pin}, ThreeCast: tc, Nominations: []types.BeatNomination{{PublicationID: pin.PublicationID, Significance: "Trade", Uncertainty: "Weather", Falsifier: "Storm", Predictions: claims}}}
	secondPin := types.NewsroomEntry{PublicationID: types.StoryPublicationID(o, second), RevisionID: "rev-" + second, VersionNumber: 1, Rank: 2, Prominence: .5}
	beat.OrderedEntries = append(beat.OrderedEntries, secondPin)
	nom := beat.Nominations[0]
	nom.PublicationID = secondPin.PublicationID
	beat.Nominations = append(beat.Nominations, nom)
	forged := pin
	forged.VersionNumber++
	if _, err := rt.publishedPin(ctx, o, c, "technology", forged); err == nil {
		t.Fatal("unpublished version passed")
	}
	world := beat
	world.BeatSlug = "world"
	world.ThreeCast.Nowcast = &types.CastFactor{Summary: "World brief"}
	world.OrderedEntries = []types.NewsroomEntry{{PublicationID: types.StoryPublicationID(o, "world"), VersionNumber: 1, RevisionID: "rev-world", Rank: 1, Prominence: .4}}
	world.Nominations = nil
	wid := reply("beat:world", "beat-host:world", "beat_decision", world)
	if err := rt.HandleNewsroomHostInbox(ctx, o, c, "beat-host:world"); err != nil {
		t.Fatal(err)
	}
	ref := reply("beat:technology", "beat-host:technology", "beat_decision", beat)
	if e := rt.HandleNewsroomHostInbox(ctx, o, c, "beat-host:technology"); e != nil {
		t.Fatal(e)
	}
	if len(pub.editions) != 2 || pub.editions[0].Edition.Section != "world" || pub.editions[1].Edition.Section != "technology" || pub.editions[1].Edition.Entries[0].BeatSlug != "technology" {
		t.Fatal(pub.editions)
	}
	legacyID := newsDigest([]string{o, c, "beat:technology", ref})
	if pub.editions[1].Edition.FrontRevisionID == "rev-beat-"+shortHashHex(legacyID) {
		t.Fatal("export reused a pre-cutover revision without an edition receipt")
	}
	prior, err := rt.previousBeatEdition(withKernelReader(ctx), o, c, "beat:technology")
	if err != nil || prior != pub.editions[1].Edition.EditionID {
		t.Fatal(prior, err)
	}
	pub.editions = nil
	if head("front:front") != 1 {
		t.Fatal("missing nomination")
	}
	pin.Lead = true
	pin.BeatSlug = "technology"
	secondPin.BeatSlug = "technology"
	front := types.FrontDecision{SchemaVersion: types.FrontDecisionSchemaV1, EditionID: "edition-1", Entries: []types.NewsroomEntry{pin, secondPin}, ThreeCast: tc, NominationRefs: []string{ref}, Forecasts: claims}
	front.Program = &types.FrontProgram{CategoryWeights: map[string]float64{"technology": 1.5}, LeadPublicationID: secondPin.PublicationID, LeadUntil: 1800000000}
	bad := front
	bad.Program = &types.FrontProgram{LeadPublicationID: "other", LeadUntil: 1800000000}
	if types.ValidateFrontDecision(bad) == nil {
		t.Fatal("unselected lead accepted")
	}
	bad = front
	bad.NominationRefs = []string{"invented"}
	candidate := types.CommitmentRecord{SenderInbox: "front:front", Inbox: "front-host:front", Final: true, Provenance: types.CommitmentProvenance{AgentID: "front:front", Desk: "front:front", Origin: types.OriginDeskRun}, Report: &types.CommitmentReport{FrontDecision: &bad}}
	if err := rt.validateNewsReply(ctx, o, c, "front:front", candidate); err == nil {
		t.Fatal("forged nomination admitted")
	}
	candidate.Report.FrontDecision = &front
	candidate.SenderInbox = "beat:technology"
	if err := rt.validateNewsReply(ctx, o, c, "front:front", candidate); err == nil {
		t.Fatal("wrong sender admitted")
	}
	fid := reply("front:front", "front-host:front", "front_decision", front)
	pub.failed = true
	if e := rt.HandleNewsroomHostInbox(ctx, o, c, "front-host:front"); e == nil {
		t.Fatal("export failure swallowed")
	}
	if n, _ := s.ReaderCursor(ctx, o, c, "front-host:front", "front-host:front"); n != 0 {
		t.Fatal("advanced on failure")
	}
	if len(pub.editions) != 1 {
		t.Fatal("missing first export")
	}
	// Replay through the actual platform client. Compare the complete wire
	// request to the failed export, including the original decision digest.
	first := pub.editions[0]
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req types.FrontEditionRequest
		if r.Method != http.MethodPost || r.URL.Path != types.FrontEditionPath || json.NewDecoder(r.Body).Decode(&req) != nil || string(mustCanonicalJSON(req)) != string(mustCanonicalJSON(first)) {
			http.Error(w, "replay diverged", http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"edition_id": req.Edition.EditionID, "decision_digest": req.Edition.DecisionDigest, "recorded": len(req.Edition.Entries)})
	}))
	defer srv.Close()
	rt.SetStoryPublisher(NewHTTPStoryPublisher("", srv.URL))
	if e := rt.HandleNewsroomHostInbox(ctx, o, c, "front-host:front"); e != nil {
		t.Fatal(e)
	}
	if entries := first.Edition.Entries; len(entries) != 2 || entries[0].PublicationID != pin.PublicationID || entries[1].PublicationID != secondPin.PublicationID {
		t.Fatal("lost editorial order", entries)
	}
	if got := first.Edition; string(mustCanonicalJSON(got.Program)) != string(mustCanonicalJSON(front.Program)) || got.DecisionDigest != newsDigest(&front) {
		t.Fatal("program lost on retry", got)
	}
	candidate.SenderInbox = "front:front"
	if err := rt.validateNewsReply(ctx, o, c, "front:front", candidate); err == nil {
		t.Fatal("stale predecessor accepted")
	}
	next := front
	next.EditionID = "edition-2"
	next.PredecessorEditionID = "edition-1"
	candidate.Report.FrontDecision = &next
	if err := rt.validateNewsReply(ctx, o, c, "front:front", candidate); err != nil {
		t.Fatal("valid successor rejected", err)
	}
	rev, e := s.GetTextureRevisionOG(ctx, o, first.Edition.FrontRevisionID)
	if e != nil || !strings.Contains(string(rev.BodyDoc), "transclusion") {
		t.Fatal("index", e)
	}
	if _, err := rt.AssignSubbeatResearch(ctx, o, c, types.ResearchSubbeatAssignment{AssignmentID: "port-1", Subbeat: "port", Question: "Open?", CaptureIDs: []string{"d1"}}); err != nil {
		t.Fatal(err)
	}
	commitSubbeatFinalReportForTest(t, rt, o, c, "port", "port-1", types.ResearchSubbeatRecommendation{AssignmentID: "port-1", Subbeat: "port", Action: types.ResearchSubbeatActionHold, Reason: "Monitoring", ThreeCast: &tc})
	for desk, id := range map[string]string{"beat:technology": ref, "beat:world": wid, "front:front": fid, "texture:technology": "rev-technology", "research:subbeat:port": "port-1"} {
		if strings.HasPrefix(desk, "beat:") || desk == "front:front" {
			ev, found, err := s.WorldMachine(o, c).GetEvent(wmKernelContext(ctx), "news:"+id+":0")
			if err != nil || !found || ev.Envelope.AuthorEntityID != newsEntity(desk) || ev.Envelope.Horizon.Sub(ev.Envelope.CreatedAt) != 24*time.Hour {
				t.Fatal("world forecast", desk, err)
			}
		}
		for _, factor := range []string{"pastcast", "nowcast", "forecast"} {
			latest, err := rt.readDeskCastEgress(ctx, "research", toolregistry.ExecutionContext{OwnerID: o, ComputerID: c}, mustCanonicalJSON(map[string]string{"desk_id": desk, "factor": factor}))
			if err != nil {
				t.Fatal(err)
			}
			raw, e := rt.readDeskCastEgress(ctx, "research", toolregistry.ExecutionContext{OwnerID: o, ComputerID: c}, mustCanonicalJSON(map[string]string{"desk_id": desk, "factor": factor, "revision_ref": id}))
			if desk == "beat:world" && factor == "nowcast" && !strings.Contains(string(raw), "World brief") {
				t.Fatal("shared beat cast")
			}
			if e != nil || string(latest) != string(raw) || !strings.Contains(string(raw), desk) {
				t.Fatal(desk, factor, e)
			}
		}
	}
	// The replay server accepts only the original wire request.
	pub = &newsroomPublisher{}
	rt.SetStoryPublisher(pub)
	checkWorkingHistory(t, rt, pub, o, c, "front:front", fid, tc, "front_decision", next)
	checkWorkingHistory(t, rt, pub, o, c, "beat:technology", ref, tc, "beat_decision", beat)
	if len(pub.editions) != 2 || pub.editions[0].Edition.PredecessorEditionID != "edition-1" || pub.editions[1].Edition.PredecessorEditionID != prior {
		t.Fatal("lost predecessor")
	}
	for _, req := range pub.editions {
		if got := req.Edition.Entries; len(got) != 2 || got[0].RevisionID != pin.RevisionID || got[1].RevisionID != secondPin.RevisionID {
			t.Fatal("lost pins", got)
		}
	}
	wd := types.BeatDecision{SchemaVersion: types.BeatDecisionSchemaV1, BeatSlug: "technology", Withdrawals: []string{pin.PublicationID}, ThreeCast: tc}
	withdrawn := stageNewsRound(t, rt, o, c, "beat:technology", "withdraw", "beat_decision", wd)
	if err := rt.HandleNewsroomHostInbox(ctx, o, c, "beat-host:technology"); err != nil {
		t.Fatal(err)
	}
	if got, err := rt.previousBeatEdition(newsKernelReader(ctx), o, c, "beat:technology"); err != nil || got != pub.editions[1].Edition.EditionID {
		t.Fatal("withdrawal lost edition", got, err)
	}
	if got, err := rt.appliedNews(newsKernelReader(ctx), o, c, "beat:technology", ""); err != nil || got == nil || got.RecordID != withdrawn {
		t.Fatal("missing withdrawal", err)
	}
	deskTestWorkerBin(t)
	for _, desk := range []string{"front:front", "beat:technology"} {
		role, _, _ := strings.Cut(desk, ":")
		did, err := BeatIndexDocID(strings.TrimPrefix(desk, role+":"))
		if err != nil {
			t.Fatal(err)
		}
		doc, err := s.GetTextureDocumentOG(newsKernelReader(ctx), o, did)
		if err != nil || doc.CurrentRevisionID == "" {
			t.Fatal("missing committed index", desk, did, err)
		}
		root := t.TempDir()
		for cycle := 0; cycle < 2; cycle++ {
			workers := newDeskSessionWorkers()
			t.Cleanup(workers.closeAll)
			tool := newDeskGoEvalTool(rt, workers, role)
			for i, src := range []string{
				"marker := 42; print(choir.ReadDoc().RevisionID)",
				"print(marker); print(choir.ReadDoc().RevisionID); print(choir.ReadDoc().BodyDoc); print(choir.ReadDoc().SourceEntities)",
			} {
				run := fmt.Sprintf("workspace-%s-%d-%d", role, cycle, i)
				rec := &types.RunRecord{RunID: run, AgentID: desk, OwnerID: o, ComputerID: c, AgentProfile: role, AgentRole: role}
				ec := toolregistry.WithExecutionContext(ctx, toolregistry.ExecutionContext{RunID: run, AgentID: desk, OwnerID: o, ComputerID: c, Profile: role, Role: role, WorkingDir: root, RunRecord: rec})
				if role == "front" {
					src += "; print(choir.ReadDoc().Content)"
				}
				out := evalDeskCell(t, tool, ec, src)
				want := doc.CurrentRevisionID
				if i == 1 {
					stored, err := s.GetTextureRevisionOG(newsKernelReader(ctx), o, want)
					if err != nil {
						t.Fatal(err)
					}
					want = "42" + want + string(stored.BodyDoc) + string(stored.SourceEntities)
				}
				if role == "front" {
					stored, err := s.GetTextureRevisionOG(newsKernelReader(ctx), o, doc.CurrentRevisionID)
					if err != nil {
						t.Fatal(err)
					}
					want += "Front program: " + string(mustCanonicalJSON(front.Program)) + "\n" + stored.Content
				}
				want = frameLabelled(worldReadLabels, want)
				if out.Error != "" || out.Stdout != want {
					t.Fatalf("%s cycle %d run %d read %q want %q error %s", desk, cycle, i, out.Stdout, want, out.Error)
				}
			}
			if cycle == 1 {
				now := time.Now().UTC()
				doc.ArchivedAt = &now
				if err := s.UpdateTextureDocumentOG(newsKernelReader(ctx), doc); err != nil {
					t.Fatal(err)
				}
				run := "workspace-archived-" + role
				rec := &types.RunRecord{RunID: run, AgentID: desk, OwnerID: o, ComputerID: c, AgentProfile: role, AgentRole: role}
				ec := toolregistry.WithExecutionContext(ctx, toolregistry.ExecutionContext{RunID: run, AgentID: desk, OwnerID: o, ComputerID: c, Profile: role, Role: role, WorkingDir: root, RunRecord: rec})
				out := evalDeskCell(t, tool, ec, "print(marker); print(choir.ReadDoc().Content); print(choir.ReadDoc().BodyDoc)")
				if out.Error != "" || out.Stdout != frameLabelled(worldReadLabels, "42"+yaegikernel.EditorUnavailable) {
					t.Fatalf("archived edition blocked repair or exposed cached pins: %q %s", out.Stdout, out.Error)
				}
			}
			workers.closeAll()
		}
	}
}

func TestNewsroomIsolation(t *testing.T) {
	for _, host := range []string{"beat-host:offbeats", "front-host:front", "capture-host:capture"} {
		in := yaegikernel.StagedIntent{Kind: yaegikernel.IntentReport, ToDesk: host, Packet: "{}"}
		if err := validateSemanticActIntent(in); err != nil {
			t.Fatal(err)
		}
		in.Kind, in.TargetRef = yaegikernel.IntentReply, "ask"
		if err := validateSemanticActIntent(in); err == nil {
			t.Fatalf("non-report accepted for %s", host)
		}
	}
	for _, pair := range [][2]string{
		{"beat:tech", "beat-host:world"},
		{"beat:tech", "front:front"},
		{"front:front", "beat:tech"},
		{"management:o", "front-host:front"},
		{"front:front", "texture:x"},
		{"beat:tech", "beat:world"},
		{"front:other", "beat:tech"},
	} {
		if _, e := ResolveAddress(pair[0], "o", pair[1]); e == nil {
			t.Fatal("accepted", pair)
		}
	}
	rt, _ := testRuntime(t)
	r := &types.RunRecord{AgentID: "front:front", AgentProfile: "front"}
	before := rt.runContextForRun(r)
	r.Metadata = map[string]any{"autoradio": "secret", "clicks": 99, "subscriptions": "secret"}
	if after := rt.runContextForRun(r); after != before || strings.Contains(after, "secret") {
		t.Fatal("reader context leaked")
	}
}

func TestNewsroomHostHardeningRegressions(t *testing.T) {
	ctx := context.Background()
	rt, s := testRuntime(t)
	o, c := "newsroom-harden", rt.cfg.ComputerID
	rt.SetDispatchActor(func(context.Context, string, string, string, string, string, string, string) error { return nil })
	pub := &newsroomPublisher{}
	rt.SetStoryPublisher(pub)

	// 1. Canonical offbeats world-machine identity (never desk:newsroom:beat:offbeats).
	if got := newsEntity("beat:offbeats"); got != worldmachine.NewsroomOffbeatsEntityID {
		t.Fatalf("newsEntity(beat:offbeats) = %q, want %q", got, worldmachine.NewsroomOffbeatsEntityID)
	}
	if got := wmTargetEntityID("beat:offbeats"); got != worldmachine.NewsroomOffbeatsEntityID {
		t.Fatalf("wmTargetEntityID(beat:offbeats) = %q, want %q", got, worldmachine.NewsroomOffbeatsEntityID)
	}

	claim := types.ThreeCastForecastClaim{Claim: "Port stays open", HorizonHours: 24, Probability: .75, Falsifier: "Closes", SettlementRule: "Port bulletin"}
	claims := []types.ThreeCastForecastClaim{claim}
	tc := types.ThreeCast{SchemaVersion: types.ThreeCastSchemaV1, Pastcast: &types.CastFactor{Summary: "Past"}, Nowcast: &types.CastFactor{Summary: "Now"}, Forecast: claims}

	// Publish an offbeat story (no registered beat -> falls back to offbeats).
	doc := seedStory(t, s, o, c, "off1", "Offbeat Port", "Offbeat port stays open.", mustCanonicalJSON(map[string]any{"three_cast": tc}))
	rt.publishStoryVersion(ctx, pub, StoryVersion{o, c, doc, "rev-" + doc, 1})

	// 2. A6 trust boundary: persisted OriginSystem Cast has empty Directive.Body.
	assigned, err := s.ListInboxRecords(ctx, o, c, "beat:offbeats", 0, 10)
	if err != nil || len(assigned) != 1 {
		t.Fatalf("offbeats assignments = %d, err = %v", len(assigned), err)
	}
	if assigned[0].Directive == nil || assigned[0].Directive.Body != "" {
		t.Fatalf("OriginSystem Cast carried non-empty Directive.Body: %q", assigned[0].Directive.Body)
	}

	// 3. Crash-restart round closure on beat-host:offbeats must advance cursor without wedging.
	closure := types.NewRoundClosureRecord("beat-host:offbeats", "beat:offbeats", 1, "interrupted_by_restart", time.Now().UTC().Format(time.RFC3339Nano))
	closure.ComputerID = c
	if err := rt.commitNews(ctx, types.CommitInboxRecordsRequest{OwnerID: o, ComputerID: c, CommandID: "test-closure-1", Records: []types.CommitmentRecord{closure}}); err != nil {
		t.Fatal(err)
	}
	if err := rt.HandleNewsroomHostInbox(ctx, o, c, "beat-host:offbeats"); err != nil {
		t.Fatalf("closure wedged host inbox: %v", err)
	}
	if cur, _ := s.ReaderCursor(ctx, o, c, "beat-host:offbeats", "beat-host:offbeats"); cur != 1 {
		t.Fatalf("cursor after closure = %d, want 1", cur)
	}

	// Publish a second offbeat story opening round 2 after the crash closure.
	doc2 := seedStory(t, s, o, c, "off2", "Offbeat Port 2", "Offbeat port round 2 stays open.", mustCanonicalJSON(map[string]any{"three_cast": tc}))
	rt.publishStoryVersion(ctx, pub, StoryVersion{o, c, doc2, "rev-" + doc2, 1})

	// Submit valid offbeats Beat decision on round 2 (proving closure did not wedge host).
	pin := types.NewsroomEntry{PublicationID: types.StoryPublicationID(o, doc2), RevisionID: "rev-" + doc2, VersionNumber: 1, Rank: 1, Prominence: .7}
	beatDec := types.BeatDecision{
		SchemaVersion:  types.BeatDecisionSchemaV1,
		BeatSlug:       worldmachine.NewsroomRoleOffbeats,
		OrderedEntries: []types.NewsroomEntry{pin},
		ThreeCast:      tc,
		Nominations:    []types.BeatNomination{{PublicationID: pin.PublicationID, Significance: "Trade", Uncertainty: "Weather", Falsifier: "Storm", Predictions: claims}},
	}
	run, err := rt.WakeRecordsInbox(ctx, o, c, "beat:offbeats")
	if err != nil || run == nil {
		t.Fatalf("wake beat:offbeats: %v", err)
	}
	page, err := rt.loadCellRecords(ctx, o, c, "beat:offbeats", run.RunID)
	if err != nil || len(page.view) < 2 || !strings.Contains(page.view[len(page.view)-1].Body, "Offbeat port round 2 stays open.") {
		t.Fatalf("hydrated newsAssignmentView missing public story text: %v %+v", err, page.view)
	}
	packet, _ := json.Marshal(map[string]any{"kind": "evidence_update", "summary": "Offbeat update", "work_disposition": "completed", "beat_decision": beatDec})
	red := rlmCallReduction{mb: rt, ledger: s, records: page, scope: ReductionScope{OwnerID: o, ComputerID: c, FromAgentID: "beat:offbeats", DeskAgentID: "beat:offbeats", FromRole: run.AgentProfile, RunID: run.RunID, CellID: "cell-off"}, rec: run}
	if err := red.commitTray(ctx, []yaegikernel.StagedIntent{{Kind: yaegikernel.IntentReport, LocalID: "r1", ToDesk: "beat-host:offbeats", Packet: string(packet)}}, 0); err != nil {
		t.Fatal(err)
	}
	if err := rt.HandleNewsroomHostInbox(ctx, o, c, "beat-host:offbeats"); err != nil {
		t.Fatal(err)
	}
	beatApplied, err := rt.appliedNews(ctx, o, c, "beat:offbeats", "")
	if err != nil || beatApplied == nil {
		t.Fatalf("applied offbeats decision missing: %v", err)
	}
	ev, found, err := s.WorldMachine(o, c).GetEvent(wmKernelContext(ctx), "news:"+beatApplied.RecordID+":0")
	if err != nil || !found || ev.Envelope.AuthorEntityID != worldmachine.NewsroomOffbeatsEntityID {
		t.Fatalf("offbeats WM event author = %q (found=%v err=%v), want %q", ev.Envelope.AuthorEntityID, found, err, worldmachine.NewsroomOffbeatsEntityID)
	}

	// Verify Front nomination OriginSystem Cast also has empty Directive.Body.
	frontAssigned, err := s.ListInboxRecords(ctx, o, c, "front:front", 0, 10)
	if err != nil || len(frontAssigned) != 1 || frontAssigned[0].Directive.Body != "" {
		t.Fatalf("Front OriginSystem Cast violated A6: %v %+v", err, frontAssigned)
	}

	// 4. Permanent Store B 409 Conflict advances cursor, emits zero orphaned WM claims, and leaves Front unblocked.
	pin.Lead = true
	pin.BeatSlug = worldmachine.NewsroomRoleOffbeats
	front1 := types.FrontDecision{
		SchemaVersion:  types.FrontDecisionSchemaV1,
		EditionID:      "edition-conflict",
		Entries:        []types.NewsroomEntry{pin},
		ThreeCast:      tc,
		NominationRefs: []string{beatApplied.RecordID},
		Forecasts:      claims,
	}
	frun, err := rt.WakeRecordsInbox(ctx, o, c, "front:front")
	if err != nil || frun == nil {
		t.Fatalf("wake front: %v", err)
	}
	fpage, err := rt.loadCellRecords(ctx, o, c, "front:front", frun.RunID)
	if err != nil || len(fpage.view) != 1 || !strings.Contains(fpage.view[0].Body, "Offbeat port round 2 stays open.") {
		t.Fatalf("hydrated front view missing story text: %v %+v", err, fpage.view)
	}
	fpacket, _ := json.Marshal(map[string]any{"kind": "evidence_update", "summary": "Front 1", "work_disposition": "completed", "front_decision": front1})
	fred := rlmCallReduction{mb: rt, ledger: s, records: fpage, scope: ReductionScope{OwnerID: o, ComputerID: c, FromAgentID: "front:front", DeskAgentID: "front:front", FromRole: frun.AgentProfile, RunID: frun.RunID, CellID: "cell-f1"}, rec: frun}
	if err := fred.commitTray(ctx, []yaegikernel.StagedIntent{{Kind: yaegikernel.IntentReport, LocalID: "r1", ToDesk: "front-host:front", Packet: string(fpacket)}}, 0); err != nil {
		t.Fatal(err)
	}
	hostRecs, _ := s.ListInboxRecords(ctx, o, c, "front-host:front", 0, 10)
	rejectedID := hostRecs[0].RecordID
	pub.frontErr = &platformStatusError{Path: types.FrontEditionPath, Status: 409, Body: "front edition conflict"}
	if err := rt.HandleNewsroomHostInbox(ctx, o, c, "front-host:front"); err != nil {
		t.Fatalf("permanent 409 wedged front-host: %v", err)
	}
	headNow, _ := s.InboxHead(ctx, o, c, "front-host:front")
	curNow, _ := s.ReaderCursor(ctx, o, c, "front-host:front", "front-host:front")
	if curNow != headNow {
		t.Fatalf("cursor=%d != head=%d after permanent 409", curNow, headNow)
	}
	if _, found, _ := s.WorldMachine(o, c).GetEvent(wmKernelContext(ctx), "news:"+rejectedID+":0"); found {
		t.Fatal("rejected Front edition left orphaned WM forecast event")
	}
	if applied, err := rt.appliedNews(ctx, o, c, "front:front", ""); err != nil || applied != nil {
		t.Fatalf("rejected Front decision treated as applied: %+v %v", applied, err)
	}
}

func TestNewsroomStoryLinks(t *testing.T) {
	for _, slug := range []string{"front", "technology", "technology/ai"} {
		story := newsStory{PublicationID: "pub-a", RevisionID: "rev-a", VersionNumber: 1, Route: "/pub/texture/example", Text: "First headline"}
		for i := 1; i <= 2; i++ {
			_, sources, _, _, err := buildNewsIndex(BeatIndexDocPrefix+slug, []newsStory{story})
			if err != nil || len(sources) != 1 {
				t.Fatal(slug, err)
			}
			target := sources[0].Target
			if target.URI != "https://choir.news"+story.Route || target.ID != story.PublicationID || len(target.Metadata) != 1 || target.Metadata["publication_id"] != story.PublicationID {
				t.Fatalf("%s version %d target %#v", slug, i, target)
			}
			story.RevisionID, story.VersionNumber, story.Text = "rev-b", 2, "Corrected headline"
		}
		story.RevisionID = ""
		if _, _, _, _, err := buildNewsIndex(BeatIndexDocPrefix+slug, []newsStory{story}); err == nil {
			t.Fatal("missing decision revision accepted")
		}
	}
}

func TestNewsroomBroadsheet(t *testing.T) {
	var stories []newsStory
	for i := 1; i <= 30; i++ {
		id := fmt.Sprintf("pub%d", i)
		stories = append(stories, newsStory{PublicationID: id, RevisionID: "rev-" + id, VersionNumber: i, Route: "/pub/texture/" + id, Text: "Story " + id})
		if i < 7 {
			continue
		}
		_, sources, _, raw, err := buildNewsIndex(BeatIndexDocPrefix+"world", stories)
		if err != nil || len(sources) != i || strings.Count(raw, `"type":"transclusion"`) != i || sources[i-1].Target.URI != "https://choir.news/pub/texture/"+id {
			t.Fatal(i, err)
		}
	}
}

func TestNewsroomFirstRun(t *testing.T) {
	for k, p := range map[string]string{"beat_decision": newsroomPrompt("beat"), "front_decision": newsroomPrompt("front"), "capture_learning_update": capturePrompt} {
		if !strings.Contains(p, "recs := choir.Records()") || !strings.Contains(p, `"`+k+`":{`) {
			t.Error(k, "missing example")
		}
	}
	ctx := context.Background()
	rt, s := testRuntime(t)
	o, c, desk := "ordering", rt.cfg.ComputerID, "beat:offbeats"
	pub := &newsroomPublisher{}
	seedStory(t, s, o, c, "unpublished", "Unpublished", "private")
	for i := 0; i < 32; i++ {
		doc := seedStory(t, s, o, c, fmt.Sprintf("story%d", i), "Story", strings.Repeat("Public ", 1500), json.RawMessage(`{"reader":"private"}`))
		if err := rt.assignPublication(ctx, pub, StoryVersion{o, c, doc, "rev-" + doc, 1}); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := s.ListInboxRecords(ctx, o, c, desk, 0, 32)
	if err != nil || len(rows) != 32 {
		t.Fatal(len(rows), err)
	}
	var v yaegikernel.InboxRecord
	if err := rt.newsAssignmentView(ctx, o, c, desk, rows[31], &v); err != nil {
		t.Fatal(err)
	}
	var b newsBrief
	if err := json.Unmarshal([]byte(v.Body), &b); err != nil {
		t.Fatal(err)
	}
	if yaegikernel.RecordSize(v) > yaegikernel.FrameItemBudget || len(b.Stories) != 30 || strings.Contains(v.Body, "private") {
		t.Fatal(len(b.Stories))
	}
	for i, story := range b.Stories {
		if story.DocID != fmt.Sprintf("story%d", 31-i) || rows[i].Directive.Body != "" {
			t.Fatal(i, story.DocID)
		}
	}
}

func TestNewsroomRoundRecovery(t *testing.T) {
	for _, desk := range []string{"beat:tech", "front:front", "capture:capture"} {
		t.Run(desk, func(t *testing.T) {
			rt, o, c := eventRuntime(t, nil)
			ctx := context.Background()
			var nudges []string
			rt.SetDispatchActor(func(_ context.Context, _, _, to, kind, content, _, _ string) error {
				if to == desk && strings.Contains(content, "re_wake") {
					nudges = append(nudges, content)
				}
				return nil
			})
			pending := true
			rt.SetActorMailboxPendingReader(func(context.Context, string, string, string) (bool, error) { return pending, nil })
			send := func(id string, want int) {
				rec := newsAssignment(c, desk, id, nil, nil)
				if err := rt.commitNews(ctx, types.CommitInboxRecordsRequest{OwnerID: o, ComputerID: c, CommandID: id, Records: []types.CommitmentRecord{rec}}); err != nil {
					t.Fatal(err)
				}
				h, err := rt.store.ConversationState(ctx, o, c, types.InboxConversationID(newsHost(desk), desk))
				if err != nil || !h.Open || h.Round != want {
					t.Fatal(h, err)
				}
			}
			send("first", 1)
			send("second", 1)
			send("third", 1)
			if len(nudges) != 2 || nudges[0] == nudges[1] || !strings.Contains(nudges[1], `"round":1`) {
				t.Error(nudges)
			}
			advanceSubbeatCursor(t, rt, o, c, desk, 0, 3, "read")
			send("fourth", 1)
			advanceSubbeatCursor(t, rt, o, c, desk, 3, 4, "read-again")
			pending = false
			send("fourth", 1)
			if desk == "capture:capture" {
				send("fifth", 1)
				h, err := rt.store.ConversationState(ctx, o, c, types.InboxConversationID(newsHost(desk), desk))
				if err != nil || len(h.PendingCasts) != 5 {
					t.Fatalf("pending Capture measurements after read and replay: %v, %v", h, err)
				}
				for i, id := range []string{"first", "second", "third", "fourth", "fifth"} {
					if h.PendingCasts[id] != int64(i+1) {
						t.Fatalf("wrong pending sequence for %s: %v", id, h.PendingCasts)
					}
				}
			} else {
				send("fifth", 2)
			}
		})
	}
}

// Failure modes: inherited desk authority makes reduction inert, drops pins
// or text, stalls the cursor, or escapes the host and admits raw Texture reads.
func checkNewsroomCell(t *testing.T, rt *Runtime, run *types.RunRecord, role string, want int) string {
	t.Helper()
	deskTestWorkerBin(t)
	if run.AgentProfile != role {
		t.Fatalf("profile %q, want %q", run.AgentProfile, role)
	}
	ctx := toolregistry.WithExecutionContext(withDeskReader(context.Background(), role), toolregistry.ExecutionContext{
		OwnerID: run.OwnerID, ComputerID: run.ComputerID, AgentID: run.AgentID, ChannelID: run.ChannelID,
		RunID: run.RunID, RunRecord: run, Profile: role, Role: role,
	})
	defer objectgraph.SetModeForTest(objectgraph.WriterGateEnforce)()
	objectgraph.ResetReaderGateCounts()
	defer requireNoReaderCrossings(t, role)
	r := rlmReductionForDeskCall(ctx, rt)
	if !r.active || len(r.records.view) != want {
		t.Fatalf("%s active=%t records=%d, want %d", role, r.active, len(r.records.view), want)
	}
	workers := newDeskSessionWorkers()
	defer workers.closeAll()
	tool := newDeskGoEvalTool(rt, workers, role)
	source := `import "choir"
rs := choir.Records()
fmt.Println("records", len(rs), rs[len(rs)-1].Body)`
	// Only a committed reply consumes newsroom records. Read-only cells
	// must leave their assignments available for the next decision.
	var wantCursor int64
	if role == "beat" {
		decision := types.BeatDecision{
			SchemaVersion: types.BeatDecisionSchemaV1, BeatSlug: "offbeats",
			OrderedEntries: []types.NewsroomEntry{{PublicationID: types.StoryPublicationID(run.OwnerID, "harbor"), RevisionID: "rev-harbor", VersionNumber: 1, Rank: 1, Prominence: .8}},
			ThreeCast: types.ThreeCast{SchemaVersion: types.ThreeCastSchemaV1, Pastcast: &types.CastFactor{Summary: "Closed"}, Nowcast: &types.CastFactor{Summary: "Open"},
				Forecast: []types.ThreeCastForecastClaim{{Claim: "Ships return", HorizonHours: 24, Probability: .72, Falsifier: "No ships", SettlementRule: "Port register"}}},
		}
		packet := mustCanonicalJSON(map[string]any{"kind": "evidence_update", "summary": "Port update", "work_disposition": "completed", "beat_decision": decision})
		source += fmt.Sprintf("\nchoir.ReportPacket(rs[0].From, %q, \"\")", string(packet))
		wantCursor = int64(want)
	}
	out, err := tool.Func(ctx, mustCanonicalJSON(map[string]any{"timeout_ms": 15000, "source": source}))
	var result struct{ Stdout, Error string }
	if err != nil || json.Unmarshal([]byte(out), &result) != nil || result.Error != "" {
		t.Fatalf("%s cell: %v %s", role, err, out)
	}
	// The host frames world-untrusted stdout. Read only the cell’s JSON line.
	_, line, ok := strings.Cut(result.Stdout, fmt.Sprintf("records %d ", want))
	if !ok {
		t.Fatalf("%s records: %s", role, out)
	}
	if n, err := rt.store.ReaderCursor(ctx, run.OwnerID, run.ComputerID, run.AgentID, run.AgentID); err != nil || n != wantCursor {
		t.Fatalf("%s cursor=%d, want %d: %v, cell: %s", role, n, wantCursor, err, out)
	}
	body, _, _ := strings.Cut(line, "\n")
	return body
}

func checkNewsroomStories(t *testing.T, owner, body string, want map[string]string) {
	t.Helper()
	var brief newsBrief
	if err := json.Unmarshal([]byte(body), &brief); err != nil || len(brief.Stories) != len(want) {
		t.Fatalf("stories: %v %s", err, body)
	}
	for _, story := range brief.Stories {
		text, ok := want[story.DocID]
		if !ok || story.Text != text || story.PublicationID != types.StoryPublicationID(owner, story.DocID) || story.RevisionID != "rev-"+story.DocID || story.VersionNumber != 1 {
			t.Fatalf("unexpected story: %+v", story)
		}
		delete(want, story.DocID)
	}
}

func TestNewsroomDeskReaders(t *testing.T) {
	ctx := context.Background()
	rt, s := testRuntime(t)
	rt.SetDispatchActor(func(context.Context, string, string, string, string, string, string, string) error { return nil })
	o, c := "desk-readers", rt.cfg.ComputerID
	for _, doc := range []string{"harbor", "freight"} {
		seedStory(t, s, o, c, doc, doc, doc+" reopened.")
		if err := rt.assignPublication(withDeskReader(ctx, "beat"), &newsroomPublisher{}, StoryVersion{o, c, doc, "rev-" + doc, 1}); err != nil {
			t.Fatal(err)
		}
	}
	if err := rt.AssignCaptureLearning(ctx, o, c, types.CaptureOutcomeMetrics{Samples: 17, FalseSplits: 2, JevBrier: .23}, time.Now()); err != nil {
		t.Fatal(err)
	}
	for _, desk := range []string{"beat:offbeats", "capture:capture"} {
		t.Run(desk, func(t *testing.T) {
			run, err := rt.WakeRecordsInbox(ctx, o, c, desk)
			if err != nil || run == nil {
				t.Fatalf("wake: %v", err)
			}
			if desk == "beat:offbeats" {
				body := checkNewsroomCell(t, rt, run, "beat", 2)
				checkNewsroomStories(t, o, body, map[string]string{"harbor": "harbor reopened.", "freight": "freight reopened."})
			} else {
				body := checkNewsroomCell(t, rt, run, "capture", 1)
				var brief captureBrief
				if err := json.Unmarshal([]byte(body), &brief); err != nil || brief.Metrics.Samples != 17 || brief.Metrics.FalseSplits != 2 || brief.Metrics.JevBrier != .23 {
					t.Fatalf("aggregate: %v %s", err, body)
				}
			}
		})
	}
}

func TestNewsroomDirectTextureReadsDenied(t *testing.T) {
	rt, s := testRuntime(t)
	o, c := "direct-reads", rt.cfg.ComputerID
	doc := seedStory(t, s, o, c, "sealed", "Sealed", "Private.")
	defer objectgraph.SetModeForTest(objectgraph.WriterGateEnforce)()
	defer objectgraph.ResetReaderGateCounts()
	for _, role := range []string{"beat", "front", "capture"} {
		ctx := withDeskReader(context.Background(), role)
		if _, err := s.GetLifecycleDocument(ctx, o, c, doc); !errors.Is(err, objectgraph.ErrWrongReader) {
			t.Errorf("%s document: %v", role, err)
		}
		if _, err := s.GetLifecycleRevision(ctx, o, c, "rev-"+doc); !errors.Is(err, objectgraph.ErrWrongReader) {
			t.Errorf("%s revision: %v", role, err)
		}
	}
}

// Failure list: emergent names steal a section, nested desks flatten, reader signals influence routing.
func TestNewsroomCanonicalRouting(t *testing.T) {
	for _, slug := range []string{"bet365", "wztv", "aest-date-time-share", "englan", "google-adicionar-uma"} {
		if got := publicationBeat(slug, types.Revision{Metadata: json.RawMessage(`{"section":"tech_ai","clicks":100,"autoradio":"sports"}`)}); got != "technology" {
			t.Fatal(slug, got)
		}
	}
	for _, slug := range []string{"technology/ai", "technology/cybersecurity", "world/europe", "world/europe/france"} {
		if got := publicationBeat(slug, types.Revision{}); got != slug {
			t.Fatal(slug, got)
		}
	}
}

// A child decision must reach its parent with verified pins and no guest
// prose in system records. It must not notify Front directly.
func TestNewsroomNestedNomination(t *testing.T) {
	ctx := newsKernelReader(t.Context())
	rt, s := testRuntime(t)
	o, c := "nested-test", rt.cfg.ComputerID
	rt.SetDispatchActor(func(context.Context, string, string, string, string, string, string, string) error { return nil })
	p := &newsroomPublisher{}
	rt.SetStoryPublisher(p)
	doc := seedStory(t, s, o, c, "model", "Model", "Model released.", mustCanonicalJSON(map[string]any{"section": "technology/ai"}))
	rt.publishStoryVersion(ctx, p, StoryVersion{o, c, doc, "rev-" + doc, 1})
	pin := types.NewsroomEntry{PublicationID: types.StoryPublicationID(o, doc), RevisionID: "rev-" + doc, VersionNumber: 1, Rank: 1, Prominence: .8}
	claim := types.ThreeCastForecastClaim{Claim: "More models", HorizonHours: 24, Probability: .7, Falsifier: "None", SettlementRule: "Count"}
	tc := types.ThreeCast{SchemaVersion: types.ThreeCastSchemaV1, Pastcast: &types.CastFactor{Summary: "Past"}, Nowcast: &types.CastFactor{Summary: "Now"}, Forecast: []types.ThreeCastForecastClaim{claim}}
	b := types.BeatDecision{SchemaVersion: types.BeatDecisionSchemaV1, BeatSlug: "technology/ai", OrderedEntries: []types.NewsroomEntry{pin}, ThreeCast: tc, Nominations: []types.BeatNomination{{PublicationID: pin.PublicationID, Significance: "guest-prose", Uncertainty: "Time", Falsifier: "None", Predictions: tc.Forecast}}}
	desk := "beat:technology/ai"
	run, err := rt.WakeRecordsInbox(ctx, o, c, desk)
	if err != nil || run == nil {
		t.Fatal(run, err)
	}
	page, err := rt.loadCellRecords(ctx, o, c, desk, run.RunID)
	if err != nil {
		t.Fatal(err)
	}
	packet := mustCanonicalJSON(map[string]any{"kind": "evidence_update", "summary": "Update", "work_disposition": "completed", "beat_decision": b})
	reduction := rlmCallReduction{mb: rt, ledger: s, records: page, scope: ReductionScope{OwnerID: o, ComputerID: c, FromAgentID: desk, DeskAgentID: desk, FromRole: run.AgentProfile, RunID: run.RunID, CellID: "nested"}, rec: run}
	if err := reduction.commitTray(ctx, []yaegikernel.StagedIntent{{Kind: yaegikernel.IntentReport, LocalID: "r1", ToDesk: newsHost(desk), Packet: string(packet)}}, 0); err != nil {
		t.Fatal(err)
	}
	if err := rt.HandleNewsroomHostInbox(ctx, o, c, newsHost(desk)); err != nil {
		t.Fatal(err)
	}
	rows, err := s.ListInboxRecords(ctx, o, c, "beat:technology", 0, 10)
	if err != nil || len(rows) != 2 || strings.Contains(string(mustCanonicalJSON(rows)), "guest-prose") {
		t.Fatal(rows, err)
	}
	if _, err := rt.publishedPin(ctx, o, c, "technology", pin); err != nil {
		t.Fatal(err)
	}
	if head, err := s.InboxHead(ctx, o, c, "front:front"); err != nil || head != 0 {
		t.Fatal(head, err)
	}
	if len(p.editions) != 1 || p.editions[0].Edition.Section != b.BeatSlug || p.editions[0].Edition.ThreeCast.Nowcast != "Now" {
		t.Fatal(p.editions)
	}
}

// Failure list: Beat promotes routine releases by default, Front pads its
// lineup, or retired pins survive cutover while the predecessor ID is lost.
func TestNewsroomFrontSelectivity(t *testing.T) {
	for role, phrases := range map[string][]string{
		"beat":  {"rank all eligible stories", "front-page-worthy", "nominations may be empty", "niche"},
		"front": {"category_weights", "lead_until", "program", "broad audience", "omissions", "niche", "retired", "offbeats is eligible", "no obligation to retain"},
	} {
		for _, phrase := range phrases {
			if !strings.Contains(newsroomPrompt(role), phrase) {
				t.Errorf("%s prompt lacks %q", role, phrase)
			}
		}
	}
}

func TestNewsroomFrontCutover(t *testing.T) {
	rt, s := testRuntime(t)
	ctx := objectgraph.WithWriter(t.Context(), objectgraph.WriterKernel)
	o, c := "cutover", rt.cfg.ComputerID
	// Historical reports at the initial reader cursor simulate pre-cutover data.
	for desk, report := range map[string]*types.CommitmentReport{
		"beat:delfi":  {BeatDecision: &types.BeatDecision{BeatSlug: "delfi", Nominations: []types.BeatNomination{{PublicationID: "old"}}, Withdrawals: []string{"older"}}},
		"front:front": {FrontDecision: &types.FrontDecision{EditionID: "prior", Entries: []types.NewsroomEntry{{BeatSlug: "delfi"}, {BeatSlug: "world"}, {BeatSlug: "technology/ai"}, {BeatSlug: "offbeats"}}}},
	} {
		rec := types.CommitmentRecord{RecordID: desk, SchemaID: types.CommitmentRecordSchemaV1, Inbox: newsHost(desk), SenderInbox: desk, Final: true, Report: report,
			Provenance: types.CommitmentProvenance{Origin: types.OriginDeskRun, Desk: desk, AgentID: desk}}
		if _, err := s.AppendCommitmentRecord(ctx, o, c, rec); err != nil {
			t.Fatal(err)
		}
		if _, err := rt.appliedNews(ctx, o, c, desk, desk); err != nil {
			t.Fatal(err)
		}
	}
	rec := newsAssignment(c, "front:front", "cutover", map[string]string{"beat_slug": "delfi", "nomination_ref": "beat:delfi", "previous_front_ref": "front:front"}, nil)
	var v yaegikernel.InboxRecord
	if err := rt.newsAssignmentView(ctx, o, c, "front:front", rec, &v); err != nil {
		t.Fatal(err)
	}
	var b newsBrief
	if err := json.Unmarshal([]byte(v.Body), &b); err != nil {
		t.Fatal(err)
	}
	if len(b.Nominations)+len(b.Stories)+len(b.Withdrawals) != 0 || b.NominationRef != "" || b.Previous == nil || b.Previous.EditionID != "prior" || len(b.Previous.Entries) != 2 || b.Previous.Entries[0].BeatSlug != "world" || b.Previous.Entries[1].BeatSlug != "offbeats" {
		t.Fatal(v.Body)
	}
}

func TestNewsroomWorkspaceScope(t *testing.T) {
	const desk = "beat:technology"
	rec := &types.RunRecord{AgentID: desk, AgentProfile: "beat", ComputerID: "paper", OwnerID: "editor"}
	e := toolregistry.ExecutionContext{AgentID: desk, ComputerID: rec.ComputerID, OwnerID: rec.OwnerID, RunRecord: rec}
	key, _ := deskSessionKey(e, 0)
	for _, field := range []string{"owner", "computer", "desk", "profile"} {
		other := e
		switch field {
		case "owner":
			other.OwnerID = "other"
		case "computer":
			other.ComputerID = "other"
		case "desk":
			other.AgentID = "beat:science"
		case "profile":
			copyRec := *rec
			copyRec.AgentProfile = "front"
			other.RunRecord = &copyRec
		}
		if field == "owner" || field == "computer" {
			if k, _ := deskSessionKey(other, 0); k == key {
				t.Fatal("shared editor interpreter", field)
			}
		}
		if d, err := (&Runtime{}).editorDocument(context.Background(), "beat", other); err == nil || d != nil {
			t.Fatal("accepted mismatched", field)
		}
	}
}

func TestNewsroomUnavailableWorkspace(t *testing.T) {
	for _, err := range []error{errors.New("private storage details"), context.DeadlineExceeded} {
		d, e := editorReadResult(nil, err)
		if e != nil || d == nil || d.Content != yaegikernel.EditorUnavailable || d.BodyDoc != "" || d.RevisionID != "" {
			t.Fatal("repair blocked or ambiguous")
		}
	}
	if d, e := editorReadResult(nil, errEditorScope); e == nil || d != nil {
		t.Fatal("scope failure degraded")
	}
	if d, e := editorReadResult(nil, nil); e != nil || d != nil {
		t.Fatal("first edition unavailable")
	}
}

func TestFrontProgramHistory(t *testing.T) {
	rt, s := testRuntime(t)
	ctx := objectgraph.WithWriter(t.Context(), objectgraph.WriterKernel)
	const o, desk = "history", "front:front"
	c, host := rt.cfg.ComputerID, newsHost(desk)
	fixture := subCallFixture{s: s, owner: o, computer: c}
	var seq int64
	add := func(id string, p *types.FrontProgram) {
		fixture.commitInbox(t, "assign-"+id, nil, newsAssignment(c, desk, "cast-"+id, nil, nil))
		rec := deskReport(id, desk, host, "decision", true)
		rec.Provenance.Origin = types.OriginDeskRun
		rec.Report.FrontDecision = &types.FrontDecision{Program: p}
		fixture.commitInbox(t, "report-"+id, fixture.readAll(t, desk), rec)
		seq++
	}
	add("old", &types.FrontProgram{CategoryWeights: map[string]float64{"world": 2}})
	add("refused", &types.FrontProgram{})
	if _, err := s.AppendCommitmentRecord(ctx, o, c, newsRejectionNotice(c, desk, host, "refused", "test")); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 33; i++ {
		add(fmt.Sprintf("keep-%d", i), nil)
	}
	beforeReset := seq
	add("reset", &types.FrontProgram{})
	for seq, want := range map[int64]string{0: "{}", beforeReset: `{"category_weights":{"world":2}}`, seq: "{}"} {
		got, err := rt.frontProgramAt(ctx, o, c, seq)
		if err != nil || string(mustCanonicalJSON(got)) != want {
			t.Fatalf("at %d: %+v %v", seq, got, err)
		}
	}
}
