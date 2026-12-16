package servicecontract

import (
	"regexp"
	"sort"
)

// ServiceCeilingFile is the site's own declaration of what it will ever run
// (I0.6), rendered by the SITE's nix (VMCTL_SERVICE_CEILING, default
// /etc/choir/service-ceiling.json) from the same option set home's catalog is
// rendered from, but on the site's own system: a compromised or confused home
// cannot exceed it. A missing or unreadable file means NO service may start
// (service_not_declared); the loader (S2a) treats an error here the same way.
type ServiceCeilingFile struct {
	Schema   int                       `json:"schema"` // 1
	Budget   ServiceBudget             `json:"budget"`
	Services map[string]ServiceCeiling `json:"services"` // key: service name
}

// ServiceBudget is the static per-site budget.
type ServiceBudget struct {
	MemMiB         int `json:"mem_mib"`           // sum over running+starting services of MemMiB+ServiceVMMOverheadMiB
	DiskGiB        int `json:"disk_gib"`          // sum of virtual DiskGiB
	MinFreeDiskGiB int `json:"min_free_disk_gib"` // free space on the state filesystem that must remain after a start
	MinFreeMemMiB  int `json:"min_free_mem_mib"`  // MemAvailable that must remain after this start and every other starting service's charge (I0.7.8)
}

// secretNameRE is the name of a service secret: the file name under the
// site's own secrets directory and the name in a ceiling's Secrets. One path
// component, never a separator or a dot (design 6.1).
var secretNameRE = regexp.MustCompile(`^[a-z][a-z0-9-]{1,30}$`)

// ValidSecretName reports whether name is a secret name (see secretNameRE).
func ValidSecretName(name string) bool { return secretNameRE.MatchString(name) }

// ServiceCeiling is what one declared service may ask at most, and which
// image of it the site considers current. Revision 7 adds the most the site
// lets the service reach and the names of the secrets the site holds for it;
// both are omitted when empty, so the file of a site that declares only the
// probe is byte for byte what it was.
type ServiceCeiling struct {
	Image       string              `json:"image"` // the release id the SITE's own configuration names for this service (ReleaseIDRE)
	MaxVCPU     int                 `json:"max_vcpu"`
	MaxMemMiB   int                 `json:"max_mem_mib"`
	MaxDiskGiB  int                 `json:"max_disk_gib"`
	Reach       ServiceReach        `json:"reach,omitzero"`         // the most this site lets the service reach (ServiceReach.Within)
	Secrets     []string            `json:"secrets,omitempty"`      // names only (SecretNameRE), sorted, unique; the site resolves each under its own directory; never a value
	HTTPIngress *ServiceHTTPIngress `json:"http_ingress,omitempty"` // exact inbound HTTP serving ingress this site grants (nil: none)
}

// DecodeCeiling reads and validates a ceiling file (strict: unknown fields,
// duplicate keys and trailing data are refused).
func DecodeCeiling(data []byte) (*ServiceCeilingFile, error) {
	var f ServiceCeilingFile
	if err := DecodeStrict(data, &f); err != nil {
		return nil, err
	}
	if err := f.Validate(); err != nil {
		return nil, err
	}
	return &f, nil
}

