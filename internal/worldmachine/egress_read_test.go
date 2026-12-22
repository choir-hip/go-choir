package worldmachine

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/dbx/dbxtest"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
)

func newEgressSQLStore(t *testing.T) (*objectgraph.SQLStore, Scope) {
	t.Helper()
	db := dbxtest.SQLite(t).Write
	og := objectgraph.NewSQLStore(db)
	if err := og.EnsureSchema(context.Background()); err != nil {
		t.Fatalf("ensure sqlstore schema: %v", err)
	}
	return og, Scope{OwnerID: "owner-egress", ComputerID: "comp-egress"}
}

func egressTestBundle(key, author string, t0 time.Time) EgressReadBundle {
	t1 := t0.Add(time.Millisecond)
	horizon := t0.Add(time.Hour)
	egressCheck := "egress-check:" + key
	forecastID := "wm:read:fc:" + key
	outcomeID := "wm:read:out:" + key
	sourceID := "wm:read:src:" + key
	scoreID := "wm:read:score:" + key
	return EgressReadBundle{
		Entities: []Entity{
			{ID: author, Kind: EntityDesk, CreatedAt: t0},
			{ID: "system:host_rule", Kind: EntityOther, CreatedAt: t0},
		},
		Forecast: Event{
			Envelope: EventEnvelope{
				ID: forecastID, AuthorEntityID: author,
				Stroke: StrokeForecast, Tense: TenseForecast, BackingKind: BackingClaim,
				InterventionMode: InterventionBaseline, CreatedAt: t0, Horizon: horizon,
				JoinedEntities: []string{egressCheck, "ent:" + key},
				TopicTags:      []string{"egress:read_capture"},
			},
			Payload: &EventPayload{Claim: &ClaimSpec{
				Probability: 0.7, Horizon: horizon, TargetKind: "egress:read_capture",
				Summary: "read expect " + key,
			}},
		},
		Outcome: Event{
			Envelope: EventEnvelope{
				ID: outcomeID, AuthorEntityID: "system:host_rule",
				Stroke: StrokeOutcome, Tense: TenseNowcast, BackingKind: BackingSources,
				InterventionMode: InterventionBaseline, CreatedAt: t1,
				JoinedEntities: []string{egressCheck},
				TopicTags:      []string{"egress:read_capture"},
			},
		},
		Source: Source{
			ID: sourceID, ArrivedAt: t1,
			BodyRef:      "egress:read_capture:" + key,
			SourceDeskID: "system:host_rule",
			Mentions:     []string{egressCheck},
		},
		AttachSourceID: sourceID, AttachEventID: outcomeID,
		AttachedBy: "system:host_rule", AttachAt: t1,
		Score: Event{
			Envelope: EventEnvelope{
				ID: scoreID, AuthorEntityID: "system:host_rule",
				Stroke: StrokeTrust, Tense: TenseNowcast, BackingKind: BackingEvents,
				InterventionMode: InterventionBaseline, CreatedAt: t1,
				JoinedEntities: []string{"system:host_rule", author},
			},
			Payload: &EventPayload{Score: &ScoreSpec{
				ForecastEventID: forecastID,
				Direction:       ScoreHostRule,
				ScorerEntityID:  "system:host_rule",
				SubjectEntityID: author,
				Value:           0.91,
				Weight:          1.0,
				Notes:           "test " + key,
			}},
		},
	}
}

// Nit 2: prepareEgressCall rejects SupersedesEventID explicitly instead of
// accepting a forecast supersession without the R92 checks.
func TestEgressReadCallRejectsSupersedesEventID(t *testing.T) {
	wm := NewStore(objectgraph.NewMemoryStore(), Scope{OwnerID: "owner-sup", ComputerID: "comp-sup"})
	t0 := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	horizon := t0.Add(time.Hour)
	ev := Event{
		Envelope: EventEnvelope{
			ID: "wm:read:fc:sup", AuthorEntityID: "desk:research",
			Stroke: StrokeForecast, Tense: TenseForecast, BackingKind: BackingClaim,
			InterventionMode: InterventionBaseline, CreatedAt: t0, Horizon: horizon,
			JoinedEntities: []string{"ent:one"}, SupersedesEventID: "wm:read:fc:earlier",
		},
		Payload: &EventPayload{Claim: &ClaimSpec{Probability: 0.7, Horizon: horizon, Summary: "x"}},
	}
	_, _, _, err := wm.prepareEgressCall(ev)
	if !errors.Is(err, ErrInvalidInput) || !strings.Contains(err.Error(), "supersedes_event_id") {
		t.Fatalf("prepareEgressCall = %v, want ErrInvalidInput naming supersedes_event_id", err)
	}
}

