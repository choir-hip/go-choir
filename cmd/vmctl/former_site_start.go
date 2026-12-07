package main

import (
	"context"
	"errors"
	"log"

	"github.com/yusefmosiah/go-choir/internal/placement"
	"github.com/yusefmosiah/go-choir/internal/vmctl"
	"github.com/yusefmosiah/go-choir/internal/vmmanager"
)

// runFormerSiteStart is home's first start on a host that was a site
// (vmctl.FormerSiteStart), over this host's real manager, registry and
// placement store. The site's state file is looked for in the manager's own VM
// state directory, which the caller names (vmStateDir); a home with no manager
// or no such directory is an error, not "never a site".
func runFormerSiteStart(ctx context.Context, registry *vmctl.OwnershipRegistry, mgr *vmmanager.Manager, vmStateDir, siteID string, store *placement.Store, hold *vmctl.SwitchHold) error {
	if mgr == nil || vmStateDir == "" {
		return errors.New("a home has no manager state directory: it cannot say whether this host was a site")
	}
	f := &vmctl.FormerSiteStart{
		StateDir:   vmStateDir,
		SiteID:     siteID,
		Manager:    &vmManagerAdapter{mgr: mgr},
		Placements: store,
		Ownership:  registry.GetOwnershipByVMID,
		// LiveFirecrackerVMs is nil when /proc cannot be read and a non-nil empty map
		// for a scan that found none: nil is passed on as "not scanned".
		Live:   func() (map[string][]int, error) { return mgr.LiveFirecrackerVMs(), nil },
		Guests: store,
		Hold:   hold,
		Logf:   log.Printf,
	}
	rep, err := f.Run(ctx)
	if err != nil {
		return err
	}
	if rep.Former {
		log.Printf("vmctl: first start of a home on a former site: done=%v computers=%d elsewhere_or_gone=%d raised=%d unnamed=%d services_left_alone=%d held=%v",
			rep.Done, rep.Computers, rep.ElsewhereOrGone, len(rep.Raised), len(rep.Unnamed), rep.Services, rep.Held)
	}
	return nil
}