// Validate checks the schema, the budget and every declared service.
func (f *ServiceCeilingFile) Validate() error {
	if f == nil || f.Schema != 1 {
		return Refuse(CodeInvalidLaunch, "ceiling file: schema must be 1")
	}
	if f.Budget.MemMiB < 1 || f.Budget.DiskGiB < 1 || f.Budget.MinFreeDiskGiB < 0 || f.Budget.MinFreeMemMiB < 0 {
		return Refuse(CodeInvalidLaunch, "ceiling file: budget needs mem_mib and disk_gib of at least 1 and min_free_disk_gib and min_free_mem_mib of at least 0")
	}
	names := make([]string, 0, len(f.Services))
	for name := range f.Services {
		names = append(names, name)
	}
	sort.Strings(names)
	seenHostPorts := map[int]string{}
	for _, name := range names {
		c := f.Services[name]
		if err := checkName(name); err != nil {
			return err
		}
		if !ReleaseIDRE.MatchString(c.Image) {
			return Refuse(CodeInvalidLaunch, "ceiling file: image of %s is not a 32-character release id", name)
		}
		if err := c.Reach.Validate(); err != nil {
			return Refuse(CodeInvalidLaunch, "ceiling file: reach of %s: %v", name, err)
		}
		if c.HTTPIngress != nil {
			if err := c.HTTPIngress.Validate(0); err != nil {
				return Refuse(CodeInvalidLaunch, "ceiling file: http_ingress of %s: %v", name, err)
			}
			if prev, dup := seenHostPorts[c.HTTPIngress.HostPort]; dup {
				return Refuse(CodeInvalidLaunch, "ceiling file: http_ingress.host_port %d of %s overlaps with %s", c.HTTPIngress.HostPort, name, prev)
			}
			seenHostPorts[c.HTTPIngress.HostPort] = name
		}
		prevSecret := ""
		for _, sn := range c.Secrets {
			if !ValidSecretName(sn) {
				return Refuse(CodeInvalidLaunch, "ceiling file: secret name %q of %s is not a secret name (a-z, 0-9 and hyphen, 2 to 31 characters, starting with a letter)", clip(sn), name)
			}
			if sn <= prevSecret {
				return Refuse(CodeInvalidLaunch, "ceiling file: secrets of %s must be sorted and unique", name)
			}
			prevSecret = sn
		}
		for _, b := range []struct {
			what      string
			v, lo, hi int
		}{
			{"max_vcpu", c.MaxVCPU, MinServiceVCPU, MaxServiceVCPU},
			{"max_mem_mib", c.MaxMemMiB, MinServiceMemMiB, MaxServiceMemMiB},
			{"max_disk_gib", c.MaxDiskGiB, MinServiceDiskGiB, MaxServiceDiskGiB},
		} {
			if b.v < b.lo || b.v > b.hi {
				return Refuse(CodeInvalidLaunch, "ceiling file: %s of %s is %d, outside %d..%d", b.what, name, b.v, b.lo, b.hi)
			}
		}
	}
	return nil
}

// THE ORDER OF StartService's checks (revision 4, frozen; FakeServiceEndpoint
// and the shared cases pin it): (1) the (op, id) fence and the body's id check
// (CheckOpKind, CheckInstruction); (2) the home-role refusal; (3) the spec's
// Validate (invalid_launch, reach_not_supported); (4) the placement epoch is at
// least 1 and not behind the obeyed epoch (stale_epoch); (5) Declared; (6)
// CheckImage; (7) the release is held and is this service's (release_missing,
// image_not_a_service, image_name_mismatch); (8) CheckSizes (sizes, then reach: revision 7); (9) the jailer
// (jailer_required); (10) the state machine (Decide); (11) after a boot
// decision, the data image's size equals the launch's (disk_shrink), then the
// budget (Admit). service_stop, service_restart and service_status do (1), (2)
// and (4) (status is epoch-gated like every site route: handle's stale check
// runs before any handler) and then their state machine.
//
// The ceiling file is re-read on EVERY service request, and a file that is
// missing, unreadable or corrupt at that moment is a nil ceiling (nothing is
// declared: fail closed), so a deploy that rewrites it takes effect without a
// restart and a half-written file starts nothing. freeDiskGiB is the state
// filesystem's available blocks (Bavail, what an unprivileged writer can use)
// in whole GiB rounded down; memAvailMiB is MemAvailable from /proc/meminfo in
// whole MiB rounded down; both are read once per request.
//
// Declared returns the ceiling of a service, or service_not_declared (a nil
// file declares nothing) or invalid_launch for a bad name. The checks of
// StartService are in this order (I0.6): Declared, CheckImage, the release
// checks, CheckSizes, the state machine, the budget.
func (f *ServiceCeilingFile) Declared(name string) (ServiceCeiling, error) {
	if err := checkName(name); err != nil {
		return ServiceCeiling{}, err
	}
	if f == nil {
		return ServiceCeiling{}, Refuse(CodeServiceNotDeclared, "this site declares no services")
	}
	c, ok := f.Services[name]
	if !ok {
		return ServiceCeiling{}, Refuse(CodeServiceNotDeclared, "this site does not declare service %q", name)
	}
	return c, nil
}

