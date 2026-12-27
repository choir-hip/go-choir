package textureowner

// Revision GET prominence availability failure list (written before the fix):
//
//  1. While the shared world-machine snapshot full-scope slot is held (a
//     cold/stalled load), public and internal revision GETs block in
//     AcquireSharedSnapshot instead of returning 200 promptly with the
//     optional prominence omitted (nil).
//  2. After the snapshot cache is reset/invalidated, a stalled revision GET
//     must not serve the old ready score and must not block; a ready snapshot
//     in another owner/computer scope must never supply this revision's score
//     while this scope's cache is cold and the slot is stalled.
//  3. A ready cached score must be preserved exactly on both routes, including
//     an explicit 0 as a present JSON field (not absent/null), without
//     starting another full-scope load. Unavailable must never fabricate 0 or
//     0.5.
//  4. Auth refusals must happen before any optional prominence wait, and the
//     revision evidence (revision_id, body_doc, source_refs) must stay intact
//     when prominence is omitted.
//
// The probes hold the real store's single ReadObjectSnapshotFiltered slot with
// a callback barrier, drive the actual revision GET handlers over the real
// runtime/store, and release the barrier plus drain handler goroutines through
// t.Cleanup on every failure path. No sleeps assume a state; short liveness
// ceilings only fail a handler that stays blocked instead of returning.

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
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
)

const snapshotSlotBarrierTimeout = 5 * time.Second

type revisionProbeResponse struct {
	code int
	body []byte
}

func seedProminenceProbeRevision(t *testing.T, rt *agentcore.Runtime, handler *Handler) (types.StartLifecycleRequest, string) {
	t.Helper()
	rt.SetDispatchActor(func(context.Context, string, string, string, string, string, string, string) error {
		return nil
	})
	start := startObservationLifecycle(t, rt.Store())
	bodyDoc, sourceEntities := runtimeStructuredRevisionFixture(t)
	req := textureRequest(t, http.MethodPost, "/api/texture/documents/"+start.InitialDocument.DocID+"/revisions", textureCreateRevisionRequest{
		BodyDoc: bodyDoc, SourceEntities: sourceEntities, ParentRevisionID: start.InitialRevision.RevisionID,
		IdempotencyKey: "prominence-availability-probe", ExpectedLifecycleVersion: 1,
	})
	w := httptest.NewRecorder()
	handler.HandleTextureRevisions(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("create revision with source graph: status=%d body=%s", w.Code, w.Body.String())
	}
	var created textureRevisionResponse
	if err := json.NewDecoder(w.Body).Decode(&created); err != nil {
		t.Fatalf("decode created revision: %v", err)
	}
	if created.RevisionID == "" {
		t.Fatal("created revision has no revision_id")
	}
	return start, created.RevisionID
}

func recordProminenceProbeForecast(t *testing.T, rt *agentcore.Runtime, owner, computer, docID, revisionID string, probability float64) {
	t.Helper()
	ctx := objectgraph.WithWriter(objectgraph.WithReader(context.Background(), objectgraph.WriterKernel), objectgraph.WriterKernel)
	_, err := worldmachine.RecordStoryProminenceForecasts(ctx, rt.Store().WorldMachine(owner, computer), worldmachine.StoryProminenceInput{
		StoryDocID:      docID,
		RevisionKey:     revisionID,
		AuthorEntityID:  "entity:probe-author",
		TopicalEntities: []string{"entity:probe-topic"},
		Items: []worldmachine.ProminenceForecastItem{{
			HorizonHours: 24,
			Probability:  probability,
		}},
		CreatedAt:       time.Now().UTC().Add(-time.Minute),
		ValueProvenance: worldmachine.ProminenceValueDeclared,
	})
	if err != nil {
		t.Fatalf("record prominence forecast: %v", err)
	}
}

func warmWorldMachineSnapshot(t *testing.T, rt *agentcore.Runtime, owner, computer string) {
	t.Helper()
	ctx := objectgraph.WithReader(context.Background(), objectgraph.WriterKernel)
	if _, err := rt.Store().WorldMachine(owner, computer).Snapshot(ctx); err != nil {
		t.Fatalf("warm world-machine snapshot: %v", err)
	}
}

