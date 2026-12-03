package main

import (
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/yusefmosiah/go-choir/internal/vmctl"
)

// installHostGuard builds home's HostController and makes it the gate every
// ordinary start of a computer of this host enters (spawnClaimed). It runs
// before the snapshot sweep, the reattach, the sweepers and the server, so no
// start happens without it. A state file that cannot be read means no guard and a
// loud line: the floors it holds would be lost, and with no moves in flight
// (nothing here starts one) none is needed.
func installHostGuard(registry *vmctl.OwnershipRegistry) *vmctl.HostController {
	stateDir := strings.TrimSpace(os.Getenv("VM_STATE_DIR"))
	if p := strings.TrimSpace(os.Getenv("VMCTL_OWNERSHIP_PATH")); p != "" {
		stateDir = filepath.Dir(p)
	}
	hc, err := vmctl.NewHomeHostController(registry, filepath.Join(stateDir, "host-ops-state.json"), nil)
	if err != nil {
		log.Printf("<3>vmctl: the host guard is NOT installed (%v): ordinary starts run as before this change", err)
		return nil
	}
	return hc
}
