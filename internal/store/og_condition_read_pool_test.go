package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
)

// Failure list (K23): Open leaves the object-graph write store without the
// read pool, so condition checks still queue behind a held writer.
func TestOpenRoutesObjectGraphConditionChecksToReadPool(t *testing.T) {
	ctx := context.Background()
	s, err := Open(filepath.Join(t.TempDir(), "runtime.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	s.ogStore.SetMutationInterceptor(func(context.Context, []objectgraph.Object, []objectgraph.Edge) error { return nil })

	held, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = held.Rollback() }()

	short, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if err := s.ogStore.PutBatchConditional(short, []objectgraph.ObjectCondition{{CanonicalID: "obj:absent"}}, objectgraph.Batch{}); err != nil {
		t.Fatalf("condition check under a held writer: %v", err)
	}
}