func filteredSnapshotStoreForTest(t *testing.T, s *store.Store) objectgraph.FilteredSnapshotStore {
	t.Helper()
	// ScopedStore.Graph returns an interface hiding its embedded objectgraph
	// store. Through the same store handle, reflect only the embedded Store
	// field so the probe uses the store's real snapshotSem and never mutates
	// production code.
	graph := s.As(objectgraph.WriterKernel).Graph()
	v := reflect.ValueOf(graph)
	if v.Kind() != reflect.Struct {
		t.Fatalf("store graph %T is not the expected scoped struct", graph)
	}
	field := v.FieldByName("Store")
	if !field.IsValid() || !field.CanInterface() {
		t.Fatalf("store graph %T does not expose its embedded Store field", graph)
	}
	fs, ok := field.Interface().(objectgraph.FilteredSnapshotStore)
	if !ok && field.Kind() == reflect.Interface && !field.IsNil() {
		fs, ok = field.Elem().Interface().(objectgraph.FilteredSnapshotStore)
	}
	if !ok {
		t.Fatalf("store graph %T does not implement FilteredSnapshotStore", graph)
	}
	return fs
}

type snapshotSlotBarrier struct {
	owner     string
	computer  string
	entered   chan struct{}
	releaseCh chan struct{}
	done      chan struct{}
	cancel    context.CancelFunc
	once      sync.Once
}

func blockSnapshotSlot(t *testing.T, rt *agentcore.Runtime, owner, computer string) *snapshotSlotBarrier {
	t.Helper()
	fs := filteredSnapshotStoreForTest(t, rt.Store())
	ctx, cancel := context.WithCancel(objectgraph.WithReader(context.Background(), objectgraph.WriterKernel))
	b := &snapshotSlotBarrier{
		owner:     owner,
		computer:  computer,
		entered:   make(chan struct{}),
		releaseCh: make(chan struct{}),
		done:      make(chan struct{}),
		cancel:    cancel,
	}
	var enteredOnce sync.Once
	go func() {
		defer close(b.done)
		_, _ = fs.ReadObjectSnapshotFiltered(ctx, owner, computer, nil, func(objectgraph.ObjectKind, json.RawMessage) bool {
			enteredOnce.Do(func() { close(b.entered) })
			select {
			case <-b.releaseCh:
			case <-ctx.Done():
			}
			return true
		})
	}()
	t.Cleanup(func() {
		if err := b.release(); err != nil {
			t.Errorf("snapshot slot barrier cleanup: %v", err)
		}
	})
	select {
	case <-b.entered:
	case <-time.After(snapshotSlotBarrierTimeout):
		err := b.release()
		if err != nil {
			t.Errorf("snapshot slot barrier cleanup after entry timeout: %v", err)
		}
		t.Fatalf("snapshot slot barrier never entered ReadObjectSnapshotFiltered within %s", snapshotSlotBarrierTimeout)
	}
	return b
}

func (b *snapshotSlotBarrier) release() error {
	b.once.Do(func() {
		close(b.releaseCh)
		if b.cancel != nil {
			b.cancel()
		}
	})
	timer := time.NewTimer(snapshotSlotBarrierTimeout)
	defer timer.Stop()
	select {
	case <-b.done:
		return nil
	case <-timer.C:
		return fmt.Errorf("snapshot slot barrier for %s/%s did not finish within %s after release/cancel", b.owner, b.computer, snapshotSlotBarrierTimeout)
	}
}

func newRevisionGETRequest(t *testing.T, route, revisionID, owner string) *http.Request {
	t.Helper()
	var req *http.Request
	switch route {
	case "public":
		req = textureRequest(t, http.MethodGet, textureRevisionsPathPrefix+revisionID, nil)
	case "internal":
		req = textureRequest(t, http.MethodGet, "/internal/texture/revisions/"+revisionID, nil)
		req.Header.Set("X-Internal-Caller", "true")
	default:
		t.Fatalf("unknown revision GET route %q", route)
	}
	if owner == "" {
		req.Header.Del("X-Authenticated-User")
	} else {
		req.Header.Set("X-Authenticated-User", owner)
	}
	return req
}

