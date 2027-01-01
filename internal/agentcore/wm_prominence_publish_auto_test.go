package agentcore

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/agentprofile"
	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
	"github.com/yusefmosiah/go-choir/internal/yaegikernel"
)

// Failure-first tests for World Machine prominence reachability on the live
// front page. Live Node B evidence (2026-12-22T07:02Z): 0 of 4,118 scores.json
// rows and 0 of 100 public front rows carried prominence because Texture runs
// stamp owner_private:{capture,document,evidence,story} onto prominence
// forecasts, and StoryProminenceScore skips owner-private events.
//
// The fix may strip ONLY the four publishAutoLabels, and ONLY when the story is
// a verified publish-auto story (publishAutoProvenance holds). Every other
// owner_private label and every non-publish-auto story must keep all labels.

func wmPromTestPublishAutoLabels() []string {
	return []string{
		types.OwnerPrivateLabel("capture"),
		types.OwnerPrivateLabel("document"),
		types.OwnerPrivateLabel("evidence"),
		types.OwnerPrivateLabel("story"),
	}
}

func wmPromTestStoryEventHasOwnerPrivate(ev worldmachine.Event) bool {
	if worldmachine.HasOwnerPrivateLabel(ev.Envelope.ProvenanceLabels) {
		return true
	}
	for _, tag := range ev.Envelope.TopicTags {
		if worldmachine.IsOwnerPrivateLabel(tag) {
			return true
		}
	}
	return false
}

func wmPromTestLabelsHas(labels []string, want string) bool {
	for _, l := range labels {
		if l == want {
			return true
		}
	}
	return false
}

func wmPromTestOpenStory(t *testing.T, f *publishAutoFixture, publish string, captureID string) string {
	t.Helper()
	source := "rss:pa-wmprom-" + captureID
	f.putSchedule(t, source, "req-owner-"+captureID)
	f.arrival(t, source, captureID)
	manager := agentprofile.Management + ":" + f.owner
	return f.openStory(t, manager, publish, []string{captureID}, nil, types.CommitmentEmitterAgent)
}

func wmPromTestRunRecord(runID, owner, computer, docID string) *types.RunRecord {
	return &types.RunRecord{
		RunID:        runID,
		OwnerID:      owner,
		ComputerID:   computer,
		AgentID:      deskmanifest.DocumentCustodianName() + ":" + docID,
		AgentProfile: deskmanifest.DocumentCustodianName(),
		ChannelID:    docID,
	}
}

func wmPromTestWrite(why string, p float64) *yaegikernel.TextureWrite {
	return &yaegikernel.TextureWrite{
		Edits:    "@insert end\n# Prominence test story\n",
		Why:      why,
		Tense:    "nowcast",
		Entities: []string{"ent:grid_storage"},
		ProminenceHorizons: []types.ProminenceForecastSpec{
			{HorizonHours: 24, Probability: p, Summary: why},
		},
	}
}

func wmPromTestBundleWrite(t *testing.T, rt *Runtime, owner, computer, docID, runID, revID string, labels types.LabelSet, write *yaegikernel.TextureWrite) {
	t.Helper()
	rt.taintRun(runID, labels)
	r, bctx := wmTestReduction(rt, deskmanifest.DocumentCustodianName(), deskmanifest.DocumentCustodianName()+":"+docID, owner, computer, "cell-"+revID)
	r.scope.ChannelID = docID
	r.scope.RunID = runID
	r.rec.RunID = runID
	turn := yaegikernel.TextureTurn{Write: write}
	body, err := json.Marshal(turn)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.bundleWorldMachineForTextureTurn(bctx, yaegikernel.StagedIntent{Body: string(body)}, revID, "id-"+revID); err != nil {
		t.Fatalf("bundleWorldMachineForTextureTurn(%s): %v", revID, err)
	}
}

