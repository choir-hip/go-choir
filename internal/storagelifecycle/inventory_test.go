package storagelifecycle

import (
	"encoding/json"
	"os"
	"testing"
)

const inventoryFile = "../../docs/evidence/storage-lifecycle-inventory-2026-12-27.json"

type inventoryDoc struct {
	Schema  string `json:"schema"`
	Entries []struct {
		Category               string   `json:"category"`
		Kind                   string   `json:"kind"`
		Registered             bool     `json:"registered"`
		SoleWriter             string   `json:"sole_writer"`
		CanonicalHome          string   `json:"canonical_home"`
		SchemaName             string   `json:"schema"`
		Privacy                string   `json:"privacy"`
		Restore                string   `json:"restore"`
		IndexedKeys            []string `json:"indexed_keys"`
		HotLookback            string   `json:"hot_lookback"`
		HistoricalReaders      []string `json:"historical_readers"`
		UnresolvedDependencies []string `json:"unresolved_dependencies"`
		Retention              string   `json:"retention"`
	} `json:"entries"`
}

// TestEditorialLifecycleInventoryRetainsUnknowns checks the K27 S0 inventory:
// every editorial object category is named with writer, home, schema, privacy,
// restore class, indexed keys, hot lookback, historical readers and unresolved
// dependencies; an unknown inventory entry keeps retention retain.
func TestEditorialLifecycleInventoryRetainsUnknowns(t *testing.T) {
	raw, err := os.ReadFile(inventoryFile)
	if err != nil {
		t.Fatal(err)
	}
	var doc inventoryDoc
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Schema != "choir.storage-lifecycle-inventory.v1" {
		t.Fatalf("schema = %q", doc.Schema)
	}
	wantCats := map[string]bool{"trajectory": false, "prediction": false, "evidence_link": false, "incident": false, "revision": false, "edition": false, "supporting_claim": false}
	current, err := Derive()
	if err != nil {
		t.Fatal(err)
	}
	byKind := map[string]BaselineEntry{}
	for _, e := range current.Entries {
		byKind[e.Family+"\x00"+e.Kind] = e
	}
	for _, e := range doc.Entries {
		if _, ok := wantCats[e.Category]; !ok {
			t.Fatalf("unknown category %q", e.Category)
		}
		wantCats[e.Category] = true
		for field, value := range map[string]string{
			"sole_writer": e.SoleWriter, "canonical_home": e.CanonicalHome, "schema": e.SchemaName,
			"privacy": e.Privacy, "restore": e.Restore, "hot_lookback": e.HotLookback, "retention": e.Retention,
		} {
			if value == "" {
				t.Fatalf("%s/%s missing %s", e.Category, e.Kind, field)
			}
		}
		if len(e.HistoricalReaders) == 0 || len(e.UnresolvedDependencies) == 0 {
			t.Fatalf("%s/%s missing readers or dependencies", e.Category, e.Kind)
		}
		if e.Registered {
			b, ok := byKind["object\x00"+e.Kind]
			if !ok {
				t.Fatalf("inventory says %s is registered but derive has no such kind", e.Kind)
			}
			if e.CanonicalHome != b.PhysicalStore {
				t.Fatalf("%s home %q != derived %q", e.Kind, e.CanonicalHome, b.PhysicalStore)
			}
		}
		unknown := e.SoleWriter == "unknown" || e.CanonicalHome == "unknown" || e.Privacy == "unknown" ||
			e.HotLookback == "unknown" || contains(e.HistoricalReaders, "unknown") || contains(e.UnresolvedDependencies, "unknown")
		if unknown && e.Retention != RetentionRetain {
			t.Fatalf("%s has unknown inventory with retention %q, want retain", e.Kind, e.Retention)
		}
	}
	for cat, seen := range wantCats {
		if !seen {
			t.Fatalf("inventory omits category %q", cat)
		}
	}
}

func contains(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}
