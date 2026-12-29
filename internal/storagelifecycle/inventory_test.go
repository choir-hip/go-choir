package storagelifecycle

import (
	"encoding/json"
	"os"
	"strings"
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
// dependencies; every registered kind agrees with Derive() on custodian,
// physical home, registered schema and derived query keys; unregistered target
// kinds are genuinely absent from Derive(); and no S0 entry authorizes deletion
// or retirement (retention stays retain).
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
	wantCats := map[string]bool{
		"trajectory":       false,
		"prediction":       false,
		"evidence_link":    false,
		"incident":         false,
		"revision":         false,
		"edition":          false,
		"supporting_claim": false,
	}
	wantKinds := map[string]bool{
		"choir.trajectory":          false,
		"choir.commitment_record":   false,
		"choir.wm_settlement":       false,
		"choir.image_forecast":      false,
		"choir.source_schedule":     false,
		"choir.prediction":          false,
		"choir.event":               false,
		"choir.event_membership":    false,
		"choir.source_ref":          false,
		"choir.source_entity":       false,
		"choir.wm_backing":          false,
		"choir.wm_citation":         false,
		"choir.event_claim":         false,
		"choir.world_event":         false,
		"choir.wm_event":            false,
		"choir.event_projection":    false,
		"choir.incident":            false,
		"choir.texture_revision":    false,
		"choir.texture_document":    false,
		"choir.texture_root":        false,
		"choir.story_index":         false,
		"choir.publication_version": false,
		"choir.publication":         false,
		"choir.edition":             false,
		"choir.agent_evidence":      false,
		"choir.citation_check":      false,
		"choir.support_verdict":     false,
		"choir.support_judgement":   false,
	}
	current, err := Derive()
	if err != nil {
		t.Fatal(err)
	}
	byKind := map[string]BaselineEntry{}
	for _, e := range current.Entries {
		byKind[e.Family+"\x00"+e.Kind] = e
	}
	seenKind := map[string]bool{}
	for _, e := range doc.Entries {
		if _, ok := wantCats[e.Category]; !ok {
			t.Fatalf("unknown category %q", e.Category)
		}
		wantCats[e.Category] = true
		if seenKind[e.Kind] {
			t.Fatalf("duplicate inventory kind %q", e.Kind)
		}
		seenKind[e.Kind] = true
		if _, ok := wantKinds[e.Kind]; ok {
			wantKinds[e.Kind] = true
		}
		for field, value := range map[string]string{
			"sole_writer": e.SoleWriter, "canonical_home": e.CanonicalHome, "schema": e.SchemaName,
			"privacy": e.Privacy, "restore": e.Restore, "hot_lookback": e.HotLookback, "retention": e.Retention,
		} {
			if strings.TrimSpace(value) == "" {
				t.Fatalf("%s/%s missing %s", e.Category, e.Kind, field)
			}
		}
		if !validPrivacy[e.Privacy] {
			t.Fatalf("%s invalid privacy %q", e.Kind, e.Privacy)
		}
		if !validLookback[e.HotLookback] {
			t.Fatalf("%s invalid hot_lookback %q", e.Kind, e.HotLookback)
		}
		if e.Restore != InventoryUnknown && !validRestore[e.Restore] {
			t.Fatalf("%s invalid restore %q", e.Kind, e.Restore)
		}
		if len(e.HistoricalReaders) == 0 || len(e.UnresolvedDependencies) == 0 {
			t.Fatalf("%s/%s missing readers or dependencies", e.Category, e.Kind)
		}
		for _, list := range []struct {
			name  string
			items []string
		}{
			{"indexed_keys", e.IndexedKeys},
			{"historical_readers", e.HistoricalReaders},
			{"unresolved_dependencies", e.UnresolvedDependencies},
		} {
			dup := map[string]bool{}
			for _, item := range list.items {
				if strings.TrimSpace(item) == "" {
					t.Fatalf("%s %s contains empty entry", e.Kind, list.name)
				}
				if dup[item] {
					t.Fatalf("%s %s contains duplicate %q", e.Kind, list.name, item)
				}
				dup[item] = true
			}
		}
		if e.Registered {
			b, ok := byKind["object\x00"+e.Kind]
			if !ok {
				t.Fatalf("inventory says %s is registered but derive has no such kind", e.Kind)
			}
			if e.SoleWriter != b.Custodian {
				t.Fatalf("%s sole_writer %q != derived custodian %q", e.Kind, e.SoleWriter, b.Custodian)
			}
			if e.CanonicalHome != b.PhysicalStore {
				t.Fatalf("%s home %q != derived %q", e.Kind, e.CanonicalHome, b.PhysicalStore)
			}
			if b.Schema != "" && e.SchemaName != b.Schema {
				t.Fatalf("%s schema %q != derived %q", e.Kind, e.SchemaName, b.Schema)
			}
			for _, dk := range b.QueryKeys {
				if !contains(e.IndexedKeys, dk) {
					t.Fatalf("%s indexed_keys %v omits derived key %q", e.Kind, e.IndexedKeys, dk)
				}
			}
		} else {
			if _, ok := byKind["object\x00"+e.Kind]; ok {
				t.Fatalf("inventory says %s is unregistered but derive now includes it", e.Kind)
			}
		}
		if e.Retention != RetentionRetain {
			t.Fatalf("%s has retention %q; K27 S0 inventory must keep retain", e.Kind, e.Retention)
		}
	}
	for cat, seen := range wantCats {
		if !seen {
			t.Fatalf("inventory omits category %q", cat)
		}
	}
	for kind, seen := range wantKinds {
		if !seen {
			t.Fatalf("inventory omits required K27 S0 kind %q", kind)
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
