package vmctl

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/yusefmosiah/go-choir/internal/placement"
	sc "github.com/yusefmosiah/go-choir/internal/servicecontract"
)

// The service site client (build plan I0.2, I0.4, I0.11, S5a1): home's four
// signed instructions to a site that runs services. Each is built and signed
// exactly as a computer instruction is (SiteClient.do and InstructionSigner:
// the same signer, the same retry after a site restart, no redirect followed,
// the answer unsigned and trusted only as site_client.go says). The signed
// operation IS the kind: service_start, service_status, service_stop,
// service_restart, each on the route and method the contract's table
// (servicecontract.SiteRoutes) names; the principal is "service:<name>"; the
// placement epoch is the call's.
//
// Home signs nothing it knows to be wrong: the (operation, id) pair is checked
// with the contract's own CheckOpKind, the body with the contract's Validate
// and CheckInstruction, before a request exists. A site's typed refusal comes
// back as *ServiceRefusal (servicecontract.Refusal) and nothing else does:
// a code the contract does not know, a known code with another HTTP status, an
// untyped answer, a redirect and a transport failure are plain errors the
// supervisor treats as "the site did not answer", never as a refusal it may
// branch on.

// SiteServiceClient is a site as the supervisor sees it (ServiceEndpoint) over
// a SiteClient.
type SiteServiceClient struct {
	C *SiteClient
}

var _ ServiceEndpoint = (*SiteServiceClient)(nil)

func (s *SiteServiceClient) SiteID() string { return s.C.Site }

// serviceRoute is the table's method and pattern for an operation.
func serviceRoute(op string) (method, pattern string, err error) {
	for _, r := range sc.SiteRoutes {
		if r.Op == op && r.Kind == sc.KindService {
			return r.Method, r.Pattern, nil
		}
	}
	return "", "", sc.Refuse(sc.CodeWrongKind, "operation %q is not a service operation", op)
}

// encodeServiceStart is the one encoding of a start body: the contract's type,
// declared field order, which Digest reads back unchanged.
func encodeServiceStart(spec sc.ServiceStartSpec) ([]byte, error) { return json.Marshal(spec) }

// call signs and sends one instruction and returns the 200 body.
func (s *SiteServiceClient) call(ctx context.Context, op, id string, epoch int64, q url.Values, body []byte) ([]byte, error) {
	if s == nil || s.C == nil {
		return nil, errors.New("no site client")
	}
	if err := sc.CheckOpKind(op, id); err != nil {
		return nil, err
	}
	if _, err := sc.ServiceName(id); err != nil {
		return nil, err
	}
	if epoch < 1 {
		return nil, sc.Refuse(sc.CodeInvalidLaunch, "placement epoch %d: an instruction names an epoch of 1 or more", epoch)
	}
	if s.C.Signer == nil {
		return nil, errors.New("home holds no instruction key: nothing is sent")
	}
	method, pattern, err := serviceRoute(op)
	if err != nil {
		return nil, err
	}
	status, _, raw, err := s.C.do(ctx, op, method, pattern, q, MoveComputer{ComputerID: id}, epoch, body)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, serviceAnswerError(status, raw)
	}
	return raw, nil
}

// serviceAnswerError turns a non-200 answer into a *ServiceRefusal only when
// the site named a code the contract defines AND used that code's HTTP status.
// Anything else is the plain error a computer call gets.
func serviceAnswerError(status int, raw []byte) error {
	var e vmctlErrorResponse
	if json.Unmarshal(raw, &e) == nil && e.Code != "" {
		for _, row := range sc.RefusalTable {
			if row.Code == e.Code && row.Status == status {
				return &sc.Refusal{Code: e.Code, Status: status, Detail: clipDetail(e.Error)}
			}
		}
	}
	return siteError(status, raw)
}

func clipDetail(s string) string {
	if r := []rune(s); len(r) > 512 {
		return string(r[:512])
	}
	return s
}

