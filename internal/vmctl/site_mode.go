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

// SiteRoleFor is the role of a vmctl started with the site id siteID (from
// VMCTL_SITE_ID, resolved by ResolveSiteID): the home when it is the home's
// site, a site otherwise. There is no way to name a site that is not the
// home's and still hold the home's authority.
func SiteRoleFor(siteID string) string {
	if siteID == "" || siteID == placement.HomeSiteID {
		return SiteRoleHome
	}
	return SiteRoleSite
}

// SiteHost is what a site's controller needs of the VM manager.
type SiteHost interface {
	ReserveBootEpoch(vmID string, minimum int64) (int64, error)
	BootVM(cfg VMManagerConfig) (*VMInstanceInfo, error)
	StopVM(vmID string) error
	GetVM(vmID string) *VMInstanceInfo
	CheckHealth(vmID string) (bool, error)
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
	Marker    guestPlannedRestartMarker
	StateFile string // where the highest obeyed epoch per computer is kept
}

// SiteController is the routes of a site's vmctl.
type SiteController struct {
	cfg    SiteConfig
	images *imageStore

	mu     sync.Mutex
	epochs map[string]int64 // computer -> highest placement epoch obeyed
	vms    map[string]startedAt
}

type startedAt struct {
	PlacementEpoch int64
	BootEpoch      int64
}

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
	s := &SiteController{cfg: cfg, images: newImageStore(cfg.StateDir), epochs: map[string]int64{}, vms: map[string]startedAt{}}
	if cfg.StateFile != "" {
		var saved struct {
			Epochs map[string]int64     `json:"epochs"`
			VMs    map[string]startedAt `json:"vms"`
		}
		if err := readJSON(cfg.StateFile, &saved); err == nil {
			if saved.Epochs != nil {
				s.epochs = saved.Epochs
			}
			if saved.VMs != nil {
				s.vms = saved.VMs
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
	return writeJSONAtomic(s.cfg.StateFile, map[string]any{"epochs": s.epochs, "vms": s.vms})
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
		s.mu.Lock()
		behind := in.PlacementEpoch < s.epochs[in.ComputerID]
		s.mu.Unlock()
		if behind {
			writeVMCTLJSON(w, http.StatusConflict, vmctlErrorResponse{Error: "the instruction's placement epoch is behind what this site has obeyed for the computer"})
			return
		}
		fn(w, r, in, body)
	}
}

// raise records that the site obeyed an instruction at epoch.
func (s *SiteController) raise(computerID string, epoch int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if epoch > s.epochs[computerID] {
		s.epochs[computerID] = epoch
		if err := s.saveLocked(); err != nil {
			log.Printf("vmctl: site %s: epoch %d of %s not saved: %v", s.cfg.SiteID, epoch, computerID, err)
		}
	}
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

func (s *SiteController) vmStatus(vmID string) EndpointStatus {
	st := EndpointStatus{Site: s.cfg.SiteID}
	if info, err := s.images.Info(vmID); err == nil {
		st.Image = info
	}
	if s.cfg.CurrentRelease != nil {
		st.GuestRelease = s.cfg.CurrentRelease()
	}
	s.mu.Lock()
	started := s.vms[vmID]
	s.mu.Unlock()
	st.BootEpoch = started.BootEpoch
	if vm := s.cfg.Host.GetVM(vmID); vm != nil {
		st.Running = vm.State == "running" || vm.State == "pending"
		st.Healthy = vm.Healthy
		if ok, err := s.cfg.Host.CheckHealth(vmID); err == nil {
			st.Healthy = ok
		}
		if vm.Epoch > st.BootEpoch {
			st.BootEpoch = vm.Epoch
		}
		st.StartedAtMove = started.PlacementEpoch
		if u, err := url.Parse(strings.TrimSpace(vm.HostURL)); err == nil && net.ParseIP(u.Hostname()) != nil {
			st.GuestAddress = u.Hostname()
		}
	}
	return st
}

func (s *SiteController) status(w http.ResponseWriter, r *http.Request, in SiteInstruction, _ []byte) {
	writeVMCTLJSON(w, http.StatusOK, s.vmStatus(r.URL.Query().Get("vm_id")))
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

func (s *SiteController) quiesce(w http.ResponseWriter, r *http.Request, in SiteInstruction, body []byte) {
	var req siteVMRequest
	if !decodeBody(w, body, &req) {
		return
	}
	// A running guest is asked to write its planned-restart marker first, as
	// home's own host does (it answers 409 while busy); the cold boot on the
	// other side then resumes its work once.
	if vm := s.cfg.Host.GetVM(req.VMID); vm != nil {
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
	}
	if err := s.stopVM(req.VMID); err != nil {
		writeVMCTLJSON(w, http.StatusBadGateway, vmctlErrorResponse{Error: err.Error()})
		return
	}
	s.raise(in.ComputerID, in.PlacementEpoch)
	info, err := s.images.Info(req.VMID)
	if err != nil {
		writeVMCTLJSON(w, http.StatusBadRequest, vmctlErrorResponse{Error: err.Error()})
		return
	}
	writeVMCTLJSON(w, http.StatusOK, info)
}

func (s *SiteController) stopVM(vmID string) error {
	if _, err := s.images.vmDir(vmID); err != nil {
		return err
	}
	if s.cfg.Host.GetVM(vmID) != nil {
		if err := s.cfg.Host.StopVM(vmID); err != nil {
			return fmt.Errorf("stop VM: %w", err)
		}
	}
	return nil
}

func (s *SiteController) stop(w http.ResponseWriter, r *http.Request, in SiteInstruction, body []byte) {
	var req siteVMRequest
	if !decodeBody(w, body, &req) {
		return
	}
	if err := s.stopVM(req.VMID); err != nil {
		writeVMCTLJSON(w, http.StatusBadGateway, vmctlErrorResponse{Error: err.Error()})
		return
	}
	s.raise(in.ComputerID, in.PlacementEpoch)
	writeVMCTLJSON(w, http.StatusOK, s.vmStatus(req.VMID))
}

func (s *SiteController) checksum(w http.ResponseWriter, r *http.Request, in SiteInstruction, body []byte) {
	var req siteVMRequest
	if !decodeBody(w, body, &req) {
		return
	}
	if s.cfg.Host.GetVM(req.VMID) != nil {
		writeVMCTLJSON(w, http.StatusConflict, vmctlErrorResponse{Error: ErrImageBusy.Error()})
		return
	}
	sum, err := s.images.Checksum(req.VMID)
	if err != nil {
		writeVMCTLJSON(w, http.StatusNotFound, vmctlErrorResponse{Error: err.Error()})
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
	vmID := r.URL.Query().Get("vm_id")
	if s.cfg.Host.GetVM(vmID) != nil {
		writeVMCTLJSON(w, http.StatusConflict, vmctlErrorResponse{Error: ErrImageBusy.Error()})
		return
	}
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
}

func (s *SiteController) imageReceived(w http.ResponseWriter, r *http.Request, in SiteInstruction, _ []byte) {
	size, ok := queryInt(r, "size")
	if !ok {
		writeVMCTLJSON(w, http.StatusBadRequest, vmctlErrorResponse{Error: "size is required"})
		return
	}
	got, err := s.images.Received(r.URL.Query().Get("vm_id"), in.PlacementEpoch, size)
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
	if s.cfg.Host.GetVM(vmID) != nil {
		writeVMCTLJSON(w, http.StatusConflict, vmctlErrorResponse{Error: ErrImageBusy.Error()})
		return
	}
	s.raise(in.ComputerID, in.PlacementEpoch)
	if err := s.images.WriteChunk(vmID, in.PlacementEpoch, size, off, body, hole, n); err != nil {
		writeVMCTLJSON(w, http.StatusConflict, vmctlErrorResponse{Error: err.Error()})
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
	if s.cfg.Host.GetVM(req.VMID) != nil {
		writeVMCTLJSON(w, http.StatusConflict, vmctlErrorResponse{Error: ErrImageBusy.Error()})
		return
	}
	switch err := s.images.Finish(req.VMID, in.PlacementEpoch, req.Size, req.SHA256); {
	case errors.Is(err, ErrChecksumMismatch):
		writeVMCTLJSON(w, http.StatusUnprocessableEntity, vmctlErrorResponse{Error: err.Error()})
	case err != nil:
		writeVMCTLJSON(w, http.StatusConflict, vmctlErrorResponse{Error: err.Error()})
	default:
		writeVMCTLJSON(w, http.StatusOK, map[string]bool{"verified": true})
	}
}

func (s *SiteController) supersede(w http.ResponseWriter, r *http.Request, in SiteInstruction, body []byte) {
	var req siteVMRequest
	if !decodeBody(w, body, &req) {
		return
	}
	if s.cfg.Host.GetVM(req.VMID) != nil {
		writeVMCTLJSON(w, http.StatusConflict, vmctlErrorResponse{Error: ErrImageBusy.Error()})
		return
	}
	if err := s.images.Supersede(req.VMID, in.PlacementEpoch); err != nil {
		writeVMCTLJSON(w, http.StatusBadGateway, vmctlErrorResponse{Error: err.Error()})
		return
	}
	s.raise(in.ComputerID, in.PlacementEpoch)
	writeVMCTLJSON(w, http.StatusOK, s.vmStatus(req.VMID))
}

// start boots the computer. It is the only place in a site's vmctl that calls
// BootVM. Beyond the instruction it needs: the request names this site and the
// instruction's computer and epoch; the image on disk is verified, for this
// epoch, and not superseded; the guest release is here.
func (s *SiteController) start(w http.ResponseWriter, r *http.Request, in SiteInstruction, body []byte) {
	var spec StartSpec
	if !decodeBody(w, body, &spec) {
		return
	}
	refuse := func(status int, format string, args ...any) {
		writeVMCTLJSON(w, status, vmctlErrorResponse{Error: fmt.Sprintf(format, args...)})
	}
	if spec.Site != s.cfg.SiteID || spec.Computer.ComputerID != in.ComputerID || spec.PlacementEpoch != in.PlacementEpoch {
		refuse(http.StatusForbidden, "the start does not match its instruction")
		return
	}
	c := spec.Computer
	if c.VMID == "" || spec.BootEpoch < 1 || spec.GatewayToken == "" && spec.ComputerCredentialEnvelope == "" {
		refuse(http.StatusBadRequest, "the start carries no VM id, boot epoch or credentials from home")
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
	if vm := s.cfg.Host.GetVM(c.VMID); vm != nil {
		s.mu.Lock()
		cur := s.vms[c.VMID]
		s.mu.Unlock()
		if cur.PlacementEpoch == in.PlacementEpoch {
			writeVMCTLJSON(w, http.StatusOK, s.vmStatus(c.VMID)) // already started for this admission
			return
		}
		refuse(http.StatusConflict, "the computer runs here under another placement epoch; stop it first")
		return
	}
	boot, err := s.cfg.Host.ReserveBootEpoch(c.VMID, spec.BootEpoch)
	if err == nil {
		// Remember the epoch the manager now holds, so the next attempt names
		// one above it (status reports it) and a refused start is not final.
		s.mu.Lock()
		cur := s.vms[c.VMID]
		if boot > cur.BootEpoch {
			cur.BootEpoch = boot
			s.vms[c.VMID] = cur
			_ = s.saveLocked()
		}
		s.mu.Unlock()
	}
	if err != nil || boot != spec.BootEpoch {
		refuse(http.StatusConflict, "boot epoch %d cannot be used on this site (it holds %d)", spec.BootEpoch, boot)
		return
	}
	s.raise(in.ComputerID, in.PlacementEpoch)
	dir, _ := s.images.vmDir(c.VMID)
	cfg := VMManagerConfig{
		VMID: c.VMID, ComputerID: c.ComputerID, RealizationID: spec.RealizationID, Epoch: boot,
		GuestPort: 8085, MachineCPUCount: c.MachineCPUCount, MachineMemSizeMib: c.MachineMemSizeMib,
		PersistentDir: dir, GatewayToken: spec.GatewayToken, ComputerCredentialEnvelope: spec.ComputerCredentialEnvelope,
		ComputerKind: c.ComputerKind, OwnerID: c.OwnerID, DesktopID: c.DesktopID,
		BootKind: "cold", WarmnessClass: c.WarmnessClass,
	}
	if _, err := s.cfg.Host.BootVM(cfg); err != nil {
		refuse(http.StatusBadGateway, "boot: %v", err)
		return
	}
	s.mu.Lock()
	s.vms[c.VMID] = startedAt{PlacementEpoch: in.PlacementEpoch, BootEpoch: boot}
	_ = s.saveLocked()
	s.mu.Unlock()
	log.Printf("vmctl: site %s started %s under placement epoch %d (boot epoch %d)", s.cfg.SiteID, c.ComputerID, in.PlacementEpoch, boot)
	writeVMCTLJSON(w, http.StatusOK, s.vmStatus(c.VMID))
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
