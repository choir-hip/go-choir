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
	"errors"
	"fmt"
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
	lastSampleClock   time.Time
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

// RunSlot executes one fixed-clock slot. Backlog sampling and recording are
// isolated from the hourly edition attempt so a backlog write error never
// skips the edition cutoff. On edition boundaries, the edition cutoff
// establishes its REPEATABLE READ READ ONLY snapshot separately after backlog
// I/O and previous-ledger lookup so delayed guests or DB waits never evade
// drift withholding or stamp post-delay state with a pre-delay clock; any
// non-future-clock predecessor refusal or edition build failure clears cached
// predecessor state and durably records an explicit unavailable cutoff.
func (p *PaperObservationScheduler) RunSlot(ctx context.Context, slotClock time.Time) error {
	if p == nil || p.svc == nil {
		return nil
	}
	slotClock = slotClock.UTC()
	var (
		backlogErr error
		blBacklog  *PaperBacklogObservation
	)
	blRec, err := p.svc.ObservePaperBacklogSample(ctx, slotClock)
	if err != nil {
		if errors.Is(err, ErrPaperObservationFutureClock) {
			return err
		}
		backlogErr = fmt.Errorf("observe backlog sample: %w", err)
	} else {
		blBacklog = blRec.Backlog
		if werr := p.svc.RecordPaperObservation(blRec); werr != nil {
			backlogErr = fmt.Errorf("record backlog sample: %w", werr)
		}
	}

	if !isAlignedUTCSlot(slotClock, p.editionInterval) {
		return backlogErr
	}

	p.mu.Lock()
	prevDigest := p.lastEditionDigest
	prevSample := p.lastSampleClock
	p.mu.Unlock()

	windowStart := slotClock.Add(-p.editionInterval)
	clearPrev := func() {
		p.mu.Lock()
		p.lastEditionDigest = ""
		p.lastSampleClock = time.Time{}
		p.mu.Unlock()
	}
	recordUnavailable := func(reason string, primaryErr error) error {
		clearPrev()
		unavailRec, ferr := p.svc.finalizeUnavailableEditionRecord(slotClock, p.svc.paperObsNow(), windowStart, reason, nil)
		if ferr != nil {
			return fmt.Errorf("%w (build unavailable cutoff: %v)", primaryErr, ferr)
		}
		if werr := p.svc.RecordPaperObservation(unavailRec); werr != nil {
			return fmt.Errorf("%w (record unavailable cutoff: %v)", primaryErr, werr)
		}
		return primaryErr
	}

	if prevDigest == "" || prevSample.IsZero() {
		prevRes, rerr := p.svc.ReadPaperObservations(windowStart, slotClock, PaperObservationKindEditionCutoff, 0)
		if rerr != nil || len(prevRes.Anomalies) != 0 {
			reason := "previous_edition_ledger_corrupt"
			refusalErr := fmt.Errorf("previous Paper edition ledger has %d anomalies", len(prevRes.Anomalies))
			if rerr != nil {
				reason = "previous_edition_ledger_unreadable"
				refusalErr = fmt.Errorf("read previous Paper edition: %w", rerr)
			}
			return errors.Join(backlogErr, recordUnavailable(reason, refusalErr))
		}
		if len(prevRes.Records) > 0 {
			for i := len(prevRes.Records) - 1; i >= 0; i-- {
				last := prevRes.Records[i]
				if last.Edition == nil || last.Edition.Status != PaperEditionObserved {
					continue
				}
				if prevDigest == "" {
					prevDigest = last.Edition.CanonicalDigest
				}
				if prevSample.IsZero() {
					rawSample := firstNonEmpty(last.Edition.SampleClock, last.SampleClock)
					if parsed, perr := parsePaperTimestamp(rawSample); perr == nil {
						prevSample = parsed
					}
				}
				break
			}
		}
	}
	if !prevSample.IsZero() && prevSample.After(windowStart) {
		windowStart = prevSample
	}

	edRec, err := p.svc.observePaperEditionLiveSlot(ctx, slotClock, windowStart, prevDigest, blBacklog)
	if err != nil {
		if errors.Is(err, ErrPaperObservationFutureClock) {
			clearPrev()
			return errors.Join(backlogErr, err)
		}
		return errors.Join(backlogErr, recordUnavailable("edition_observation_failed", fmt.Errorf("observe Paper edition: %w", err)))
	}
	if err := p.svc.RecordPaperObservation(edRec); err != nil {
		clearPrev()
		return errors.Join(backlogErr, fmt.Errorf("record edition cutoff: %w", err))
	}
	p.mu.Lock()
	if edRec.Edition != nil && edRec.Edition.Status == PaperEditionObserved {
		p.lastEditionDigest = edRec.Edition.CanonicalDigest
		if parsed, perr := parsePaperTimestamp(firstNonEmpty(edRec.Edition.SampleClock, edRec.SampleClock)); perr == nil {
			p.lastSampleClock = parsed
		} else {
			p.lastSampleClock = time.Time{}
		}
	} else {
		p.lastEditionDigest = ""
		p.lastSampleClock = time.Time{}
	}
	p.mu.Unlock()
	return backlogErr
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
