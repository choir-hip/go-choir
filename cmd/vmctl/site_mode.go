package main

import (
	"log"
	"os"
	"strings"

	"github.com/yusefmosiah/go-choir/internal/server"
	"github.com/yusefmosiah/go-choir/internal/vmctl"
	"github.com/yusefmosiah/go-choir/internal/vmmanager"
)

// runSiteMode is vmctl on a host that is not the home (station M5; the role is
// SiteRoleFor(VMCTL_SITE_ID)). It builds the VM manager and the site's
// controller and nothing else: no ownership registry, no control database, no
// placement table or gate, no credential issuer, no route authority, no idle
// sweeper, no deploy refresh, no reattach loop, no start at boot. Its only
// routes are /health and the instructed operations of internal/vmctl/site_mode.go,
// each of which needs a signed instruction from home's vmctl.
//
// Not built here, named in docs/changes/2026-12-03-cold-move.md: after a restart
// of a site's vmctl a VM that survived is not re-adopted (the manager's own
// process table is what stop and status see), and nothing on the site wakes a
// computer on a request: a stopped computer on a site is started only by home.
func runSiteMode(siteID string) {
	port := server.PortFromEnv("VMCTL_PORT", "8083")
	if !vmmanager.IsFirecrackerAvailable() {
		log.Fatal("vmctl (site): Firecracker is mandatory")
	}
	mgrCfg := vmmanager.LoadConfigFromEnv()
	if err := mgrCfg.Validate(); err != nil {
		log.Fatalf("vmctl (site): Firecracker config validation failed: %v", err)
	}
	mgr := vmmanager.NewManager(mgrCfg)
	mgr.Start()
	defer mgr.StopHealthChecks() // guests outlive vmctl, as on the home

	keyPath := strings.TrimSpace(os.Getenv("VMCTL_HOME_INSTRUCTION_PUBKEY_FILE"))
	if keyPath == "" {
		keyPath = "/etc/choir/home-instruction.pub"
	}
	verifier, err := vmctl.SiteVerifierFromFile(keyPath, siteID)
	if err != nil {
		// Not fatal: a site with no key refuses every instruction, so it starts
		// nothing, and its health says what is missing.
		log.Printf("vmctl (site %s): WARNING: no home instruction key (%v): this site starts nothing until one is installed", siteID, err)
		verifier = nil
	}
	ctl, err := vmctl.NewSiteController(vmctl.SiteConfig{
		SiteID:   siteID,
		StateDir: mgrCfg.StateDir,
		Verifier: verifier,
		Host:     &vmManagerAdapter{mgr: mgr},
		HasRelease: func(id string) bool {
			cur, _ := mgr.CurrentGuestReleaseInfo()
			return cur != "" && cur == id
		},
		CurrentRelease: func() string { cur, _ := mgr.CurrentGuestReleaseInfo(); return cur },
		StateFile:      mgrCfg.StateDir + "/.site-instructions.json",
	})
	if err != nil {
		log.Fatalf("vmctl (site): %v", err)
	}
	s := server.NewServer("vmctl", port)
	ctl.RegisterSiteRoutes(s)
	log.Printf("vmctl: SITE MODE for %s: no placements, no credentials, no registry; starts a VM only on home's signed instruction", siteID)
	s.Start()
}
