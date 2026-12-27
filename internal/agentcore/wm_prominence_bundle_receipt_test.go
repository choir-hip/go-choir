package agentcore

// Turn-bundle mapping diagnostics, failure list first. These are controls on
// current behavior (expected to pass), not the revision-basis regressions of
// internal/textureowner.
//
//  1. The bundle keys on something other than the receipt's revision_id and
//     stores a second forecast set for one revision.
//  2. The duplicate replaces the early write's stored event.
//  3. A duplicate record's returned events are taken for stored state: they
//     are rebuilt from the second input.
//  4. A receipt without revision_id falls back to the turn's idempotency key,
//     so one revision gets two forecast ids, the second superseding the first.
//  5. Either emission changes the story's settled calibration.
//
// The committer here is a stand-in that performs the early write and chooses
// the receipt; wm_prominence_bundle_cell_test.go runs the real one.

import (
	"context"
	"encoding/json"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/committer"
	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
	"github.com/yusefmosiah/go-choir/internal/yaegikernel"
)

const bundleDiagTopic = "ent:grid_storage"

func bundleDiagContext() context.Context {
	return objectgraph.WithWriter(objectgraph.WithReader(context.Background(), objectgraph.WriterKernel), objectgraph.WriterKernel)
}

func bundleDiagRecord(t *testing.T, wm *worldmachine.Store, docID, revisionKey string, probability float64, at time.Time) []worldmachine.Event {
	t.Helper()
	out, err := worldmachine.RecordStoryProminenceForecasts(bundleDiagContext(), wm, worldmachine.StoryProminenceInput{
		StoryDocID: docID, RevisionKey: revisionKey, AuthorEntityID: "entity:bundle-diag",
		TopicalEntities: []string{bundleDiagTopic}, CreatedAt: at,
		Items: []worldmachine.ProminenceForecastItem{{HorizonHours: 24, Probability: probability}},
	})
	if err != nil {
		t.Fatalf("record %s: %v", revisionKey, err)
	}
	return out
}

func bundleDiagSnapshot(t *testing.T, wm *worldmachine.Store) *worldmachine.Snapshot {
	t.Helper()
	snap, err := wm.Snapshot(bundleDiagContext())
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	return snap
}

func assertBundleDiagCalibration(t *testing.T, snap *worldmachine.Snapshot, docID string) {
	t.Helper()
	sum := worldmachine.StoryProminenceScore(snap, docID, time.Now().UTC())
	// One settled miss at p=0.9 damps the current p=0.6 forecast.
	want := 0.6 * (1 - 0.2*0.81)
	if sum.SettledCount != 1 || math.Abs(sum.MeanBrier-0.81) > 1e-9 || math.Abs(sum.Score-want) > 1e-9 {
		t.Fatalf("settled=%d brier=%v score=%v, want 1, 0.81, %v", sum.SettledCount, sum.MeanBrier, sum.Score, want)
	}
}

func TestProminenceDuplicateRecordReturnsRebuiltNotStoredEvents(t *testing.T) {
	rt, _ := testRuntime(t)
	wm := rt.store.WorldMachine("owner-bundle-return", "comp-bundle-return")
	first := time.Now().UTC().Add(-time.Hour)
	bundleDiagRecord(t, wm, "doc-return", "rev-1", 0.6, first)
	returned := bundleDiagRecord(t, wm, "doc-return", "rev-1", 0.1, first.Add(time.Minute))
	id := worldmachine.ProminenceForecastEventID("doc-return", "rev-1", 24)
	stored, ok := bundleDiagSnapshot(t, wm).Events[id]
	if !ok || stored.Payload == nil || stored.Payload.Claim == nil {
		t.Fatalf("stored event %s = %+v", id, stored)
	}
	if len(returned) != 1 || returned[0].Envelope.ID != id || returned[0].Payload.Claim.Probability != 0.1 {
		t.Fatalf("returned = %+v, want one rebuilt event at 0.1", returned)
	}
	if stored.Payload.Claim.Probability != 0.6 || !stored.Envelope.CreatedAt.Equal(first) || returned[0].Envelope.CreatedAt.Equal(first) {
		t.Fatalf("stored p=%v at %v, returned at %v; want the first write stored", stored.Payload.Claim.Probability, stored.Envelope.CreatedAt, returned[0].Envelope.CreatedAt)
	}
}

