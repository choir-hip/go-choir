package vmctl

import (
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/yusefmosiah/go-choir/internal/placement"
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
	case siteEnv == placement.HomeSiteID:
		return SiteRoleHome, siteEnv
	case siteEnv == "" && hasControlDSN:
		return SiteRoleHome, placement.HomeSiteID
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
	Host     SiteHost
	// FreeDisk, FreeMemMiB and Release default to the real host's.
	FreeDisk       func(path string) (uint64, error)
	FreeMemMiB     func() (int, error)
	HasRelease     func(id string) bool // is this guest release on this site
	CurrentRelease func() string
	// Marker asks a running guest for its planned-restart marker before the
	// site stops it (default: the HTTP call home's own vmctl makes).
	Marker guestPlannedRestartMarker
	// StateFile keeps what the site started and obeyed (see siteState). A write
	// that fails fails the operation that needed it.
	StateFile string
}

// siteVMRecord is what the site started: enough to re-adopt or kill and
// confirm after its own restart.
type siteVMRecord struct {
	ComputerID     string `json:"computer_id"`
	VMID           string `json:"vm_id"`
	PlacementEpoch int64  `json:"placement_epoch"`
	BootEpoch      int64  `json:"boot_epoch"`
	HostURL        string `json:"host_url,omitempty"`
	Phase          string `json:"phase"` // starting | running | stopped
}

type siteState struct {
	Epochs    map[string]int64         `json:"epochs"`     // computer -> highest placement epoch obeyed
	StopFloor map[string]int64         `json:"stop_floor"` // computer -> epoch at or below which no start is booted (set by an explicit stop)
	VMs       map[string]*siteVMRecord `json:"vms"`        // vm id -> record
	Bound     map[string]string        `json:"bound"`      // vm id -> the computer it was first used for
}

// SiteController is the routes of a site's vmctl.
type SiteController struct {
	cfg    SiteConfig
	images *imageStore

	mu    sync.Mutex
	st    siteState
	locks map[string]*sync.Mutex
}

var errNotProvenDown = errors.New("the VM cannot be proven down on this site (it may still be running)")

// NewSiteController returns the controller of a site.
func NewSiteController(cfg SiteConfig) (*SiteController, error) {
	if cfg.SiteID == "" || cfg.SiteID == placement.HomeSiteID {
		return nil, errors.New("a site's controller needs a site id that is not the home's")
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
	s := &SiteController{cfg: cfg, images: newImageStore(cfg.StateDir), locks: map[string]*sync.Mutex{}}
	s.st = siteState{Epochs: map[string]int64{}, StopFloor: map[string]int64{}, VMs: map[string]*siteVMRecord{}, Bound: map[string]string{}}
	if cfg.StateFile != "" {
		var saved siteState
		if err := readJSON(cfg.StateFile, &saved); err == nil {
			if saved.Epochs != nil {
				s.st.Epochs = saved.Epochs
			}
			if saved.StopFloor != nil {
				s.st.StopFloor = saved.StopFloor
			}
			if saved.VMs != nil {
				s.st.VMs = saved.VMs
			}
			if saved.Bound != nil {
				s.st.Bound = saved.Bound
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("site state %s: %w", cfg.StateFile, err)
		}
	}
	return s, nil
}

func (s *SiteController) saveLocked() error {
	if s.cfg.StateFile == "" {
		return nil
	}
	return writeJSONAtomic(s.cfg.StateFile, s.st)
}

// vmLock serializes start, stop, quiesce, supersede and the image's install
// for one VM.
func (s *SiteController) vmLock(vmID string) func() {
	s.mu.Lock()
	l := s.locks[vmID]
	if l == nil {
		l = &sync.Mutex{}
		s.locks[vmID] = l
	}
	s.mu.Unlock()
	l.Lock()
	return l.Unlock
}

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
	mux.HandleFunc("/internal/site/image/received", s.handle("image_received", http.MethodGet, s.imageReceived))
	mux.HandleFunc("/internal/site/image/write", s.handle("image_write", http.MethodPut, s.imageWrite))
	mux.HandleFunc("/internal/site/image/finish", s.handle("image_finish", http.MethodPost, s.imageFinish))
	mux.HandleFunc("/internal/site/start", s.handle("start", http.MethodPost, s.start))
	mux.HandleFunc("/internal/site/stop", s.handle("stop", http.MethodPost, s.stop))
	mux.HandleFunc("/internal/site/supersede", s.handle("supersede", http.MethodPost, s.supersede))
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
			writeVMCTLJSON(w, ierr.Status, vmctlErrorResponse{Error: ierr.Reason})
			return
		}
		// An instruction behind what this site has obeyed for the computer is
		// a stale one (a replay of an old move, a delayed message): refused.
		if s.behind(in) {
			writeVMCTLJSON(w, http.StatusConflict, vmctlErrorResponse{Error: "the instruction's placement epoch is behind what this site has obeyed for the computer"})
			return
		}
		fn(w, r, in, body)
	}
}

