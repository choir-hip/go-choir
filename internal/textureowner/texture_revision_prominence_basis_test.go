package textureowner

// Revision prominence basis failure list, written before any fix:
// docs/problems/revision-get-serves-the-storys-present-prominence-2026-12-27.md
//
// A revision is immutable, so the prominence served with it must be the score
// in force when its forecasts were persisted. Every test records through the
// live write path (Runtime.RecordTextureWriteProminence), reads through the
// real revision GET handlers, and takes its reference from the real scorer
// immediately after the write. Each perturbation asserts that the story's
// present score really moved, so a red GET assertion is not a setup accident.

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/agentcore"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
	"github.com/yusefmosiah/go-choir/internal/yaegikernel"
)

const basisWait = 5 * time.Second

var basisRoutes = []string{"public", "internal"}

var basisTopics = []string{"ent:grid_storage"}

type basisFixture struct {
	core    *agentcore.Runtime
	handler *Handler
	start   types.StartLifecycleRequest
	head    string
	seq     int
}

func newBasisFixture(t *testing.T) *basisFixture {
	t.Helper()
	core, handler := testAPISetup(t)
	core.SetDispatchActor(func(context.Context, string, string, string, string, string, string, string) error {
		return nil
	})
	start := startObservationLifecycle(t, core.Store())
	return &basisFixture{core: core, handler: handler, start: start, head: start.InitialRevision.RevisionID}
}

// revise commits one immutable revision through the public revisions route.
func (f *basisFixture) revise(t *testing.T) string {
	t.Helper()
	f.seq++
	snap, err := f.core.Store().GetLifecycleSnapshot(t.Context(), f.start.OwnerID, f.start.ComputerID, f.start.TrajectoryID)
	if err != nil {
		t.Fatalf("lifecycle snapshot: %v", err)
	}
	bodyDoc, sourceEntities := runtimeStructuredRevisionFixture(t)
	req := textureRequest(t, http.MethodPost, "/api/texture/documents/"+f.start.InitialDocument.DocID+"/revisions", textureCreateRevisionRequest{
		BodyDoc: bodyDoc, SourceEntities: sourceEntities, ParentRevisionID: f.head,
		IdempotencyKey:           fmt.Sprintf("prominence-basis-%d", f.seq),
		ExpectedLifecycleVersion: snap.Trajectory.LifecycleVersion,
	})
	w := httptest.NewRecorder()
	f.handler.HandleTextureRevisions(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("create revision %d: status=%d body=%s", f.seq, w.Code, w.Body.String())
	}
	var created textureRevisionResponse
	if err := json.NewDecoder(w.Body).Decode(&created); err != nil {
		t.Fatalf("decode revision %d: %v", f.seq, err)
	}
	if created.RevisionID == "" || created.RevisionID == f.head {
		t.Fatalf("revision %d id = %q, want a new revision", f.seq, created.RevisionID)
	}
	f.head = created.RevisionID
	return created.RevisionID
}

func (f *basisFixture) write(revisionID string, probability float64, entities []string, labels ...string) error {
	docID := f.start.InitialDocument.DocID
	rec := &types.RunRecord{
		RunID: "run-basis-" + revisionID, OwnerID: f.start.OwnerID, ComputerID: f.start.ComputerID,
		AgentID: "texture:" + docID, AgentProfile: "texture", ChannelID: docID, Labels: labels,
	}
	return f.core.RecordTextureWriteProminence(context.Background(), rec, docID, revisionID, &yaegikernel.TextureWrite{
		Why: "prominence basis", Tense: "nowcast", Entities: entities,
		ProminenceHorizons: []types.ProminenceForecastSpec{{HorizonHours: 24, Probability: probability, Summary: "basis"}},
	})
}

func (f *basisFixture) mustWrite(t *testing.T, revisionID string, probability float64, entities []string, labels ...string) {
	t.Helper()
	if err := f.write(revisionID, probability, entities, labels...); err != nil {
		t.Fatalf("record prominence for %s: %v", revisionID, err)
	}
}

func basisKernel() context.Context {
	return objectgraph.WithWriter(objectgraph.WithReader(context.Background(), objectgraph.WriterKernel), objectgraph.WriterKernel)
}

func (f *basisFixture) wm() *worldmachine.Store {
	return f.core.Store().WorldMachine(f.start.OwnerID, f.start.ComputerID)
}

