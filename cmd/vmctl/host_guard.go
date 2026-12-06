package main

import (
	"log"

	"github.com/yusefmosiah/go-choir/internal/vmctl"
	"github.com/yusefmosiah/go-choir/internal/vmrecords"
)

// hostOpsStatePath is where the host guard keeps its floors: in the records directory
// (VMCTL_RECORDS_DIR) when that is set, otherwise in the registry's data-image state
// directory, which is VM_STATE_DIR (a test holds the two equal).
func hostOpsStatePath(registry *vmctl.OwnershipRegistry) string {
	return vmrecords.HostOpsState(registry.DataImageStateDir())
}

// installHostGuard builds home's HostController and makes it the gate every
// ordinary start of a computer of this host enters (spawnClaimed). It runs
// before the snapshot sweep, the reattach, the sweepers and the server, so no
// start happens without it. The state file lives in the registry's own data-image
// state directory: ONE source for where this host keeps its state. A state file
// that cannot be READ means no guard and a loud line (the floors it holds would
// be lost); one that cannot be written never refuses an ordinary start.
func installHostGuard(registry *vmctl.OwnershipRegistry) *vmctl.HostController {
	hc, err := vmctl.NewHomeHostController(registry, hostOpsStatePath(registry), nil)
	if err != nil {
		log.Printf("<3>vmctl: the host guard is NOT installed (%v): ordinary starts run as before this change", err)
		return nil
	}
	return hc
}