// Status is GET service/status?name=<name>; no body.
func (s *SiteServiceClient) Status(ctx context.Context, id string, placementEpoch int64) (ServiceStatus, error) {
	name, err := serviceNameFor("service_status", id)
	if err != nil {
		return ServiceStatus{}, err
	}
	raw, err := s.call(ctx, "service_status", id, placementEpoch, url.Values{"name": {name}}, nil)
	if err != nil {
		return ServiceStatus{}, err
	}
	var st ServiceStatus
	if err := json.Unmarshal(raw, &st); err != nil {
		return ServiceStatus{}, fmt.Errorf("site %s sent a service status that is not JSON: %w", s.C.Site, err)
	}
	if st.Kind != sc.KindService {
		return ServiceStatus{}, fmt.Errorf("site %s answered a service status with kind %q", s.C.Site, st.Kind)
	}
	// The answer is checked against what was asked. ServiceStatus carries no
	// service name (S2b requirement: it should), so what it does carry is held to
	// what home knows: the site that answered, an obeyed epoch that cannot exceed
	// the epoch asked at (status is epoch-gated: a higher one would have been
	// stale_epoch), and a phase the table has. A mismatch is a plain error, never
	// a held floor, so the next pass asks again.
	if st.Site != s.C.Site {
		return ServiceStatus{}, fmt.Errorf("site %s answered a service status for site %q", s.C.Site, st.Site)
	}
	if st.ObeyedEpoch > placementEpoch {
		return ServiceStatus{}, fmt.Errorf("site %s answered %s at epoch %d with an obeyed epoch %d", s.C.Site, id, placementEpoch, st.ObeyedEpoch)
	}
	switch st.Phase {
	case sc.PhaseNone, sc.PhaseStarting, sc.PhaseRunning, sc.PhaseStopped:
	default:
		return ServiceStatus{}, fmt.Errorf("site %s answered a service status with phase %q", s.C.Site, st.Phase)
	}
	if err := checkServiceStatusLive(st); err != nil {
		return ServiceStatus{}, fmt.Errorf("site %s answered a service status that contradicts itself: %w", s.C.Site, err)
	}
	return st, nil
}

// Start is POST service/start. The instruction's id is service:<Launch.Name>.
func (s *SiteServiceClient) Start(ctx context.Context, placementEpoch int64, spec sc.ServiceStartSpec) error {
	if err := spec.Validate(); err != nil {
		return err
	}
	id, err := sc.ServiceID(spec.Launch.Name)
	if err != nil {
		return err
	}
	if err := spec.CheckInstruction(id); err != nil {
		return err
	}
	body, err := encodeServiceStart(spec)
	if err != nil {
		return err
	}
	_, err = s.call(ctx, "service_start", id, placementEpoch, nil, body)
	return err
}

// Stop is POST service/stop {name}; it leaves a floor at the epoch.
func (s *SiteServiceClient) Stop(ctx context.Context, id string, placementEpoch int64) error {
	name, err := serviceNameFor("service_stop", id)
	if err != nil {
		return err
	}
	req := sc.ServiceStopRequest{Name: name}
	if err := req.Validate(); err != nil {
		return err
	}
	body, _ := json.Marshal(req)
	_, err = s.call(ctx, "service_stop", id, placementEpoch, nil, body)
	return err
}

// Restart is POST service/restart {name, boot_epoch}; it leaves no floor.
func (s *SiteServiceClient) Restart(ctx context.Context, id string, placementEpoch, bootEpoch int64) error {
	name, err := serviceNameFor("service_restart", id)
	if err != nil {
		return err
	}
	req := sc.ServiceRestartRequest{Name: name, BootEpoch: bootEpoch}
	if err := req.Validate(); err != nil {
		return err
	}
	body, _ := json.Marshal(req)
	_, err = s.call(ctx, "service_restart", id, placementEpoch, nil, body)
	return err
}

