package vmmanager

import (
	sc "github.com/yusefmosiah/go-choir/internal/servicecontract"
)

// The two read-only checks a site controller makes BEFORE it writes a record
// (build plan S2b, I0.6 checks 7 and 9): neither writes, reserves or launches
// anything. BootVM makes the same checks again; these exist so that a missing
// release or a missing jailer is a pre-effect refusal (no record, no epoch
// raised) and not a failure of an accepted boot.

// CheckServiceRelease is the release half of a service launch, on its own: the
// config is validated (the same checks BootVM's service path begins with) and
// the image must be held under the service release directory, be a plain
// single-disk release, carry a service.json that names this service and set no
// launch-owned kernel argument: release_missing, image_not_a_service,
// image_name_mismatch. It reads files and writes nothing.
func (m *Manager) CheckServiceRelease(cfg VMConfig) error {
	svc, err := checkServiceVMConfig(cfg)
	if err != nil {
		return err
	}
	_, err = m.serviceReleaseFor(svc)
	return err
}

// ServiceJailerReady is nil when a service can be launched under the jailer on
// this host now, else jailer_required: the same decision bootServiceVM makes
// before it writes anything (a service is never launched direct).
func (m *Manager) ServiceJailerReady(vmID string) error {
	if mode, reason := m.decideServiceConfinement(vmID); mode != ConfinementJailer {
		return sc.Refuse(sc.CodeJailerRequired, "a service never launches without the jailer (%s)", reason)
	}
	return nil
}