func (s *SiteController) behind(in SiteInstruction) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return in.PlacementEpoch < s.st.Epochs[in.ComputerID]
}

// raise records that the site obeys an instruction at epoch, durably. It
// refuses (returns the reason) an epoch behind the high-water mark, checked
// under the same lock as the write, and a write that cannot be made: the
// operation then does not happen.
func (s *SiteController) raise(computerID string, epoch int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if epoch < s.st.Epochs[computerID] {
		return errStaleInstruction
	}
	if epoch > s.st.Epochs[computerID] {
		prev := s.st.Epochs[computerID]
		s.st.Epochs[computerID] = epoch
		if err := s.saveLocked(); err != nil {
			s.st.Epochs[computerID] = prev
			return fmt.Errorf("the site's state cannot be saved: %w", err)
		}
	}
	return nil
}

var errStaleInstruction = errors.New("the instruction's placement epoch is behind what this site has obeyed for the computer")

// vmOp is the preamble of an operation on a VM: the VM id is bound to the
// instruction's computer (the first computer to use a VM id owns it here), and
// the epoch high-water mark is raised under the VM's lock. unlock is nil when
// the response has been written.
func (s *SiteController) vmOp(w http.ResponseWriter, in SiteInstruction, vmID string, raise bool) (unlock func()) {
	if vmID == "" {
		writeVMCTLJSON(w, http.StatusBadRequest, vmctlErrorResponse{Error: "vm_id is required"})
		return nil
	}
	if _, err := s.images.vmDir(vmID); err != nil {
		writeVMCTLJSON(w, http.StatusBadRequest, vmctlErrorResponse{Error: err.Error()})
		return nil
	}
	unlock = s.vmLock(vmID)
	s.mu.Lock()
	owner, bound := s.st.Bound[vmID]
	if bound && owner != in.ComputerID {
		s.mu.Unlock()
		unlock()
		writeVMCTLJSON(w, http.StatusForbidden, vmctlErrorResponse{Error: "the VM id belongs to another computer on this site"})
		return nil
	}
	if !bound {
		s.st.Bound[vmID] = in.ComputerID
		if err := s.saveLocked(); err != nil {
			delete(s.st.Bound, vmID)
			s.mu.Unlock()
			unlock()
			writeVMCTLJSON(w, http.StatusInternalServerError, vmctlErrorResponse{Error: "the site's state cannot be saved: " + err.Error()})
			return nil
		}
	}
	s.mu.Unlock()
	if raise {
		if err := s.raise(in.ComputerID, in.PlacementEpoch); err != nil {
			unlock()
			status := http.StatusInternalServerError
			if errors.Is(err, errStaleInstruction) {
				status = http.StatusConflict
			}
			writeVMCTLJSON(w, status, vmctlErrorResponse{Error: err.Error()})
			return nil
		}
	}
	return unlock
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

// vmUpState is the one proof, shared by a site and by home's own host, that a
// VM is or is not running. A VM is down only when the manager does not track it
// AND no Firecracker process of that VM id exists; a process table that cannot
// be read is unknown, never down; a process the manager does not track is up.
func vmUpState(tracked func(vmID string) bool, live func() (map[string][]int, error), vmID string) (up, unknown bool) {
	if tracked(vmID) {
		return true, false
	}
	table, err := live()
	if err != nil || table == nil {
		return false, true
	}
	if len(table[vmID]) > 0 {
		return true, false // running, but not tracked: an orphan of a restart
	}
	return false, false
}

func (s *SiteController) liveState(vmID string) (up, unknown bool) {
	return vmUpState(func(id string) bool { return s.cfg.Host.GetVM(id) != nil }, s.cfg.Host.LiveVMs, vmID)
}

// provenDown is nil only when the VM is proven down.
func (s *SiteController) provenDown(vmID string) error {
	up, unknown := s.liveState(vmID)
	if unknown || up {
		return errNotProvenDown
	}
	return nil
}

func (s *SiteController) vmStatus(vmID string) EndpointStatus {
	st := EndpointStatus{Site: s.cfg.SiteID}
	if info, err := s.images.Info(vmID); err == nil {
		st.Image = info
	}
	if s.cfg.CurrentRelease != nil {
		st.GuestRelease = s.cfg.CurrentRelease()
	}
	s.mu.Lock()
	rec := s.st.VMs[vmID]
	s.mu.Unlock()
	if rec != nil {
		st.BootEpoch = rec.BootEpoch
		st.StartedAtMove = rec.PlacementEpoch
	}
	up, unknown := s.liveState(vmID)
	st.Running, st.Unknown = up, unknown
	if vm := s.cfg.Host.GetVM(vmID); vm != nil {
		st.Healthy = vm.Healthy
		if ok, err := s.cfg.Host.CheckHealth(vmID); err == nil {
			st.Healthy = ok
		}
		if vm.Epoch > st.BootEpoch {
			st.BootEpoch = vm.Epoch
		}
		if u, err := url.Parse(strings.TrimSpace(vm.HostURL)); err == nil && net.ParseIP(u.Hostname()) != nil {
			st.GuestAddress = u.Hostname()
		}
	}
	return st
}

func (s *SiteController) status(w http.ResponseWriter, r *http.Request, in SiteInstruction, _ []byte) {
	vmID := r.URL.Query().Get("vm_id")
	unlock := s.vmOp(w, in, vmID, false)
	if unlock == nil {
		return
	}
	defer unlock()
	writeVMCTLJSON(w, http.StatusOK, s.vmStatus(vmID))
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
}

// stopVM stops the VM and returns nil only when it is proven down: a tracked
// VM is stopped through the manager, a process that is still there after that
// (or one the manager never tracked, a survivor of a restart) is reaped, and
// the process table is read again.
func (s *SiteController) stopVM(vmID string) error {
	if s.cfg.Host.GetVM(vmID) != nil {
		if err := s.cfg.Host.StopVM(vmID); err != nil {
			return fmt.Errorf("stop VM: %w", err)
		}
	}
	live, err := s.cfg.Host.LiveVMs()
	if err != nil {
		return fmt.Errorf("%w: %v", errNotProvenDown, err)
	}
	if len(live[vmID]) > 0 {
		if err := s.cfg.Host.ReapVM(vmID); err != nil {
			return fmt.Errorf("%w: reap: %v", errNotProvenDown, err)
		}
	}
	return s.provenDown(vmID)
}

func (s *SiteController) quiesce(w http.ResponseWriter, r *http.Request, in SiteInstruction, body []byte) {
	var req siteVMRequest
	if !decodeBody(w, body, &req) {
		return
	}
	unlock := s.vmOp(w, in, req.VMID, true)
	if unlock == nil {
		return
	}
	defer unlock()
	up, unknown := s.liveState(req.VMID)
	if unknown {
		writeVMCTLJSON(w, http.StatusConflict, vmctlErrorResponse{Error: errNotProvenDown.Error()})
		return
	}
	if up {
		// A running guest is asked to write its planned-restart marker first, as
		// home's own host does (it answers 409 while busy); the cold boot on the
		// other side then resumes its work once. A survivor the manager does not
		// track cannot be asked: it is refused, not stopped blind.
		vm := s.cfg.Host.GetVM(req.VMID)
		if vm == nil {
			writeVMCTLJSON(w, http.StatusConflict, vmctlErrorResponse{Error: errNotProvenDown.Error() + ": a process the manager does not track runs it"})
			return
		}
		marker := s.cfg.Marker
		if marker == nil {
			marker = httpGuestMarker{}
		}
		switch outcome, detail := marker.mark(r.Context(), VMOwnership{VMID: req.VMID, ComputerURL: vm.HostURL}, "cold-move", req.AllowBusy); outcome {
		case guestMarkWritten:
		case guestMarkBusy:
			writeVMCTLJSON(w, http.StatusConflict, vmctlErrorResponse{Error: "busy: " + detail})
			return
		default:
			writeVMCTLJSON(w, http.StatusBadGateway, vmctlErrorResponse{Error: fmt.Sprintf("the guest could not write its planned-restart marker (%s): %s", outcome, detail)})
			return
		}
		if err := s.stopVM(req.VMID); err != nil {
			writeVMCTLJSON(w, http.StatusConflict, vmctlErrorResponse{Error: err.Error()})
			return
		}
		if err := s.markStopped(req.VMID, false, in.ComputerID, in.PlacementEpoch); err != nil {
			writeVMCTLJSON(w, http.StatusInternalServerError, vmctlErrorResponse{Error: "the VM was stopped but the site's state cannot be saved: " + err.Error()})
			return
		}
	}
	info, err := s.images.Info(req.VMID)
	if err != nil {
		writeVMCTLJSON(w, http.StatusBadRequest, vmctlErrorResponse{Error: err.Error()})
		return
	}
	writeVMCTLJSON(w, http.StatusOK, info)
}

// markStopped records that the VM is down. A stop that is the rollback's
// barrier (floor) also forbids any later start at or below the epoch.
func (s *SiteController) markStopped(vmID string, floor bool, computerID string, epoch int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if rec := s.st.VMs[vmID]; rec != nil {
		rec.Phase = "stopped"
	}
	if floor && epoch > s.st.StopFloor[computerID] {
		s.st.StopFloor[computerID] = epoch
	}
	return s.saveLocked()
}

func (s *SiteController) stop(w http.ResponseWriter, r *http.Request, in SiteInstruction, body []byte) {
	var req siteVMRequest
	if !decodeBody(w, body, &req) {
		return
	}
	unlock := s.vmOp(w, in, req.VMID, true)
	if unlock == nil {
		return
	}
	defer unlock()
	if err := s.stopVM(req.VMID); err != nil {
		writeVMCTLJSON(w, http.StatusConflict, vmctlErrorResponse{Error: err.Error()})
		return
	}
	// Answered only after the floor is durable: the 200 says "down, and no
	// start at this epoch or below will ever boot here".
	if err := s.markStopped(req.VMID, true, in.ComputerID, in.PlacementEpoch); err != nil {
		writeVMCTLJSON(w, http.StatusInternalServerError, vmctlErrorResponse{Error: "the site's state cannot be saved: " + err.Error()})
		return
	}
	writeVMCTLJSON(w, http.StatusOK, s.vmStatus(req.VMID))
}

// atRest runs fn for an operation on the image of a VM that must be proven
// down; a VM that is up or unknown is a 409.
func (s *SiteController) atRest(w http.ResponseWriter, in SiteInstruction, vmID string, raise bool, fn func()) {
	unlock := s.vmOp(w, in, vmID, raise)
	if unlock == nil {
		return
	}
	defer unlock()
	if err := s.provenDown(vmID); err != nil {
		writeVMCTLJSON(w, http.StatusConflict, vmctlErrorResponse{Error: ErrImageBusy.Error() + ": " + err.Error()})
		return
	}
	fn()
}

func (s *SiteController) checksum(w http.ResponseWriter, r *http.Request, in SiteInstruction, body []byte) {
	var req siteVMRequest
	if !decodeBody(w, body, &req) {
		return
	}
	s.atRest(w, in, req.VMID, false, func() {
		sum, err := s.images.Checksum(req.VMID)
		if err != nil {
			writeVMCTLJSON(w, http.StatusNotFound, vmctlErrorResponse{Error: err.Error()})
			return
		}
		writeVMCTLJSON(w, http.StatusOK, map[string]string{"sha256": sum})
	})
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
	vmID := r.URL.Query().Get("vm_id")
	s.atRest(w, in, vmID, false, func() {
		data, hole, length, err := s.images.ReadChunk(vmID, off, int(n))
		if err != nil {
			writeVMCTLJSON(w, http.StatusNotFound, vmctlErrorResponse{Error: err.Error()})
			return
		}
		w.Header().Set("X-Chunk-Length", strconv.Itoa(length))
		if hole {
			w.Header().Set("X-Chunk-Hole", "1")
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(data)
	})
}

func (s *SiteController) imageReceived(w http.ResponseWriter, r *http.Request, in SiteInstruction, _ []byte) {
	size, ok := queryInt(r, "size")
	if !ok {
		writeVMCTLJSON(w, http.StatusBadRequest, vmctlErrorResponse{Error: "size is required"})
		return
	}
	vmID := r.URL.Query().Get("vm_id")
	unlock := s.vmOp(w, in, vmID, false)
	if unlock == nil {
		return
	}
	defer unlock()
	got, err := s.images.Received(vmID, in.PlacementEpoch, size)
	if err != nil {
		writeVMCTLJSON(w, http.StatusBadRequest, vmctlErrorResponse{Error: err.Error()})
		return
	}
	writeVMCTLJSON(w, http.StatusOK, map[string]int64{"received": got})
}

func (s *SiteController) imageWrite(w http.ResponseWriter, r *http.Request, in SiteInstruction, body []byte) {
	off, ok1 := queryInt(r, "offset")
	size, ok2 := queryInt(r, "size")
	hole := r.URL.Query().Get("hole") == "1"
	n, ok3 := queryInt(r, "length")
	vmID := r.URL.Query().Get("vm_id")
	if !ok1 || !ok2 || (hole && !ok3) {
		writeVMCTLJSON(w, http.StatusBadRequest, vmctlErrorResponse{Error: "offset and size (and length for a hole) are required"})
		return
	}
	s.atRest(w, in, vmID, true, func() {
		if err := s.images.WriteChunk(vmID, in.PlacementEpoch, size, off, body, hole, n); err != nil {
			writeVMCTLJSON(w, http.StatusConflict, vmctlErrorResponse{Error: err.Error()})
			return
		}
		writeVMCTLJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})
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
	s.atRest(w, in, req.VMID, true, func() {
		switch err := s.images.Finish(req.VMID, in.PlacementEpoch, req.Size, req.SHA256); {
		case errors.Is(err, ErrChecksumMismatch):
			writeVMCTLJSON(w, http.StatusUnprocessableEntity, vmctlErrorResponse{Error: err.Error()})
		case err != nil:
			writeVMCTLJSON(w, http.StatusConflict, vmctlErrorResponse{Error: err.Error()})
		default:
			writeVMCTLJSON(w, http.StatusOK, map[string]bool{"verified": true})
		}
	})
}

func (s *SiteController) supersede(w http.ResponseWriter, r *http.Request, in SiteInstruction, body []byte) {
	var req siteVMRequest
	if !decodeBody(w, body, &req) {
		return
	}
	s.atRest(w, in, req.VMID, true, func() {
		if err := s.images.Supersede(req.VMID, in.PlacementEpoch); err != nil {
			writeVMCTLJSON(w, http.StatusBadGateway, vmctlErrorResponse{Error: err.Error()})
			return
		}
		writeVMCTLJSON(w, http.StatusOK, s.vmStatus(req.VMID))
	})
}

// start boots the computer. It is the only place in a site's vmctl that calls
// BootVM. Beyond the instruction it needs: the request names this site and the
// instruction's computer and epoch; BOTH credentials from home; the image on
// disk verified for this epoch and not superseded; the guest release here; an
// epoch above any explicit stop of the computer. It is idempotent by
// (computer, placement epoch): a second start at the epoch of a VM that is up
// boots nothing, and the boot epoch is not minted again.
func (s *SiteController) start(w http.ResponseWriter, r *http.Request, in SiteInstruction, body []byte) {
	var spec StartSpec
	if !decodeBody(w, body, &spec) {
		return
	}
	refuse := func(status int, format string, args ...any) {
		writeVMCTLJSON(w, status, vmctlErrorResponse{Error: fmt.Sprintf(format, args...)})
	}
	c := spec.Computer
	if spec.Site != s.cfg.SiteID || c.ComputerID != in.ComputerID || spec.PlacementEpoch != in.PlacementEpoch {
		refuse(http.StatusForbidden, "the start does not match its instruction")
		return
	}
	if c.VMID == "" || spec.BootEpoch < 1 || spec.GatewayToken == "" || spec.ComputerCredentialEnvelope == "" {
		refuse(http.StatusBadRequest, "the start carries no VM id, boot epoch or both credentials from home")
		return
	}
	unlock := s.vmOp(w, in, c.VMID, false)
	if unlock == nil {
		return
	}
	defer unlock()

	s.mu.Lock()
	floor := s.st.StopFloor[c.ComputerID]
	rec := s.st.VMs[c.VMID]
	s.mu.Unlock()
	if in.PlacementEpoch <= floor {
		refuse(http.StatusConflict, "the computer was stopped at placement epoch %d: nothing starts at or below it", floor)
		return
	}
	up, unknown := s.liveState(c.VMID)
	if unknown {
		refuse(http.StatusConflict, "%s", errNotProvenDown.Error())
		return
	}
	if up {
		if rec != nil && rec.PlacementEpoch == in.PlacementEpoch && s.cfg.Host.GetVM(c.VMID) != nil {
			writeVMCTLJSON(w, http.StatusOK, s.vmStatus(c.VMID)) // already started for this admission
			return
		}
		refuse(http.StatusConflict, "the computer runs here under another placement epoch (or untracked); stop it first")
		return
	}
	if rec != nil && rec.PlacementEpoch == in.PlacementEpoch && !spec.Restart {
		refuse(http.StatusConflict, "the computer was already started at placement epoch %d and is down; a new epoch is needed", in.PlacementEpoch)
		return
	}
	img, err := s.images.Info(c.VMID)
	if err != nil || !img.Present {
		refuse(http.StatusConflict, "this site holds no data image for the computer")
		return
	}
	if img.Superseded {
		refuse(http.StatusConflict, "the data image here is superseded: it was left behind by a move")
		return
	}
	// A start of a computer that just arrived runs only the image verified for
	// exactly this placement epoch. A restart of the site's own image (a
	// rollback of a move out of here) runs an image verified at or before it.
	if (!spec.Restart && img.Epoch != in.PlacementEpoch) || (spec.Restart && img.Epoch > in.PlacementEpoch) {
		refuse(http.StatusConflict, "the data image was verified for placement epoch %d, not %d", img.Epoch, in.PlacementEpoch)
		return
	}
	if spec.GuestRelease != "" && (s.cfg.HasRelease == nil || !s.cfg.HasRelease(spec.GuestRelease)) {
		refuse(http.StatusConflict, "guest release %s is not on this site", spec.GuestRelease)
		return
	}
	boot, err := s.cfg.Host.ReserveBootEpoch(c.VMID, spec.BootEpoch)
	if err == nil && boot != spec.BootEpoch {
		s.mu.Lock()
		if rec := s.st.VMs[c.VMID]; rec != nil && boot > rec.BootEpoch {
			rec.BootEpoch = boot
		}
		serr := s.saveLocked()
		s.mu.Unlock()
		if serr != nil {
			refuse(http.StatusInternalServerError, "the site's state cannot be saved: %v", serr)
			return
		}
	}
	if err != nil || boot != spec.BootEpoch {
		refuse(http.StatusConflict, "boot epoch %d cannot be used on this site (it holds %d)", spec.BootEpoch, boot)
		return
	}
	// The epoch is raised BEFORE any record is written: a refusal (a higher
	// instruction landed meanwhile) leaves nothing behind.
	if err := s.raise(in.ComputerID, in.PlacementEpoch); err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, errStaleInstruction) {
			status = http.StatusConflict
		}
		refuse(status, "%v", err)
		return
	}
	// Written before the boot, so a crash in the middle leaves evidence: a
	// "starting" record the next start-up reconciles against the process table.
	s.mu.Lock()
	prev := s.st.VMs[c.VMID]
	s.st.VMs[c.VMID] = &siteVMRecord{ComputerID: c.ComputerID, VMID: c.VMID, PlacementEpoch: in.PlacementEpoch, BootEpoch: boot, Phase: "starting"}
	err = s.saveLocked()
	if err != nil {
		if prev != nil {
			s.st.VMs[c.VMID] = prev
		} else {
			delete(s.st.VMs, c.VMID)
		}
	}
	s.mu.Unlock()
	if err != nil {
		refuse(http.StatusInternalServerError, "the site's state cannot be saved: %v", err)
		return
	}
	dir, _ := s.images.vmDir(c.VMID)
	cfg := VMManagerConfig{
		VMID: c.VMID, ComputerID: c.ComputerID, RealizationID: spec.RealizationID, Epoch: boot,
		GuestPort: 8085, MachineCPUCount: c.MachineCPUCount, MachineMemSizeMib: c.MachineMemSizeMib,
		PersistentDir: dir, GatewayToken: spec.GatewayToken, ComputerCredentialEnvelope: spec.ComputerCredentialEnvelope,
		ComputerKind: c.ComputerKind, OwnerID: c.OwnerID, DesktopID: c.DesktopID,
		BootKind: "cold", WarmnessClass: c.WarmnessClass,
	}
	info, err := s.cfg.Host.BootVM(cfg)
	if err != nil {
		refuse(http.StatusBadGateway, "boot: %v", err)
		return
	}
	s.mu.Lock()
	if rec := s.st.VMs[c.VMID]; rec != nil {
		rec.Phase = "running"
		if info != nil {
			rec.HostURL = info.HostURL
		}
	}
	err = s.saveLocked()
	s.mu.Unlock()
	if err != nil {
		// A VM nothing on this site records cannot be found again after a
		// restart: it is stopped, and the start fails.
		if serr := s.stopVM(c.VMID); serr != nil {
			refuse(http.StatusInternalServerError, "the VM booted, its record could not be saved (%v), and it could NOT be stopped (%v): it is unproven", err, serr)
			return
		}
		refuse(http.StatusInternalServerError, "the VM booted but the site's state cannot be saved (%v); it was stopped", err)
		return
	}
	log.Printf("vmctl: site %s started %s under placement epoch %d (boot epoch %d)", s.cfg.SiteID, c.ComputerID, in.PlacementEpoch, boot)
	writeVMCTLJSON(w, http.StatusOK, s.vmStatus(c.VMID))
}