// NeedsStatusRead reports whether a failed call must be followed by a read of
// service_status before anything is sent again (revision 6). `starting`: the
// site holds the service's lock and a boot is in flight (a caller that timed
// out only stopped listening; the boot goes on to its terminal save), so a
// retry would only get `starting` again: read the status later. An APPLIED
// failure (boot_failed): the instruction took effect, the epoch is raised and
// the record is kept stopped: the status says what is true; a blind retry at the
// same epochs is refused.
func NeedsStatusRead(err error) bool {
	code := sc.CodeOf(err)
	return code == sc.CodeStarting || sc.Applied(code)
}

// serviceNameFor is the fence every call starts with: the (operation, id) kind
// pair first (a computer id is wrong_kind), then the name (a service form with
// a bad name is invalid_launch), exactly the order a site checks them in.
func serviceNameFor(op, id string) (string, error) {
	if err := sc.CheckOpKind(op, id); err != nil {
		return "", err
	}
	return sc.ServiceName(id)
}

// serviceCallTimeout bounds one service call. It is set on the client, not
// left to SiteClient's own default, so a change there cannot unbound it. A boot
// that outlives it goes on at the site and the retry answers `starting`.
const serviceCallTimeout = 2 * time.Minute

// siteLookupTimeout bounds the read of one site row.
const siteLookupTimeout = 10 * time.Second

// siteLookup is what the endpoint factory reads of the placement store.
type siteLookup interface {
	Site(ctx context.Context, id string) (placement.Site, error)
	CheckEndpoint(endpoint string) error
}

// LocalServiceEndpoint is home's own host as the supervisor and operator see
// it (station S5b): an in-process ServiceEndpoint over home's HostController,
// parallel to cold_move_local.go's LocalEndpoint for computers. Every call
// passes through the same kind fence, body validation, ceiling, budget and
// state machine as a remote site.
type LocalServiceEndpoint struct {
	Site string
	HC   *HostController
}

var _ ServiceEndpoint = (*LocalServiceEndpoint)(nil)

func (l *LocalServiceEndpoint) SiteID() string { return l.Site }

func (l *LocalServiceEndpoint) Status(ctx context.Context, id string, placementEpoch int64) (ServiceStatus, error) {
	if l == nil || l.HC == nil {
		return ServiceStatus{}, sc.Refuse(sc.CodeWrongKind, "home has no local service host controller")
	}
	if err := ctx.Err(); err != nil {
		return ServiceStatus{}, err
	}
	name, err := serviceNameFor("service_status", id)
	if err != nil {
		return ServiceStatus{}, err
	}
	return l.HC.StatusService(name, SiteInstruction{Op: "service_status", Site: l.Site, ComputerID: id, PlacementEpoch: placementEpoch})
}

