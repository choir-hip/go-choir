package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/placement"
	"github.com/yusefmosiah/go-choir/internal/vmctl"
	"github.com/yusefmosiah/go-choir/internal/vmrecords"
)

// setUpColdMove gives the home's vmctl its mover (station M5). The mover is
// operator-stepped: at start it only REPORTS the moves that need an operator
// (the host controller has already re-made the image holds); it resumes,
// abandons and resolves nothing. The one thing home does by itself is restart
// in place a computer that died on the site it is placed on.
//
//	choir-instruction-key (a systemd credential), or VMCTL_INSTRUCTION_KEY_FILE
//	             home's Ed25519 key (PKCS#8 PEM) that signs instructions
//
// A site's endpoint is its row in `sites` (POST /internal/vmctl/sites), read at
// the time of every move. With no key, or no endpoint for a site, a move to or
// from that site is refused with that reason; the home's own host needs neither,
// and a home with no site enrolled behaves as it did before this existed.
func setUpColdMove(h *vmctl.Handler, registry *vmctl.OwnershipRegistry, store *placement.Store, siteID string, hc *vmctl.HostController) {
	if hc == nil {
		log.Printf("<3>vmctl: cold move: not started (home has no host controller: its state file could not be read)")
		return
	}
	stateDir := strings.TrimSpace(os.Getenv("VM_STATE_DIR"))
	if p := strings.TrimSpace(os.Getenv("VMCTL_OWNERSHIP_PATH")); p != "" {
		stateDir = filepath.Dir(p)
	}
	local := vmctl.NewLocalEndpoint(siteID, registry, hc)

	var signer *vmctl.InstructionSigner
	if keyPath := instructionKeyPath(os.Getenv); keyPath != "" {
		key, err := vmctl.LoadInstructionPrivateKey(keyPath)
		if err != nil {
			log.Printf("vmctl: cold move: instruction key not loaded (moves to other sites are refused): %v", err)
		} else {
			signer = vmctl.NewInstructionSigner(key)
		}
	}
	mover := &vmctl.Mover{
		Ready:       hc.Degraded,
		Store:       store,
		Fence:       &vmctl.FenceClient{GatewayURL: os.Getenv("VMCTL_GATEWAY_URL"), CorpusdURL: os.Getenv("VMCTL_CORPUSD_URL")},
		Tape:        vmctl.HTTPMoveTape{Reader: vmctl.HTTPRecoveryHeadReader{BaseURL: os.Getenv("VMCTL_CORPUSD_URL")}},
		Minter:      vmctl.RegistryMinter{Registry: registry},
		Receipts:    vmctl.FileReceipts{Dir: vmrecords.ColdMovesDir(stateDir)},
		Computer:    vmctl.RegistryComputers(registry),
		Class:       vmctl.RegistryClass(registry),
		Endpoints:   vmctl.NewSiteEndpoints(store, siteID, local, signer),
		HomeRelease: func() string { return currentGuestRelease(registry) },
	}
	h.SetMover(mover)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		mover.ReportStuck(ctx)
	}()
	// The watch over computers placed on other sites: one that dies there is
	// restarted in place (vmctl.SiteWatcher). It runs for the life of this
	// process and does nothing while no computer is placed on a site.
	watcher := &vmctl.SiteWatcher{Mover: mover, Held: vmctl.RegistryHeld(registry)}
	h.SetSiteWatcher(watcher) // /health counts the computers it cannot settle; an alert unit reads it
	go watcher.Run(context.Background())

	// Periodic fail-closed superseded cold-move image & jail hardlink reaper
	// across home (node-b) and active enrolled sites (node-a, ...).
	reaper := &vmctl.SupersededReaper{
		HostController: hc,
		HomeID:         siteID,
		Placements:     store,
		Ownerships:     registry,
		Receipts:       mover.Receipts,
		Mover:          mover,
		Endpoints:      mover.Endpoints,
		MinAge:         vmctl.SupersededReapMinAgeFromEnv(os.Getenv),
	}
	h.SetSupersededReaper(reaper)
	go reaper.Run(context.Background())
}

// instructionKeyPath is where home's instruction key is: the environment's
// VMCTL_INSTRUCTION_KEY_FILE, else the systemd credential choir-instruction-key
// when the unit has one. "" is no key.
func instructionKeyPath(getenv func(string) string) string {
	if p := strings.TrimSpace(getenv("VMCTL_INSTRUCTION_KEY_FILE")); p != "" {
		return p
	}
	if dir := strings.TrimSpace(getenv("CREDENTIALS_DIRECTORY")); dir != "" {
		p := filepath.Join(dir, "choir-instruction-key")
		if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() {
			return p
		}
	}
	return ""
}

// currentGuestRelease is the id of the release home cold boots computers on
// ("" when the manager cannot say).
func currentGuestRelease(registry *vmctl.OwnershipRegistry) string {
	type reader interface {
		CurrentGuestReleaseInfo() (id, commit string)
	}
	if r, ok := registry.VMManagerHandle().(reader); ok {
		id, _ := r.CurrentGuestReleaseInfo()
		return id
	}
	return ""
}

// tunnelLine is the one line vmctl logs at start about its tunnel.
func tunnelLine(tn placement.Tunnel) string {
	if !tn.Configured() {
		return "vmctl: no tunnel configured: no site can be enrolled or moved to"
	}
	return fmt.Sprintf("vmctl: tunnel network %s (home %s): site endpoints must be inside it", tn.Net, tn.Home)
}
