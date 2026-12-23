package vmctl

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/yusefmosiah/go-choir/internal/hostauth"
	sc "github.com/yusefmosiah/go-choir/internal/servicecontract"
)

// Site mode's read-only release-retention fact.
//
// GET /internal/vmctl/guest-releases is what the host's own
// go-choir-guest-release-retention unit reads before deleting a release
// directory or a stale Firecracker jail. On home it is served by the
// database-backed Handler on loopback. A site has no ownership
// registry to ask and sits behind the tunnel, where internalTransport
// refuses a tunnel address: so the site serves the same route (and only
// this route) on a host-local, root-only unix socket (VMCTL_LOCAL_SOCKET),
// authenticated by internalTransport + X-Internal-Caller + the host's
// internal credential, and answers from the controller's own records and
// state directory without writing anything.
//
// Never register this handler on RegisterSiteRoutes (the tunnel mux): the
// tunnel is for /health and signed home instructions only.

// SiteLocalGuestReleasesPath is the route served on the site's host-local
// unix socket.
const SiteLocalGuestReleasesPath = "/internal/vmctl/guest-releases"

// guestReleaseIDRe is the release directory name shape retention recognizes
// (scripts/node-b-guest-release-retention id_re).
var guestReleaseIDRe = regexp.MustCompile(`^[0-9a-df-np-sv-z]{32}$`)

// guestReleasePathRe finds guest release names in a VM's fc-config.json
// drive paths, as the retention script's filesystem scan does.
var guestReleasePathRe = regexp.MustCompile(`guest-releases/([0-9a-df-np-sv-z]{32})`)

// GuestReleaseEntry is one release in the site's retention answer. Its JSON
// shape is the same as home's vmmanager.GuestReleaseInUse, so the retention
// script reads both answers with one decoder.
type GuestReleaseEntry struct {
	ID        string   `json:"id"`
	BaseID    string   `json:"base_id,omitempty"`
	ToolIDs   []string `json:"tool_ids,omitempty"`
	Running   []string `json:"running"`
	Snapshots []string `json:"snapshots"`
	PinnedBy  string   `json:"pinned_by,omitempty"`
}

// SiteGuestReleases is GET /internal/vmctl/guest-releases from a site.
// KnownVMs is the authoritative list of VM ids owned by this site (live,
// recorded, or with a VM state directory on disk); the retention script
// keeps every jail named by it and removes only jails of VMs absent from it
// (subject also to the live-process and mount guards).
type SiteGuestReleases struct {
	Retain   bool                `json:"retain"`
	Current  string              `json:"current"`
	Complete bool                `json:"complete"`
	InUse    []GuestReleaseEntry `json:"in_use"`
	KnownVMs []string            `json:"known_vms,omitempty"`
}

// MarshalJSON omits known_vms when it is nil (incomplete inventory, fail
// closed) while preserving an explicit empty array [] when Complete is true
// and the site owns zero VMs.
func (a SiteGuestReleases) MarshalJSON() ([]byte, error) {
	inUse := a.InUse
	if inUse == nil {
		inUse = []GuestReleaseEntry{}
	}
	if a.KnownVMs == nil {
		return json.Marshal(struct {
			Retain   bool                `json:"retain"`
			Current  string              `json:"current"`
			Complete bool                `json:"complete"`
			InUse    []GuestReleaseEntry `json:"in_use"`
		}{
			Retain:   a.Retain,
			Current:  a.Current,
			Complete: a.Complete,
			InUse:    inUse,
		})
	}
	return json.Marshal(struct {
		Retain   bool                `json:"retain"`
		Current  string              `json:"current"`
		Complete bool                `json:"complete"`
		InUse    []GuestReleaseEntry `json:"in_use"`
		KnownVMs []string            `json:"known_vms"`
	}{
		Retain:   a.Retain,
		Current:  a.Current,
		Complete: a.Complete,
		InUse:    inUse,
		KnownVMs: a.KnownVMs,
	})
}

// SiteManagerReleaseUsage is the site manager's own release usage
// (vmmanager.Manager.GuestReleaseUsage), adapted by cmd/vmctl.
type SiteManagerReleaseUsage struct {
	Retain   bool
	Current  string
	Complete bool
	InUse    []GuestReleaseEntry
}

// RegisterLocalRoutes registers the host-local read-only routes a site serves
// only on its local unix socket. Never pass the tunnel's mux here.
func (s *SiteController) RegisterLocalRoutes(mux interface {
	HandleFunc(pattern string, handler func(http.ResponseWriter, *http.Request))
}) {
	mux.HandleFunc(SiteLocalGuestReleasesPath, s.HandleLocalGuestReleases)
}