// present is the story's score now, from the real scorer.
func (f *basisFixture) present(t *testing.T) float64 {
	t.Helper()
	snap, err := f.wm().Snapshot(basisKernel())
	if err != nil {
		t.Fatalf("world-machine snapshot: %v", err)
	}
	sum := worldmachine.StoryProminenceScore(snap, f.start.InitialDocument.DocID, time.Now().UTC())
	if !sum.HasProminence {
		t.Fatal("precondition: story has no prominence")
	}
	return sum.Score
}

func (f *basisFixture) requireMoved(t *testing.T, from float64) {
	t.Helper()
	if now := f.present(t); math.Abs(now-from) < 0.01 {
		t.Fatalf("precondition: present story score %v did not move from %v", now, from)
	}
}

func (f *basisFixture) settle(t *testing.T, revisionID string) {
	t.Helper()
	id := worldmachine.ProminenceForecastEventID(f.start.InitialDocument.DocID, revisionID, 24)
	if _, err := f.wm().SettleAtHorizon(basisKernel(), id, time.Now().UTC().Add(30*24*time.Hour)); err != nil {
		t.Fatalf("settle %s: %v", id, err)
	}
}

func (f *basisFixture) get(t *testing.T, route, revisionID string) *float64 {
	t.Helper()
	path := textureRevisionsPathPrefix + revisionID
	if route == "internal" {
		path = "/internal/texture/revisions/" + revisionID
	}
	req := textureRequest(t, http.MethodGet, path, nil)
	req.Header.Set("X-Authenticated-User", f.start.OwnerID)
	w := httptest.NewRecorder()
	if route == "internal" {
		req.Header.Set("X-Internal-Caller", "true")
		f.handler.HandleInternalTextureRevision(w, req)
	} else {
		f.handler.HandleTextureRevision(w, req)
	}
	return decodeBasisResponse(t, route, revisionID, w.Code, w.Body.Bytes())
}

