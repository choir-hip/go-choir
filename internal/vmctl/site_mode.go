package vmctl

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	sc "github.com/yusefmosiah/go-choir/internal/servicecontract"
	"github.com/yusefmosiah/go-choir/internal/siteforward"
)

// Site mode (station M5; the role is read from configuration, see
// SiteRoleFor). A vmctl that is not the home's holds NO authority:
//
//   - it has no control database, no placement table, no registry of
//     computers, no credential issuer and no route authority; cmd/vmctl does
//     not build any of them in this mode;
//   - it never writes a placement and never mints a credential;
//   - it starts a VM only on a valid, signed instruction from home's vmctl
//     (site_instruction.go) that names this site, the computer, the admitted
//     placement epoch, and carries what the boot needs (the credentials home
//     minted for that admission, the boot epoch). With no instruction, a bad
//     one, one for another site, or one whose epoch is behind what this site
//     has already obeyed for the computer, it starts nothing;
//   - it boots only from a data image it verified by checksum on arrival, for
//     the same placement epoch.
//
// "No DSN means no gate" (the development path of the home's vmctl) is not
// what protects a site: a site has no gate to leave open, only these routes,
// and every one of them but /health demands the instruction.

// SiteRole values.
const (
	SiteRoleHome = "home"
	SiteRoleSite = "site"
)

// ResolveRole decides what this vmctl is, failing closed: a host is home only
// by an explicit marker, never by the absence of one.
//
//   - VMCTL_ROLE=home or =site says so outright;
//   - else a site id that is exactly the home's (node-b) is home;
//   - else, with NO site id, the host is home only if it holds the control
//     database (CHOIR_PG_CONTROL_DSN): that is what Node B is today (its unit
//     sets no VMCTL_SITE_ID, nix/node-b.nix choirSite.siteId = null, and has
//     the DSN), so Node B stays home with no host change, while a site, which
//     never has the control database, is not;
//   - everything else, an unset id with no control database, a typo, a named
//     site, is a SITE: it holds no authority and starts nothing without
//     home's instruction.
//
// siteID is the id the role runs under: the configured one, or the home's for
// a home with none.
func ResolveRole(roleEnv, siteEnv string, hasControlDSN bool) (role, siteID string) {
	roleEnv, siteEnv = strings.ToLower(strings.TrimSpace(roleEnv)), strings.TrimSpace(siteEnv)
	switch {
	case roleEnv == SiteRoleHome:
		return SiteRoleHome, ResolveSiteID(siteEnv)
	case roleEnv == SiteRoleSite:
		return SiteRoleSite, siteEnv
	case siteEnv == DefaultSiteID:
		// The legacy implicit marker: a host whose site id is node-b and that
		// names no role is home, as it always was. A home that is not node-b
		// names VMCTL_ROLE=home; its site id must then be the database's home
		// (InitPlacements refuses it otherwise).
		return SiteRoleHome, siteEnv
	}
	return SiteRoleSite, siteEnv
}

// SiteHost is what a site's controller needs of the VM manager. "Not in the
// manager's table" is never "stopped": a Firecracker process that survived a
// vmctl restart is in the process table and not in the manager's, so a site
// proves a VM down only with both (LiveVMs), and an answer it cannot get is
// unknown, never down.
type SiteHost interface {
	ReserveBootEpoch(vmID string, minimum int64) (int64, error)
	BootVM(cfg VMManagerConfig) (*VMInstanceInfo, error)
	StopVM(vmID string) error
	GetVM(vmID string) *VMInstanceInfo
	CheckHealth(vmID string) (bool, error)
	// LiveVMs is the Firecracker processes on the host, by VM id.
	LiveVMs() (map[string][]int, error)
	// ReapVM kills the processes of a VM the manager does not track and
	// returns only once they are gone.
	ReapVM(vmID string) error
	// ReattachVM adopts a surviving process the site itself started.
	ReattachVM(vmID, hostURL string, bootEpoch int64) (*VMInstanceInfo, error)
}