func TestWMBundleProminenceKeyFollowsTheCommitReceipt(t *testing.T) {
	for _, tc := range []struct {
		name, receipt string
		fallback      bool
	}{
		{name: "revision-id", receipt: `{"revision_id":"rev-early"}`},
		{name: "empty-receipt", receipt: "", fallback: true},
		{name: "receipt-without-revision-id", receipt: `{}`, fallback: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rt, _ := testRuntime(t)
			owner, computer, docID := "owner-bundle-key", "comp-bundle-key", "doc-bundle-key"
			wm := rt.store.WorldMachine(owner, computer)
			bundleDiagRecord(t, wm, docID, "rev-old", 0.9, time.Now().UTC().Add(-time.Minute))
			oldID := worldmachine.ProminenceForecastEventID(docID, "rev-old", 24)
			if _, err := wm.SettleAtHorizon(bundleDiagContext(), oldID, time.Now().UTC().Add(30*24*time.Hour)); err != nil {
				t.Fatalf("settle: %v", err)
			}

			agentID := deskmanifest.DocumentCustodianName() + ":" + docID
			r, ctx := wmTestReduction(rt, deskmanifest.DocumentCustodianName(), agentID, owner, computer, "cell-bundle-key")
			write := &yaegikernel.TextureWrite{
				Edits: "@insert end\nx\n", Why: "bundle key", Entities: []string{bundleDiagTopic},
				ProminenceHorizons: []types.ProminenceForecastSpec{{HorizonHours: 24, Probability: 0.6}},
			}
			var identity string
			dispose, err := rt.Committers().Register(TextureRevisionKind, committer.Func(func(ctx context.Context, rec *types.RunRecord, _, revisionIdentity string) (string, error) {
				identity = revisionIdentity
				return tc.receipt, rt.RecordTextureWriteProminence(ctx, rec, docID, "rev-early", write)
			}))
			if err != nil {
				t.Fatalf("register committer: %v", err)
			}
			t.Cleanup(dispose)
			body, err := json.Marshal(yaegikernel.TextureTurn{Write: write})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := r.commitTextureAuthorIntent(ctx, yaegikernel.StagedIntent{LocalID: "tray-1", Kind: yaegikernel.IntentTextureTurn, Body: string(body)}); err != nil {
				t.Fatalf("commit: %v", err)
			}
			if !strings.HasPrefix(identity, "rlm:cell-bundle-key:tray-1:") {
				t.Fatalf("identity = %q", identity)
			}

			snap := bundleDiagSnapshot(t, wm)
			earlyID := worldmachine.ProminenceForecastEventID(docID, "rev-early", 24)
			fallbackID := worldmachine.ProminenceForecastEventID(docID, identity, 24)
			early, ok := snap.Events[earlyID]
			if !ok {
				t.Fatalf("missing early forecast %s", earlyID)
			}
			key := "rev-early"
			if tc.fallback {
				key = identity
			}
			revEvent, ok := snap.Events[wmTextureRevEventID(key)]
			if !ok {
				t.Fatalf("the bundle did not run under key %q", key)
			}
			// The bundle stamps one time on all it emits: an earlier forecast
			// is the early write's, not the bundle's.
			if !early.Envelope.CreatedAt.Before(revEvent.Envelope.CreatedAt) {
				t.Fatalf("early forecast at %v, bundle at %v", early.Envelope.CreatedAt, revEvent.Envelope.CreatedAt)
			}
			second, has := snap.Events[fallbackID]
			switch {
			case !tc.fallback && has:
				t.Fatalf("second forecast %s stored beside the revision's", fallbackID)
			case tc.fallback && !has:
				t.Fatalf("missing fallback forecast %s", fallbackID)
			case tc.fallback && (second.Envelope.SupersedesEventID != earlyID || !second.Envelope.CreatedAt.Equal(revEvent.Envelope.CreatedAt)):
				t.Fatalf("fallback supersedes %q at %v, want %q at %v", second.Envelope.SupersedesEventID, second.Envelope.CreatedAt, earlyID, revEvent.Envelope.CreatedAt)
			}
			assertBundleDiagCalibration(t, snap, docID)
		})
	}
}