func decodeBasisResponse(t *testing.T, route, revisionID string, code int, body []byte) *float64 {
	t.Helper()
	if code != http.StatusOK {
		t.Fatalf("GET %s %s: status=%d body=%s", route, revisionID, code, body)
	}
	var resp struct {
		RevisionID string   `json:"revision_id"`
		Prominence *float64 `json:"prominence"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		t.Fatalf("GET %s %s: decode: %v", route, revisionID, err)
	}
	if resp.RevisionID != revisionID {
		t.Fatalf("GET %s returned revision %q, want %q", route, resp.RevisionID, revisionID)
	}
	return resp.Prominence
}

func (f *basisFixture) assertScore(t *testing.T, revisionID string, want float64) {
	t.Helper()
	for _, route := range basisRoutes {
		got := f.get(t, route, revisionID)
		if got == nil {
			t.Errorf("GET %s %s omitted prominence, want %v", route, revisionID, want)
		} else if math.Abs(*got-want) > 1e-9 {
			t.Errorf("GET %s %s prominence=%v, want %v", route, revisionID, *got, want)
		}
	}
}

func (f *basisFixture) assertNoScore(t *testing.T, revisionID string) {
	t.Helper()
	for _, route := range basisRoutes {
		if got := f.get(t, route, revisionID); got != nil {
			t.Errorf("GET %s %s prominence=%v, want the field absent", route, revisionID, *got)
		}
	}
}

// scoredRevision commits a revision, records its forecast and captures the
// reference score in force at that moment.
func (f *basisFixture) scoredRevision(t *testing.T, probability float64) (string, float64) {
	t.Helper()
	id := f.revise(t)
	f.mustWrite(t, id, probability, basisTopics)
	return id, f.present(t)
}

func TestRevisionBasisDelayedGETAfterLaterRevision(t *testing.T) {
	f := newBasisFixture(t)
	a, refA := f.scoredRevision(t, 0.2)
	f.assertScore(t, a, refA)
	b, refB := f.scoredRevision(t, 0.9)
	f.requireMoved(t, refA)
	f.assertScore(t, b, refB)
	f.assertScore(t, a, refA)
}

func TestRevisionBasisSurvivesLaterSettlement(t *testing.T) {
	f := newBasisFixture(t)
	a, refA := f.scoredRevision(t, 0.6)
	f.settle(t, a)
	f.requireMoved(t, refA)
	f.assertScore(t, a, refA)
}

func TestRevisionBasisSurvivesLateSource(t *testing.T) {
	f := newBasisFixture(t)
	a, refA := f.scoredRevision(t, 0.2)
	ctx := basisKernel()
	src := worldmachine.Source{
		ID: "src-basis-late", ArrivedAt: time.Now().UTC(), BodyRef: "body:basis-late",
		OriginPublisher: "outlet.example", Mentions: basisTopics,
	}
	if err := f.wm().Arrive(ctx, src); err != nil {
		t.Fatalf("arrive: %v", err)
	}
	const outcome = "wm:basis:outcome-late"
	if err := f.wm().OpenOutcomeEvent(ctx, worldmachine.Event{Envelope: worldmachine.EventEnvelope{
		ID: outcome, AuthorEntityID: worldmachine.CaptureDeskEntityID, Stroke: worldmachine.StrokeOutcome,
		Tense: worldmachine.TenseNowcast, BackingKind: worldmachine.BackingSources,
		InterventionMode: worldmachine.InterventionBaseline, CreatedAt: src.ArrivedAt,
	}}); err != nil {
		t.Fatalf("open outcome: %v", err)
	}
	if err := f.wm().Attach(ctx, src.ID, outcome, worldmachine.CaptureDeskEntityID, src.ArrivedAt); err != nil {
		t.Fatalf("attach: %v", err)
	}
	f.requireMoved(t, refA)
	f.assertScore(t, a, refA)
}

func TestRevisionBasisKeepsHistoricalCalibration(t *testing.T) {
	f := newBasisFixture(t)
	old, _ := f.scoredRevision(t, 0.9)
	f.settle(t, old) // lapsed: a miss that damps every later score on this story
	a, refA := f.scoredRevision(t, 0.6)
	if math.Abs(refA-0.6) < 0.01 {
		t.Fatalf("precondition: reference %v carries no historical calibration", refA)
	}
	f.assertScore(t, a, refA)
	f.scoredRevision(t, 0.95)
	f.requireMoved(t, refA)
	f.assertScore(t, a, refA)
}

func TestRevisionBasisKeepsExplicitZero(t *testing.T) {
	f := newBasisFixture(t)
	a, refA := f.scoredRevision(t, 0)
	if refA != 0 {
		t.Fatalf("precondition: reference = %v, want explicit 0", refA)
	}
	f.assertScore(t, a, 0)
	f.scoredRevision(t, 0.9)
	f.requireMoved(t, 0)
	f.assertScore(t, a, 0)
}

func TestRevisionBasisIneligibleDoesNotBorrow(t *testing.T) {
	f := newBasisFixture(t)
	a := f.revise(t)
	f.mustWrite(t, a, 0.4, nil)
	f.assertNoScore(t, a)
	f.scoredRevision(t, 0.9)
	f.assertNoScore(t, a)
}

func TestRevisionBasisUnavailableDoesNotBorrow(t *testing.T) {
	f := newBasisFixture(t)
	a := f.revise(t)
	if err := f.write(a, 2, basisTopics); err == nil {
		t.Fatal("precondition: out-of-range probability was accepted")
	}
	f.assertNoScore(t, a)
	f.scoredRevision(t, 0.9)
	f.assertNoScore(t, a)
}

func TestRevisionBasisNoRowDoesNotBorrow(t *testing.T) {
	f := newBasisFixture(t)
	a := f.revise(t)
	f.assertNoScore(t, a)
	f.scoredRevision(t, 0.9)
	f.assertNoScore(t, a)
}

func TestRevisionBasisPrivateDoesNotBorrow(t *testing.T) {
	f := newBasisFixture(t)
	public, ref := f.scoredRevision(t, 0.7)
	private := f.revise(t)
	f.mustWrite(t, private, 0.9, basisTopics, types.OwnerPrivateLabel("mail"))
	if now := f.present(t); math.Abs(now-ref) > 1e-9 {
		t.Fatalf("precondition: private forecast moved the public score %v -> %v", ref, now)
	}
	f.assertScore(t, public, ref)
	f.assertNoScore(t, private)
}

// The turn bundle repeats the early write's event ids for the same revision.
func TestRevisionBasisReplayedWriteKeepsFirst(t *testing.T) {
	f := newBasisFixture(t)
	a, refA := f.scoredRevision(t, 0.4)
	f.mustWrite(t, a, 0.9, basisTopics)
	f.assertScore(t, a, refA)
	f.scoredRevision(t, 0.8)
	f.mustWrite(t, a, 0.9, basisTopics)
	f.requireMoved(t, refA)
	f.assertScore(t, a, refA)
}

func TestRevisionBasisIsolatedByOwnerAndComputer(t *testing.T) {
	f := newBasisFixture(t)
	a, refA := f.scoredRevision(t, 0.3)
	for _, scope := range [][2]string{{"other-owner", f.start.ComputerID}, {f.start.OwnerID, "other-computer"}} {
		if _, err := worldmachine.RecordStoryProminenceForecasts(basisKernel(), f.core.Store().WorldMachine(scope[0], scope[1]), worldmachine.StoryProminenceInput{
			StoryDocID: f.start.InitialDocument.DocID, RevisionKey: a, AuthorEntityID: "entity:other",
			TopicalEntities: basisTopics, CreatedAt: time.Now().UTC(),
			Items: []worldmachine.ProminenceForecastItem{{HorizonHours: 24, Probability: 1}},
		}); err != nil {
			t.Fatalf("record in %v: %v", scope, err)
		}
	}
	f.assertScore(t, a, refA)
}

// With the full-scope snapshot cold and its single load slot held, a scored
// revision still answers promptly with its retained score: omission is not an
// accepted cold answer.
func TestRevisionBasisColdGETServesRetainedScore(t *testing.T) {
	for _, route := range basisRoutes {
		t.Run(route, func(t *testing.T) {
			f := newBasisFixture(t)
			a, refA := f.scoredRevision(t, 0.8)
			f.core.Store().ResetWorldMachineSnapshotCacheForTests()
			release := holdBasisSnapshotSlot(t, f)

			finished := make(chan struct{})
			path := textureRevisionsPathPrefix + a
			if route == "internal" {
				path = "/internal/texture/revisions/" + a
			}
			req := textureRequest(t, http.MethodGet, path, nil)
			req.Header.Set("X-Authenticated-User", f.start.OwnerID)
			w := httptest.NewRecorder()
			go func() {
				defer close(finished)
				if route == "internal" {
					req.Header.Set("X-Internal-Caller", "true")
					f.handler.HandleInternalTextureRevision(w, req)
				} else {
					f.handler.HandleTextureRevision(w, req)
				}
			}()
			t.Cleanup(func() {
				release()
				select {
				case <-finished:
				case <-time.After(basisWait):
					t.Errorf("GET %s did not drain after the snapshot slot was released", route)
				}
			})
			select {
			case <-finished:
			case <-time.After(basisWait):
				t.Fatalf("GET %s blocked on the cold world-machine snapshot", route)
			}
			got := decodeBasisResponse(t, route, a, w.Code, w.Body.Bytes())
			if got == nil || math.Abs(*got-refA) > 1e-9 {
				t.Fatalf("cold GET %s prominence=%v, want retained %v", route, got, refA)
			}
		})
	}
}

// holdBasisSnapshotSlot occupies the store's one full-scope snapshot slot from
// inside a filtered read's keep callback until release is called.
func holdBasisSnapshotSlot(t *testing.T, f *basisFixture) func() {
	t.Helper()
	// ScopedStore.Graph hides its embedded objectgraph store behind an
	// interface; reach it so the hold uses the store's real slot.
	graph := f.core.Store().As(objectgraph.WriterKernel).Graph()
	v := reflect.ValueOf(graph)
	if v.Kind() != reflect.Struct {
		t.Fatalf("store graph %T is not the expected scoped struct", graph)
	}
	field := v.FieldByName("Store")
	if !field.IsValid() || !field.CanInterface() {
		t.Fatalf("store graph %T does not expose its embedded Store field", graph)
	}
	fs, ok := field.Interface().(objectgraph.FilteredSnapshotStore)
	if !ok {
		t.Fatalf("store graph %T does not implement FilteredSnapshotStore", graph)
	}
	ctx, cancel := context.WithCancel(basisKernel())
	entered := make(chan struct{})
	stopped := make(chan struct{})
	var enteredOnce, releaseOnce sync.Once
	go func() {
		defer close(stopped)
		_, _ = fs.ReadObjectSnapshotFiltered(ctx, f.start.OwnerID, f.start.ComputerID, nil, func(objectgraph.ObjectKind, json.RawMessage) bool {
			enteredOnce.Do(func() { close(entered) })
			<-ctx.Done()
			return true
		})
	}()
	release := func() {
		releaseOnce.Do(func() {
			cancel()
			select {
			case <-stopped:
			case <-time.After(basisWait):
				t.Error("snapshot slot holder did not stop after cancel")
			}
		})
	}
	t.Cleanup(release)
	select {
	case <-entered:
	case <-time.After(basisWait):
		t.Fatal("snapshot slot holder never entered the filtered read")
	}
	return release
}