// SiteConfig configures a site's controller.
type SiteConfig struct {
	SiteID   string
	StateDir string // VM_STATE_DIR: <StateDir>/<vmID>/data.img
	Verifier *InstructionVerifier
	// Forward verifies the proxy's signed forwards of browsers' requests
	// (internal/siteforward). Nil: every forward is refused.
	Forward *siteforward.Verifier
	Host    SiteHost
	// FreeDisk, FreeMemMiB and Release default to the real host's.
	FreeDisk       func(path string) (uint64, error)
	FreeMemMiB     func() (int, error)
	HasRelease     func(id string) bool // is this guest release on this site
	CurrentRelease func() string
	// LaunchRelease is the release a boot of the computer would use now
	// (vmmanager.Manager.LaunchReleaseID); nil when the site cannot say.
	LaunchRelease func(computerID string) string
	// ReleaseContent is what a release runs, without its build commit
	// (vmmanager.Manager.ReleaseContentKey); "" when it cannot say. Nil: the
	// site never says, and a computer on an older release id is refreshed.
	ReleaseContent func(releaseID string) string
	// Marker asks a running guest for its planned-restart marker before the
	// site stops it (default: the HTTP call home's own vmctl makes).
	Marker guestPlannedRestartMarker
	// StateFile keeps what the site started and obeyed (see siteState). A write
	// that fails fails the operation that needed it.
	StateFile string
	// Role is SiteRoleSite (the default) or SiteRoleHome. A controller of the
	// home role refuses every service operation (wrong_kind) until S5b.
	Role string
	// ServiceCeiling is the site's own ceiling file, read at every service
	// request; nil (a missing or unreadable file) declares nothing.
	ServiceCeiling func() *sc.ServiceCeilingFile
	// ManagerUsage, when set, is the VM manager's own release usage
	// (vmmanager.Manager.GuestReleaseUsage), adapted by cmd/vmctl. The
	// site's host-local guest-releases answer merges it with the host's
	// records and state directory.
	ManagerUsage   func() SiteManagerReleaseUsage
	JailChrootBase string
	JailExecName   string
}

// SiteController is the signed-HTTP adapter of the one host-side implementation
// (host_ops.go) for a site's vmctl: it verifies the instruction and maps the
// route to a HostController call. It has no stop, proof, floor, lock or image
// logic of its own.
type SiteController struct {
	cfg    SiteConfig
	hc     *HostController
	images *imageStore
}

// NewSiteController returns the controller of a site.
func NewSiteController(cfg SiteConfig) (*SiteController, error) {
	// A site has no database and is told no home: whether this id is home's is
	// decided where the database is (home's vmctl refuses to start unless its
	// own id is the table's home), not here.
	if cfg.SiteID == "" {
		return nil, errors.New("a site's controller needs a site id")
	}
	if cfg.StateDir == "" {
		return nil, errors.New("a site's controller needs a state directory")
	}
	if cfg.FreeDisk == nil {
		cfg.FreeDisk = freeBytes
	}
	if cfg.FreeMemMiB == nil {
		cfg.FreeMemMiB = hostAvailableMemMiB
	}
	// NewSiteController is the constructor of a SITE: an unset role means site,
	// "home" is accepted so a test can build a home-role controller, anything
	// else is a mistake. (A HostController built any other way, with no Role, is
	// the home role and refuses every service call.)
	switch cfg.Role {
	case "":
		cfg.Role = SiteRoleSite
	case SiteRoleSite, SiteRoleHome:
	default:
		return nil, fmt.Errorf("a site's controller has role %q: want %q or %q", cfg.Role, SiteRoleSite, SiteRoleHome)
	}
	s := &SiteController{cfg: cfg}
	hc, err := newHostController(HostConfig{
		Label:     cfg.SiteID,
		StateDir:  cfg.StateDir,
		StateFile: func() string { return s.cfg.StateFile },
		Host:      func() SiteHost { return s.cfg.Host },
		Marker:    func() guestPlannedRestartMarker { return s.cfg.Marker },
		Role:      cfg.Role,
		ServiceCeiling: func() *sc.ServiceCeilingFile {
			if s.cfg.ServiceCeiling == nil {
				return nil
			}
			return s.cfg.ServiceCeiling()
		},
		FreeDisk:       func(p string) (uint64, error) { return s.cfg.FreeDisk(p) },
		FreeMemMiB:     func() (int, error) { return s.cfg.FreeMemMiB() },
		JailChrootBase: cfg.JailChrootBase,
		JailExecName:   cfg.JailExecName,
	})
	if err != nil {
		return nil, err
	}
	s.hc, s.images = hc, hc.images
	return s, nil
}

