package vmctl

// Stubs for the review-round-2 tests, so they compile and fail first. Replaced
// by the fix in the next commit.

import (
	"context"
	"errors"
)

var ErrStartedNotRecorded = errors.New("the computer started but the record of it was not saved")

func (m *Mover) ResolveStuck(ctx context.Context) error { return nil }
func (m *Mover) StuckMoves() []MoveReceipt              { return nil }

func (e *LocalEndpoint) verifyMoveStart(computerID string, epoch int64) error                  { return nil }
func (r *OwnershipRegistry) SetMoveStartVerifier(f func(computerID string, epoch int64) error) {}

func RoleStartable(role string, hasControlDSN bool) error { return nil }
