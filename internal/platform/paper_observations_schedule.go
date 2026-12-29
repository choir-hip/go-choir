package platform

// Fixed-clock UTC scheduler for Paper publication availability and backlog
// observations (GAP-N0-6).
//
// Always runs on exact UTC clock boundaries (every 5 minutes for backlog
// samples; every UTC hour for canonical edition cutoffs). Performs zero model
// calls, never wakes stopped computers, and never backfills missed downtime
// slots on restart (downtime gaps stay explicit in missing_*_slots).

import (
	"context"
	"log"
	"sync"
	"time"
)

// PaperObservationSchedulerOptions configures fixed-clock intervals and clock
// seam for deterministic tests. Zero fields use production defaults.
type PaperObservationSchedulerOptions struct {
	BacklogInterval time.Duration
	EditionInterval time.Duration
	Now             func() time.Time
}

// PaperObservationScheduler drives fixed-clock UTC observations inside corpusd.
type PaperObservationScheduler struct {
	svc             *Service
	backlogInterval time.Duration
	editionInterval time.Duration
	now             func() time.Time

	mu                sync.Mutex
	lastEditionDigest string
	started           bool
	done              chan struct{}
}

// NewPaperObservationScheduler creates a fixed-clock Paper observation
// scheduler. Production runs with zero-value options (5m backlog, 1h edition).
func NewPaperObservationScheduler(svc *Service, opts PaperObservationSchedulerOptions) *PaperObservationScheduler {
	bi := opts.BacklogInterval
	if bi <= 0 {
		bi = DefaultPaperBacklogInterval
	}
	ei := opts.EditionInterval
	if ei <= 0 {
		ei = DefaultPaperEditionInterval
	}
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = func() time.Time { return time.Now().UTC() }
	}
	return &PaperObservationScheduler{
		svc:             svc,
		backlogInterval: bi,
		editionInterval: ei,
		now:             nowFn,
	}
}

// Start launches the fixed-clock UTC loop. It wakes on the next aligned UTC
// grid boundary and never backfills missed slots across downtime.
func (p *PaperObservationScheduler) Start(ctx context.Context) {
	if p == nil || p.svc == nil {
		return
	}
	p.mu.Lock()
	if p.started {
		p.mu.Unlock()
		return
	}
	p.started = true
	p.done = make(chan struct{})
	p.mu.Unlock()

	go func() {
		defer close(p.done)
		for {
			nextSlot := nextFixedUTCSlot(p.now().UTC(), p.backlogInterval)
			wait := nextSlot.Sub(p.now().UTC())
			if wait < 0 {
				wait = 0
			}
			timer := time.NewTimer(wait)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
			if err := p.RunSlot(ctx, nextSlot); err != nil && ctx.Err() == nil {
				log.Printf("corpusd: paper observation slot %s failed: %v", nextSlot.Format(time.RFC3339), err)
			}
		}
	}()
}

// Wait blocks until the scheduler loop finishes or ctx expires.
func (p *PaperObservationScheduler) Wait(ctx context.Context) error {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	done := p.done
	p.mu.Unlock()
	if done == nil {
		return nil
	}
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// RunSlot executes one fixed-clock slot. On edition boundaries (slot aligned to
// editionInterval), it reads guest obligations ONCE and persists both the
// backlog_sample and edition_cutoff records.
func (p *PaperObservationScheduler) RunSlot(ctx context.Context, slotClock time.Time) error {
	if p == nil || p.svc == nil {
		return nil
	}
	slotClock = slotClock.UTC()
	recordedAt := p.svc.paperObsNow()
	backlog := p.svc.readPaperBacklog(ctx, slotClock)

	blRec, err := p.svc.finalizePaperObservation(PaperObservationRecord{
		Schema:        PaperObservationSchema,
		Kind:          PaperObservationKindBacklogSample,
		ObservationID: paperObservationID(PaperObservationKindBacklogSample, slotClock),
		SlotClock:     slotClock.Format(time.RFC3339),
		RecordedAt:    recordedAt.Format(time.RFC3339Nano),
		SlotDriftMS:   recordedAt.Sub(slotClock).Milliseconds(),
		Scope:         p.svc.paperObsScope(),
		Backlog:       backlog,
	})
	if err != nil {
		return err
	}
	if err := p.svc.RecordPaperObservation(blRec); err != nil {
		return err
	}

	if !isAlignedUTCSlot(slotClock, p.editionInterval) {
		return nil
	}

	p.mu.Lock()
	prevDigest := p.lastEditionDigest
	p.mu.Unlock()

	windowStart := slotClock.Add(-p.editionInterval)
	if prevDigest == "" {
		if prevRes, rerr := p.svc.ReadPaperObservations(windowStart, slotClock, PaperObservationKindEditionCutoff, 1); rerr == nil && len(prevRes.Records) > 0 && prevRes.Records[0].Edition != nil && prevRes.Records[0].Edition.Status == PaperEditionObserved {
			prevDigest = prevRes.Records[0].Edition.CanonicalDigest
		}
	}
	edRec, err := p.svc.observePaperEditionCutoffWithBacklog(ctx, slotClock, windowStart, prevDigest, backlog)
	if err != nil {
		return err
	}
	if err := p.svc.RecordPaperObservation(edRec); err != nil {
		return err
	}
	p.mu.Lock()
	if edRec.Edition != nil && edRec.Edition.Status == PaperEditionObserved {
		p.lastEditionDigest = edRec.Edition.CanonicalDigest
	} else {
		p.lastEditionDigest = ""
	}
	p.mu.Unlock()
	return nil
}

func nextFixedUTCSlot(now time.Time, step time.Duration) time.Time {
	now = now.UTC()
	base := now.Truncate(step)
	if !base.After(now) {
		return base.Add(step)
	}
	return base
}

func isAlignedUTCSlot(t time.Time, step time.Duration) bool {
	if step <= 0 {
		return false
	}
	u := t.UTC()
	return u.Equal(u.Truncate(step))
}