func executeRevisionGET(handler *Handler, route string, req *http.Request) revisionProbeResponse {
	w := httptest.NewRecorder()
	if route == "internal" {
		handler.HandleInternalTextureRevision(w, req)
	} else {
		handler.HandleTextureRevision(w, req)
	}
	return revisionProbeResponse{code: w.Code, body: append([]byte(nil), w.Body.Bytes()...)}
}

func callRevisionGETWithin(t *testing.T, limit time.Duration, handler *Handler, route string, req *http.Request) revisionProbeResponse {
	t.Helper()
	ctx, cancel := context.WithCancel(req.Context())
	req = req.WithContext(ctx)
	resCh := make(chan revisionProbeResponse, 1)
	go func() { resCh <- executeRevisionGET(handler, route, req) }()
	select {
	case res := <-resCh:
		cancel()
		return res
	case <-time.After(limit):
		cancel()
		select {
		case <-resCh:
			t.Fatalf("revision GET route=%s did not return within %s (request cancelled and drained)", route, limit)
		case <-time.After(5 * time.Second):
			t.Fatalf("revision GET route=%s did not return within %s and did not drain within 5s after request cancel", route, limit)
		}
		return revisionProbeResponse{}
	}
}

func callRevisionGETWhileStalled(t *testing.T, barrier *snapshotSlotBarrier, limit time.Duration, handler *Handler, route string, req *http.Request) revisionProbeResponse {
	t.Helper()
	resCh := make(chan revisionProbeResponse, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		resCh <- executeRevisionGET(handler, route, req)
	}()
	t.Cleanup(func() {
		if err := barrier.release(); err != nil {
			t.Errorf("revision GET route=%s cleanup: %v", route, err)
		}
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Errorf("revision GET route=%s goroutine did not finish within 10s after releasing snapshot barrier", route)
		}
	})
	select {
	case res := <-resCh:
		return res
	case <-time.After(limit):
		t.Fatalf("revision GET route=%s did not return within %s while snapshot load is stalled", route, limit)
		return revisionProbeResponse{}
	}
}

