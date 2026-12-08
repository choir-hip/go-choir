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

// The service half of the site's host seam (build plan S2b): vmctl.ServiceHost
// over the manager's service launch path (S3a).

var _ vmctl.ServiceHost = siteHost{}

// toManagerServiceConfig maps a service launch to the manager's config: the VM
// id and Service, no computer field.
func toManagerServiceConfig(cfg vmctl.VMManagerConfig) vmmanager.VMConfig {
	s := cfg.Service
	return vmmanager.VMConfig{
		VMID: cfg.VMID,
		Service: &vmmanager.ServiceConfig{
			Name: s.Name, ImageID: s.ImageID, VCPU: s.VCPU, MemMiB: s.MemMiB, DiskGiB: s.DiskGiB, GuestPort: s.GuestPort,
			Reach: s.Reach, LaunchDigest: s.LaunchDigest, PlacementEpoch: s.PlacementEpoch, BootEpoch: s.BootEpoch, Secrets: s.Secrets,
		},
	}
}

func (h siteHost) CheckServiceRelease(cfg vmctl.VMManagerConfig) error {
	return h.mgr.CheckServiceRelease(toManagerServiceConfig(cfg))
}

func (h siteHost) ServiceJailerReady(vmID string) error { return h.mgr.ServiceJailerReady(vmID) }

func (h siteHost) CreateServiceDataImage(cfg vmctl.VMManagerConfig) error {
	return h.mgr.CreateServiceDataImage(toManagerServiceConfig(cfg))
}

func (h siteHost) RemoveServiceSecretsDisk(vmID string) { h.mgr.RemoveServiceSecretsDisk(vmID) }

func (h siteHost) ServiceProvenDown(name string) (bool, error) {
	return h.mgr.ServiceProvenDown(name)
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
