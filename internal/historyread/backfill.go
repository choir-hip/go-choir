package historyread

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/historycatalog"
	"github.com/yusefmosiah/go-choir/internal/store"
)

// BackfillSource is the host durable event replay page read the backfill
// uses (the production guest HTTPClient implements it). Each page carries the
// canonical event and its signed event-head receipt; the batch payload is
// resolved and verified through the same opaque host lookup as live apply.
type BackfillSource interface {
	EventsPage(ctx context.Context, computerID string, afterSequence uint64, pageSize int) ([]computerevent.DurableEvent, error)
}

// BackfillProjectionHistory brings the guest catalog from its last contiguous
// verified tape step to targetSequence/targetHeadDigest using the host's
// canonical replay page and the recorder's verified opaque lookup. It is
// idempotent and resumable: if the catalog is already at the target it does
// nothing, and a failure leaves the last committed contiguous step as the
// resume point (never a gap or fabricated coverage).
func BackfillProjectionHistory(ctx context.Context, catalog *historycatalog.Catalog, recorder *ProjectionRecorder, computerID string, source BackfillSource, targetSequence uint64, targetHeadDigest string) error {
	if catalog == nil || recorder == nil || source == nil || strings.TrimSpace(computerID) == "" {
		return errors.New("history read: backfill needs catalog, recorder, source and computer id")
	}
	if targetSequence == 0 {
		return nil
	}
	if !computerevent.IsSHA256(targetHeadDigest) {
		return fmt.Errorf("%w: backfill target head digest is required", historycatalog.ErrConflict)
	}
	last, found, err := catalog.LastTapeStep(ctx, computerID)
	if err != nil {
		return err
	}
	after := uint64(0)
	prevDigest := computerevent.ZeroHead
	if found {
		after = last.Sequence
		prevDigest = last.EventDigest
		if after > targetSequence {
			return fmt.Errorf("%w: catalog head %d is beyond target %d", historycatalog.ErrConflict, after, targetSequence)
		}
		if after == targetSequence {
			if last.EventDigest != targetHeadDigest {
				return fmt.Errorf("%w: catalog head digest differs from target", historycatalog.ErrConflict)
			}
			return nil
		}
	}
	for after < targetSequence {
		page, err := source.EventsPage(ctx, computerID, after, computerevent.EventReplayPageSize)
		if err != nil {
			return backfillPageError(after, err)
		}
		if len(page) == 0 {
			return fmt.Errorf("%w: replay page is empty at sequence %d before target %d", historycatalog.ErrCorrupt, after, targetSequence)
		}
		for _, durable := range page {
			event := durable.Request.Event
			if event.ComputerID != computerID {
				return fmt.Errorf("%w: replay event computer mismatch", historycatalog.ErrCorrupt)
			}
			if event.Sequence != after+1 {
				return fmt.Errorf("%w: replay sequence gap at %d after %d", historycatalog.ErrCorrupt, after+1, after)
			}
			if event.PreviousHead != prevDigest {
				return fmt.Errorf("%w: replay lineage mismatch at sequence %d", historycatalog.ErrCorrupt, event.Sequence)
			}
			if event.Sequence > targetSequence {
				break
			}
			eventJSON, err := event.CanonicalBytes()
			if err != nil {
				return fmt.Errorf("%w: canonical replay event: %v", historycatalog.ErrCorrupt, err)
			}
			digest, err := event.Digest()
			if err != nil {
				return fmt.Errorf("%w: replay event digest: %v", historycatalog.ErrCorrupt, err)
			}
			if durable.Request.EventDigest != "" && durable.Request.EventDigest != digest {
				return fmt.Errorf("%w: replay event digest mismatch at sequence %d", historycatalog.ErrCorrupt, event.Sequence)
			}
			receiptJSON, err := durable.Receipt.CanonicalBytes()
			if err != nil {
				return fmt.Errorf("%w: canonical event head receipt: %v", historycatalog.ErrCorrupt, err)
			}
			rec := store.ProjectionHistoryRecord{
				ComputerID: computerID, Sequence: event.Sequence, EventID: event.EventID,
				EventDigest: digest, EventKind: string(event.EventKind), PreviousHead: event.PreviousHead,
				PrivacyClass: event.PrivacyClass, PayloadCommitment: event.PayloadCommitment,
				EventJSON: eventJSON, EventHeadReceiptJSON: receiptJSON, Batch: nil,
			}
			if err := recorder.RecordProjectionHistory(ctx, rec); err != nil {
				return fmt.Errorf("history read: backfill sequence %d: %w", event.Sequence, err)
			}
			after = event.Sequence
			prevDigest = digest
			if after == targetSequence {
				if digest != targetHeadDigest {
					return fmt.Errorf("%w: replay reached sequence %d with a different head digest", historycatalog.ErrConflict, after)
				}
				break
			}
		}
	}
	if prevDigest != targetHeadDigest {
		return fmt.Errorf("%w: backfill ended at %s not target %s", historycatalog.ErrConflict, prevDigest, targetHeadDigest)
	}
	return nil
}

// backfillPageError classifies malformed replay page transport/decode errors
// as permanent corruption while leaving ordinary transport/index failures
// transient for a retry.
func backfillPageError(after uint64, err error) error {
	var syntax *json.SyntaxError
	var typeErr *json.UnmarshalTypeError
	if errors.As(err, &syntax) || errors.As(err, &typeErr) {
		return fmt.Errorf("%w: backfill replay page after %d is malformed: %w", historycatalog.ErrCorrupt, after, err)
	}
	return fmt.Errorf("history read: backfill replay page after %d: %w", after, err)
}
