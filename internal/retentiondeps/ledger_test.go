package retentiondeps

import (
	"errors"
	"testing"
)

// Failure list, written before implementation:
//   - retire a content block while another live manifest depends on it;
//   - retire an unknown node or a node with an unresolved dependency;
//   - silently drop a dependency when re-retaining a node with fewer deps;
//   - delete or mutate data on a retirement check.

func TestSharedBlockIsRetainedUntilEveryDependentReleases(t *testing.T) {
	l := New()
	if err := l.Retain(Node{ID: "block:shared", Kind: "content_block"}); err != nil {
		t.Fatal(err)
	}
	if err := l.Retain(Node{ID: "revision:1", Kind: "manifest", Deps: []string{"block:shared", "block:a"}}); err != nil {
		t.Fatal(err)
	}
	// block:a is unresolved (not registered yet) and block:shared is known.
	if err := l.Retain(Node{ID: "block:a", Kind: "content_block"}); err != nil {
		t.Fatal(err)
	}
	if err := l.Retain(Node{ID: "revision:2", Kind: "manifest", Deps: []string{"block:shared"}}); err != nil {
		t.Fatal(err)
	}
	if dec := l.Check("block:shared"); dec.Allowed || len(dec.Dependents) != 2 {
		t.Fatalf("shared block check = %+v", dec)
	}
	if _, err := l.Retire("block:shared"); !errors.Is(err, ErrDependencyRetained) {
		t.Fatalf("retire shared block = %v", err)
	}
	if l.Len() != 4 {
		t.Fatalf("refusal mutated ledger: len=%d", l.Len())
	}
	// Release revision:1; revision:2 still retains the shared block.
	if !l.Release("revision:1") {
		t.Fatal("release revision:1 failed")
	}
	if dec := l.Check("block:shared"); dec.Allowed || len(dec.Dependents) != 1 || dec.Dependents[0] != "revision:2" {
		t.Fatalf("after one release = %+v", dec)
	}
	// Releasing revision:2 makes the block eligible; retirement is logical
	// only and records a receipt.
	l.Release("revision:2")
	dec, err := l.Retire("block:shared")
	if err != nil || !dec.Allowed || dec.ReceiptDigest == "" {
		t.Fatalf("retire eligible block = %+v err=%v", dec, err)
	}
	if len(l.Retired()) != 1 {
		t.Fatal("missing retirement receipt")
	}
}

func TestUnknownUnresolvedAndHeldNodesAreRetained(t *testing.T) {
	l := New()
	if dec := l.Check("nothing"); dec.Allowed || len(dec.Reasons) == 0 {
		t.Fatalf("unknown node check = %+v", dec)
	}
	if _, err := l.Retire("nothing"); !errors.Is(err, ErrUnknownNode) {
		t.Fatalf("unknown retire = %v", err)
	}
	if err := l.Retain(Node{ID: "rev", Kind: "manifest", Deps: []string{"missing:block"}}); err != nil {
		t.Fatal(err)
	}
	if dec := l.Check("rev"); dec.Allowed || len(dec.Unresolved) != 1 {
		t.Fatalf("unresolved dependency check = %+v", dec)
	}
	if _, err := l.Retire("rev"); !errors.Is(err, ErrUnresolved) {
		t.Fatalf("unresolved retire = %v", err)
	}
	// Register the missing block and add a hold.
	if err := l.Retain(Node{ID: "missing:block", Kind: "content_block"}); err != nil {
		t.Fatal(err)
	}
	if err := l.SetHold("rev", true); err != nil {
		t.Fatal(err)
	}
	if dec := l.Check("rev"); dec.Allowed || dec.Reasons[0] != "explicit retain hold" {
		t.Fatalf("held node check = %+v", dec)
	}
	// Retaining the same node with dropped deps is a conflict, not a silent
	// loss of dependency.
	if err := l.Retain(Node{ID: "rev", Kind: "manifest", Deps: []string{}}); !errors.Is(err, ErrConflict) {
		t.Fatalf("dropped dependency retained = %v", err)
	}
}