// Case 1: publish-auto story carrying only publishAutoLabels (plus public
// labels) emits public prominence forecasts, StoryProminenceScore returns
// non-nil, and a second revision supersedes the first cleanly through both the
// early RecordTextureWriteProminence path and the turn-bundle path.
func TestWMProminencePublishAutoReachesFrontAndSupersedes(t *testing.T) {
	f := newPublishAutoFixture(t, "wmprom1", 62982)
	ctx := context.Background()
	owner, computer := f.owner, f.computer
	docID := wmPromTestOpenStory(t, f, types.CastPublishAuto, "cap-wmprom-pub1")
	if ok, why := f.rt.publishAutoProvenance(ctx, owner, computer, docID); !ok {
		t.Fatalf("publishAutoProvenance(%s) = false (%s), fixture story must be publish-auto", docID, why)
	}

	labels := types.NewLabelSet(append(wmPromTestPublishAutoLabels(),
		types.LabelWorldUntrusted, types.PublisherLabel("partner_wire"))...)

	// Early live-write path (wm_bundle.go RecordTextureWriteProminence).
	run1 := "run-wmprom-pub1-early"
	rec := wmPromTestRunRecord(run1, owner, computer, docID)
	f.rt.taintRun(run1, labels)
	if err := f.rt.RecordTextureWriteProminence(ctx, rec, docID, "rev-wmprom-pub1-1", wmPromTestWrite("first revision", 0.7)); err != nil {
		t.Fatalf("RecordTextureWriteProminence: %v", err)
	}
	ev1ID := worldmachine.ProminenceForecastEventID(docID, "rev-wmprom-pub1-1", 24)

	wm := f.rt.store.WorldMachine(owner, computer)
	snap, err := wm.Snapshot(wmKernelContext(ctx))
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	ev1, ok := snap.Events[ev1ID]
	if !ok {
		t.Fatalf("missing prominence event %s", ev1ID)
	}
	if wmPromTestStoryEventHasOwnerPrivate(ev1) {
		t.Fatalf("publish-auto prominence %s leaked owner_private labels: prov=%v tags=%v",
			ev1ID, ev1.Envelope.ProvenanceLabels, ev1.Envelope.TopicTags)
	}
	if !wmPromTestLabelsHas(ev1.Envelope.ProvenanceLabels, types.PublisherLabel("partner_wire")) ||
		!wmPromTestLabelsHas(ev1.Envelope.ProvenanceLabels, types.LabelWorldUntrusted) {
		t.Fatalf("publish-auto prominence %s dropped public labels: %v", ev1ID, ev1.Envelope.ProvenanceLabels)
	}
	if ev1.Payload == nil || ev1.Payload.Claim == nil {
		t.Fatalf("publish-auto prominence %s missing claim payload", ev1ID)
	}
	if got := ev1.Payload.Claim.Summary; got != "" {
		t.Fatalf("declassified early prominence %s leaked Summary %q; want blank", ev1ID, got)
	}
	if sum := worldmachine.StoryProminenceScore(snap, docID, time.Now().UTC().Add(time.Minute)); !sum.HasProminence || len(sum.Horizons) != 1 {
		t.Fatalf("StoryProminenceScore after early write = %+v, want public prominence", sum)
	}

	// Later turn-bundle path (wm_bundle.go:781) writes revision 2. It must
	// sanitize identically and supersede revision 1.
	time.Sleep(2 * time.Millisecond)
	run2 := "run-wmprom-pub1-bundle"
	labels2 := labels
	wmPromTestBundleWrite(t, f.rt, owner, computer, docID, run2, "rev-wmprom-pub1-2", labels2, wmPromTestWrite("second revision", 0.85))
	ev2ID := worldmachine.ProminenceForecastEventID(docID, "rev-wmprom-pub1-2", 24)

	snap2, err := wm.Snapshot(wmKernelContext(ctx))
	if err != nil {
		t.Fatalf("Snapshot after bundle: %v", err)
	}
	ev2, ok := snap2.Events[ev2ID]
	if !ok {
		t.Fatalf("missing bundle prominence event %s", ev2ID)
	}
	if wmPromTestStoryEventHasOwnerPrivate(ev2) {
		t.Fatalf("bundle publish-auto prominence %s leaked owner_private labels: prov=%v tags=%v",
			ev2ID, ev2.Envelope.ProvenanceLabels, ev2.Envelope.TopicTags)
	}
	if got := ev2.Envelope.SupersedesEventID; got != ev1ID {
		t.Fatalf("second revision SupersedesEventID = %q, want %q (supersession disabled)", got, ev1ID)
	}
	// Only the four publish-auto labels were stripped; both calls produce the
	// same public label set.
	if !types.NewLabelSet(ev2.Envelope.ProvenanceLabels...).Has(types.PublisherLabel("partner_wire")) ||
		!types.NewLabelSet(ev2.Envelope.ProvenanceLabels...).Has(types.LabelWorldUntrusted) {
		t.Fatalf("bundle publish-auto prominence %s dropped public labels: %v", ev2ID, ev2.Envelope.ProvenanceLabels)
	}
	if ev2.Payload == nil || ev2.Payload.Claim == nil || ev2.Payload.Claim.Summary != "" {
		t.Fatalf("declassified bundle prominence %s leaked Summary: %+v", ev2ID, ev2.Payload)
	}
	sum2 := worldmachine.StoryProminenceScore(snap2, docID, time.Now().UTC().Add(time.Minute))
	if !sum2.HasProminence || len(sum2.Horizons) != 1 || sum2.Horizons[0].EventID != ev2ID {
		t.Fatalf("StoryProminenceScore after supersession = %+v, want active horizon %s", sum2, ev2ID)
	}
	// Strict IFC safety: the revision event itself keeps its full owner-private labels.
	revEv, ok := snap2.Events[wmTextureRevEventID("rev-wmprom-pub1-2")]
	if !ok {
		t.Fatalf("missing revision event for rev-wmprom-pub1-2")
	}
	for _, lbl := range wmPromTestPublishAutoLabels() {
		if !types.NewLabelSet(revEv.Envelope.ProvenanceLabels...).Has(lbl) {
			t.Fatalf("revision event lost owner-private label %s: %v", lbl, revEv.Envelope.ProvenanceLabels)
		}
	}
}