// HandleLocalGuestReleases serves GET /internal/vmctl/guest-releases for the
// site's host-local retention unit. Internal callers only: unix-socket or
// loopback transport, the internal-caller marker, and the host internal
// credential checked by hostauth.Middleware (which must wrap this handler).
// It fails closed unless internal auth is actually being enforced (mode
// enforce with a credential loaded): a process running in off or observe
// mode answers 403 even to a marked caller.
func (s *SiteController) HandleLocalGuestReleases(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeVMCTLJSON(w, http.StatusMethodNotAllowed, vmctlErrorResponse{Error: "method not allowed"})
		return
	}
	if !hostauth.Enforcing() {
		writeVMCTLJSON(w, http.StatusForbidden, vmctlErrorResponse{Error: "internal authentication is not enforced on this host"})
		return
	}
	if strings.TrimSpace(r.Header.Get(hostauth.MarkerHeader)) != "true" || !isInternalCaller(r) {
		writeVMCTLJSON(w, http.StatusForbidden, vmctlErrorResponse{Error: "vmctl control endpoints are not publicly accessible"})
		return
	}
	raw, err := json.Marshal(s.GuestReleaseState())
	if err != nil {
		writeVMCTLJSON(w, http.StatusInternalServerError, vmctlErrorResponse{Error: err.Error()})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(raw)
}

type siteVMDirInfo struct {
	releases    []string
	service     bool
	determined  bool
	legacyEmpty bool
	// readErr records a non-ENOENT filesystem error while reading the VM
	// directory, its launch record or a Firecracker config. It makes the
	// answer incomplete even when a controller record names a release.
	readErr bool
}

