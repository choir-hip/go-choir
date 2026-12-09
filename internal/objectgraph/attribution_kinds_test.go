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
//  A2 The edge ids cannot be built for them, or the object kind names the
//     ends use do not form canonical ids (the ends are ids of kinds the
//     registry does not hold yet, which must not matter to an id).
//     TestAttributionIDsBuild.
//  A3 The object kinds are registered before their writer exists (the
//     registry would state a custodian that does not write them).
//     TestAttributionObjectKindsAreNotRegisteredBeforeTheirWriter; commit 2
//     deletes that test with the registration.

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

func TestAttributionObjectKindsAreNotRegisteredBeforeTheirWriter(t *testing.T) {
	reg := DefaultRegistry()
	for _, kind := range []ObjectKind{"choir.attribution", "choir.attribution_node"} {
		if _, err := reg.LookupKind(kind); err == nil {
			t.Errorf("%s is registered with no writer; commit 2 registers it with its writer", kind)
		}
	}
}