// Reconcile is HostController.Reconcile.
func (s *SiteController) Reconcile() []string { return s.hc.Reconcile() }

// RegisterSiteRoutes registers the site's routes and nothing else: /health
// and the instructed operations.
func (s *SiteController) RegisterSiteRoutes(mux interface {
	HandleFunc(pattern string, handler http.HandlerFunc)
}) {
	mux.HandleFunc("/internal/site/status", s.handle("status", http.MethodGet, s.status))
	mux.HandleFunc("/internal/site/preflight", s.handle("preflight", http.MethodPost, s.preflight))
	mux.HandleFunc("/internal/site/quiesce", s.handle("quiesce", http.MethodPost, s.quiesce))
	mux.HandleFunc("/internal/site/checksum", s.handle("checksum", http.MethodPost, s.checksum))
	mux.HandleFunc("/internal/site/image/read", s.handle("image_read", http.MethodGet, s.imageRead))
	mux.HandleFunc("/internal/site/image/read-live", s.handle("image_read_live", http.MethodGet, s.imageReadLive))
	mux.HandleFunc("/internal/site/image/digests", s.handle("image_digests", http.MethodGet, s.imageDigests))
	mux.HandleFunc("/internal/site/image/write-blocks", s.handle("image_write_blocks", http.MethodPut, s.imageWriteBlocks))
	mux.HandleFunc("/internal/site/image/received", s.handle("image_received", http.MethodGet, s.imageReceived))
	mux.HandleFunc("/internal/site/image/write", s.handle("image_write", http.MethodPut, s.imageWrite))
	mux.HandleFunc("/internal/site/image/finish", s.handle("image_finish", http.MethodPost, s.imageFinish))
	mux.HandleFunc("/internal/site/start", s.handle("start", http.MethodPost, s.start))
	mux.HandleFunc("/internal/site/stop", s.handle("stop", http.MethodPost, s.stop))
	mux.HandleFunc("/internal/site/stop-for-restart", s.handle("stop_for_restart", http.MethodPost, s.stopForRestart))
	mux.HandleFunc("/internal/site/supersede", s.handle("supersede", http.MethodPost, s.supersede))
	mux.HandleFunc("/internal/site/restore", s.handle("restore", http.MethodPost, s.restore))
	mux.HandleFunc("/internal/site/reap-superseded", s.handle("reap_superseded", http.MethodPost, s.reapSuperseded))
	// The service family (build plan S2b): the contract's state machine over
	// the manager's service launch path (service_routes.go).
	mux.HandleFunc("/internal/site/service/status", s.handle("service_status", http.MethodGet, s.serviceStatus))
	mux.HandleFunc("/internal/site/service/start", s.handle("service_start", http.MethodPost, s.serviceStart))
	mux.HandleFunc("/internal/site/service/stop", s.handle("service_stop", http.MethodPost, s.serviceStop))
	mux.HandleFunc("/internal/site/service/restart", s.handle("service_restart", http.MethodPost, s.serviceRestart))
	// Not an instruction: the signed forward of a browser's request for a
	// computer that runs here (site_forward.go).
	mux.HandleFunc(siteforward.Prefix+"/", s.forward)
}

type siteHandler func(w http.ResponseWriter, r *http.Request, in SiteInstruction, body []byte)

const siteBodyLimit = MoveChunkSize + (1 << 20)

