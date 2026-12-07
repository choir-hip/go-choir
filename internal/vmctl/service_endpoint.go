package vmctl

import (
	"context"

	sc "github.com/yusefmosiah/go-choir/internal/servicecontract"
)

// ServiceRefusal is the typed refusal a site answers with (I0.3): Code, Status
// and Detail. Use errors.As, or servicecontract.CodeOf; never a string match.
type ServiceRefusal = sc.Refusal

// ServiceEndpoint is one site as the supervisor sees it: a SiteClient over the
// tunnel, or (S5b) home's own host (build plan I0.11). Every method's
// placement epoch is the instruction's PlacementEpoch; id is "service:<name>".
// Each method maps to exactly one route and body of I0.2 and I0.4; answers are
// the typed refusals of I0.3 as *ServiceRefusal, and a transport failure is
// any other error. S5a1 and S5a2 are written against FakeServiceEndpoint.
type ServiceEndpoint interface {
	SiteID() string
	Status(ctx context.Context, id string, placementEpoch int64) (ServiceStatus, error) // GET service/status?name=
	Start(ctx context.Context, placementEpoch int64, spec sc.ServiceStartSpec) error    // POST service/start
	Stop(ctx context.Context, id string, placementEpoch int64) error                    // POST service/stop {name}; leaves a floor
	Restart(ctx context.Context, id string, placementEpoch, bootEpoch int64) error      // POST service/restart {name, boot_epoch}; leaves no floor
}

// ServiceStatus is the body of GET /internal/site/service/status?name=<name>:
// an EndpointStatus plus the budget view, JSON-encoded as one object (the
// embedded fields are flattened by encoding/json). It is read-only: it never
// binds a VM id and never writes. Services report Kind, ObeyedEpoch,
// RunningImage and LaunchDigest, and never RunningRelease, LaunchRelease or
// GuestRelease.
type ServiceStatus struct {
	EndpointStatus
	Budget ServiceBudgetView `json:"budget"`
	// CeilingImage is the release id the SITE's ceiling names for this service
	// ("" if undeclared): home reads it to decide wait vs start (I0.7.10).
	CeilingImage string `json:"ceiling_image,omitempty"`
	// Phase is the record's phase: "none", "starting", "running" or "stopped".
	// A caller whose request timed out reads it before retrying: `starting` means
	// a boot is in flight (or died with its controller) and the retry will be
	// answered `starting` until it ends; `running` or `stopped` is its result.
	Phase string `json:"phase,omitempty"`
	// Live is the site's own reading of the process: sc.LiveUp, LiveUntracked,
	// LiveDown or LiveUnknown. "" is an older site; see ServiceLive.
	Live string `json:"live,omitempty"`
}

// ServiceLive is the liveness a status reports. An absent Live (an older site)
// is the reading home always had: up if Running, unknown if Unknown, else down.
func ServiceLive(st ServiceStatus) string {
	if st.Live != "" {
		return st.Live
	}
	switch {
	case st.Unknown:
		return sc.LiveUnknown
	case st.Running:
		return sc.LiveUp
	}
	return sc.LiveDown
}

// ServiceBudgetView is the site's static budget as it stands, exactly the
// ledger of servicecontract.Ledger. MemMiB is MemMiB+ServiceVMMOverheadMiB
// summed over RESIDENT records: phase `starting`, or phase `running` with the
// process not proven down (a crashed record and a stopped one count none).
// DiskGiB is the VIRTUAL size summed over ALL records (each holds its image).
// The totals come from the site's ceiling file.
type ServiceBudgetView struct {
	MemMiBUsed   int `json:"mem_mib_used"`
	MemMiBTotal  int `json:"mem_mib_total"`
	DiskGiBUsed  int `json:"disk_gib_used"`
	DiskGiBTotal int `json:"disk_gib_total"`
}
