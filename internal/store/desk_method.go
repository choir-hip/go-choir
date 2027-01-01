package store

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/types"
)

const (
	deskMethodKind     objectgraph.ObjectKind = "choir.desk_method"
	deskMethodHeadKind objectgraph.ObjectKind = "choir.desk_method_head"
)

type deskMethodHead struct {
	Digest string `json:"digest"`
}

func methodKey(desk, name string) string {
	b, _ := json.Marshal([2]string{desk, name})
	return fmt.Sprintf("%x", sha256.Sum256(b))
}

func methodDigest(owner, computer string, m types.DeskMethod) string {
	m.Digest = ""
	b, _ := json.Marshal([]any{owner, computer, m})
	return fmt.Sprintf("%x", sha256.Sum256(b))
}

// SaveDeskMethod atomically creates the immutable body and advances only
// the head whose prior digest the author saw. A stale save creates no orphan.
func (s *Store) SaveDeskMethod(ctx context.Context, owner, computer string, m types.DeskMethod) (types.DeskMethod, error) {
	if owner == "" || computer == "" || m.Author == "" || m.Name == "" || m.RunID == "" || m.Digest != "" || (m.Exact == "") == (m.Prompt == "") {
		return types.DeskMethod{}, fmt.Errorf("invalid desk method revision")
	}
	head, err := loadInboxCached[deskMethodHead](ctx, s, deskMethodHeadKind, owner, computer, methodKey(m.Author, m.Name))
	if err != nil {
		return types.DeskMethod{}, err
	}
	if head.value.Digest != m.Previous || head.exists != (m.Previous != "") {
		return types.DeskMethod{}, fmt.Errorf("stale desk method head: %w", objectgraph.ErrConflict)
	}
	m.Digest = methodDigest(owner, computer, m)
	now := time.Now().UTC()
	body, err := lifecycleObject(deskMethodKind, owner, computer, m.Digest, m, map[string]any{"computer_id": computer, "labels": m.Labels}, now, now)
	if err != nil {
		return types.DeskMethod{}, err
	}
	head.value.Digest = m.Digest
	next, cas, err := head.write(deskMethodHeadKind, owner, computer, map[string]any{}, now)
	if err != nil {
		return types.DeskMethod{}, err
	}
	err = s.ogStore.PutBatchConditional(ctx, []objectgraph.ObjectCondition{cas, {CanonicalID: body.CanonicalID}}, objectgraph.Batch{Objects: []objectgraph.Object{body, next}})
	if err != nil {
		return types.DeskMethod{}, err
	}
	return m, nil
}

// ReadDeskMethod selects the current head only for an unpinned workspace
// read. Invocation always supplies the full digest.
func (s *Store) ReadDeskMethod(ctx context.Context, owner, computer, desk, name, digest string) (types.DeskMethod, error) {
	if digest == "" {
		head, err := loadInboxCached[deskMethodHead](ctx, s, deskMethodHeadKind, owner, computer, methodKey(desk, name))
		if err != nil {
			return types.DeskMethod{}, err
		}
		if !head.exists {
			return types.DeskMethod{}, ErrNotFound
		}
		digest = head.value.Digest
	}
	body, err := loadInboxCached[types.DeskMethod](ctx, s, deskMethodKind, owner, computer, digest)
	if err != nil {
		return types.DeskMethod{}, err
	}
	m := body.value
	if !body.exists || m.Author != desk || m.Name != name || m.Digest != digest || methodDigest(owner, computer, m) != digest {
		return types.DeskMethod{}, ErrNotFound
	}
	return m, nil
}
