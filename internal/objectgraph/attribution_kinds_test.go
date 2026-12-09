package objectgraph

import (
	"encoding/json"
	"strings"
	"testing"
)

// Failure list for the registration of the attribution edge kinds (G2a commit
// 1; docs/design/graph-attribution-edges-2026-12-09.md section 7). The two
// object kinds (choir.attribution, choir.attribution_node) are NOT registered
// here: a Reserved corpusd kind cannot satisfy writer_gate_test.go:27 (a
// Reserved kind's writer is system:autoradio) and writer_gate_test.go:41 (a
// corpusd-owned kind's writer is corpusd) at once, so commit 2 registers them
// with their writer, owned by corpusd, not Reserved.
//
//  A1 relayed_by or published_by is not a registered edge kind, or is owned
//     by another package. TestAttributionEdgeKindsAreRegistered.
//  A2 The canonical ids and edge ids of the two object kinds and two edge
//     kinds cannot be built (formatting only: this test calls no store). The
//     real write of these ids through PutEdgeUnchecked and the Postgres store
//     is proved by the writer tests in internal/platform
//     (attribution_writer_test.go). TestAttributionIDsBuild.
//  A3 (commit 2) The object kinds are registered with their writer, owned by
//     corpusd and not Reserved. TestAttributionObjectKindsAreRegisteredWithTheirWriter.

func TestAttributionEdgeKindsAreRegistered(t *testing.T) {
	reg := DefaultRegistry()
	for _, kind := range []EdgeKind{"relayed_by", "published_by"} {
		e, err := reg.LookupEdge(kind)
		if err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
		if e.Owner != OwnerCorpusd {
			t.Errorf("%s owner = %q, want %q", kind, e.Owner, OwnerCorpusd)
		}
	}
}

func TestAttributionIDsBuild(t *testing.T) {
	for _, kind := range []ObjectKind{"choir.attribution", "choir.attribution_node"} {
		id, err := BuildCanonicalID(kind, "owner-1", StableSuffixFromKey("attribution:capture-1"))
		if err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
		gotKind, owner, _, err := ParseCanonicalID(id)
		if err != nil || gotKind != kind || owner != "owner-1" {
			t.Fatalf("%s: parse %q = %v %q %v", kind, id, gotKind, owner, err)
		}
	}
	for _, kind := range []EdgeKind{"relayed_by", "published_by"} {
		id, err := BuildEdgeID("obj:a", "obj:b", kind, json.RawMessage(`{}`))
		if err != nil || !strings.HasPrefix(id, "edge:"+string(kind)+":") {
			t.Fatalf("%s: edge id %q %v", kind, id, err)
		}
	}
}

// A3 (commit 2): the object kinds are registered, owned by corpusd, not
// Reserved, with the corpusd custodian. Red if registered Reserved or owned by
// autoradio (the writer gate and coverage tests would also fail).
func TestAttributionObjectKindsAreRegisteredWithTheirWriter(t *testing.T) {
	reg := DefaultRegistry()
	for _, kind := range []ObjectKind{"choir.attribution", "choir.attribution_node"} {
		k, err := reg.LookupKind(kind)
		if err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
		if k.Reserved || k.Owner != OwnerCorpusd || k.Writer != WriterCorpusd {
			t.Errorf("%s = %+v, want owned by corpusd, writer corpusd, not Reserved", kind, k)
		}
	}
}
