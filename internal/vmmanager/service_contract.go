package vmmanager

import (
	"regexp"
	"strings"

	sc "github.com/yusefmosiah/go-choir/internal/servicecontract"
)

// The service VM launch seam (build plan I0.8), TYPES AND VALIDATION ONLY.
//
// The guest contract the manager will launch against (S3a): the guest answers
// GET /health with 200 on GuestPort; the kernel command line is the release's
// kernel-params, console=ttyS0,115200 reboot=k panic=1 and the i8042
// arguments, guest_port=<n>, vm_id=<id>, epoch=<boot>, and
// ip=<guest>::<host>:255.255.255.252::eth0:off, with no choir.* argument.
// vmmanager uses servicecontract.ServiceReach itself (the packages share the
// leaf package, so there is no copy to keep in step).
// Nothing in this package reads them yet: VMConfig has no Service field, bootVM
// does not branch on it, and launchRecord does not carry them. Station S3a adds
// the field, the branch and the record fields; S3b the tap policy. Until then
// this file changes no behavior of the manager.

// RecordKindService is the launchRecord's Kind of a service ("" is a computer).
const RecordKindService = sc.KindService

var launchDigestRE = regexp.MustCompile(`^[0-9a-f]{64}$`)

// ServiceConfig is VMConfig.Service. A nil Service is the computer path, byte
// for byte. EVERY field is required: there are no defaults on this path
// (applyLaunchDefaults is not called for a service), and the manager resolves
// paths itself from ImageID: a caller never supplies one.
type ServiceConfig struct {
	Name           string // servicecontract.ServiceNameRE; VMConfig.VMID must equal "service-"+Name
	ImageID        string // the 32-character release id; resolved under the service release directory
	VCPU           int
	MemMiB         int
	DiskGiB        int // creates a blank sparse ext4 data.img at this size when absent; never seeds a checkout; an existing image must be EXACTLY this size (slice 1 neither shrinks nor grows)
	GuestPort      int
	Reach          sc.ServiceReach // slice 1: zero
	LaunchDigest   string          // ServiceLaunch.Digest() of the launch these fields describe
	PlacementEpoch int64
	BootEpoch      int64 // the reserved boot epoch; ServiceLaunchRecord.BootEpoch is this
	// Secrets are the NAMES of the secret files the site's ceiling gives this
	// service (revision 7, W2). Not part of the launch digest (home never names
	// one); the manager resolves each under its own secrets directory.
	Secrets []string
	// HTTPIngress declares the optional inbound HTTP serving port and host
	// loopback forwarder port (S7). Part of the launch digest.
	HTTPIngress *sc.ServiceHTTPIngress
}

// launch is the ServiceLaunch the fields describe.
func (c ServiceConfig) launch() sc.ServiceLaunch {
	return sc.ServiceLaunch{Name: c.Name, ImageID: c.ImageID, VCPU: c.VCPU, MemMiB: c.MemMiB, DiskGiB: c.DiskGiB, GuestPort: c.GuestPort, Reach: c.Reach, HTTPIngress: c.HTTPIngress.Clone()}
}

func checkServiceFields(vmID string, l sc.ServiceLaunch, digest string, placementEpoch int64) error {
	if err := l.Validate(); err != nil {
		return err
	}
	want, err := sc.ServiceVMID(l.Name)
	if err != nil || vmID != want {
		return sc.Refuse(sc.CodePrincipalVMMismatch, "VM id %q is not the service's derived VM id", vmID)
	}
	if !launchDigestRE.MatchString(digest) {
		return sc.Refuse(sc.CodeInvalidLaunch, "launch digest is not 64 lowercase hex characters")
	}
	if digest != l.Digest() {
		return sc.Refuse(sc.CodeInvalidLaunch, "launch digest is not the digest of the launch the fields describe")
	}
	if placementEpoch < 1 {
		return sc.Refuse(sc.CodeInvalidLaunch, "placement epoch %d is below 1", placementEpoch)
	}
	return nil
}

