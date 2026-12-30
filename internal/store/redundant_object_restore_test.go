package store_test

import (
	"path/filepath"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/agentcore"
	"github.com/yusefmosiah/go-choir/internal/computerversion"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/snapshot"
	"github.com/yusefmosiah/go-choir/internal/store"
)

// The v1 restore verifier must accept both the original file and a
// post-maintenance copy against the same pre-drop witness.
func TestRedundantObjectIndexRestore(t *testing.T) {
	ctx := t.Context()
	s, err := store.Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.DB().Exec("CREATE INDEX idx_og_objects_kind_owner_computer ON og_objects(object_kind, owner_id, computer_id, canonical_id)"); err != nil {
		t.Fatal(err)
	}
	// Build the record without any retired-index handling, as the
	// pre-upgrade binary did. VerifySnapshotFile uses the new extractor.
	tables := store.WitnessLogicalTables()
	objects := tables["og_objects"]
	objects.RetiredIndexes = nil
	tables["og_objects"] = objects
	w, err := (computerversion.SQLiteStateExtractor{
		DB: s.ReadDB(), Database: "texture", LogicalTables: tables,
		IgnoredTables: map[string]struct{}{objectgraph.DerivedKeysTable: {}},
		IgnoredContentColumns: map[string]map[string]struct{}{
			"computer_event_index":            store.EventIndexIgnoredColumns(),
			"computer_event_projection_heads": {"updated_at": {}},
		},
	}).Digests(ctx)
	if err != nil {
		t.Fatal(err)
	}
	record := snapshot.Record{Version: snapshot.Version, WitnessRoot: w.ContentRoot, SchemaHash: w.SchemaHash}
	for _, phase := range []string{"old", "new"} {
		if phase == "new" {
			if dropped, err := s.DropRedundantObjectIndexes(ctx); err != nil || len(dropped) != 1 {
				t.Fatalf("drop %v %v", dropped, err)
			}
		}
		path := filepath.Join(t.TempDir(), "snapshot.db")
		if _, err := s.DB().Exec("VACUUM INTO ?", path); err != nil {
			t.Fatal(err)
		}
		if err := agentcore.VerifySnapshotFile(ctx, record, path); err != nil {
			t.Fatalf("%s: %v", phase, err)
		}
	}
}
