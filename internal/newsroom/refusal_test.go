package newsroom

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/worldmachine"
)

type refusingEvidence struct {
	evidenceWriter
	refuse  string
	hit     bool
	failure error
}

func (w *refusingEvidence) Cite(ctx context.Context, c worldmachine.Citation) error {
	if c.Kind == w.refuse {
		w.hit = true
		return w.failure
	}
	return w.evidenceWriter.Cite(ctx, c)
}

func (w *refusingEvidence) Learn(ctx context.Context, ev worldmachine.Event, cited []string) error {
	if ev.Payload.Lesson.Rule == w.refuse {
		w.hit = true
		return w.failure
	}
	return w.evidenceWriter.Learn(ctx, ev, cited)
}

func TestReplayRefusesMissingEvidence(t *testing.T) {
	for _, failure := range []error{worldmachine.ErrNotFound, worldmachine.ErrAlreadyExists} {
		for _, kind := range []string{worldmachine.CiteSupports, worldmachine.CitePrediction, worldmachine.CiteTranscludes, "correction_stays_same_route", "delayed_update_revises_account", "front_open_incident_omission"} {
			t.Run(kind+"/"+failure.Error(), func(t *testing.T) {
				ctx := context.Background()
				sc := mustScenario(t)
				e, err := Open(ctx, sc, RunOptions{ProjectionPath: filepath.Join(t.TempDir(), "evidence.db")})
				if err != nil {
					t.Fatal(err)
				}
				defer e.Close()
				w := &refusingEvidence{evidenceWriter: e.wm, refuse: kind, failure: failure}
				e.evidence = w
				for i := range sc.Batches {
					err = e.ProcessBatch(ctx, i)
					if err != nil || w.hit {
						break
					}
				}
				if !w.hit {
					t.Fatalf("fixture missed %s: %v", kind, err)
				}
				if !errors.Is(err, failure) {
					t.Errorf("refusal lost: %v", err)
				}
				e.evidence = e.wm
				if retry := e.ProcessBatch(ctx, e.processedBatches); !errors.Is(retry, failure) {
					t.Errorf("partial retry: %v", retry)
				}
				if e.Archive().Digest != "" || e.BuildReceipt().Digest != "" {
					t.Error("sealed a failed engine")
				}
			})
		}
	}
}

func TestReplayPreflightCanRetry(t *testing.T) {
	ctx := context.Background()
	e, err := Open(ctx, mustScenario(t), RunOptions{ProjectionPath: filepath.Join(t.TempDir(), "preflight.db")})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	if err := e.ProcessBatch(ctx, 1); err == nil {
		t.Fatal("accepted out of order batch")
	}
	if err := e.ProcessBatch(ctx, 0); err != nil {
		t.Fatal(err)
	}
	if e.Archive().Digest == "" || e.BuildReceipt().Digest == "" {
		t.Fatal("preflight failure poisoned clean batch")
	}
}