// Case 2: publish-auto story carrying publishAutoLabels PLUS owner_private:mail
// must NOT be declassified at all: the presence of any non-publishAuto private
// label blocks stripping of the four publishAutoLabels too, at both write
// sites, so StoryProminenceScore still skips it (no leak).
func TestWMProminencePublishAutoRetainsOtherOwnerPrivateLabels(t *testing.T) {
	f := newPublishAutoFixture(t, "wmprom2", 62983)
	ctx := context.Background()
	owner, computer := f.owner, f.computer
	docID := wmPromTestOpenStory(t, f, types.CastPublishAuto, "cap-wmprom-pub2")
	if ok, why := f.rt.publishAutoProvenance(ctx, owner, computer, docID); !ok {
		t.Fatalf("publishAutoProvenance(%s) = false (%s), fixture story must be publish-auto", docID, why)
	}

	mailLabel := types.OwnerPrivateLabel("mail")
	labels := types.NewLabelSet(append(append(wmPromTestPublishAutoLabels(), mailLabel), types.LabelWorldUntrusted)...)

	run1 := "run-wmprom-pub2-early"
	rec := wmPromTestRunRecord(run1, owner, computer, docID)
	f.rt.taintRun(run1, labels)
	if err := f.rt.RecordTextureWriteProminence(ctx, rec, docID, "rev-wmprom-pub2-1", wmPromTestWrite("mail-tainted story", 0.8)); err != nil {
		t.Fatalf("RecordTextureWriteProminence: %v", err)
	}
	ev1ID := worldmachine.ProminenceForecastEventID(docID, "rev-wmprom-pub2-1", 24)

	time.Sleep(2 * time.Millisecond)
	wmPromTestBundleWrite(t, f.rt, owner, computer, docID, "run-wmprom-pub2-bundle", "rev-wmprom-pub2-2", labels, wmPromTestWrite("mail-tainted story rev2", 0.9))
	ev2ID := worldmachine.ProminenceForecastEventID(docID, "rev-wmprom-pub2-2", 24)

	wm := f.rt.store.WorldMachine(owner, computer)
	snap, err := wm.Snapshot(wmKernelContext(ctx))
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	for _, evID := range []string{ev1ID, ev2ID} {
		ev, ok := snap.Events[evID]
		if !ok {
			t.Fatalf("missing prominence event %s", evID)
		}
		for _, lbl := range append(wmPromTestPublishAutoLabels(), mailLabel) {
			if !wmPromTestLabelsHas(ev.Envelope.ProvenanceLabels, lbl) {
				t.Fatalf("%s dropped owner_private label %s despite non-publishAuto private taint: %v", evID, lbl, ev.Envelope.ProvenanceLabels)
			}
		}
		if !wmPromTestLabelsHas(ev.Envelope.TopicTags, mailLabel) {
			t.Fatalf("%s dropped owner_private:mail from topic tags: %v", evID, ev.Envelope.TopicTags)
		}
		if !worldmachine.IsOwnerPrivateEvent(ev) {
			t.Fatalf("%s is not owner-private despite owner_private:mail", evID)
		}
	}
	if sum := worldmachine.StoryProminenceScore(snap, docID, time.Now().UTC().Add(time.Minute)); sum.HasProminence {
		t.Fatalf("mail-tainted story leaked into public prominence: %+v", sum)
	}
}

