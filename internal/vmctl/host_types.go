package vmctl

import "errors"

// The vocabulary the host-side implementation (host_ops.go), the site's
// controller and the image store share with whoever drives a move.

// errCrashed is what a test's crash hook returns: a crash point ends the call as a
// crash would.
var errCrashed = errors.New("simulated crash")

// ErrComputerBusy: the guest refused its planned-restart marker (it is working).
var ErrComputerBusy = errors.New("the computer is busy; the move waits for it to be idle")

// ErrStartedNotRecorded: the computer started, and the record of it could not be
// saved. The caller treats the computer as running.
var ErrStartedNotRecorded = errors.New("the computer started but the record of it was not saved")

// MoveComputer is what the mover needs to know of a computer.
type MoveComputer struct {
	ComputerID        string `json:"computer_id"`
	VMID              string `json:"vm_id"`
	OwnerID           string `json:"owner_id"`
	DesktopID         string `json:"desktop_id"`
	ComputerKind      string `json:"computer_kind"`
	MachineCPUCount   int    `json:"cpu"`
	MachineMemSizeMib int    `json:"mem_mib"`
	WarmnessClass     string `json:"warmness_class,omitempty"`
}

// ImageInfo describes a computer's live data image on one site.
type ImageInfo struct {
	Present    bool   `json:"present"`
	Size       int64  `json:"size"`
	SHA256     string `json:"sha256,omitempty"` // of the image as verified on arrival
	Epoch      int64  `json:"epoch,omitempty"`  // the move that brought it
	Superseded bool   `json:"superseded,omitempty"`
	// Moved is the placement epoch of the move whose image is aside, or 0.
	Moved             int64 `json:"moved,omitempty"`
	SupersededAtEpoch int64 `json:"superseded_at_epoch,omitempty"`
	// AsideBeside is the epoch of an image aside that sits beside a live regular
	// file. Never a healthy shape: a blank image the manager made in the window
	// between the rename aside and the placeholder cannot be told from a real one by
	// its content, so the structure refuses.
	AsideBeside int64 `json:"aside_beside_live,omitempty"`
}

// EndpointStatus is what a site says about a computer.
type EndpointStatus struct {
	Site    string `json:"site"`
	Running bool   `json:"running"`
	// Unknown: the site cannot say whether the VM is up (its process table is
	// unreadable, or a process runs that it does not track). "Not running" is
	// believed only when Unknown is false.
	Unknown bool `json:"unknown,omitempty"`
	// UnknownWhy says which of the cases Unknown is, for the alert that names
	// the computer (it is not read for any decision).
	UnknownWhy    string    `json:"unknown_why,omitempty"`
	Healthy       bool      `json:"healthy"`
	BootEpoch     int64     `json:"boot_epoch"`
	StartedAtMove int64     `json:"started_at_placement_epoch"` // the placement epoch it was started under
	Image         ImageInfo `json:"image"`
	GuestRelease  string    `json:"guest_release,omitempty"`
	// GuestAddress is the guest's own address on the site, once it runs (station R1:
	// home binds it for the relayed identity).
	GuestAddress string `json:"guest_address,omitempty"`
	// RunningRelease is the guest release the running VM was launched from
	// ("" when it does not run, or the host cannot say). GuestRelease above is
	// the release the site boots now; the two differ after the site took a
	// new release and until the computer is restarted.
	RunningRelease string `json:"running_release,omitempty"`
	// GuestHealth is the guest's /health as the site read it now, answered only
	// to a status that asks for it (home's ring walk). Healthy above is the
	// status code alone; this also carries the appender wedge in the body.
	GuestHealth *ringHealth `json:"guest_health,omitempty"`
	// LaunchRelease is the release a boot of THIS computer on this site would
	// use now ("" when the site cannot say). It is not always GuestRelease: a
	// computer in the layered ring boots the layered release, and one the
	// ring walk holds boots an earlier one. A running guest is behind exactly
	// when RunningRelease differs from it.
	LaunchRelease string `json:"launch_release,omitempty"`
	// RunningContent and LaunchContent are what those two releases run,
	// without the commit their images were built from (vmmanager
	// ReleaseContentKey: release.json's content_digest, a hash of the guest's
	// whole fileset, kernel, initrd, layers and policy numbers; NOT
	// floor_digest, which leaves out autoputer, the frontend and skills). Release ids
	// are store-path hashes of an image that embeds the build commit, so a
	// deploy that changes no guest content still mints a new id; two ids with
	// the same non-empty content are the same guest. "" is unknown, and
	// unknown is never equal to anything (see runsLaunchContent).
	RunningContent string `json:"running_content,omitempty"`
	LaunchContent  string `json:"launch_content,omitempty"`
	// StoppedAt is the site's stop floor for the computer: the placement epoch
	// at or below which it was told to stop and will start nothing (0: never
	// told). A computer down at or below it is down by instruction, not dead.
	StoppedAt int64 `json:"stopped_at_placement_epoch,omitempty"`
	// RecordPhase is the host record's phase for the VM ("starting", "running",
	// "stopped"): a VM whose boot is in flight is down but not stopped.
	RecordPhase string `json:"record_phase,omitempty"`

	// The four fields below are the service VM contract (build plan I0.5). They
	// are for BOTH kinds, omitempty, and nothing sets them until station S2a:
	// today's JSON is byte for byte unchanged.
	//
	// Kind is "computer" or "service".
	Kind string `json:"kind,omitempty"`
	// ObeyedEpoch is the highest placement epoch this host has obeyed for the id
	// (HostController.st.Epochs).
	ObeyedEpoch int64 `json:"obeyed_epoch,omitempty"`
	// RunningImage is the release id the running VM was launched from ("" if not
	// running).
	RunningImage string `json:"running_image,omitempty"`
	// LaunchDigest is a service's Launch.Digest() at its running boot ("" for a
	// computer).
	LaunchDigest string `json:"launch_digest,omitempty"`
}