// Validate checks every field and that vmID is the VM id derived from Name. It
// returns a typed servicecontract refusal and touches nothing on disk.
func (c ServiceConfig) Validate(vmID string) error {
	if err := checkServiceFields(vmID, c.launch(), c.LaunchDigest, c.PlacementEpoch); err != nil {
		return err
	}
	if c.BootEpoch < 1 {
		return sc.Refuse(sc.CodeInvalidLaunch, "boot epoch %d is below 1", c.BootEpoch)
	}
	return nil
}

// Record is the launch record of this config's boot.
func (c ServiceConfig) Record() ServiceLaunchRecord {
	return ServiceLaunchRecord{Name: c.Name, ImageID: c.ImageID, LaunchDigest: c.LaunchDigest, VCPU: c.VCPU, MemMiB: c.MemMiB,
		DiskGiB: c.DiskGiB, GuestPort: c.GuestPort, Reach: c.Reach, PlacementEpoch: c.PlacementEpoch, BootEpoch: c.BootEpoch, Secrets: c.Secrets, HTTPIngress: c.HTTPIngress.Clone()}
}

// ServiceLaunchRecord is launchRecord.Service (guest-release.json, beside
// launchRecord.Kind = "service"): what a service was launched with, so that
// reattach, the tap policy and a rebuild read the record and never infer. A
// record that fails Validate is treated as MISSING, and a service with no
// valid record gets no tap rule beyond the anti-spoof drop and is never
// adopted with computer rules (S3a, S3b).
type ServiceLaunchRecord struct {
	Name           string                 `json:"name"`
	ImageID        string                 `json:"image_id"`
	LaunchDigest   string                 `json:"launch_digest"`
	VCPU           int                    `json:"vcpu"`
	MemMiB         int                    `json:"mem_mib"`
	DiskGiB        int                    `json:"disk_gib"`
	GuestPort      int                    `json:"guest_port"`
	Reach          sc.ServiceReach        `json:"reach"`
	PlacementEpoch int64                  `json:"placement_epoch"`
	BootEpoch      int64                  `json:"boot_epoch"`
	Secrets        []string               `json:"secrets,omitempty"`      // the names on the drive at this boot; never a value, never a hash
	HTTPIngress    *sc.ServiceHTTPIngress `json:"http_ingress,omitempty"` // optional S7 inbound HTTP serving port + host loopback port
}

// Validate checks the record against the state directory name it was read
// from (dirName is the VM id).
func (r ServiceLaunchRecord) Validate(dirName string) error {
	l := sc.ServiceLaunch{Name: r.Name, ImageID: r.ImageID, VCPU: r.VCPU, MemMiB: r.MemMiB, DiskGiB: r.DiskGiB, GuestPort: r.GuestPort, Reach: r.Reach, HTTPIngress: r.HTTPIngress.Clone()}
	if err := checkServiceFields(dirName, l, r.LaunchDigest, r.PlacementEpoch); err != nil {
		return err
	}
	if r.BootEpoch < 1 {
		return sc.Refuse(sc.CodeInvalidLaunch, "boot epoch %d is below 1", r.BootEpoch)
	}
	return nil
}

// VMIsService reports whether a VM is a service by either witness. It is the
// only kind test for VM ids and state directories (the "service-" id space);
// servicecontract.KindOfID is the only kind test for PRINCIPALS (the "service:"
// id space). The two never mix: manager code uses this, the site's route fence
// uses KindOfID. Revision 4.
//
// Original wording: its state
// directory name begins "service-" or its launch record's kind says service.
// Whichever says it, it is one: the most restrictive reading wins.
func VMIsService(dirName, recordKind string) bool {
	return strings.HasPrefix(dirName, sc.ServiceVMPrefix) || recordKind == RecordKindService
}
