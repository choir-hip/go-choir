package platform

import (
	"context"
	"testing"
	"time"
)

// Recreate the scheduler on day four to exercise predecessor lookup.
func TestPaperObservationOfflineScheduledWeek(t *testing.T) {
	svc, _, root := newPaperObsFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	start := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	var now time.Time
	svc.paperObsClock = func() time.Time { return now }
	svc.SetPaperObligationsReader("fixture", func(context.Context) (PaperGuestObligations, error) {
		return PaperGuestObligations{ComputerID: "fixture", ComputerState: "active", GeneratedAt: now, Actors: &PaperGuestActorObligations{}, Runs: map[string]int{"pending": 0}}, nil
	})
	sched := NewPaperObservationScheduler(svc, PaperObservationSchedulerOptions{})
	for slot := start; slot.Before(start.AddDate(0, 0, 7)); slot = slot.Add(DefaultPaperBacklogInterval) {
		if slot.Equal(start.AddDate(0, 0, 3)) {
			sched = NewPaperObservationScheduler(svc, PaperObservationSchedulerOptions{})
		}
		now = slot.Add(750 * time.Millisecond)
		if err := sched.RunSlot(ctx, slot); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := ReadOfflinePaperWindow(root, start, svc.paperObsScope())
	if err != nil || len(rows) != 2184 {
		t.Fatalf("scheduled week: %d records, %v", len(rows), err)
	}
}
