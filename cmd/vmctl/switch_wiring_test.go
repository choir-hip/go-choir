package main

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/vmctl"
)

// The production wiring of the switch's hold: the mover home builds (the one the
// site watcher is given) carries the SAME hold as the registry and the handler, the
// deploy's busy policy and the host controller's readiness; a test that sets the
// field by hand proves nothing about this.
func TestTheProductionMoverCarriesTheHoldAndTheBusyPolicy(t *testing.T) {
	registry := vmctl.NewOwnershipRegistry("http://127.0.0.1:8085")
	hold := vmctl.NewSwitchHold(filepath.Join(t.TempDir(), "hold.json"))
	ready := func() error { return nil }
	m := newMover(registry, nil, "node-b", nil, nil, t.TempDir(), hold, ready)
	if m.Hold != hold {
		t.Fatal("the mover home builds does not carry the hold")
	}
	if m.BusyAllowed == nil || m.Ready == nil {
		t.Fatalf("the mover lost its busy policy or readiness: %+v", m)
	}
	if m.BusyAllowed("computer-nobody") {
		t.Fatal("the busy policy allowed a computer it knows nothing of")
	}
}

func TestAHomeWithNoStateDirectoryCannotSayItWasNeverASite(t *testing.T) {
	registry := vmctl.NewOwnershipRegistry("http://127.0.0.1:8085")
	hold := vmctl.NewSwitchHold(filepath.Join(t.TempDir(), "hold.json"))
	if err := runFormerSiteStart(context.Background(), registry, nil, "", "node-a", nil, hold); err == nil {
		t.Fatal("a home with no manager state directory started as if it had never been a site")
	}
}