// handle wraps a route: method, then the instruction, then the epoch rule,
// then the operation. Nothing is done before the instruction verifies.
func (s *SiteController) handle(op, method string, fn siteHandler) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != method {
			writeVMCTLJSON(w, http.StatusMethodNotAllowed, vmctlErrorResponse{Error: "method not allowed"})
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, siteBodyLimit))
		if err != nil {
			writeVMCTLJSON(w, http.StatusBadRequest, vmctlErrorResponse{Error: "request body too large or unreadable"})
			return
		}
		in, ierr := s.cfg.Verifier.Verify(r, op, body)
		if ierr != nil {
			log.Printf("vmctl: site %s refused %s: %s", s.cfg.SiteID, op, ierr.Reason)
			writeVMCTLJSON(w, ierr.Status, vmctlErrorResponse{Error: ierr.Reason, Code: ierr.Code})
			return
		}
		// THE choke point of the kind fence (I0.4): the operation must be in the
		// route table, and its kind must be the kind of the principal's form. It
		// runs on a verified instruction and before anything reads the computer
		// or a VM id, and before any handler. A refusal changes nothing.
		if err := sc.CheckOpKind(op, in.ComputerID); err != nil {
			log.Printf("vmctl: site %s refused %s: %v", s.cfg.SiteID, clipID(op), err)
			writeRefusal(w, err)
			return
		}
		// An instruction behind what this site has obeyed for the computer is
		// a stale one (a replay of an old move, a delayed message): refused.
		// A service call judges the epoch itself, after its body is validated and
		// with the typed stale_epoch (service_host.go serviceAdmit).
		if !sc.IsServiceID(in.ComputerID) && s.hc.behind(in.ComputerID, in.PlacementEpoch) {
			writeVMCTLJSON(w, http.StatusConflict, vmctlErrorResponse{Error: errStaleInstruct.Error()})
			return
		}
		fn(w, r, in, body)
	}
}

// reply writes the error of a host operation with the status it carries.
func reply(w http.ResponseWriter, err error) {
	var he *hostError
	if errors.As(err, &he) {
		code := he.Code
		if errors.Is(he, ErrComputerBusy) {
			code = CodeBusy
		}
		writeVMCTLJSON(w, he.Status, vmctlErrorResponse{Error: he.Error(), Code: code})
		return
	}
	writeVMCTLJSON(w, http.StatusInternalServerError, vmctlErrorResponse{Error: err.Error()})
}