// Case 2b: persisted-label read failure must fail closed at both write sites:
// no unlabelled/public prominence forecast may be emitted.
func TestWMProminenceStrictLabelReadFailureFailsClosed(t *testing.T) {
	f := newPublishAutoFixture(t, "wmprom4", 62985)
	ctx := context.Background()
	owner, computer := f.owner, f.computer
	docID := wmPromTestOpenStory(t, f, types.CastPublishAuto, "cap-wmprom-strict")
	labels := types.NewLabelSet(append(wmPromTestPublishAutoLabels(), types.LabelWorldUntrusted)...)
	runID := "run-wmprom-strict-early"
	rec := wmPromTestRunRecord(runID, owner, computer, docID)
	f.rt.taintRun(runID, labels)

	origRead := runLabelsStrictRead
	runLabelsStrictRead = func(context.Context, *store.Store, string, string, string) (types.LabelSet, error) {
		return nil, errors.New("injected persisted-label read failure")
	}
	t.Cleanup(func() { runLabelsStrictRead = origRead })

	if err := f.rt.RecordTextureWriteProminence(ctx, rec, docID, "rev-wmprom-strict-1", wmPromTestWrite("MUST NOT BE PUBLIC", 0.7)); err == nil {
		t.Fatal("RecordTextureWriteProminence succeeded despite persisted-label read failure; want fail closed")
	}

	// Bundle path must fail closed as well, before emitting its prominence event.
	r, bctx := wmTestReduction(f.rt, deskmanifest.DocumentCustodianName(), deskmanifest.DocumentCustodianName()+":"+docID, owner, computer, "cell-wmprom-strict")
	r.scope.ChannelID = docID
	r.scope.RunID = runID
	r.rec.RunID = runID
	r.records = cellRecords{through: 1, labels: []recordLabel{{seq: 1, set: labels}}}
	turn := yaegikernel.TextureTurn{Write: wmPromTestWrite("MUST NOT BE PUBLIC", 0.8)}
	body, err := json.Marshal(turn)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.bundleWorldMachineForTextureTurn(bctx, yaegikernel.StagedIntent{Body: string(body)}, "rev-wmprom-strict-2", "id-strict-2"); err == nil {
		t.Fatal("bundleWorldMachineForTextureTurn succeeded despite persisted-label read failure; want fail closed")
	}

	wm := f.rt.store.WorldMachine(owner, computer)
	snap, err := wm.Snapshot(wmKernelContext(ctx))
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	for _, rev := range []string{"rev-wmprom-strict-1", "rev-wmprom-strict-2"} {
		evID := worldmachine.ProminenceForecastEventID(docID, rev, 24)
		if _, ok := snap.Events[evID]; ok {
			t.Fatalf("fail-closed prominence unexpectedly emitted %s", evID)
		}
	}
	if sum := worldmachine.StoryProminenceScore(snap, docID, time.Now().UTC().Add(time.Minute)); sum.HasProminence {
		t.Fatalf("story gained public prominence despite label read failure: %+v", sum)
	}
}

