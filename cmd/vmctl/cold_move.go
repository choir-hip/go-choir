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
)

// setUpColdMove gives the home's vmctl its mover (station M5) and resolves, at
// start, any move the placement table says was in flight: forward if the
// target already runs the computer, otherwise rolled back at a higher epoch.
//
//	VMCTL_INSTRUCTION_KEY_FILE   home's Ed25519 key (PKCS#8 PEM) that signs instructions
//	VMCTL_SITE_ENDPOINTS         site=URL pairs, comma separated (the sites' vmctl over the tunnel)
//
// With no key or no endpoint for a site, a move to or from that site is
// refused with that reason; the home's own host needs neither.
func setUpColdMove(h *vmctl.Handler, registry *vmctl.OwnershipRegistry, store *placement.Store, siteID string) {
	stateDir := strings.TrimSpace(os.Getenv("VM_STATE_DIR"))
	if p := strings.TrimSpace(os.Getenv("VMCTL_OWNERSHIP_PATH")); p != "" {
		stateDir = filepath.Dir(p)
	}
	local, lerr := vmctl.NewLocalEndpoint(siteID, registry, filepath.Join(stateDir, "cold-move-local.json"))
	if lerr != nil {
		log.Printf("<3>vmctl: cold move: not started (a state file that cannot be read would lose the stop floors): %v", lerr)
		return
	}

	var signer *vmctl.InstructionSigner
	if keyPath := strings.TrimSpace(os.Getenv("VMCTL_INSTRUCTION_KEY_FILE")); keyPath != "" {
		key, err := vmctl.LoadInstructionPrivateKey(keyPath)
		if err != nil {
			log.Printf("vmctl: cold move: instruction key not loaded (moves to other sites are refused): %v", err)
		} else {
			signer = vmctl.NewInstructionSigner(key)
		}
	}
	endpoints := map[string]string{}
	for _, pair := range strings.Split(os.Getenv("VMCTL_SITE_ENDPOINTS"), ",") {
		if site, url, ok := strings.Cut(strings.TrimSpace(pair), "="); ok && site != "" && url != "" {
			endpoints[strings.TrimSpace(site)] = strings.TrimSpace(url)
		}
	}
	mover := &vmctl.Mover{
		HomeSite: siteID,
		Store:    store,
		Fence:    &vmctl.FenceClient{GatewayURL: os.Getenv("VMCTL_GATEWAY_URL"), CorpusdURL: os.Getenv("VMCTL_CORPUSD_URL")},
		Tape:     vmctl.HTTPMoveTape{Reader: vmctl.HTTPRecoveryHeadReader{BaseURL: os.Getenv("VMCTL_CORPUSD_URL")}},
		Minter:   vmctl.RegistryMinter{Registry: registry},
		Receipts: vmctl.FileReceipts{Dir: filepath.Join(stateDir, "cold-moves")},
		Computer: vmctl.RegistryComputers(registry),
		Endpoints: func(id string) (vmctl.MoveEndpoint, error) {
			if id == siteID {
				return local, nil
			}
			if signer == nil {
				return nil, fmt.Errorf("home holds no instruction key (VMCTL_INSTRUCTION_KEY_FILE)")
			}
			url, ok := endpoints[id]
			if !ok {
				return nil, fmt.Errorf("no endpoint is configured for site %s (VMCTL_SITE_ENDPOINTS)", id)
			}
			return &vmctl.SiteClient{Site: id, BaseURL: url, Signer: signer}, nil
		},
	}
	h.SetMover(mover)
	// Stuck is retried, not only at start: every minute, for every computer at once.
	go mover.RunResolver(context.Background(), time.Minute)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		if err := mover.RecoverOnBoot(ctx); err != nil {
			log.Printf("vmctl: cold move: a move found in flight at start is not resolved (its row still reads moving; the proxy answers the typed 503): %v", err)
		}
	}()
}