// GuestReleaseState builds the read-only guest-release answer from this
// site's HostController records, its manager usage (when supplied) and the
// VM state directories on disk. It never mutates anything.
func (s *SiteController) GuestReleaseState() SiteGuestReleases {
	ans := SiteGuestReleases{
		InUse:    []GuestReleaseEntry{},
		KnownVMs: []string{},
		Complete: true,
	}
	if s.cfg.CurrentRelease != nil {
		ans.Current = s.cfg.CurrentRelease()
	}
	var usage SiteManagerReleaseUsage
	if s.cfg.ManagerUsage != nil {
		usage = s.cfg.ManagerUsage()
		ans.Retain = usage.Retain
		if ans.Current == "" {
			ans.Current = usage.Current
		}
		if !usage.Complete {
			ans.Complete = false
		}
	}
	byID := map[string]*GuestReleaseEntry{}
	entry := func(id string) *GuestReleaseEntry {
		if e, ok := byID[id]; ok {
			return e
		}
		e := &GuestReleaseEntry{ID: id, Running: []string{}, Snapshots: []string{}}
		byID[id] = e
		return e
	}
	for _, e := range usage.InUse {
		if !guestReleaseIDRe.MatchString(e.ID) {
			continue
		}
		cur := entry(e.ID)
		if cur.BaseID == "" {
			cur.BaseID = e.BaseID
		}
		if len(cur.ToolIDs) == 0 && len(e.ToolIDs) > 0 {
			cur.ToolIDs = append([]string(nil), e.ToolIDs...)
		}
		if cur.PinnedBy == "" {
			cur.PinnedBy = e.PinnedBy
		}
		cur.Running = appendUniqueSiteStrings(cur.Running, e.Running...)
		cur.Snapshots = appendUniqueSiteStrings(cur.Snapshots, e.Snapshots...)
	}

	// Live Firecracker processes: an unreadable process table is unknown,
	// never "nothing is running".
	live := map[string]bool{}
	if s.cfg.Host == nil {
		ans.Complete = false
	} else if lv, err := s.cfg.Host.LiveVMs(); err != nil {
		ans.Complete = false
	} else {
		for id := range lv {
			live[id] = true
		}
	}

	// Snapshot the controller's records under its lock. siteVMRecord is
	// mutated in place by some paths, so copy the struct value.
	type recCopy struct {
		rec    siteVMRecord
		nilRec bool
	}
	records := map[string]recCopy{}
	if s.hc != nil {
		s.hc.mu.Lock()
		for id, rec := range s.hc.st.VMs {
			if rec == nil {
				records[id] = recCopy{nilRec: true}
			} else {
				records[id] = recCopy{rec: *rec}
			}
		}
		s.hc.mu.Unlock()
	}

	known := map[string]bool{}
	for id := range live {
		if id != "" && ValidVMID(id) == nil {
			known[id] = true
		} else if id != "" {
			// Keep a strange live id out of the prunable set only if it
			// cannot name a jail directory; a valid jail name is still kept.
			if isVMStateDirName(id) {
				known[id] = true
			}
		}
	}
	for id := range records {
		known[id] = true
	}

	// Read VM state directories on disk: every vm-*/service-*/candidate-*
	// directory is a known VM (so a stopped computer's jail is never pruned)
	// and its launch record / Firecracker config names its release.
	dirs := map[string]siteVMDirInfo{}
	stateDir := strings.TrimSpace(s.cfg.StateDir)
	if stateDir == "" {
		ans.Complete = false
	} else {
		entries, err := os.ReadDir(stateDir)
		if err != nil {
			// The state directory is the inventory of VMs on disk; an
			// unreadable directory (or a missing one) means known_vms could
			// be partial, never "no VMs on disk".
			ans.Complete = false
		}
		if err == nil {
			for _, e := range entries {
				name := e.Name()
				if strings.HasPrefix(name, ".") || !isVMStateDirName(name) || ValidVMID(name) != nil {
					continue
				}
				if e.Type()&os.ModeSymlink != 0 {
					// A symlinked VM directory is not a real VM state dir;
					// an unexpected one makes the inventory untrusted rather
					// than silently skipped.
					known[name] = true
					ans.Complete = false
					continue
				}
				if !e.IsDir() {
					continue
				}
				known[name] = true
				dirs[name] = readSiteVMDir(filepath.Join(stateDir, name), name)
				if dirs[name].readErr {
					ans.Complete = false
				}
			}
		}
	}

	isRunning := func(vmID string) bool {
		if live[vmID] {
			return true
		}
		if rc, ok := records[vmID]; ok && !rc.nilRec {
			return rc.rec.Phase == "starting" || rc.rec.Phase == "running"
		}
		return false
	}
	isService := func(vmID string) bool {
		if HasServiceVMPrefix(vmID) {
			return true
		}
		if rc, ok := records[vmID]; ok && !rc.nilRec && rc.rec.Kind == sc.KindService {
			return true
		}
		if d, ok := dirs[vmID]; ok && d.service {
			return true
		}
		return false
	}

	for vmID := range known {
		var rels []string
		determined := false
		// diskOK is monotonic: once a disk read/parse error occurred for a VM,
		// no controller record can make the answer complete again.
		diskOK := true
		if d, ok := dirs[vmID]; ok {
			rels = append(rels, d.releases...)
			determined = d.determined
			diskOK = !d.readErr
		}
		if rc, ok := records[vmID]; ok && !rc.nilRec {
			if r := strings.TrimSpace(rc.rec.GuestRelease); r != "" {
				if guestReleaseIDRe.MatchString(r) {
					rels = append(rels, r)
					if diskOK {
						determined = true
					}
				} else {
					determined = false
				}
			}
		}
		service := isService(vmID)
		if service {
			// A service VM's image is a service release, not a guest release.
			determined = true
			rels = nil
		}
		if !diskOK || !determined {
			ans.Complete = false
		}
		running := isRunning(vmID)
		seen := map[string]bool{}
		for _, rel := range rels {
			if !guestReleaseIDRe.MatchString(rel) || seen[rel] {
				continue
			}
			seen[rel] = true
			e := entry(rel)
			if running {
				e.Running = appendUniqueSiteStrings(e.Running, vmID)
			} else if e.PinnedBy == "" {
				// A stopped persisted VM's release is referenced on disk;
				// retention must keep it past the support window even though
				// no VM is running on it.
				e.PinnedBy = "site-persisted"
			}
		}
	}

	ids := make([]string, 0, len(byID))
	for id := range byID {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		e := byID[id]
		sort.Strings(e.Running)
		sort.Strings(e.Snapshots)
		ans.InUse = append(ans.InUse, *e)
	}
	if !ans.Complete {
		// Fail closed: known_vms could be partial (unreadable LiveVMs, state
		// directory, VM config or launch record), so never offer it as an
		// authoritative prune list.
		ans.KnownVMs = nil
		return ans
	}
	for id := range known {
		ans.KnownVMs = append(ans.KnownVMs, id)
	}
	sort.Strings(ans.KnownVMs)
	return ans
}