// Reconcile is run once when the site's vmctl starts, before it serves. It
// starts nothing and KILLS NOTHING: a surviving process may be the rightful
// current copy, and killing it is a guess. For each VM the site recorded as
// started that is still a live process it tries to re-adopt it (the manager can
// then stop it); where it cannot, and for a live process it has no record of,
// the VM is left running and unproven: every operation on it answers 409 until
// a signed stop instruction (the only thing that kills) or a re-adoption. It
// returns what it found, one line each, for the journal; the caller logs each
// at error priority.
func (s *SiteController) Reconcile() []string {
	var out []string
	live, err := s.cfg.Host.LiveVMs()
	if err != nil {
		return []string{fmt.Sprintf("the process table cannot be read (%v): every VM stays unproven", err)}
	}
	s.mu.Lock()
	recs := make(map[string]siteVMRecord, len(s.st.VMs))
	for id, rec := range s.st.VMs {
		recs[id] = *rec
	}
	s.mu.Unlock()
	for vmID, pids := range live {
		rec, known := recs[vmID]
		switch {
		case !known || rec.Phase == "stopped":
			out = append(out, fmt.Sprintf("VM %s runs as pids %v and this site has no running record of it: left alone, unproven", vmID, pids))
		case rec.HostURL == "":
			out = append(out, fmt.Sprintf("VM %s of %s runs as pids %v and its record (%s) names no VMM address: it cannot be re-adopted; left alone, unproven", vmID, rec.ComputerID, pids, rec.Phase))
		default:
			if _, err := s.cfg.Host.ReattachVM(vmID, rec.HostURL, rec.BootEpoch); err != nil {
				out = append(out, fmt.Sprintf("VM %s of %s runs as pids %v and could not be re-adopted (%v): left alone, unproven; a stop instruction from home ends it", vmID, rec.ComputerID, pids, err))
			} else {
				out = append(out, fmt.Sprintf("VM %s of %s re-adopted (placement epoch %d)", vmID, rec.ComputerID, rec.PlacementEpoch))
			}
		}
	}
	return out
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