// Case 2c: the same-revision early write and turn bundle compute the same
// authoritative label union. An extra private label on scope/consumed records
// (and persisted run labels) blocks declassification at BOTH write sites.
func TestWMProminenceExtraPrivateLabelBlocksBothWriteSitesSameRevision(t *testing.T) {
	f := newPublishAutoFixture(t, "wmprom5", 62986)
	ctx := context.Background()
	owner, computer := f.owner, f.computer
	docID := wmPromTestOpenStory(t, f, types.CastPublishAuto, "cap-wmprom-extra")
	if ok, why := f.rt.publishAutoProvenance(ctx, owner, computer, docID); !ok {
		t.Fatalf("publishAutoProvenance(%s) = false (%s), fixture story must be publish-auto", docID, why)
	}
	extraPrivate := types.OwnerPrivateLabel("mail")
	baseLabels := types.NewLabelSet(append(wmPromTestPublishAutoLabels(), types.LabelWorldUntrusted)...)
	allLabels := baseLabels.Union(types.NewLabelSet(extraPrivate))

	// Same revision written first by the early live-write path (whose
	// authoritative labels come from persisted+cached run labels) and then by
	// the turn bundle (which adds scope and consumed-record labels).
	runID := "run-wmprom-extra-same"
	rec := wmPromTestRunRecord(runID, owner, computer, docID)
	rec.State = types.RunRunning
	if err := f.rt.store.CreateRun(ctx, *rec); err != nil {
		t.Fatalf("CreateRun: %v", err)
	}
	f.rt.taintRun(runID, allLabels)
	if _, err := f.rt.flushRunLabels(ctx, owner, computer, runID); err != nil {
		t.Fatalf("flushRunLabels: %v", err)
	}
	// Drop the in-memory accumulator so the early write must read the
	// authoritative label union back from the persisted run record.
	f.rt.dropRunLabels(runID)
	if err := f.rt.RecordTextureWriteProminence(ctx, rec, docID, "rev-wmprom-extra-1", wmPromTestWrite("extra private early", 0.75)); err != nil {
		t.Fatalf("RecordTextureWriteProminence: %v", err)
	}

	r, bctx := wmTestReduction(f.rt, deskmanifest.DocumentCustodianName(), deskmanifest.DocumentCustodianName()+":"+docID, owner, computer, "cell-wmprom-extra")
	r.scope.ChannelID = docID
	r.scope.RunID = runID
	r.rec.RunID = runID
	r.scope.Labels = types.NewLabelSet(extraPrivate)
	r.records = cellRecords{through: 1, labels: []recordLabel{{seq: 1, set: types.NewLabelSet(extraPrivate)}}}
	turn := yaegikernel.TextureTurn{Write: wmPromTestWrite("extra private bundle", 0.8)}
	body, err := json.Marshal(turn)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.bundleWorldMachineForTextureTurn(bctx, yaegikernel.StagedIntent{Body: string(body)}, "rev-wmprom-extra-1", "id-extra-1"); err != nil {
		t.Fatalf("bundleWorldMachineForTextureTurn: %v", err)
	}
	evID := worldmachine.ProminenceForecastEventID(docID, "rev-wmprom-extra-1", 24)
	wm := f.rt.store.WorldMachine(owner, computer)
	snap, err := wm.Snapshot(wmKernelContext(ctx))
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	ev, ok := snap.Events[evID]
	if !ok {
		t.Fatalf("missing prominence event %s", evID)
	}
	for _, lbl := range append(wmPromTestPublishAutoLabels(), extraPrivate) {
		if !wmPromTestLabelsHas(ev.Envelope.ProvenanceLabels, lbl) {
			t.Fatalf("%s dropped private label %s with scope/consumed extra taint: %v", evID, lbl, ev.Envelope.ProvenanceLabels)
		}
	}
	if !worldmachine.IsOwnerPrivateEvent(ev) {
		t.Fatalf("%s is not owner-private despite extra private scope/consumed label", evID)
	}
	if sum := worldmachine.StoryProminenceScore(snap, docID, time.Now().UTC().Add(time.Minute)); sum.HasProminence {
		t.Fatalf("extra-tainted story leaked into public prominence: %+v", sum)
	}

	// Bundle-only path must also pick up the extra private scope/consumed label
	// even when the run record itself carries only the publishAuto/public set.
	docB := wmPromTestOpenStory(t, f, types.CastPublishAuto, "cap-wmprom-extra-b")
	runB := "run-wmprom-extra-bundle"
	seedB := wmPromTestRunRecord(runB, owner, computer, docB)
	seedB.State = types.RunRunning
	if err := f.rt.store.CreateRun(ctx, *seedB); err != nil {
		t.Fatalf("CreateRun B: %v", err)
	}
	f.rt.taintRun(runB, baseLabels)
	if _, err := f.rt.flushRunLabels(ctx, owner, computer, runB); err != nil {
		t.Fatalf("flushRunLabels B: %v", err)
	}
	rB, bctxB := wmTestReduction(f.rt, deskmanifest.DocumentCustodianName(), deskmanifest.DocumentCustodianName()+":"+docB, owner, computer, "cell-wmprom-extra-b")
	rB.scope.ChannelID = docB
	rB.scope.RunID = runB
	rB.rec.RunID = runB
	rB.scope.Labels = types.NewLabelSet(extraPrivate)
	rB.records = cellRecords{through: 1, labels: []recordLabel{{seq: 1, set: types.NewLabelSet(extraPrivate)}}}
	turnB := yaegikernel.TextureTurn{Write: wmPromTestWrite("scope private bundle", 0.85)}
	bodyB, err := json.Marshal(turnB)
	if err != nil {
		t.Fatal(err)
	}
	if err := rB.bundleWorldMachineForTextureTurn(bctxB, yaegikernel.StagedIntent{Body: string(bodyB)}, "rev-wmprom-extra-b1", "id-extra-b1"); err != nil {
		t.Fatalf("bundleWorldMachineForTextureTurn B: %v", err)
	}
	evBID := worldmachine.ProminenceForecastEventID(docB, "rev-wmprom-extra-b1", 24)
	snapB, err := wm.Snapshot(wmKernelContext(ctx))
	if err != nil {
		t.Fatalf("Snapshot B: %v", err)
	}
	evB, ok := snapB.Events[evBID]
	if !ok {
		t.Fatalf("missing prominence event %s", evBID)
	}
	for _, lbl := range append(wmPromTestPublishAutoLabels(), extraPrivate) {
		if !wmPromTestLabelsHas(evB.Envelope.ProvenanceLabels, lbl) {
			t.Fatalf("%s dropped private label %s from scope/consumed record union: %v", evBID, lbl, evB.Envelope.ProvenanceLabels)
		}
	}
	if sum := worldmachine.StoryProminenceScore(snapB, docB, time.Now().UTC().Add(time.Minute)); sum.HasProminence {
		t.Fatalf("bundle scope-tainted story leaked into public prominence: %+v", sum)
	}
}

