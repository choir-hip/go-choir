package main

import (
	"log"
	"path/filepath"

	"github.com/yusefmosiah/go-choir/internal/vmctl"
)

// installHostGuard builds home's HostController and makes it the gate every
// ordinary start of a computer of this host enters (spawnClaimed). It runs
// before the snapshot sweep, the reattach, the sweepers and the server, so no
// start happens without it. The state file lives in the registry's own data-image
// state directory: ONE source for where this host keeps its state. A state file
// that cannot be READ means no guard and a loud line (the floors it holds would
// be lost); one that cannot be written never refuses an ordinary start.
func installHostGuard(registry *vmctl.OwnershipRegistry) *vmctl.HostController {
	dir := registry.DataImageStateDir()
	hc, err := vmctl.NewHomeHostController(registry, filepath.Join(dir, "host-ops-state.json"), nil)
	if err != nil {
		log.Printf("<3>vmctl: the host guard is NOT installed (%v): ordinary starts run as before this change", err)
		return nil
	}
	return hc
}