// CheckImage: the launch's image must be the one the site names
// (image_not_current).
func (c ServiceCeiling) CheckImage(l ServiceLaunch) error {
	if l.ImageID != c.Image {
		return Refuse(CodeImageNotCurrent, "image %s is not the image this site names for %s", clip(l.ImageID), l.Name)
	}
	return nil
}

// CheckSizes: every size, then the reach, within the ceiling
// (service_ceiling_exceeded). A reach this revision does not carry at all is
// the launch's own Validate (reach_not_supported), which runs before.
func (c ServiceCeiling) CheckSizes(l ServiceLaunch) error {
	switch {
	case l.VCPU > c.MaxVCPU:
		return Refuse(CodeServiceCeilingExceeded, "vcpu %d is above this site's ceiling %d", l.VCPU, c.MaxVCPU)
	case l.MemMiB > c.MaxMemMiB:
		return Refuse(CodeServiceCeilingExceeded, "mem_mib %d is above this site's ceiling %d", l.MemMiB, c.MaxMemMiB)
	case l.DiskGiB > c.MaxDiskGiB:
		return Refuse(CodeServiceCeilingExceeded, "disk_gib %d is above this site's ceiling %d", l.DiskGiB, c.MaxDiskGiB)
	case !l.Reach.Within(c.Reach):
		return Refuse(CodeServiceCeilingExceeded, "reach asks for more than this site's ceiling grants")
	case l.HTTPIngress != nil && !l.HTTPIngress.Equal(c.HTTPIngress):
		return Refuse(CodeServiceCeilingExceeded, "http_ingress %d->%d is not granted by this site's ceiling", l.HTTPIngress.HostPort, l.HTTPIngress.GuestPort)
	}
	return nil
}

// Allows runs Declared, CheckImage and CheckSizes in that order (the release
// checks of the site sit between the last two in StartService).
func (f *ServiceCeilingFile) Allows(l ServiceLaunch) error {
	c, err := f.Declared(l.Name)
	if err != nil {
		return err
	}
	if err := c.CheckImage(l); err != nil {
		return err
	}
	return c.CheckSizes(l)
}

// THE LEDGER INVARIANT (revision 6). The budget is a ledger over the site's
// service RECORDS and nothing else. A record is written only AFTER the service's
// data image exists (admission, then idempotent image creation, then the
// record), so by construction "a record exists" == "its image exists"; a record
// is never deleted in slice 1. (A failure to create the image is a pre-effect
// refusal, image_create_failed: no record, no epoch raised, nothing charged.)
//
//	used memory == the sum, over records that are RESIDENT, of Charge(launch);
//	    a record is RESIDENT iff its phase is `starting` (that record IS the
//	    reservation) or its phase is `running` and its process is not proven
//	    down (liveness up, untracked or unknown). A `stopped` record, and a
//	    `running` record whose process is proven down (a crash), are not
//	    resident: they charge no memory.
//	used disk   == the sum, over ALL records, of the launch's DiskGiB (every
//	    record holds its image, whatever its phase and liveness).
//	admission of a boot of a service whose record already exists counts NO new
//	    disk (the image is already allocated and, by the disk rule, equal in
//	    size); a first boot counts DiskGiB as new allocation against free space.
//	the two sums move ONLY through the clauses above: a refusal, a status read
//	    and a controller restart move neither; a boot, a stop and a restart move
//	    them exactly as the phase and liveness they write say (a stop or a
//	    restart that writes `stopped` ends residency; a boot that is accepted
//	    begins it; a first accepted boot adds its image to disk); nothing else
//	    does.
//
// Ledger is the one place the sums are computed; Admit and the fake's status
// view both call it, and the property tests recompute them independently.