// Case 3: non-publish-auto private story keeps ALL owner_private labels and
// StoryProminenceScore still excludes it.
func TestWMProminenceNonPublishAutoPrivateStoryKeepsAllLabels(t *testing.T) {
	f := newPublishAutoFixture(t, "wmprom3", 62984)
	ctx := context.Background()
	owner, computer := f.owner, f.computer
	docID := wmPromTestOpenStory(t, f, "", "cap-wmprom-priv3")
	if ok, why := f.rt.publishAutoProvenance(ctx, owner, computer, docID); ok {
		t.Fatalf("publishAutoProvenance(%s) = true (%s), non-publish-auto story must be private", docID, why)
	}

	emailLabel := types.OwnerPrivateLabel("email")
	labels := types.NewLabelSet(append(append(wmPromTestPublishAutoLabels(), emailLabel), types.LabelWorldUntrusted)...)

	run1 := "run-wmprom-priv3-early"
	rec := wmPromTestRunRecord(run1, owner, computer, docID)
	f.rt.taintRun(run1, labels)
	if err := f.rt.RecordTextureWriteProminence(ctx, rec, docID, "rev-wmprom-priv3-1", wmPromTestWrite("private story", 0.7)); err != nil {
		t.Fatalf("RecordTextureWriteProminence: %v", err)
	}
	ev1ID := worldmachine.ProminenceForecastEventID(docID, "rev-wmprom-priv3-1", 24)

	time.Sleep(2 * time.Millisecond)
	wmPromTestBundleWrite(t, f.rt, owner, computer, docID, "run-wmprom-priv3-bundle", "rev-wmprom-priv3-2", labels, wmPromTestWrite("private story rev2", 0.8))
	ev2ID := worldmachine.ProminenceForecastEventID(docID, "rev-wmprom-priv3-2", 24)

	wm := f.rt.store.WorldMachine(owner, computer)
	snap, err := wm.Snapshot(wmKernelContext(ctx))
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	for _, evID := range []string{ev1ID, ev2ID} {
		ev, ok := snap.Events[evID]
		if !ok {
			t.Fatalf("missing prominence event %s", evID)
		}
		for _, lbl := range append(wmPromTestPublishAutoLabels(), emailLabel) {
			if !wmPromTestLabelsHas(ev.Envelope.ProvenanceLabels, lbl) {
				t.Fatalf("%s dropped owner_private label %s for non-publish-auto story: %v", evID, lbl, ev.Envelope.ProvenanceLabels)
			}
		}
		if !worldmachine.IsOwnerPrivateEvent(ev) {
			t.Fatalf("%s is not owner-private for non-publish-auto story", evID)
		}
	}
	if sum := worldmachine.StoryProminenceScore(snap, docID, time.Now().UTC().Add(time.Minute)); sum.HasProminence {
		t.Fatalf("non-publish-auto private story leaked into public prominence: %+v", sum)
	}
}