func (l *LocalServiceEndpoint) Start(ctx context.Context, placementEpoch int64, spec sc.ServiceStartSpec) error {
	if l == nil || l.HC == nil {
		return sc.Refuse(sc.CodeWrongKind, "home has no local service host controller")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := spec.Validate(); err != nil {
		return err
	}
	id, err := sc.ServiceID(spec.Launch.Name)
	if err != nil {
		return err
	}
	if err := spec.CheckInstruction(id); err != nil {
		return err
	}
	return l.HC.StartService(spec, SiteInstruction{Op: "service_start", Site: l.Site, ComputerID: id, PlacementEpoch: placementEpoch})
}

func (l *LocalServiceEndpoint) Stop(ctx context.Context, id string, placementEpoch int64) error {
	if l == nil || l.HC == nil {
		return sc.Refuse(sc.CodeWrongKind, "home has no local service host controller")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	name, err := serviceNameFor("service_stop", id)
	if err != nil {
		return err
	}
	if err := (sc.ServiceStopRequest{Name: name}).Validate(); err != nil {
		return err
	}
	return l.HC.StopService(name, SiteInstruction{Op: "service_stop", Site: l.Site, ComputerID: id, PlacementEpoch: placementEpoch})
}

func (l *LocalServiceEndpoint) Restart(ctx context.Context, id string, placementEpoch, bootEpoch int64) error {
	if l == nil || l.HC == nil {
		return sc.Refuse(sc.CodeWrongKind, "home has no local service host controller")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	name, err := serviceNameFor("service_restart", id)
	if err != nil {
		return err
	}
	if err := (sc.ServiceRestartRequest{Name: name, BootEpoch: bootEpoch}).Validate(); err != nil {
		return err
	}
	return l.HC.RestartService(name, bootEpoch, SiteInstruction{Op: "service_restart", Site: l.Site, ComputerID: id, PlacementEpoch: placementEpoch})
}

// NewServiceSiteEndpoints is the service stations' endpoint factory, as
// NewSiteEndpoints is the mover's: a remote site is a SiteClient at the
// endpoint its row in `sites` names, signed with home's key. Pass a local
// ServiceEndpoint via NewServiceSiteEndpointsWithLocal so home supervises its
// own locally-placed services directly (station S5b).
func NewServiceSiteEndpoints(sites siteLookup, homeID string, signer *InstructionSigner) func(siteID string) (ServiceEndpoint, error) {
	return NewServiceSiteEndpointsWithLocal(sites, homeID, nil, signer)
}

// NewServiceSiteEndpointsWithLocal is NewServiceSiteEndpoints with home's own
// local service endpoint (station S5b). When id == homeID and local != nil,
// home supervises its own host directly with no tunnel or signing key needed.
func NewServiceSiteEndpointsWithLocal(sites siteLookup, homeID string, local ServiceEndpoint, signer *InstructionSigner) func(siteID string) (ServiceEndpoint, error) {
	return func(id string) (ServiceEndpoint, error) {
		if id == homeID {
			if local != nil {
				return local, nil
			}
			return nil, sc.Refuse(sc.CodeWrongKind, "home has no local service host controller configured")
		}
		if signer == nil {
			return nil, errors.New("home holds no instruction key (the choir-instruction-key credential, or VMCTL_INSTRUCTION_KEY_FILE)")
		}
		ctx, cancel := context.WithTimeout(context.Background(), siteLookupTimeout)
		defer cancel()
		site, err := sites.Site(ctx, id)
		if err != nil {
			return nil, fmt.Errorf("site %s is not enrolled: %w", id, err)
		}
		if site.Endpoint == "" {
			return nil, fmt.Errorf("site %s has no endpoint: enrol it (POST /internal/vmctl/sites)", id)
		}
		if err := sites.CheckEndpoint(site.Endpoint); err != nil {
			return nil, fmt.Errorf("site %s has an endpoint home will not send instructions to: %w", id, err)
		}
		return &SiteServiceClient{C: &SiteClient{Site: id, BaseURL: site.Endpoint, Signer: signer, Timeout: serviceCallTimeout}}, nil
	}
}

// checkServiceStatusLive refuses a status whose `live` is not one of the four
// values, or contradicts `running` or `unknown`: a contradictory status is an
// error, never a value (an absent `live` is an older site and is read as before).
func checkServiceStatusLive(st ServiceStatus) error {
	switch st.Live {
	case "":
		return nil
	case sc.LiveUp, sc.LiveUntracked, sc.LiveDown, sc.LiveUnknown:
	default:
		return fmt.Errorf("live %q is not up, untracked, down or unknown", st.Live)
	}
	if st.Running && st.Live != sc.LiveUp {
		return fmt.Errorf("running with live %q", st.Live)
	}
	if st.Unknown != (st.Live == sc.LiveUnknown) {
		return fmt.Errorf("unknown=%v with live %q", st.Unknown, st.Live)
	}
	return nil
}