// runsLaunchRelease is true when the running guest is not behind a boot of its
// computer: it runs that release, or one with the same guest content under
// another id (a deploy that changed no guest content). It is the one test the
// site watch and RefreshInPlace share. Content is compared only when both
// sides say it; an unknown on either side falls back to the ids alone, so the
// guest is refreshed as it was before contents were carried.
func (st EndpointStatus) runsLaunchRelease() bool {
	if st.RunningRelease == st.LaunchRelease {
		return true
	}
	return st.RunningContent != "" && st.RunningContent == st.LaunchContent
}

// PreflightNeed is what a computer needs of a target.
type PreflightNeed struct {
	VMID         string `json:"vm_id"`
	DiskBytes    int64  `json:"disk_bytes"`
	MemMiB       int    `json:"mem_mib"`
	GuestRelease string `json:"guest_release,omitempty"`
}

// PreflightResult is the target's answer. Reasons is why not, if not OK.
type PreflightResult struct {
	OK           bool     `json:"ok"`
	Reasons      []string `json:"reasons,omitempty"`
	GuestRelease string   `json:"guest_release,omitempty"`
}

// StartSpec is what a target needs to cold boot the computer.
type StartSpec struct {
	Computer       MoveComputer `json:"computer"`
	PlacementEpoch int64        `json:"placement_epoch"`
	Site           string       `json:"site"`
	BootEpoch      int64        `json:"boot_epoch"`
	RealizationID  string       `json:"realization_id"`
	GuestRelease   string       `json:"guest_release,omitempty"`
	// Restart is a rollback's start of the image the site already held, not
	// the start of one that arrived for this epoch.
	Restart bool `json:"restart,omitempty"`
	// ImageSHA256 is the checksum of the image the move brought (the row's sha:):
	// the start of a moving computer on home is held to exactly it.
	ImageSHA256 string `json:"image_sha256,omitempty"`
	// Minted by home for exactly this admission; empty for home's own host,
	// which mints through its registry.
	GatewayToken               string `json:"gateway_token,omitempty"`
	ComputerCredentialEnvelope string `json:"computer_credential_envelope,omitempty"`
}
