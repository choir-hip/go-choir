package main

import (
	"errors"
	"log"
	"os"
	"strings"
	"syscall"

	sc "github.com/yusefmosiah/go-choir/internal/servicecontract"
	"github.com/yusefmosiah/go-choir/internal/vmctl"
	"github.com/yusefmosiah/go-choir/internal/vmmanager"
)

// The service half of the host seam (build plan S2b, S5b): vmctl.ServiceHost
// over the manager's service launch path (S3a). Implemented on vmManagerAdapter
// so both a site (siteHost embeds *vmManagerAdapter) and home (homeHost reads
// r.vmManager) share the exact same service launch path.

var (
	_ vmctl.ServiceHost = (*vmManagerAdapter)(nil)
	_ vmctl.ServiceHost = siteHost{}
)

// toManagerServiceConfig maps a service launch to the manager's config: the VM
// id and Service, no computer field.
func toManagerServiceConfig(cfg vmctl.VMManagerConfig) vmmanager.VMConfig {
	s := cfg.Service
	return vmmanager.VMConfig{
		VMID: cfg.VMID,
		Service: &vmmanager.ServiceConfig{
			Name: s.Name, ImageID: s.ImageID, VCPU: s.VCPU, MemMiB: s.MemMiB, DiskGiB: s.DiskGiB, GuestPort: s.GuestPort,
			Reach: s.Reach, LaunchDigest: s.LaunchDigest, PlacementEpoch: s.PlacementEpoch, BootEpoch: s.BootEpoch, Secrets: s.Secrets,
			HTTPIngress: s.HTTPIngress.Clone(),
		},
	}
}

func (a *vmManagerAdapter) CheckServiceRelease(cfg vmctl.VMManagerConfig) error {
	return a.mgr.CheckServiceRelease(toManagerServiceConfig(cfg))
}

func (a *vmManagerAdapter) ServiceJailerReady(vmID string) error {
	return a.mgr.ServiceJailerReady(vmID)
}

func (a *vmManagerAdapter) CreateServiceDataImage(cfg vmctl.VMManagerConfig) error {
	return a.mgr.CreateServiceDataImage(toManagerServiceConfig(cfg))
}

func (a *vmManagerAdapter) RemoveServiceSecretsDisk(vmID string) {
	a.mgr.RemoveServiceSecretsDisk(vmID)
}

func (a *vmManagerAdapter) ServiceProvenDown(name string) (bool, error) {
	return a.mgr.ServiceProvenDown(name)
}

// serviceCeilingLoader reads the site's own ceiling file at EVERY call
// (VMCTL_SERVICE_CEILING, default /etc/choir/service-ceiling.json), so a deploy
// that rewrites it takes effect without a restart. A file that is missing,
// unreadable or corrupt at that moment is nil: nothing is declared, nothing
// starts (fail closed). Only a missing file is silent; any other failure is
// logged.
func serviceCeilingLoader(getenv func(string) string) func() *sc.ServiceCeilingFile {
	path := strings.TrimSpace(getenv("VMCTL_SERVICE_CEILING"))
	if path == "" {
		path = "/etc/choir/service-ceiling.json"
	}
	return func() *sc.ServiceCeilingFile {
		raw, err := os.ReadFile(path)
		if err != nil {
			if !errors.Is(err, os.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR) {
				log.Printf("vmctl: the service ceiling file cannot be read (%v): this site declares no service", err)
			}
			return nil
		}
		f, err := sc.DecodeCeiling(raw)
		if err != nil {
			log.Printf("vmctl: the service ceiling file is not valid (%v): this site declares no service", err)
			return nil
		}
		return f
	}
}