// BudgetEntry is one service record as the ledger sees it.
type BudgetEntry struct {
	Launch ServiceLaunch
	Phase  string // PhaseStarting, PhaseRunning or PhaseStopped
	Live   string // LiveUp, LiveUntracked, LiveDown or LiveUnknown (of a running record)
}

// Resident reports whether the record's charge counts against memory.
func (e BudgetEntry) Resident() bool {
	switch e.Phase {
	case PhaseStarting:
		return true
	case PhaseRunning:
		return e.Live != LiveDown
	}
	return false
}

// Charge is the memory one service counts: MemMiB plus the VMM overhead.
func Charge(l ServiceLaunch) int { return l.MemMiB + ServiceVMMOverheadMiB }

// Ledger returns used memory and used disk over records (see the invariant).
func Ledger(records []BudgetEntry) (memMiB, diskGiB int) {
	for _, r := range records {
		diskGiB += r.Launch.DiskGiB
		if r.Resident() {
			memMiB += Charge(r.Launch)
		}
	}
	return
}

// Admit is the static budget check of one boot (I0.7.8). records is every
// service record at the site; the entry with l's own name is the one being
// booted and is not counted (its charge is l's). newImage is true exactly when
// no record (so no image) exists for l's name: only then is l.DiskGiB new
// allocation against the free-space floor. The checks, in this order: memory
// over the budget; virtual disk over the budget; free disk (negative means
// unknown, which is a refusal) after the NEW allocation at least
// MinFreeDiskGiB; memAvailMiB (MemAvailable, one read; negative is unknown) at
// least MinFreeMemMiB + this charge + the charge of every OTHER `starting`
// record (not yet resident in MemAvailable). HostController.StartService calls
// this under its lock; the record in phase starting is the reservation; a
// refusal reserves nothing.
func (b ServiceBudget) Admit(records []BudgetEntry, l ServiceLaunch, freeDiskGiB, memAvailMiB int, newImage bool) error {
	var others []BudgetEntry
	startingOthers := 0
	for _, r := range records {
		if r.Launch.Name == l.Name {
			continue
		}
		others = append(others, r)
		if r.Phase == PhaseStarting {
			startingOthers += Charge(r.Launch)
		}
	}
	mem, disk := Ledger(others)
	mem += Charge(l)
	disk += l.DiskGiB
	newAlloc := 0
	if newImage {
		newAlloc = l.DiskGiB
	}
	switch {
	case mem > b.MemMiB:
		return Refuse(CodeServiceBudget, "memory %d MiB with overhead is over the site's budget %d MiB", mem, b.MemMiB)
	case disk > b.DiskGiB:
		return Refuse(CodeServiceBudget, "disk %d GiB is over the site's budget %d GiB", disk, b.DiskGiB)
	case freeDiskGiB < 0:
		return Refuse(CodeServiceBudget, "free disk is unknown")
	case freeDiskGiB-newAlloc < b.MinFreeDiskGiB:
		return Refuse(CodeServiceBudget, "%d GiB free less %d GiB of new allocation would leave under the minimum %d GiB", freeDiskGiB, newAlloc, b.MinFreeDiskGiB)
	case memAvailMiB < 0:
		return Refuse(CodeServiceBudget, "available memory is unknown")
	case memAvailMiB < b.MinFreeMemMiB+Charge(l)+startingOthers:
		return Refuse(CodeServiceBudget, "%d MiB available is under the floor %d MiB plus this and other starting services' %d MiB", memAvailMiB, b.MinFreeMemMiB, Charge(l)+startingOthers)
	}
	return nil
}