// egressRaceStore forces the first conditional batch to conflict after a
// competing first-ever read commits its bundle, exactly the window between
// this read's load and its commit where a concurrent outcome event commits.
type egressRaceStore struct {
	*objectgraph.SQLStore
	mu       sync.Mutex
	injected bool
	winner   func(context.Context) error
}

func (s *egressRaceStore) PutBatchConditional(ctx context.Context, conditions []objectgraph.ObjectCondition, batch objectgraph.Batch) error {
	s.mu.Lock()
	if !s.injected && s.winner != nil {
		s.injected = true
		winner := s.winner
		s.mu.Unlock()
		if err := winner(ctx); err != nil {
			return err
		}
		return objectgraph.ErrConflict
	}
	s.mu.Unlock()
	return s.SQLStore.PutBatchConditional(ctx, conditions, batch)
}

func assertEgressBundleCommitted(t *testing.T, snap *Snapshot, key string) {
	t.Helper()
	for _, kind := range []string{"fc", "out", "score"} {
		id := "wm:read:" + kind + ":" + key
		if _, ok := snap.Events[id]; !ok {
			t.Errorf("missing event %s after egress read", id)
		}
	}
	if _, ok := snap.Sources["wm:read:src:"+key]; !ok {
		t.Errorf("missing source wm:read:src:%s after egress read", key)
	}
	if _, ok := snap.Backings["wm:read:src:"+key]; !ok {
		t.Errorf("missing backing for source wm:read:src:%s after egress read", key)
	}
	if _, ok := snap.Citations[citationKey("wm:read:score:"+key, "wm:read:fc:"+key)]; !ok {
		t.Errorf("missing score_of citation for %s after egress read", key)
	}
}

// Nit 1: a first-ever egress read that conflicts on the shared author/scorer
// entities re-reads and retries instead of dropping its whole bundle; real
// concurrent handles also all commit their forecasts, outcomes, sources and scores.
func TestEgressReadRetriesConflictAndConcurrentFirstReadsBothCommit(t *testing.T) {
	ctx := context.Background()

	t.Run("conflict retry", func(t *testing.T) {
		og, scope := newEgressSQLStore(t)
		t0 := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
		winner := egressTestBundle("winner", "desk:research", t0)
		loser := egressTestBundle("loser", "desk:research", t0)
		winStore := NewStore(og, scope)
		race := &egressRaceStore{SQLStore: og, winner: func(ctx context.Context) error {
			return winStore.RecordEgressRead(ctx, winner)
		}}
		loserStore := NewStore(race, scope)
		if err := loserStore.RecordEgressRead(ctx, loser); err != nil {
			t.Fatalf("RecordEgressRead after conflict: %v", err)
		}
		race.mu.Lock()
		injected := race.injected
		race.mu.Unlock()
		if !injected {
			t.Fatal("conflict was not injected; retry path was not exercised")
		}
		snap, err := loserStore.Snapshot(ctx)
		if err != nil {
			t.Fatal(err)
		}
		assertEgressBundleCommitted(t, snap, "winner")
		assertEgressBundleCommitted(t, snap, "loser")
		if len(snap.Events) != 6 || len(snap.Sources) != 2 || len(snap.Citations) != 2 {
			t.Fatalf("snap counts events=%d sources=%d citations=%d, want 6/2/2", len(snap.Events), len(snap.Sources), len(snap.Citations))
		}
	})

	t.Run("concurrent first-ever reads", func(t *testing.T) {
		og, scope := newEgressSQLStore(t)
		t0 := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
		const n = 6
		start := make(chan struct{})
		errCh := make(chan error, n)
		var wg sync.WaitGroup
		for i := 0; i < n; i++ {
			key := fmt.Sprintf("c%d", i)
			bundle := egressTestBundle(key, "desk:research", t0)
			wg.Add(1)
			go func() {
				defer wg.Done()
				wm := NewStore(og, scope)
				<-start
				errCh <- wm.RecordEgressRead(ctx, bundle)
			}()
		}
		close(start)
		wg.Wait()
		close(errCh)
		for err := range errCh {
			if err != nil {
				t.Fatalf("concurrent RecordEgressRead: %v", err)
			}
		}
		snap, err := NewStore(og, scope).Snapshot(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for i := 0; i < n; i++ {
			assertEgressBundleCommitted(t, snap, fmt.Sprintf("c%d", i))
		}
		if len(snap.Events) != 3*n || len(snap.Sources) != n || len(snap.Citations) != n {
			t.Fatalf("snap counts events=%d sources=%d citations=%d, want %d/%d/%d", len(snap.Events), len(snap.Sources), len(snap.Citations), 3*n, n, n)
		}
	})
}