// isVMStateDirName is the VM state-directory name rule: a vm-* computer
// (generated), a service-* service VM, or a candidate-* legacy candidate VM.
// Other entries under vm-state are host records (receipts/, cold-moves/) and
// are not VMs.
func isVMStateDirName(name string) bool {
	if name == "" || strings.HasPrefix(name, ".") {
		return false
	}
	return strings.HasPrefix(name, "vm-") || strings.HasPrefix(name, "candidate-") || HasServiceVMPrefix(name)
}

// readSiteVMDir reads one VM state directory's launch record and Firecracker
// configs to determine the guest release it names. A service VM has no guest
// release. A missing or unparseable record with no fc-config release is not
// determined (complete=false, fail closed).
func readSiteVMDir(dir, vmID string) siteVMDirInfo {
	info := siteVMDirInfo{service: HasServiceVMPrefix(vmID)}
	found := map[string]bool{}
	addReleases := func(raw []byte) {
		for _, m := range guestReleasePathRe.FindAllSubmatch(raw, -1) {
			id := string(m[1])
			if guestReleaseIDRe.MatchString(id) {
				found[id] = true
			}
		}
	}

	recordValid := false
	recRelease := ""
	recKind := ""
	recErr := false
	if raw, err := os.ReadFile(filepath.Join(dir, "guest-release.json")); err == nil {
		var rec struct {
			Release string          `json:"release"`
			Kind    string          `json:"kind"`
			Service json.RawMessage `json:"service"`
		}
		if jerr := json.Unmarshal(raw, &rec); jerr == nil {
			recordValid = true
			recRelease, recKind = strings.TrimSpace(rec.Release), strings.TrimSpace(rec.Kind)
		} else {
			recErr = true
			info.readErr = true
		}
	} else if !errors.Is(err, os.ErrNotExist) && !os.IsNotExist(err) {
		recErr = true
		info.readErr = true
	}
	if recKind == sc.KindService {
		info.service = true
	} else if recordValid && recRelease != "" && !guestReleaseIDRe.MatchString(recRelease) {
		recErr = true
		info.readErr = true
	}

	// Scan the VM's Firecracker config (top-level and per-boot subdirs) the
	// same way the retention script's filesystem scan does. Missing config
	// files are normal; any other read error makes the VM's answer unknown.
	addFromFile := func(path string) {
		raw, err := os.ReadFile(path)
		if err == nil {
			if !json.Valid(raw) {
				info.readErr = true
			}
			addReleases(raw)
			return
		}
		if !errors.Is(err, os.ErrNotExist) && !os.IsNotExist(err) {
			info.readErr = true
		}
	}
	addFromFile(filepath.Join(dir, "fc-config.json"))
	if sub, err := os.ReadDir(dir); err == nil {
		for _, e := range sub {
			if strings.HasPrefix(e.Name(), ".") {
				continue
			}
			if e.Type()&os.ModeSymlink != 0 || !e.IsDir() {
				if e.Type()&os.ModeSymlink != 0 {
					info.readErr = true
				}
				continue
			}
			addFromFile(filepath.Join(dir, e.Name(), "fc-config.json"))
		}
	} else if !errors.Is(err, os.ErrNotExist) && !os.IsNotExist(err) {
		info.readErr = true
	}

	for id := range found {
		info.releases = append(info.releases, id)
	}
	sort.Strings(info.releases)

	if info.service {
		info.determined = !info.readErr
		info.releases = nil
		return info
	}
	switch {
	case recordValid && recRelease != "" && guestReleaseIDRe.MatchString(recRelease):
		if !found[recRelease] && !siteContainsString(info.releases, recRelease) {
			info.releases = append(info.releases, recRelease)
			sort.Strings(info.releases)
		}
		info.determined = true
	case recordValid && recRelease == "":
		// A valid record with no release is a legacy launch (releases off).
		// fc-config paths, if any, still count as references; the record
		// itself tells us the guest does not boot from a release directory.
		info.legacyEmpty = true
		info.determined = true
	case len(info.releases) > 0 && !recErr:
		// The launch record is missing, but the Firecracker config names a
		// release: determined from disk.
		info.determined = true
	default:
		// Missing/unparseable launch record with no fc-config release (or an
		// invalid one): unknown, fail closed.
		info.determined = false
	}
	if info.readErr {
		// A read error means the disk answer is incomplete even when the
		// launch record itself names a release.
		info.determined = false
	}
	return info
}

func appendUniqueSiteStrings(dst []string, values ...string) []string {
	for _, v := range values {
		if v != "" && !siteContainsString(dst, v) {
			dst = append(dst, v)
		}
	}
	return dst
}

func siteContainsString(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
