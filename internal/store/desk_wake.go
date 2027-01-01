package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// QueueDeskWake atomically pins the requested continuation and schedules
// its inbox delivery. The request is outside the inbox until the due
// occurrence, so a different activation cannot consume it early.
func (s *Store) QueueDeskWake(ctx context.Context, owner, computer string, rec types.CommitmentRecord, after time.Duration) error {
	now := time.Now().UTC()
	agent := rec.Provenance.AgentID
	if agent == "" || agent != rec.Addressee || rec.Inbox != "" || rec.ComputerID != computer || rec.RecordID == "" || after < 0 {
		return ErrLifecycleInvalidTransition
	}
	metadata := commitmentMetadata(rec, now)
	metadata["addressee"], metadata["record_kind"] = rec.Addressee, rec.Kind
	obj, err := lifecycleObject(ogKindCommitmentRecord, owner, computer, rec.RecordID, rec, metadata, now, now)
	if err != nil {
		return err
	}
	var due time.Time
	if after > 0 {
		due = now.Add(after)
	}
	_, wake, err := actorWakeOutbox(obj, rec.RecordID, agent, "", agent, InboxRecordWakeKind, rec.RecordID, due, rec.RecordID)
	if err != nil {
		return err
	}
	err = s.ogStore.PutBatchConditional(ctx, []objectgraph.ObjectCondition{{CanonicalID: obj.CanonicalID}, {CanonicalID: wake.CanonicalID}}, objectgraph.Batch{Objects: []objectgraph.Object{obj, wake}})
	if errors.Is(err, objectgraph.ErrConflict) {
		return fmt.Errorf("wake refused: no progress since prior basis")
	}
	return err
}
