package objectgraph

import (
	"encoding/json"
	"strings"
	"testing"
)

// Failure list for the registration of the attribution kinds (G2a commit 1;
// docs/design/graph-attribution-edges-2026-12-09.md section 7, test 17).
// Nothing writes them yet, so the two object kinds are Reserved; commit 2
// names them in production code and drops the mark (TestEveryRegisteredKind
// HasAWriter then fails a kind that stays Reserved).
//
//  A1 choir.attribution or choir.attribution_node is not registered, or is
//     not Reserved while no production code names it, or is held by an owner
//     other than the Reserved one: DefaultRegistry loses a row.
//     TestAttributionKindsAreRegisteredReservedAndHeldByAutoradio.
//  A2 The kernel-service manifest of autoradio stops claiming them, or a desk
//     claims them as well: DeriveCustody refuses the load (panic in
//     DefaultRegistry), and the writer is no longer system:autoradio.
//     Same test.
//  A3 relayed_by or published_by is not a registered edge kind, or is owned
//     by another package. TestAttributionEdgeKindsAreRegistered.
//  A4 The kinds are not usable ids: BuildCanonicalID or BuildEdgeID refuses
//     them. TestAttributionKindsBuildIDs.
//  A5 Nothing in production names the two object kinds yet (the Reserved
//     mark is honest today): the existing TestEveryRegisteredKindHasAWriter
//     is the standing check; it fails a Reserved kind that is named.

func TestAttributionKindsAreRegisteredReservedAndHeldByAutoradio(t *testing.T) {
	reg := DefaultRegistry()
	for _, kind := range []ObjectKind{"choir.attribution", "choir.attribution_node"} {
		k, err := reg.LookupKind(kind)
		if err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
		if !k.Reserved {
			t.Errorf("%s must be Reserved until commit 2 writes it", kind)
		}
		// While Reserved the writer gate's tests hold the kind to the
		// autoradio custodian; commit 2 moves it to corpusd.
		if k.Owner != OwnerAutoradio {
			t.Errorf("%s owner = %q, want %q while Reserved", kind, k.Owner, OwnerAutoradio)
		}
		if k.Writer != WriterAutoradio {
			t.Errorf("%s writer = %q, want %q (the kernel-service manifest)", kind, k.Writer, WriterAutoradio)
		}
		if k.IdentityMode != IdentityExternalKey {
			t.Errorf("%s identity mode = %q, want external_key (its id is a function of a key)", kind, k.IdentityMode)
		}
		if k.Versioned || k.OwnerEdits {
			t.Errorf("%s must be neither versioned nor owner-edited", kind)
		}
	}
}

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

func TestAttributionKindsBuildIDs(t *testing.T) {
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