func decodeRevisionProbeFields(t *testing.T, route string, res revisionProbeResponse) map[string]json.RawMessage {
	t.Helper()
	if res.code != http.StatusOK {
		t.Fatalf("revision GET route=%s status=%d body=%s, want 200", route, res.code, string(res.body))
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(res.body, &fields); err != nil {
		t.Fatalf("revision GET route=%s decode: %v body=%s", route, err, string(res.body))
	}
	return fields
}

func assertRevisionProbeEvidence(t *testing.T, route string, fields map[string]json.RawMessage, revisionID string) {
	t.Helper()
	var gotID string
	if raw, ok := fields["revision_id"]; !ok || json.Unmarshal(raw, &gotID) != nil || gotID != revisionID {
		t.Fatalf("revision GET route=%s revision_id=%s, want %q", route, string(fields["revision_id"]), revisionID)
	}
	if len(fields["body_doc"]) == 0 {
		t.Fatalf("revision GET route=%s omitted body_doc evidence", route)
	}
	var refs []json.RawMessage
	if raw, ok := fields["source_refs"]; !ok || json.Unmarshal(raw, &refs) != nil || len(refs) == 0 {
		t.Fatalf("revision GET route=%s omitted source_refs evidence: raw=%s", route, string(fields["source_refs"]))
	}
}

func assertRevisionProbeNoProminence(t *testing.T, route string, res revisionProbeResponse, revisionID string) {
	t.Helper()
	fields := decodeRevisionProbeFields(t, route, res)
	if raw, present := fields["prominence"]; present {
		t.Fatalf("revision GET route=%s served prominence=%s while snapshot is unavailable; want the optional field omitted", route, string(raw))
	}
	assertRevisionProbeEvidence(t, route, fields, revisionID)
}

func assertRevisionProbeScore(t *testing.T, route string, res revisionProbeResponse, revisionID string, want float64) {
	t.Helper()
	fields := decodeRevisionProbeFields(t, route, res)
	raw, present := fields["prominence"]
	if !present {
		t.Fatalf("revision GET route=%s omitted ready prominence, want %v", route, want)
	}
	var got *float64
	if err := json.Unmarshal(raw, &got); err != nil || got == nil {
		t.Fatalf("revision GET route=%s prominence=%s is not a present number: %v", route, string(raw), err)
	}
	if math.Abs(*got-want) > 1e-9 {
		t.Fatalf("revision GET route=%s prominence=%v, want %v", route, *got, want)
	}
	assertRevisionProbeEvidence(t, route, fields, revisionID)
}

func TestRevisionGETProvidesNoProminenceWhileSnapshotStalled(t *testing.T) {
	for _, route := range []string{"public", "internal"} {
		t.Run(route, func(t *testing.T) {
			core, handler := testAPISetup(t)
			start, revisionID := seedProminenceProbeRevision(t, core, handler)
			recordProminenceProbeForecast(t, core, start.OwnerID, start.ComputerID, start.InitialDocument.DocID, revisionID, 0.8)
			core.Store().ResetWorldMachineSnapshotCacheForTests()
			barrier := blockSnapshotSlot(t, core, start.OwnerID, start.ComputerID)

			const callers = 3
			results := make(chan revisionProbeResponse, callers)
			var wg sync.WaitGroup
			for i := 0; i < callers; i++ {
				req := newRevisionGETRequest(t, route, revisionID, start.OwnerID)
				wg.Add(1)
				go func() {
					defer wg.Done()
					results <- executeRevisionGET(handler, route, req)
				}()
			}
			t.Cleanup(func() {
				if err := barrier.release(); err != nil {
					t.Errorf("revision GET route=%s cleanup: %v", route, err)
				}
				done := make(chan struct{})
				go func() {
					wg.Wait()
					close(done)
				}()
				select {
				case <-done:
				case <-time.After(10 * time.Second):
					t.Errorf("revision GET route=%s goroutines did not finish within 10s after barrier release", route)
				}
			})

			deadline := time.NewTimer(2 * time.Second)
			defer deadline.Stop()
			for i := 0; i < callers; i++ {
				select {
				case res := <-results:
					assertRevisionProbeNoProminence(t, route, res, revisionID)
				case <-deadline.C:
					t.Fatalf("revision GET route=%s returned %d/%d responses within 2s while the snapshot load is stalled", route, i, callers)
				}
			}
		})
	}
}

func TestRevisionGETPreservesReadyProminenceScore(t *testing.T) {
	for _, tc := range []struct {
		name        string
		probability float64
		want        float64
	}{
		{name: "nonzero", probability: 0.8, want: 0.8},
		{name: "explicit-zero", probability: 0, want: 0},
	} {
		for _, route := range []string{"public", "internal"} {
			t.Run(tc.name+"/"+route, func(t *testing.T) {
				core, handler := testAPISetup(t)
				start, revisionID := seedProminenceProbeRevision(t, core, handler)
				recordProminenceProbeForecast(t, core, start.OwnerID, start.ComputerID, start.InitialDocument.DocID, revisionID, tc.probability)
				warmWorldMachineSnapshot(t, core, start.OwnerID, start.ComputerID)
				callsBefore := objectgraph.ReadObjectSnapshotFilteredCalls()
				req := newRevisionGETRequest(t, route, revisionID, start.OwnerID)
				res := callRevisionGETWithin(t, 2*time.Second, handler, route, req)
				assertRevisionProbeScore(t, route, res, revisionID, tc.want)
				if calls := objectgraph.ReadObjectSnapshotFilteredCalls() - callsBefore; calls != 0 {
					t.Fatalf("ready revision GET route=%s entered ReadObjectSnapshotFiltered %d times; want 0 from a ready cache", route, calls)
				}
			})
		}
	}
}

func TestRevisionGETDoesNotBlockOrServeStaleProminenceAfterInvalidation(t *testing.T) {
	for _, route := range []string{"public", "internal"} {
		t.Run(route, func(t *testing.T) {
			core, handler := testAPISetup(t)
			start, revisionID := seedProminenceProbeRevision(t, core, handler)
			recordProminenceProbeForecast(t, core, start.OwnerID, start.ComputerID, start.InitialDocument.DocID, revisionID, 0.8)
			warmWorldMachineSnapshot(t, core, start.OwnerID, start.ComputerID)
			core.Store().ResetWorldMachineSnapshotCacheForTests()
			barrier := blockSnapshotSlot(t, core, start.OwnerID, start.ComputerID)
			req := newRevisionGETRequest(t, route, revisionID, start.OwnerID)
			res := callRevisionGETWhileStalled(t, barrier, 2*time.Second, handler, route, req)
			assertRevisionProbeNoProminence(t, route, res, revisionID)
		})
	}
}

func TestRevisionGETProminenceUsesRevisionScopeWhenOtherScopeReady(t *testing.T) {
	for _, route := range []string{"public", "internal"} {
		t.Run(route, func(t *testing.T) {
			core, handler := testAPISetup(t)
			start, revisionID := seedProminenceProbeRevision(t, core, handler)
			recordProminenceProbeForecast(t, core, start.OwnerID, start.ComputerID, start.InitialDocument.DocID, revisionID, 0.8)
			recordProminenceProbeForecast(t, core, "other-owner", "other-computer", start.InitialDocument.DocID, revisionID, 0.9)
			core.Store().ResetWorldMachineSnapshotCacheForTests()
			warmWorldMachineSnapshot(t, core, "other-owner", "other-computer")
			barrier := blockSnapshotSlot(t, core, start.OwnerID, start.ComputerID)
			req := newRevisionGETRequest(t, route, revisionID, start.OwnerID)
			res := callRevisionGETWhileStalled(t, barrier, 2*time.Second, handler, route, req)
			assertRevisionProbeNoProminence(t, route, res, revisionID)
		})
	}
}

func TestRevisionGETAuthDoesNotWaitOnStalledSnapshot(t *testing.T) {
	t.Setenv("CHOIR_GUEST_TRUST_LOOPBACK", "")
	core, handler := testAPISetup(t)
	start, revisionID := seedProminenceProbeRevision(t, core, handler)
	blockSnapshotSlot(t, core, start.OwnerID, start.ComputerID)

	cases := []struct {
		name string
		req  func() *http.Request
		want int
	}{
		{
			name: "public-unsigned",
			req:  func() *http.Request { return newRevisionGETRequest(t, "public", revisionID, "") },
			want: http.StatusUnauthorized,
		},
		{
			name: "public-other-owner",
			req:  func() *http.Request { return newRevisionGETRequest(t, "public", revisionID, "other-user") },
			want: http.StatusNotFound,
		},
		{
			name: "internal-missing-marker",
			req: func() *http.Request {
				req := newRevisionGETRequest(t, "internal", revisionID, start.OwnerID)
				req.Header.Del("X-Internal-Caller")
				return req
			},
			want: http.StatusForbidden,
		},
		{
			name: "internal-missing-owner",
			req:  func() *http.Request { return newRevisionGETRequest(t, "internal", revisionID, "") },
			want: http.StatusBadRequest,
		},
		{
			name: "internal-loopback",
			req: func() *http.Request {
				req := newRevisionGETRequest(t, "internal", revisionID, start.OwnerID)
				req.RemoteAddr = "127.0.0.1:40000"
				return req
			},
			want: http.StatusForbidden,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			route := "public"
			if len(tc.name) >= len("internal") && tc.name[:len("internal")] == "internal" {
				route = "internal"
			}
			res := callRevisionGETWithin(t, 2*time.Second, handler, route, tc.req())
			if res.code != tc.want {
				t.Fatalf("revision GET %s status=%d body=%s, want %d", tc.name, res.code, string(res.body), tc.want)
			}
		})
	}
}