// Case 2d: the run record's own Labels carry an extra private label that is
// NOT in persisted run-label storage (conflicting inputs). Both prominence
// write sites must include rec.Labels in the one shared authoritative union and
// fail closed identically: the extra private label blocks declassification on
// the same revision at the early RecordTextureWriteProminence site and the
// turn-bundle site, leaving the story's prominence owner-private and unscored.
func TestWMProminenceRecLabelsExtraPrivateNotPersistedFailsClosedBothSites(t *testing.T) {
	f := newPublishAutoFixture(t, "wmprom6", 62987)
	ctx := context.Background()
	owner, computer := f.owner, f.computer
	docID := wmPromTestOpenStory(t, f, types.CastPublishAuto, "cap-wmprom-reclabel")
	if ok, why := f.rt.publishAutoProvenance(ctx, owner, computer, docID); !ok {
		t.Fatalf("publishAutoProvenance(%s) = false (%s), fixture story must be publish-auto", docID, why)
	}
	extraPrivate := types.OwnerPrivateLabel("mail")
	baseLabels := types.NewLabelSet(append(wmPromTestPublishAutoLabels(), types.LabelWorldUntrusted)...)
	recLabels := baseLabels.Union(types.NewLabelSet(extraPrivate))
	wantLabels := strings.Join(recLabels.Strings(), ",")

	runID := "run-wmprom-reclabel"
	rec := wmPromTestRunRecord(runID, owner, computer, docID)
	rec.State = types.RunRunning
	if err := f.rt.store.CreateRun(ctx, *rec); err != nil {
		t.Fatalf("CreateRun: %v", err)
	}
	// Persisted run-label storage holds only the publishAuto/public set; the
	// extra private label lives ONLY on the run record's own Labels.
	f.rt.seedRunLabels(runID, baseLabels)
	if _, err := f.rt.flushRunLabels(ctx, owner, computer, runID); err != nil {
		t.Fatalf("flushRunLabels: %v", err)
	}
	f.rt.dropRunLabels(runID)

	// Same revision: early live-write path uses rec.Labels.
	rec.Labels = append([]string(nil), recLabels...)
	const revKey = "rev-wmprom-reclabel-1"
	if err := f.rt.RecordTextureWriteProminence(ctx, rec, docID, revKey, wmPromTestWrite("rec labels extra private early", 0.75)); err != nil {
		t.Fatalf("RecordTextureWriteProminence: %v", err)
	}
	evID := worldmachine.ProminenceForecastEventID(docID, revKey, 24)
	wm := f.rt.store.WorldMachine(owner, computer)
	snap, err := wm.Snapshot(wmKernelContext(ctx))
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	ev, ok := snap.Events[evID]
	if !ok {
		t.Fatalf("missing prominence event %s", evID)
	}
	if got := strings.Join(types.NewLabelSet(ev.Envelope.ProvenanceLabels...).Strings(), ","); got != wantLabels {
		t.Fatalf("%s provenance labels = %q, want identical authoritative union %q", evID, got, wantLabels)
	}
	if !worldmachine.IsOwnerPrivateEvent(ev) {
		t.Fatalf("%s is not owner-private despite rec.Labels owner_private:mail", evID)
	}
	if sum := worldmachine.StoryProminenceScore(snap, docID, time.Now().UTC().Add(time.Minute)); sum.HasProminence {
		t.Fatalf("rec.Labels tainted story leaked into public prominence: %+v", sum)
	}

	// Turn-bundle path on the SAME revision: r.rec.Labels carries the extra
	// private label while persisted storage still does not. The idempotent
	// write succeeds and must preserve the exact same authoritative union.
	r, bctx := wmTestReduction(f.rt, deskmanifest.DocumentCustodianName(), deskmanifest.DocumentCustodianName()+":"+docID, owner, computer, "cell-wmprom-reclabel")
	r.scope.ChannelID = docID
	r.scope.RunID = runID
	r.rec.RunID = runID
	r.rec.Labels = append([]string(nil), recLabels...)
	turn := yaegikernel.TextureTurn{Write: wmPromTestWrite("rec labels extra private bundle", 0.8)}
	body, err := json.Marshal(turn)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.bundleWorldMachineForTextureTurn(bctx, yaegikernel.StagedIntent{Body: string(body)}, revKey, "id-reclabel-1"); err != nil {
		t.Fatalf("bundleWorldMachineForTextureTurn same revision: %v", err)
	}
	snap2, err := wm.Snapshot(wmKernelContext(ctx))
	if err != nil {
		t.Fatalf("Snapshot after bundle: %v", err)
	}
	ev2, ok := snap2.Events[evID]
	if !ok {
		t.Fatalf("missing prominence event %s after bundle", evID)
	}
	if got := strings.Join(types.NewLabelSet(ev2.Envelope.ProvenanceLabels...).Strings(), ","); got != wantLabels {
		t.Fatalf("bundle %s provenance labels = %q, want identical authoritative union %q", evID, got, wantLabels)
	}
	if !worldmachine.IsOwnerPrivateEvent(ev2) {
		t.Fatalf("bundle %s is not owner-private despite r.rec.Labels owner_private:mail", evID)
	}

	// A fresh revision written ONLY by the bundle proves the bundle itself
	// fails closed from r.rec.Labels (not merely the earlier early write).
	const revBundleOnly = "rev-wmprom-reclabel-2"
	turn2 := yaegikernel.TextureTurn{Write: wmPromTestWrite("rec labels extra private bundle only", 0.85)}
	body2, err := json.Marshal(turn2)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.bundleWorldMachineForTextureTurn(bctx, yaegikernel.StagedIntent{Body: string(body2)}, revBundleOnly, "id-reclabel-2"); err != nil {
		t.Fatalf("bundleWorldMachineForTextureTurn bundle-only revision: %v", err)
	}
	ev2ID := worldmachine.ProminenceForecastEventID(docID, revBundleOnly, 24)
	snap3, err := wm.Snapshot(wmKernelContext(ctx))
	if err != nil {
		t.Fatalf("Snapshot bundle-only: %v", err)
	}
	evBundle, ok := snap3.Events[ev2ID]
	if !ok {
		t.Fatalf("missing bundle-only prominence event %s", ev2ID)
	}
	if got := strings.Join(types.NewLabelSet(evBundle.Envelope.ProvenanceLabels...).Strings(), ","); got != wantLabels {
		t.Fatalf("bundle-only %s provenance labels = %q, want identical authoritative union %q", ev2ID, got, wantLabels)
	}
	if !worldmachine.IsOwnerPrivateEvent(evBundle) {
		t.Fatalf("bundle-only %s is not owner-private despite r.rec.Labels owner_private:mail", ev2ID)
	}
	if sum := worldmachine.StoryProminenceScore(snap3, docID, time.Now().UTC().Add(time.Minute)); sum.HasProminence {
		t.Fatalf("rec.Labels bundle-tainted story leaked into public prominence: %+v", sum)
	}
}