func decodeBody(w http.ResponseWriter, body []byte, v any) bool {
	dec := json.NewDecoder(strings.NewReader(string(body)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		writeVMCTLJSON(w, http.StatusBadRequest, vmctlErrorResponse{Error: "invalid JSON body"})
		return false
	}
	return true
}

func (s *SiteController) status(w http.ResponseWriter, r *http.Request, in SiteInstruction, _ []byte) {
	vmID := r.URL.Query().Get("vm_id")
	if err := s.hc.VerifyVM(vmID, in.ComputerID); err != nil {
		reply(w, err)
		return
	}
	st := s.hc.StatusFor(vmID, in.ComputerID)
	st.Site = s.cfg.SiteID
	st.StoppedAt = s.hc.StopFloorOf(in.ComputerID)
	if s.cfg.LaunchRelease != nil {
		st.LaunchRelease = s.cfg.LaunchRelease(in.ComputerID)
	}
	if s.cfg.ReleaseContent != nil {
		if st.RunningRelease != "" {
			st.RunningContent = s.cfg.ReleaseContent(st.RunningRelease)
		}
		if st.LaunchRelease != "" {
			st.LaunchContent = s.cfg.ReleaseContent(st.LaunchRelease)
		}
	}
	if s.cfg.CurrentRelease != nil {
		st.GuestRelease = s.cfg.CurrentRelease()
	}
	if r.URL.Query().Get("guest_health") == "1" && st.Running && !st.Unknown {
		st.GuestHealth = s.guestHealth(r.Context(), in.ComputerID, in.PlacementEpoch)
	}
	writeVMCTLJSON(w, http.StatusOK, st)
}

// siteGuestHealthTimeout bounds the site's read of its guest's /health, inside
// home's tick deadline (ringProbeDeadline).
const siteGuestHealthTimeout = 8 * time.Second

// guestHealth reads /health of the guest this site's own record names at the
// instructed placement epoch (GuestFor), never an address from the request.
func (s *SiteController) guestHealth(ctx context.Context, computerID string, epoch int64) *ringHealth {
	guest, err := s.hc.GuestFor(computerID, epoch)
	if err != nil {
		return &ringHealth{Unprobed: true, Detail: ringPrintable(err.Error(), 300)}
	}
	ctx, cancel := context.WithTimeout(ctx, siteGuestHealthTimeout)
	defer cancel()
	h := httpRingHealth(ctx, VMOwnership{ComputerURL: guest})
	h.Detail = ringPrintable(h.Detail, 300)
	return &h
}

func (s *SiteController) preflight(w http.ResponseWriter, r *http.Request, in SiteInstruction, body []byte) {
	var need PreflightNeed
	if !decodeBody(w, body, &need) {
		return
	}
	res := PreflightResult{OK: true}
	fail := func(format string, args ...any) {
		res.OK = false
		res.Reasons = append(res.Reasons, fmt.Sprintf(format, args...))
	}
	if free, err := s.cfg.FreeDisk(s.cfg.StateDir); err != nil {
		fail("disk space not readable: %v", err)
	} else if need.DiskBytes > 0 && free < uint64(need.DiskBytes) {
		fail("disk: %d bytes free, the image needs %d", free, need.DiskBytes)
	}
	if mem, err := s.cfg.FreeMemMiB(); err != nil {
		fail("memory not readable: %v", err)
	} else if need.MemMiB > 0 && mem < need.MemMiB {
		fail("memory: %d MiB available, the computer needs %d", mem, need.MemMiB)
	}
	if s.cfg.CurrentRelease != nil {
		res.GuestRelease = s.cfg.CurrentRelease()
	}
	if need.GuestRelease != "" && (s.cfg.HasRelease == nil || !s.cfg.HasRelease(need.GuestRelease)) {
		fail("guest release %s is not available on this site", need.GuestRelease)
	}
	writeVMCTLJSON(w, http.StatusOK, res)
}

type siteVMRequest struct {
	VMID      string `json:"vm_id"`
	AllowBusy bool   `json:"allow_busy,omitempty"`
	// MoveEpoch, on a quiesce, is the epoch of the move that holds the image: the
	// stop and the hold are one operation.
	MoveEpoch int64 `json:"move_epoch,omitempty"`
	// Target, on a stop for a restart, is what the guest's planned-restart
	// marker names (the release it will be started on).
	Target string `json:"target,omitempty"`
	// BootEpoch, on a stop for a restart, is the one boot it stops.
	BootEpoch int64 `json:"boot_epoch,omitempty"`
	// OnlyUnwritable, on a stop for a restart, stops only a guest that answers
	// that its disk is read-only.
	OnlyUnwritable bool `json:"only_unwritable,omitempty"`
}

func (s *SiteController) quiesce(w http.ResponseWriter, r *http.Request, in SiteInstruction, body []byte) {
	var req siteVMRequest
	if !decodeBody(w, body, &req) {
		return
	}
	info, err := s.hc.QuiesceAndHold(r.Context(), req.VMID, in.ComputerID, in.PlacementEpoch, req.MoveEpoch, req.AllowBusy)
	if err != nil {
		reply(w, err)
		return
	}
	writeVMCTLJSON(w, http.StatusOK, info)
}

func (s *SiteController) stop(w http.ResponseWriter, r *http.Request, in SiteInstruction, body []byte) {
	var req siteVMRequest
	if !decodeBody(w, body, &req) {
		return
	}
	if err := s.hc.Stop(req.VMID, in.ComputerID, in.PlacementEpoch); err != nil {
		reply(w, err)
		return
	}
	st := s.hc.StatusFor(req.VMID, in.ComputerID)
	st.Site = s.cfg.SiteID
	writeVMCTLJSON(w, http.StatusOK, st)
}

// stopForRestart is the planned stop of a refresh in place: marker, stop, no
// floor (HostController.StopForRestart).
func (s *SiteController) stopForRestart(w http.ResponseWriter, r *http.Request, in SiteInstruction, body []byte) {
	var req siteVMRequest
	if !decodeBody(w, body, &req) {
		return
	}
	var err error
	if req.OnlyUnwritable {
		err = s.hc.StopIfUnwritable(r.Context(), req.VMID, in.ComputerID, in.PlacementEpoch, req.BootEpoch)
	} else {
		err = s.hc.StopForRestart(r.Context(), req.VMID, in.ComputerID, in.PlacementEpoch, req.BootEpoch, req.Target, req.AllowBusy)
	}
	if err != nil {
		reply(w, err)
		return
	}
	st := s.hc.StatusFor(req.VMID, in.ComputerID)
	st.Site = s.cfg.SiteID
	writeVMCTLJSON(w, http.StatusOK, st)
}

func (s *SiteController) checksum(w http.ResponseWriter, r *http.Request, in SiteInstruction, body []byte) {
	var req siteVMRequest
	if !decodeBody(w, body, &req) {
		return
	}
	sum, err := s.hc.Checksum(req.VMID, in.ComputerID, in.PlacementEpoch)
	if err != nil {
		reply(w, err)
		return
	}
	writeVMCTLJSON(w, http.StatusOK, map[string]string{"sha256": sum})
}

func queryInt(r *http.Request, name string) (int64, bool) {
	n, err := strconv.ParseInt(r.URL.Query().Get(name), 10, 64)
	return n, err == nil && n >= 0
}

func (s *SiteController) imageRead(w http.ResponseWriter, r *http.Request, in SiteInstruction, _ []byte) {
	off, ok1 := queryInt(r, "offset")
	n, ok2 := queryInt(r, "length")
	if !ok1 || !ok2 || n == 0 || n > MoveChunkSize {
		writeVMCTLJSON(w, http.StatusBadRequest, vmctlErrorResponse{Error: "offset and length (at most one chunk) are required"})
		return
	}
	data, hole, length, err := s.hc.ReadChunk(r.URL.Query().Get("vm_id"), in.ComputerID, in.PlacementEpoch, off, int(n))
	if err != nil {
		reply(w, err)
		return
	}
	w.Header().Set("X-Chunk-Length", strconv.Itoa(length))
	if hole {
		w.Header().Set("X-Chunk-Hole", "1")
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	_, _ = w.Write(data)
}

// imageReadLive is imageRead for a computer that still runs (the warm copy):
// the bytes may be torn and are only a head start.
func (s *SiteController) imageReadLive(w http.ResponseWriter, r *http.Request, in SiteInstruction, _ []byte) {
	off, ok1 := queryInt(r, "offset")
	n, ok2 := queryInt(r, "length")
	if !ok1 || !ok2 || n == 0 || n > MoveChunkSize {
		writeVMCTLJSON(w, http.StatusBadRequest, vmctlErrorResponse{Error: "offset and length (at most one chunk) are required"})
		return
	}
	data, hole, length, err := s.hc.ReadChunkLive(r.URL.Query().Get("vm_id"), in.ComputerID, in.PlacementEpoch, off, int(n))
	if err != nil {
		reply(w, err)
		return
	}
	w.Header().Set("X-Chunk-Length", strconv.Itoa(length))
	if hole {
		w.Header().Set("X-Chunk-Hole", "1")
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	_, _ = w.Write(data)
}

// imageDigests answers the digests of each 64 KiB block of a range, 32 bytes
// each, as raw bytes. incoming=1 asks about the incoming file of image_epoch and
// size; live=1 allows the live image of a computer that runs.
func (s *SiteController) imageDigests(w http.ResponseWriter, r *http.Request, in SiteInstruction, _ []byte) {
	q := r.URL.Query()
	imageEpoch, ok1 := queryInt(r, "image_epoch")
	size, ok2 := queryInt(r, "size")
	off, ok3 := queryInt(r, "offset")
	length, ok4 := queryInt(r, "length")
	if !ok1 || !ok2 || !ok3 || !ok4 {
		writeVMCTLJSON(w, http.StatusBadRequest, vmctlErrorResponse{Error: "image_epoch, size, offset and length are required"})
		return
	}
	out, err := s.hc.BlockDigests(q.Get("vm_id"), in.ComputerID, in.PlacementEpoch, q.Get("incoming") == "1", imageEpoch, size, off, length, q.Get("live") == "1")
	if err != nil {
		reply(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	_, _ = w.Write(out)
}

// imageWriteBlocks rewrites blocks of a complete incoming image; the body is
// records of an 8-byte big-endian offset, a 4-byte big-endian length and the
// data (decodeBlockWrites). The body limit is the chunk limit of every route.
func (s *SiteController) imageWriteBlocks(w http.ResponseWriter, r *http.Request, in SiteInstruction, body []byte) {
	size, ok := queryInt(r, "size")
	if !ok {
		writeVMCTLJSON(w, http.StatusBadRequest, vmctlErrorResponse{Error: "size is required"})
		return
	}
	blocks, err := decodeBlockWrites(body)
	if err != nil {
		writeVMCTLJSON(w, http.StatusBadRequest, vmctlErrorResponse{Error: err.Error()})
		return
	}
	if err := s.hc.WriteBlocks(r.URL.Query().Get("vm_id"), in.ComputerID, in.PlacementEpoch, size, blocks); err != nil {
		reply(w, err)
		return
	}
	writeVMCTLJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *SiteController) imageReceived(w http.ResponseWriter, r *http.Request, in SiteInstruction, _ []byte) {
	size, ok := queryInt(r, "size")
	if !ok {
		writeVMCTLJSON(w, http.StatusBadRequest, vmctlErrorResponse{Error: "size is required"})
		return
	}
	got, err := s.hc.Received(r.URL.Query().Get("vm_id"), in.ComputerID, in.PlacementEpoch, size)
	if err != nil {
		reply(w, err)
		return
	}
	writeVMCTLJSON(w, http.StatusOK, map[string]int64{"received": got})
}

func (s *SiteController) imageWrite(w http.ResponseWriter, r *http.Request, in SiteInstruction, body []byte) {
	off, ok1 := queryInt(r, "offset")
	size, ok2 := queryInt(r, "size")
	hole := r.URL.Query().Get("hole") == "1"
	n, ok3 := queryInt(r, "length")
	if !ok1 || !ok2 || (hole && !ok3) {
		writeVMCTLJSON(w, http.StatusBadRequest, vmctlErrorResponse{Error: "offset and size (and length for a hole) are required"})
		return
	}
	if err := s.hc.WriteChunk(r.URL.Query().Get("vm_id"), in.ComputerID, in.PlacementEpoch, size, off, body, hole, n); err != nil {
		reply(w, err)
		return
	}
	writeVMCTLJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

type siteFinishRequest struct {
	VMID   string `json:"vm_id"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

func (s *SiteController) imageFinish(w http.ResponseWriter, r *http.Request, in SiteInstruction, body []byte) {
	var req siteFinishRequest
	if !decodeBody(w, body, &req) {
		return
	}
	if err := s.hc.Finish(req.VMID, in.ComputerID, in.PlacementEpoch, req.Size, req.SHA256); err != nil {
		reply(w, err)
		return
	}
	writeVMCTLJSON(w, http.StatusOK, map[string]bool{"verified": true})
}

func (s *SiteController) supersede(w http.ResponseWriter, r *http.Request, in SiteInstruction, body []byte) {
	var req siteVMRequest
	if !decodeBody(w, body, &req) {
		return
	}
	if err := s.hc.Supersede(req.VMID, in.ComputerID, in.PlacementEpoch); err != nil {
		reply(w, err)
		return
	}
	st := s.hc.StatusFor(req.VMID, in.ComputerID)
	st.Site = s.cfg.SiteID
	writeVMCTLJSON(w, http.StatusOK, st)
}

func (s *SiteController) restore(w http.ResponseWriter, r *http.Request, in SiteInstruction, body []byte) {
	var req siteVMRequest
	if !decodeBody(w, body, &req) {
		return
	}
	if err := s.hc.Restore(req.VMID, in.ComputerID, in.PlacementEpoch, req.MoveEpoch); err != nil {
		reply(w, err)
		return
	}
	writeVMCTLJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// start is the site's adapter of HostController.Start: the instruction names the
// site, the computer and the epoch; both credentials from home must be present;
// the guest release must be on this site; the boot reserves the boot epoch and
// calls the manager, the only BootVM call in a site's vmctl.
func (s *SiteController) start(w http.ResponseWriter, r *http.Request, in SiteInstruction, body []byte) {
	var spec StartSpec
	if !decodeBody(w, body, &spec) {
		return
	}
	c := spec.Computer
	if spec.Site != s.cfg.SiteID || c.ComputerID != in.ComputerID || spec.PlacementEpoch != in.PlacementEpoch {
		writeVMCTLJSON(w, http.StatusForbidden, vmctlErrorResponse{Error: "the start does not match its instruction"})
		return
	}
	if spec.GatewayToken == "" || spec.ComputerCredentialEnvelope == "" {
		writeVMCTLJSON(w, http.StatusBadRequest, vmctlErrorResponse{Error: "the start carries no VM id, boot epoch or both credentials from home"})
		return
	}
	if spec.GuestRelease != "" && (s.cfg.HasRelease == nil || !s.cfg.HasRelease(spec.GuestRelease)) {
		writeVMCTLJSON(w, http.StatusConflict, vmctlErrorResponse{Error: fmt.Sprintf("guest release %s is not on this site", spec.GuestRelease)})
		return
	}
	err := s.hc.Start(spec, func() (*VMInstanceInfo, error) {
		host := s.cfg.Host
		boot, err := host.ReserveBootEpoch(c.VMID, spec.BootEpoch)
		if err != nil {
			return nil, err
		}
		if boot != spec.BootEpoch {
			return nil, &bootEpochHeld{Held: boot}
		}
		dir, _ := s.images.vmDir(c.VMID)
		return host.BootVM(VMManagerConfig{
			VMID: c.VMID, ComputerID: c.ComputerID, RealizationID: spec.RealizationID, Epoch: boot,
			GuestPort: 8085, MachineCPUCount: c.MachineCPUCount, MachineMemSizeMib: c.MachineMemSizeMib,
			PersistentDir: dir, GatewayToken: spec.GatewayToken, ComputerCredentialEnvelope: spec.ComputerCredentialEnvelope,
			ComputerKind: c.ComputerKind, OwnerID: c.OwnerID, DesktopID: c.DesktopID,
			BootKind: "cold", WarmnessClass: c.WarmnessClass,
		})
	})
	if err != nil {
		reply(w, err)
		return
	}
	st := s.hc.StatusFor(c.VMID, in.ComputerID)
	st.Site = s.cfg.SiteID
	writeVMCTLJSON(w, http.StatusOK, st)
}

// SitePublicKeyFromFile builds the verifier of a site from the home's public
// key file.
func SiteVerifierFromFile(path, siteID string) (*InstructionVerifier, error) {
	pub, err := LoadInstructionPublicKey(path)
	if err != nil {
		return nil, err
	}
	return NewInstructionVerifier(ed25519.PublicKey(pub), siteID), nil
}

// hostAvailableMemMiB reads MemAvailable from /proc/meminfo.
func hostAvailableMemMiB() (int, error) {
	raw, err := os.ReadFile(filepath.Join("/proc", "meminfo"))
	if err != nil {
		return 0, err
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if strings.HasPrefix(line, "MemAvailable:") {
			f := strings.Fields(line)
			if len(f) >= 2 {
				kb, err := strconv.ParseInt(f[1], 10, 64)
				return int(kb / 1024), err
			}
		}
	}
	return 0, errors.New("MemAvailable not found")
}

// RoleStartable refuses to start a vmctl that is home but holds no control
// database: that is the "no DSN means no gate" development path, in which
// computers start with no placement. A host is home only with the database; a
// site needs none.
func RoleStartable(role string, hasControlDSN bool) error {
	if role == SiteRoleHome && !hasControlDSN {
		return errors.New("this vmctl is the home but CHOIR_PG_CONTROL_DSN is not set: with no control database there is no placement gate, and the home does not start")
	}
	return nil
}

// ResolveRoleChecked is ResolveRole for a process that must start: a host with
// no role marker, no site id and no control database is not guessed to be a site
// (it would serve /health and nothing else, silently): it is an error that says
// to name the role.
func ResolveRoleChecked(roleEnv, siteEnv string, hasControlDSN bool) (role, siteID string, err error) {
	role, siteID = ResolveRole(roleEnv, siteEnv, hasControlDSN)
	if role == SiteRoleSite && siteID == "" {
		return "", "", errors.New("this vmctl is neither home nor a named site: set VMCTL_ROLE=home (the home host, with CHOIR_PG_CONTROL_DSN), or VMCTL_SITE_ID=<site> (and VMCTL_ROLE=site); the database is never read to decide the role")
	}
	if err := RoleStartable(role, hasControlDSN); err != nil {
		return "", "", err
	}
	return role, siteID, nil
}
