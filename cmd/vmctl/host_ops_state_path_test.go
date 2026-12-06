package main

import (
	"testing"

	"github.com/yusefmosiah/go-choir/internal/vmctl"
)

// The host guard's state file used to be <the registry's data-image state directory>/host-ops-state.json.
// Behind internal/vmrecords it must still be exactly that with VMCTL_RECORDS_DIR unset, and the data-image
// state directory must be VM_STATE_DIR (the setting the other records' paths follow), with the pressure
// settings the unit gives vmctl and with none.
func TestHostOpsStatePathIsWhereItWas(t *testing.T) {
	t.Setenv("VMCTL_RECORDS_DIR", "")
	// the unit sets VMCTL_PRESSURE_RECLAIM_MODE and VM_STATE_DIR
	t.Setenv("VM_STATE_DIR", "/var/lib/go-choir/vm-state")
	t.Setenv("VMCTL_PRESSURE_RECLAIM_MODE", "active")
	r := vmctl.NewOwnershipRegistry("http://127.0.0.1:8085")
	cfg, ok := pressureReclaimConfigFromEnv()
	if !ok {
		t.Fatal("the pressure settings were not read")
	}
	r.SetPressureReclaimConfig(cfg)
	if got := r.DataImageStateDir(); got != "/var/lib/go-choir/vm-state" {
		t.Fatalf("data-image state dir = %q, want VM_STATE_DIR", got)
	}
	if got := hostOpsStatePath(r); got != "/var/lib/go-choir/vm-state/host-ops-state.json" {
		t.Fatalf("host-ops state = %q", got)
	}
	// another VM_STATE_DIR is followed
	t.Setenv("VM_STATE_DIR", "/x/vm")
	cfg, _ = pressureReclaimConfigFromEnv()
	r.SetPressureReclaimConfig(cfg)
	if got := hostOpsStatePath(r); got != "/x/vm/host-ops-state.json" {
		t.Fatalf("host-ops state = %q", got)
	}
	// with no pressure settings the registry's default is the compiled-in vm-state, the same place
	r2 := vmctl.NewOwnershipRegistry("http://127.0.0.1:8085")
	if got := hostOpsStatePath(r2); got != "/var/lib/go-choir/vm-state/host-ops-state.json" {
		t.Fatalf("default host-ops state = %q", got)
	}
	// and the records setting moves it
	t.Setenv("VMCTL_RECORDS_DIR", "/rec")
	if got := hostOpsStatePath(r2); got != "/rec/host-ops-state.json" {
		t.Fatalf("with VMCTL_RECORDS_DIR: %q", got)
	}
}
