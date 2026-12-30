package platform

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"time"
)

// ReadOfflinePaperWindow reads a custodian-provided, immutable copy of the
// daily artifacts. It never starts a service or contacts the live guest.
// The caller must independently establish provenance and expected scope.
func ReadOfflinePaperWindow(root string, start time.Time, scope PaperObservationScope) ([]PaperObservationRecord, error) {
	start = start.UTC()
	end := start.AddDate(0, 0, 7)
	invalid := errors.New("paper window: invalid schedule or incomplete evidence")
	// The current producer encodes both empty and unrestricted owner sets
	// as null. That digest cannot distinguish the two scopes.
	ambiguous := sha256.Sum256([]byte("null"))
	digest, err := hex.DecodeString(scope.OwnerSetSHA256)
	if err != nil || len(digest) != sha256.Size || scope.OwnerSetSHA256 != hex.EncodeToString(digest) || scope.OwnerSetSHA256 == hex.EncodeToString(ambiguous[:]) || strings.TrimSpace(scope.ComputerID) == "" {
		return nil, invalid
	}
	now := time.Now()
	if start.IsZero() || !start.Equal(start.Truncate(24*time.Hour)) || end.After(now) {
		return nil, invalid
	}
	svc := &Service{artifactsRoot: root}
	result, err := svc.ReadPaperObservations(start, end, "", 0)
	if err != nil {
		return nil, errors.New("paper window: unreadable ledger")
	}
	cov := result.Coverage
	// The grid counts distinct slots. The length check also catches extra
	// off-grid records and multiple IDs assigned to the same slot.
	editions := int(end.Sub(start) / DefaultPaperEditionInterval)
	samples := int(end.Sub(start) / DefaultPaperBacklogInterval)
	if result.Truncated || len(result.Anomalies) != 0 || len(result.Records) != editions+samples ||
		cov.ObservedEditionSlots != editions || cov.BacklogObservedCount != samples {
		return nil, invalid
	}
	var previous time.Time
	for _, r := range result.Records {
		slot, e1 := parsePaperTimestamp(r.SlotClock)
		sample, e2 := parsePaperTimestamp(r.SampleClock)
		recorded, e3 := parsePaperTimestamp(r.RecordedAt)
		if e1 != nil || e2 != nil || e3 != nil || r.Scope != scope || r.ObservationID != paperObservationID(r.Kind, slot) ||
			sample.Before(slot) || !sample.Before(end) || recorded.Before(sample) || recorded.After(now) ||
			r.SlotDriftMS != sample.Sub(slot).Milliseconds() {
			return nil, invalid
		}
		if r.Kind == PaperObservationKindBacklogSample {
			b := r.Backlog
			if b == nil || r.Edition != nil || r.EditionID != "" || r.WindowStart != "" ||
				b.Status != PaperBacklogObserved || b.MissingReason != "" ||
				b.ComputerID != scope.ComputerID || b.ObservedAt != r.SampleClock || !sample.Before(slot.Add(DefaultPaperBacklogInterval)) ||
				!b.QueueWaitExact || b.QueueWaitMS == nil || *b.QueueWaitMS < 0 || b.QueueDepth == nil || *b.QueueDepth < 0 {
				return nil, invalid
			}
			continue
		}
		e := r.Edition
		window, err := parsePaperTimestamp(r.WindowStart)
		// The first predecessor may be outside the copy. Its sample must
		// still lie within the same drift limit as an observed edition.
		priorSlot := slot.Add(-DefaultPaperEditionInterval)
		if err != nil || window.Before(priorSlot) || window.After(priorSlot.Add(paperObsLiveWindow)) ||
			!previous.IsZero() && !window.Equal(previous) ||
			e == nil || e.Status != PaperEditionObserved || e.UnavailableReason != "" || e.SampleClock != r.SampleClock ||
			sample.Sub(slot) > paperObsLiveWindow || r.EditionID != "edition-"+slot.Format("20060102T1504Z") ||
			e.CanonicalStoryCount != len(e.Stories) || e.CanonicalDigest != paperCanonicalDigest(e.Stories) {
			return nil, invalid
		}
		if e.ExactAsOfSlot != sample.Equal(slot) || e.ExactAsOfSlot && e.ClockNote != PaperEditionClockNoteExactSlot ||
			!e.ExactAsOfSlot && e.ClockNote != PaperEditionClockNoteLiveSample {
			return nil, invalid
		}
		previous = sample
	}
	return result.Records, nil
}