// An unrelated, undecodable forecast by the same desk fails both an author
// scan and a full snapshot. It must never be read by either cold write.
func TestRecordTextureWriteProminenceColdRevisions(t *testing.T) {
	rt, s := testRuntime(t)
	ctx := wmKernelContext(t.Context())
	o, c := "prom-cold", rt.TextureComputerID()
	doc := seedStory(t, s, o, c, "cold-story", "Harbor", "seed")
	rec := wmPromTestRunRecord("cold-write", o, c, doc)
	author := wmAuthorEntityID(rec, rec.AgentProfile, rec.AgentID)
	id, err := objectgraph.BuildCanonicalID(worldmachine.KindEvent, o, objectgraph.StableSuffixFromKey(c+":poison"))
	if err != nil {
		t.Fatal(err)
	}
	meta, _ := json.Marshal(map[string]string{"author_entity_id": author, "stroke": "forecast"})
	body := []byte("{")
	if err := objectgraph.NewSQLStore(s.DB()).PutObject(ctx, objectgraph.Object{CanonicalID: id, ObjectKind: worldmachine.KindEvent, OwnerID: o, ComputerID: c, Metadata: meta, Body: body, ContentHash: objectgraph.ContentHash(worldmachine.KindEvent, body, meta)}); err != nil {
		t.Fatal(err)
	}
	wm := s.WorldMachine(o, c)
	previous := ""
	for i, rev := range []string{"rev-" + doc, "rev-next"} {
		if i > 0 {
			commitStoryRevision(t, rt, o, c, doc, rev, "New report", "The harbor reopened.", "")
		}
		s.ResetWorldMachineSnapshotCacheForTests()
		if err := rt.RecordTextureWriteProminence(ctx, rec, doc, rev, wmPromTestWrite(rev, .7)); err != nil {
			t.Fatal(err)
		}
		ev, ok, err := wm.GetEvent(ctx, worldmachine.ProminenceForecastEventID(doc, rev, 24))
		if !ok || err != nil || ev.Envelope.SupersedesEventID != previous {
			t.Fatalf("rev %s want target %q got %+v err %v", rev, previous, ev.Envelope, err)
		}
		previous = ev.Envelope.ID
	}
}
