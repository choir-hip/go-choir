package objectgraph

import "testing"

// Failure list for the registration of the graph event kinds (G1 step 1b,
// docs/design/graph-event-identity-2026-12-09.md sections 3 and 10, F38). The
// kinds are registered in the same commit as the route that writes them
// (internal/platform/graph_events.go): a Reserved corpusd-owned kind cannot
// exist (writer_gate_test.go: a Reserved kind's writer is autoradio, a
// corpusd-owned kind's writer is corpusd), so neither gate is loosened.
//
//  E1 choir.event_projection or choir.event_claim is not registered, or is
//     not durable, external-key, corpusd-owned with the corpusd writer, or is
//     marked Reserved (the registration moved to a Reserved row or lost its
//     writer). TestEventKindsAreRegisteredWithTheirWriter.
//  E2 the kinds have no custodian claim in kernelservice (the registry load
//     fails on a kind with none); covered by every test that builds
//     DefaultRegistry.
//  E3 in_event is not registered or not owned by corpusd.
//     TestEventKindsAreRegisteredWithTheirWriter.
//  E4 the ids do not build, or the owner is not part of the id.
//     TestEventIDsBuildWithTheOwnerInThem.

func TestEventKindsAreRegisteredWithTheirWriter(t *testing.T) {
	reg := DefaultRegistry()
	for _, kind := range []ObjectKind{"choir.event_projection", "choir.event_claim"} {
		k, err := reg.LookupKind(kind)
		if err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
		if k.Store != StoreTypeDolt || k.IdentityMode != IdentityExternalKey || k.Owner != OwnerCorpusd || k.Writer != WriterCorpusd || k.Reserved {
			t.Errorf("%s = %+v, want durable, external key, corpusd owner and writer, not Reserved", kind, k)
		}
	}
	e, err := reg.LookupEdge("in_event")
	if err != nil || e.Owner != OwnerCorpusd {
		t.Errorf("in_event = %+v %v", e, err)
	}
}

func TestEventIDsBuildWithTheOwnerInThem(t *testing.T) {
	for _, kind := range []ObjectKind{"choir.event_projection", "choir.event_claim"} {
		a, err := BuildCanonicalID(kind, "owner-1", StableSuffixFromKey("ev-0123456789abcdef0123"))
		if err != nil {
			t.Fatal(err)
		}
		b, _ := BuildCanonicalID(kind, "owner-2", StableSuffixFromKey("ev-0123456789abcdef0123"))
		if a == b {
			t.Fatalf("%s: two owners, one id", kind)
		}
		gotKind, owner, _, err := ParseCanonicalID(a)
		if err != nil || gotKind != kind || owner != "owner-1" {
			t.Fatalf("parse %q = %v %q %v", a, gotKind, owner, err)
		}
	}
}
