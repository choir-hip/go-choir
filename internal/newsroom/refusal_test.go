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
	refuse string
	hit    bool
}

func (w *refusingEvidence) Cite(ctx context.Context, c worldmachine.Citation) error {
	if c.Kind == w.refuse {
		w.hit = true
		return worldmachine.ErrNotFound
	}
	return w.evidenceWriter.Cite(ctx, c)
}

func (w *refusingEvidence) Learn(ctx context.Context, ev worldmachine.Event, cited []string) error {
	if ev.Payload.Lesson.Rule == w.refuse {
		w.hit = true
		return worldmachine.ErrNotFound
	}
	return w.evidenceWriter.Learn(ctx, ev, cited)
}

func TestReplayRefusesMissingEvidence(t *testing.T) {
	for _, kind := range []string{worldmachine.CiteSupports, worldmachine.CitePrediction, worldmachine.CiteTranscludes, "correction_stays_same_route", "delayed_update_revises_account", "front_open_incident_omission"} {
		t.Run(kind, func(t *testing.T) {
			ctx := context.Background()
			sc := mustScenario(t)
			e, err := Open(ctx, sc, RunOptions{ProjectionPath: filepath.Join(t.TempDir(), "evidence.db")})
			if err != nil {
				t.Fatal(err)
			}
			defer e.Close()
			w := &refusingEvidence{evidenceWriter: e.wm, refuse: kind}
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
			if !errors.Is(err, worldmachine.ErrNotFound) {
				t.Fatalf("refusal lost: %v", err)
			}
		})
	}
}