// Preload real world-machine records rather than synthesizing error codes.
func TestReplayStoredConflicts(t *testing.T) {
	ctx := context.Background()
	sc := mustScenario(t)
	open := func(t *testing.T) *Engine {
		t.Helper()
		e, err := Open(ctx, sc, RunOptions{ProjectionPath: filepath.Join(t.TempDir(), "projection.db")})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { e.Close() })
		return e
	}
	clean := open(t)
	for i := range sc.Batches {
		if err := clean.ProcessBatch(ctx, i); err != nil {
			t.Fatal(err)
		}
	}
	snap, err := clean.wm.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var backing worldmachine.Backing
	for _, b := range snap.Backings {
		if backing.SourceID == "" || b.SourceID < backing.SourceID {
			backing = b
		}
	}
	if backing.SourceID == "" {
		t.Fatal("fixture missing backing")
	}
	for _, kind := range []string{"identical", "source", "outcome", "attachment", "prediction", "revision", "story", "teaching", "prominence"} {
		t.Run(kind, func(t *testing.T) {
			e := open(t)
			want := worldmachine.ErrAlreadyExists
			src := snap.Sources[backing.SourceID]
			outcome := snap.Events[backing.EventID]
			if kind == "source" {
				src.BodyRef += ":changed"
			}
			if kind == "outcome" {
				outcome.Envelope.TopicTags = []string{"changed"}
			}
			if err := e.wm.Arrive(ctx, src); err != nil {
				t.Fatal(err)
			}
			if err := e.wm.OpenOutcomeEvent(ctx, outcome); err != nil {
				t.Fatal(err)
			}
			switch kind {
			case "attachment":
				want = worldmachine.ErrAlreadyAttached
				if err := e.wm.Attach(ctx, src.ID, backing.EventID, "other", backing.AttachedAt); err != nil {
					t.Fatal(err)
				}
			case "story":
				var row worldmachine.Entity
				for id, entity := range snap.Entities {
					if entity.Metadata[worldmachine.NewsroomRoleKey] == worldmachine.NewsroomRoleStory && (row.ID == "" || id < row.ID) {
						row = entity
					}
				}
				if row.ID == "" {
					t.Fatal("missing story")
				}
				row.ParentEntityID = worldmachine.NewsroomFrontEntityID
				if err := e.wm.PutEntity(ctx, row); err != nil {
					t.Fatal(err)
				}
			case "teaching":
				var score worldmachine.Event
				for id, event := range snap.Events {
					if event.Payload != nil && event.Payload.Score != nil && event.Payload.Score.Direction == worldmachine.ScoreHostRule && event.Payload.Score.SubjectEntityID == worldmachine.NewsroomFrontEntityID && (score.Envelope.ID == "" || id < score.Envelope.ID) {
						score = event
					}
				}
				if score.Envelope.ID == "" {
					t.Fatal("missing teaching score")
				}
				if err := e.wm.Call(ctx, snap.Events[score.Payload.Score.ForecastEventID]); err != nil {
					t.Fatal(err)
				}
				score.Envelope.PayloadDigest = ""
				payload := *score.Payload
				spec := *payload.Score
				spec.Notes += " changed"
				payload.Score = &spec
				score.Payload = &payload
				if err := e.wm.RecordScore(ctx, score); err != nil {
					t.Fatal(err)
				}
			case "prediction", "revision", "prominence":
				var chosen worldmachine.Event
				for id, event := range snap.Events {
					if event.Payload == nil || event.Payload.Claim == nil {
						continue
					}
					if (kind == "prediction" && (clean.predictions[id] == nil || event.Envelope.AuthorEntityID == worldmachine.NewsroomFrontEntityID)) || (kind == "revision" && event.Payload.Claim.TargetKind != "texture_revision") || (kind == "prominence" && clean.prominenceByEvent[id].eventID == "") {
						continue
					}
					if chosen.Envelope.ID == "" || id < chosen.Envelope.ID {
						chosen = event
					}
				}
				if chosen.Envelope.ID == "" {
					t.Fatal("missing event")
				}
				chosen.Envelope.TopicTags = []string{"changed"}
				if err := e.wm.Call(ctx, chosen); err != nil {
					t.Fatal(err)
				}
			}
			var err error
			for i := range sc.Batches {
				if err = e.ProcessBatch(ctx, i); err != nil {
					break
				}
			}
			if kind == "identical" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if !errors.Is(err, want) {
				t.Fatalf("wanted stored conflict, got %v", err)
			}
			if !errors.Is(e.ProcessBatch(ctx, 0), want) || e.Archive().Digest != "" || e.BuildReceipt().Digest != "" {
				t.Fatal("conflicted batch was reusable")
			}
		})
	}
}

func TestDurableEvidenceRefusalInvalidatesBatch(t *testing.T) {
	ctx := context.Background()
	sc := mustScenario(t)
	dir := t.TempDir()
	e := openDurableTest(t, sc, dir, true, newCountingResearchExecutor())
	defer e.Close()
	w := &refusingEvidence{evidenceWriter: e.wm, refuse: worldmachine.CiteSupports, failure: worldmachine.ErrAlreadyExists}
	e.evidence = w
	for i := range sc.Batches {
		before := durableWorkingSet(t, e)
		err := e.ProcessBatch(ctx, i)
		if err == nil {
			continue
		}
		if !w.hit || !errors.Is(err, w.failure) || !errors.Is(e.ProcessBatch(ctx, i), w.failure) {
			t.Fatalf("durable evidence refusal lost: %v", err)
		}
		if e.Archive().Digest != "" || e.BuildReceipt().Digest != "" || durableWorkingSet(t, e) != before {
			t.Fatal("failed batch exposed partial evidence")
		}
		return
	}
	t.Fatal("fixture missed support citation")
}
