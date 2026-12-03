package main

import (
	"os"
	"strings"
	"testing"
)

// Site mode builds the VM manager and the site's controller and nothing that
// could start a computer without home's instruction: no registry, no placement
// gate, no reattach or boot of its own, no sweeps. The manager's Start
// (internal/vmmanager/manager.go, func (m *Manager) Start) adopts and boots
// nothing; this pins that site_mode.go calls no registry or lifecycle path.
func TestSiteModeCallsNoRegistryOrLifecyclePath(t *testing.T) {
	raw, err := os.ReadFile("site_mode.go")
	if err != nil {
		t.Fatal(err)
	}
	// Code only: comments may name what is not done.
	var code []string
	for _, line := range strings.Split(string(raw), "\n") {
		if i := strings.Index(line, "//"); i >= 0 {
			line = line[:i]
		}
		code = append(code, line)
	}
	src := strings.Join(code, "\n")
	for _, forbidden := range []string{
		"NewOwnershipRegistry", "ReattachManagedVMs", "ReattachVM(", "BootVM(", "ResumeVM", "RecoverVM", "RefreshVM",
		"SetPlacementGate", "InitPlacements", "StartIdleSweeper", "StartDeployRefreshRetry", "NewHandler(", "RegisterRoutes(",
		"CHOIR_PG_CONTROL_DSN", "OpenPostgres",
	} {
		if strings.Contains(src, forbidden) {
			t.Errorf("site_mode.go references %s: a site starts only on home's instruction", forbidden)
		}
	}
}
