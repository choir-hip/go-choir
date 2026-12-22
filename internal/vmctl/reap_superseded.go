package vmctl

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/yusefmosiah/go-choir/internal/placement"
	sc "github.com/yusefmosiah/go-choir/internal/servicecontract"
)

// DefaultSupersededReapMinAge is the minimum age a superseded disk image must
// reach before automatic or site-instructed reaping may delete it.
// Configurable upward via VMCTL_SUPERSEDED_REAP_MIN_AGE or SupersededReaper.MinAge,
// and clamped so production hosts never reap images younger than 72h.
const DefaultSupersededReapMinAge = 72 * time.Hour

const (
	defaultSupersededReapInterval = 1 * time.Hour
	supersededFilePrefix          = imageFile + ".superseded-"
)

// PlacementReader provides authoritative placement and site lookup for the reaper.
type PlacementReader interface {
	List(ctx context.Context) ([]placement.Placement, error)
	Sites(ctx context.Context) ([]placement.Site, error)
	Site(ctx context.Context, id string) (placement.Site, error)
}

// SupersededOwnershipReader resolves VMID <-> ComputerID mappings on home.
type SupersededOwnershipReader interface {
	GetOwnershipByVMID(vmID string) *VMOwnership
	GetOwnershipByComputerID(computerID string) *VMOwnership
}

// SupersededReceiptReader inspects cold-move continuity receipts on home.
type SupersededReceiptReader interface {
	Load(computerID string) (MoveReceipt, bool, error)
}

// SiteReapSupersededRequest is the signed body for POST /internal/site/reap-superseded.
type SiteReapSupersededRequest struct {
	VMID             string `json:"vm_id"`
	PlacementSite    string `json:"placement_site"`
	PlacementEpoch   int64  `json:"placement_epoch"`
	TargetImageEpoch int64  `json:"target_image_epoch,omitempty"`
	TargetVerified   bool   `json:"target_verified"`
	DryRun           bool   `json:"dry_run,omitempty"`
	MinAgeSeconds    int64  `json:"min_age_seconds,omitempty"`
}

// SupersededReapVMInput describes one local VM evaluation on a HostController.
type SupersededReapVMInput struct {
	VMID             string
	ComputerID       string
	PlacementSite    string
	PlacementEpoch   int64
	TargetImageEpoch int64
	PlacementState   string
	PlacementStuck   string
	TargetVerified   bool
	DryRun           bool
	MinAge           time.Duration
}

// SupersededFileDecision records what happened to one data.img.superseded-* file.
type SupersededFileDecision struct {
	Path       string `json:"path"`
	Epoch      int64  `json:"epoch"`
	SizeBytes  int64  `json:"size_bytes"`
	AllocBytes uint64 `json:"alloc_bytes"`
	Action     string `json:"action"` // "reaped" | "would_reap" | "skipped"
	Reason     string `json:"reason,omitempty"`
}

// SupersededVMReport is the structured per-VM evaluation/reap receipt.
type SupersededVMReport struct {
	SiteID          string                   `json:"site_id"`
	VMID            string                   `json:"vm_id"`
	ComputerID      string                   `json:"computer_id,omitempty"`
	DryRun          bool                     `json:"dry_run"`
	ReapedCount     int                      `json:"reaped_count"`
	WouldReapCount  int                      `json:"would_reap_count"`
	SkippedCount    int                      `json:"skipped_count"`
	JailDir         string                   `json:"jail_dir,omitempty"`
	JailAction      string                   `json:"jail_action,omitempty"` // "removed" | "would_remove" | "skipped" | "absent"
	JailSkipReason  string                   `json:"jail_skip_reason,omitempty"`
	BytesReclaimed  uint64                   `json:"bytes_reclaimed"`
	PlaceholderKept bool                     `json:"placeholder_kept,omitempty"`
	Files           []SupersededFileDecision `json:"files,omitempty"`
	SkipReason      string                   `json:"skip_reason,omitempty"`
}

// SupersededReapReport is the host/fleet summary returned by ReapAll and HTTP endpoints.
type SupersededReapReport struct {
	Status           string               `json:"status"`
	DryRun           bool                 `json:"dry_run"`
	MinAgeSeconds    int64                `json:"min_age_seconds"`
	EvaluatedVMs     int                  `json:"evaluated_vms"`
	EvaluatedFiles   int                  `json:"evaluated_files"`
	ReapedFiles      int                  `json:"reaped_files"`
	WouldReapFiles   int                  `json:"would_reap_files"`
	SkippedFiles     int                  `json:"skipped_files"`
	JailsRemoved     int                  `json:"jails_removed"`
	WouldRemoveJails int                  `json:"would_remove_jails"`
	BytesReclaimed   uint64               `json:"bytes_reclaimed"`
	VMs              []SupersededVMReport `json:"vms,omitempty"`
	Errors           []string             `json:"errors,omitempty"`
}

type supersededReapEndpoint interface {
	ReapSuperseded(ctx context.Context, c MoveComputer, req SiteReapSupersededRequest) (SupersededVMReport, error)
}

type inodeKey struct {
	dev uint64
	ino uint64
}

type supersededCandidate struct {
	name  string
	path  string
	epoch int64
}

// ParseSupersededReapMinAge parses raw into a duration, clamping to >= 72h.
func ParseSupersededReapMinAge(raw string) time.Duration {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return DefaultSupersededReapMinAge
	}
	d, err := time.ParseDuration(raw)
	if err != nil {
		return DefaultSupersededReapMinAge
	}
	return clampSupersededMinAge(d)
}

// SupersededReapMinAgeFromEnv resolves VMCTL_SUPERSEDED_REAP_MIN_AGE with a >=72h floor.
func SupersededReapMinAgeFromEnv(getenv func(string) string) time.Duration {
	if getenv == nil {
		return DefaultSupersededReapMinAge
	}
	return ParseSupersededReapMinAge(getenv("VMCTL_SUPERSEDED_REAP_MIN_AGE"))
}

func clampSupersededMinAge(d time.Duration) time.Duration {
	if d < DefaultSupersededReapMinAge {
		return DefaultSupersededReapMinAge
	}
	return d
}

// parseSupersededImageName accepts data.img.superseded-<epoch> or
// data.img.superseded-<epoch>.<ns> where <epoch> >= 1 and <ns> is all digits.
func parseSupersededImageName(name string) (int64, bool) {
	if !strings.HasPrefix(name, supersededFilePrefix) {
		return 0, false
	}
	rest := strings.TrimPrefix(name, supersededFilePrefix)
	if rest == "" {
		return 0, false
	}
	epochStr := rest
	if dot := strings.IndexByte(rest, '.'); dot >= 0 {
		epochStr = rest[:dot]
		ns := rest[dot+1:]
		if ns == "" || !allASCII(ns) {
			return 0, false
		}
	}
	if epochStr == "" || !allASCII(epochStr) {
		return 0, false
	}
	epoch, err := strconv.ParseInt(epochStr, 10, 64)
	if err != nil || epoch < 1 {
		return 0, false
	}
	return epoch, true
}

func allASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func statInode(info os.FileInfo) (key inodeKey, nlink uint64, ok bool) {
	if info == nil {
		return inodeKey{}, 0, false
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || st == nil {
		return inodeKey{}, 0, false
	}
	return inodeKey{dev: uint64(st.Dev), ino: uint64(st.Ino)}, uint64(st.Nlink), true
}

func statLinkCount(path string) (uint64, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return 0, err
	}
	_, nlink, ok := statInode(fi)
	if !ok {
		return 0, fmt.Errorf("stat link count unavailable for %s", path)
	}
	return nlink, nil
}

// hasProcMountUnder checks /proc/mounts for any mount at dir or beneath dir.
// If /proc/mounts does not exist (non-Linux host), returns false, nil. If
// /proc/mounts exists but cannot be read, fails closed with an error.
func hasProcMountUnder(dir string) (bool, error) {
	raw, err := os.ReadFile("/proc/mounts")
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	cleanDir := filepath.Clean(dir)
	prefix := cleanDir + string(filepath.Separator)
	for _, line := range strings.Split(string(raw), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		mp := filepath.Clean(unescapeProcMountField(fields[1]))
		if mp == cleanDir || strings.HasPrefix(mp, prefix) {
			return true, nil
		}
	}
	return false, nil
}

func unescapeProcMountField(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) && s[i+1] >= '0' && s[i+1] <= '7' && s[i+2] >= '0' && s[i+2] <= '7' && s[i+3] >= '0' && s[i+3] <= '7' {
			v, err := strconv.ParseUint(s[i+1:i+4], 8, 8)
			if err == nil {
				b.WriteByte(byte(v))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// SetJailConfig configures Firecracker's jail directory root and exec name on hc.
func (h *HostController) SetJailConfig(chrootBase, execName string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.cfg.JailChrootBase = strings.TrimSpace(chrootBase)
	h.cfg.JailExecName = strings.TrimSpace(execName)
}

// SetOwnershipInactiveChecker registers a home ownership activity predicate.
func (h *HostController) SetOwnershipInactiveChecker(fn func(vmID string) string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.cfg.OwnershipInactive = fn
}

func fileActivityTime(info os.FileInfo) time.Time {
	t := info.ModTime()
	if ct, ok := statCtime(info); ok && ct.After(t) {
		return ct
	}
	return t
}

// SetNow overrides the clock used for age-floor checks (intended for tests).
func (h *HostController) SetNow(fn func() time.Time) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.cfg.Now = fn
}

func (h *HostController) now() time.Time {
	h.mu.Lock()
	fn := h.cfg.Now
	h.mu.Unlock()
	if fn != nil {
		return fn()
	}
	return time.Now()
}

// SetHasMountUnder overrides the mount-point guard (intended for tests).
func (h *HostController) SetHasMountUnder(fn func(path string) (bool, error)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.cfg.HasMountUnder = fn
}

func (h *HostController) jailConfig() (chrootBase, execName string) {
	h.mu.Lock()
	chrootBase = strings.TrimSpace(h.cfg.JailChrootBase)
	execName = strings.TrimSpace(h.cfg.JailExecName)
	stateDir := strings.TrimSpace(h.cfg.StateDir)
	h.mu.Unlock()
	if chrootBase == "" && stateDir != "" {
		chrootBase = filepath.Join(stateDir, ".jail")
	}
	if execName == "" {
		execName = "firecracker"
	}
	base := filepath.Base(execName)
	if base == "." || base == ".." || base == string(filepath.Separator) || base == "" {
		return "", ""
	}
	return chrootBase, base
}

func (h *HostController) ownershipInactiveReason(vmID string) string {
	h.mu.Lock()
	fn := h.cfg.OwnershipInactive
	h.mu.Unlock()
	if fn == nil {
		return ""
	}
	return strings.TrimSpace(fn(vmID))
}

func (h *HostController) mountChecker() func(path string) (bool, error) {
	h.mu.Lock()
	fn := h.cfg.HasMountUnder
	h.mu.Unlock()
	if fn != nil {
		return fn
	}
	return hasProcMountUnder
}

func (h *HostController) vmJailDir(vmID string) (string, bool) {
	if err := ValidVMID(vmID); err != nil {
		return "", false
	}
	base, execName := h.jailConfig()
	if base == "" || execName == "" {
		return "", false
	}
	return filepath.Join(base, execName, vmID), true
}

// ReapSupersededVM runs fail-closed local safety verification and reaps eligible
// data.img.superseded-* images and orphaned .jail/firecracker/<vm_id> dirs for
// one VM, while always preserving the 0500 data.img placeholder directory.
func (h *HostController) ReapSupersededVM(in SupersededReapVMInput) SupersededVMReport {
	minAge := clampSupersededMinAge(in.MinAge)
	label := h.siteLabel()
	rep := SupersededVMReport{
		SiteID:     label,
		VMID:       strings.TrimSpace(in.VMID),
		ComputerID: strings.TrimSpace(in.ComputerID),
		DryRun:     in.DryRun,
		JailAction: "absent",
	}
	if err := ValidVMID(rep.VMID); err != nil {
		rep.SkipReason = "invalid_vm_id"
		return rep
	}
	if err := checkVMID(rep.ComputerID, rep.VMID); err != nil {
		rep.SkipReason = "principal_vm_mismatch"
		return rep
	}
	if rep.ComputerID != "" {
		if reason := h.checkControllerBindingAndEpoch(rep.VMID, rep.ComputerID, in.PlacementEpoch); reason != "" {
			rep.SkipReason = reason
			return rep
		}
	}
	dir, err := h.images.vmDir(rep.VMID)
	if err != nil {
		rep.SkipReason = "invalid_vm_dir"
		return rep
	}
	jailDir, hasJailCfg := h.vmJailDir(rep.VMID)

	// Fast no-op check so site sweeps over computers that never lived here neither
	// touch host state nor report noise.
	candidates, hasAnySupDir, placeholderPresent, err := scanVMSupersededCandidates(dir)
	jailPresent := false
	if hasJailCfg {
		if _, jerr := os.Lstat(jailDir); jerr == nil {
			jailPresent = true
			rep.JailDir = jailDir
		} else if !errors.Is(jerr, os.ErrNotExist) {
			rep.SkipReason = "jail_stat_error"
			return rep
		}
	}
	if err != nil && !hasAnySupDir && !jailPresent {
		// Wait: if dir existed and ReadDir failed, fail closed only when jail or dir exists.
		if !errors.Is(err, os.ErrNotExist) {
			rep.SkipReason = "vm_dir_unreadable"
			return rep
		}
	}
	if !hasAnySupDir && !jailPresent {
		rep.PlaceholderKept = placeholderPresent
		return rep
	}

	failAll := func(reason string) SupersededVMReport {
		rep.SkipReason = reason
		rep.PlaceholderKept = placeholderPresent
		if jailPresent {
			rep.JailAction = "skipped"
			rep.JailSkipReason = reason
		}
		for _, c := range candidates {
			rep.SkippedCount++
			rep.Files = append(rep.Files, SupersededFileDecision{
				Path:   c.path,
				Epoch:  c.epoch,
				Action: "skipped",
				Reason: reason,
			})
		}
		return rep
	}

	// Verify authoritative remote placement parameters before locking per-VM gate.
	if rep.ComputerID == "" {
		return failAll("computer_identity_unknown")
	}
	if sc.CheckPrincipalVM(rep.ComputerID, rep.VMID) != nil {
		return failAll("principal_vm_mismatch")
	}
	if in.PlacementState != placement.StatePlaced {
		return failAll("placement_not_placed")
	}
	if strings.TrimSpace(in.PlacementSite) == "" {
		return failAll("placement_site_missing")
	}
	if label == "" || in.PlacementSite == label {
		return failAll("placed_on_this_host")
	}
	if strings.TrimSpace(in.PlacementStuck) != "" {
		return failAll("placement_stuck")
	}
	if !in.TargetVerified {
		return failAll("target_placement_unverified")
	}

	// Acquire exclusive per-VM gate without waiting behind an in-flight start.
	g := h.gate(rep.VMID)
	if !g.tryLockExcl() {
		return failAll("vm_gate_busy")
	}
	defer g.unlockExcl()

	// Re-check local activity after taking exclusive gate.
	if reason := h.localVMActiveReason(rep.VMID); reason != "" {
		return failAll(reason)
	}

	// Re-scan vmDir under the gate and inspect live data.img / in-flight files.
	candidates, hasAnySupDir, placeholderPresent, err = scanVMSupersededCandidates(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return failAll("vm_dir_unreadable")
	}
	rep.PlaceholderKept = placeholderPresent
	if !errors.Is(err, os.ErrNotExist) {
		if reason := checkVMDirSafeForSupersededReap(dir, hasAnySupDir); reason != "" {
			return failAll(reason)
		}
	}

	now := h.now()
	hasRemainingSuperseded := false
	reapedInodes := map[inodeKey]uint64{}
	pendingHardlinked := map[inodeKey]uint64{}

	for _, cand := range candidates {
		fi, err := os.Lstat(cand.path)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			hasRemainingSuperseded = true
			rep.SkippedCount++
			rep.Files = append(rep.Files, SupersededFileDecision{
				Path:   cand.path,
				Epoch:  cand.epoch,
				Action: "skipped",
				Reason: "stat_failed",
			})
			continue
		}
		alloc := uint64(0)
		if a := allocatedBytes(fi); a > 0 {
			alloc = uint64(a)
		}
		dec := SupersededFileDecision{
			Path:       cand.path,
			Epoch:      cand.epoch,
			SizeBytes:  fi.Size(),
			AllocBytes: alloc,
		}
		if fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
			hasRemainingSuperseded = true
			dec.Action = "skipped"
			dec.Reason = "superseded_not_regular_file"
			rep.SkippedCount++
			rep.Files = append(rep.Files, dec)
			continue
		}
		if now.Sub(fileActivityTime(fi)) < minAge {
			hasRemainingSuperseded = true
			dec.Action = "skipped"
			dec.Reason = "too_young"
			rep.SkippedCount++
			rep.Files = append(rep.Files, dec)
			continue
		}
		if in.PlacementEpoch < cand.epoch {
			hasRemainingSuperseded = true
			dec.Action = "skipped"
			dec.Reason = "placement_epoch_behind"
			rep.SkippedCount++
			rep.Files = append(rep.Files, dec)
			continue
		}
		if in.TargetImageEpoch > 0 && in.TargetImageEpoch < cand.epoch {
			hasRemainingSuperseded = true
			dec.Action = "skipped"
			dec.Reason = "target_image_epoch_behind"
			rep.SkippedCount++
			rep.Files = append(rep.Files, dec)
			continue
		}

		// Eligible for reap! Re-check live state right before unlinking.
		if reason := h.localVMActiveReason(rep.VMID); reason != "" {
			hasRemainingSuperseded = true
			dec.Action = "skipped"
			dec.Reason = reason
			rep.SkippedCount++
			rep.Files = append(rep.Files, dec)
			continue
		}

		ikey, nlink, hasStat := statInode(fi)
		if in.DryRun {
			dec.Action = "would_reap"
			rep.WouldReapCount++
			rep.Files = append(rep.Files, dec)
			if hasStat {
				if nlink <= 1 {
					if _, dup := reapedInodes[ikey]; !dup {
						reapedInodes[ikey] = alloc
						rep.BytesReclaimed += alloc
					}
				} else {
					pendingHardlinked[ikey] = alloc
				}
			} else {
				rep.BytesReclaimed += alloc
			}
			continue
		}

		if err := os.Remove(cand.path); err != nil {
			hasRemainingSuperseded = true
			dec.Action = "skipped"
			dec.Reason = fmt.Sprintf("remove_failed: %v", err)
			rep.SkippedCount++
			rep.Files = append(rep.Files, dec)
			continue
		}
		_ = syncDir(dir)
		dec.Action = "reaped"
		rep.ReapedCount++
		rep.Files = append(rep.Files, dec)
		if hasStat {
			if nlink <= 1 {
				if _, dup := reapedInodes[ikey]; !dup {
					reapedInodes[ikey] = alloc
					rep.BytesReclaimed += alloc
				}
			} else {
				pendingHardlinked[ikey] = alloc
			}
		} else {
			rep.BytesReclaimed += alloc
		}
	}

	// Re-evaluate orphaned Firecracker jail directory (.jail/firecracker/<vm_id>).
	if jailPresent {
		rep = h.evaluateOrRemoveJailDir(rep, jailDir, minAge, now, hasRemainingSuperseded, in.DryRun, reapedInodes, pendingHardlinked)
	}

	// Final invariant check on hold placeholder (never delete 0500 data.img dir).
	if placeholderPresent {
		if hi, herr := os.Lstat(filepath.Join(dir, imageFile)); herr == nil && hi.IsDir() {
			rep.PlaceholderKept = true
		} else {
			rep.PlaceholderKept = false
		}
	}
	return rep
}

func (h *HostController) checkControllerBindingAndEpoch(vmID, computerID string, placementEpoch int64) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	if bound := h.st.Bound[vmID]; bound != "" && bound != computerID {
		return "computer_vm_mismatch"
	}
	if rec := h.st.VMs[vmID]; rec != nil {
		if rec.Kind != "" && rec.Kind != sc.KindComputer {
			return "wrong_kind"
		}
		if rec.ComputerID != "" && rec.ComputerID != computerID {
			return "computer_vm_mismatch"
		}
		if rec.Phase == "starting" || rec.Phase == "running" {
			return "vm_phase_active"
		}
		if rec.PlacementEpoch > placementEpoch {
			return "stale_placement_epoch"
		}
	}
	if highest := h.st.Epochs[computerID]; highest > 0 && placementEpoch < highest {
		return "stale_instruct"
	}
	return ""
}

func (h *HostController) localVMActiveReason(vmID string) string {
	if reason := h.ownershipInactiveReason(vmID); reason != "" {
		return reason
	}
	up, unknown := h.liveState(vmID)
	if unknown {
		return "live_state_unknown"
	}
	if up {
		return "vm_running_locally"
	}
	host := h.host()
	if host == nil {
		return "host_unavailable"
	}
	if h.trackedUp(vmID) != nil {
		return "vm_active_in_manager"
	}
	if vm := host.GetVM(vmID); vm != nil && (vm.State == "running" || vm.State == "starting") {
		return "vm_active_in_manager"
	}
	h.mu.Lock()
	rec := h.st.VMs[vmID]
	var phase string
	if rec != nil {
		phase = rec.Phase
	}
	h.mu.Unlock()
	if phase == "starting" || phase == "running" {
		return "vm_phase_active"
	}
	return ""
}

func (h *HostController) evaluateOrRemoveJailDir(
	rep SupersededVMReport,
	jailDir string,
	minAge time.Duration,
	now time.Time,
	hasRemainingSuperseded bool,
	dryRun bool,
	reapedInodes map[inodeKey]uint64,
	pendingHardlinked map[inodeKey]uint64,
) SupersededVMReport {
	jInfo, err := os.Lstat(jailDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			rep.JailAction = "absent"
			return rep
		}
		rep.JailAction = "skipped"
		rep.JailSkipReason = "jail_stat_failed"
		return rep
	}
	if jInfo.Mode()&os.ModeSymlink != 0 || !jInfo.IsDir() {
		rep.JailAction = "skipped"
		rep.JailSkipReason = "jail_not_directory"
		return rep
	}
	if hasRemainingSuperseded {
		rep.JailAction = "skipped"
		rep.JailSkipReason = "superseded_files_remain"
		return rep
	}
	mounted, err := h.mountChecker()(jailDir)
	if err != nil {
		rep.JailAction = "skipped"
		rep.JailSkipReason = "jail_mount_check_failed"
		return rep
	}
	if mounted {
		rep.JailAction = "skipped"
		rep.JailSkipReason = "jail_has_active_mount"
		return rep
	}
	if rep.ReapedCount == 0 && rep.WouldReapCount == 0 && now.Sub(fileActivityTime(jInfo)) < minAge {
		rep.JailAction = "skipped"
		rep.JailSkipReason = "jail_too_young"
		return rep
	}

	// measureDirUniqueBytes counts every regular file in jailDir whose inode is
	// not already in reapedInodes (including hardlinked data.img inodes from
	// pendingHardlinked, which only free blocks once jailDir is removed) and
	// marks each inode in reapedInodes so it is counted exactly once.
	jailBytes, _ := measureDirUniqueBytes(jailDir, reapedInodes)
	_ = pendingHardlinked

	if dryRun {
		rep.JailAction = "would_remove"
		rep.BytesReclaimed += jailBytes
		return rep
	}

	// Final race-safe check before removing jailDir.
	if reason := h.localVMActiveReason(rep.VMID); reason != "" {
		rep.JailAction = "skipped"
		rep.JailSkipReason = reason
		return rep
	}
	if err := os.RemoveAll(jailDir); err != nil {
		rep.JailAction = "skipped"
		rep.JailSkipReason = fmt.Sprintf("jail_remove_failed: %v", err)
		return rep
	}
	_ = syncDir(filepath.Dir(jailDir))
	rep.JailAction = "removed"
	rep.BytesReclaimed += jailBytes
	return rep
}

func scanVMSupersededCandidates(dir string) (candidates []supersededCandidate, hasAny bool, placeholderPresent bool, err error) {
	di, lerr := os.Lstat(dir)
	if lerr != nil {
		return nil, false, false, lerr
	}
	if di.Mode()&os.ModeSymlink != 0 || !di.IsDir() {
		return nil, false, false, fmt.Errorf("vm dir %s is not a real directory", dir)
	}
	entries, rerr := os.ReadDir(dir)
	if rerr != nil {
		return nil, false, false, rerr
	}
	for _, e := range entries {
		name := e.Name()
		if name == imageFile {
			if hi, herr := os.Lstat(filepath.Join(dir, name)); herr == nil && hi.Mode()&os.ModeSymlink == 0 && hi.IsDir() {
				placeholderPresent = true
			}
			continue
		}
		if ep, ok := parseSupersededImageName(name); ok {
			candidates = append(candidates, supersededCandidate{
				name:  name,
				path:  filepath.Join(dir, name),
				epoch: ep,
			})
		}
	}
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].epoch != candidates[j].epoch {
			return candidates[i].epoch < candidates[j].epoch
		}
		return candidates[i].name < candidates[j].name
	})
	return candidates, len(candidates) > 0, placeholderPresent, nil
}

func checkVMDirSafeForSupersededReap(dir string, hasSuperseded bool) string {
	livePath := filepath.Join(dir, imageFile)
	if fi, err := os.Lstat(livePath); err == nil {
		if fi.Mode()&os.ModeSymlink != 0 {
			return "data_img_symlink"
		}
		if fi.Mode().IsRegular() {
			return "data_img_is_regular_file"
		}
		if !fi.IsDir() {
			return "data_img_unexpected_type"
		}
		sub, rerr := os.ReadDir(livePath)
		if rerr != nil || len(sub) > 0 {
			return "data_img_dir_nonempty"
		}
	} else if errors.Is(err, os.ErrNotExist) {
		if hasSuperseded {
			return "data_img_placeholder_missing"
		}
	} else {
		return "data_img_stat_failed"
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		return "vm_dir_unreadable"
	}
	for _, e := range entries {
		name := e.Name()
		switch {
		case strings.HasPrefix(name, imageFile+".moved-"):
			return "moved_image_in_flight"
		case strings.HasPrefix(name, imageFile+".incoming"):
			return "incoming_image_in_flight"
		case name == installMeta:
			return "install_in_flight"
		case strings.HasPrefix(name, imageFile+".staging"):
			return "staging_image_in_flight"
		}
	}
	return ""
}

func measureDirUniqueBytes(root string, alreadyCounted map[inodeKey]uint64) (extraBytes uint64, seenInodes map[inodeKey]bool) {
	seenInodes = map[inodeKey]bool{}
	_ = filepath.WalkDir(root, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if d.IsDir() {
			return nil
		}
		fi, serr := d.Info()
		if serr != nil || !fi.Mode().IsRegular() {
			return nil
		}
		a := uint64(0)
		if b := allocatedBytes(fi); b > 0 {
			a = uint64(b)
		}
		ikey, _, ok := statInode(fi)
		if ok {
			seenInodes[ikey] = true
			if _, counted := alreadyCounted[ikey]; counted {
				return nil
			}
			alreadyCounted[ikey] = a
		}
		extraBytes += a
		return nil
	})
	return extraBytes, seenInodes
}

// SupersededReaper coordinates fail-closed superseded-image reaping across
// home's local HostController and enrolled active site hosts.
type SupersededReaper struct {
	HostController *HostController
	HomeID         string
	Placements     PlacementReader
	Ownerships     SupersededOwnershipReader
	Receipts       SupersededReceiptReader
	Mover          *Mover
	Endpoints      func(ctx context.Context, siteID string) (MoveEndpoint, error)
	MinAge         time.Duration
	Interval       time.Duration
}

// Run runs the periodic superseded-image reaper until ctx is cancelled.
func (r *SupersededReaper) Run(ctx context.Context) {
	if r == nil {
		return
	}
	interval := r.Interval
	if interval <= 0 {
		interval = defaultSupersededReapInterval
	}
	// Initial sweep shortly after startup so hosts recover reclaimed space promptly
	// without delaying startup.
	select {
	case <-ctx.Done():
		return
	case <-time.After(2 * time.Minute):
	}
	r.logSweep(r.ReapAll(ctx, false))

	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			r.logSweep(r.ReapAll(ctx, false))
		}
	}
}

func (r *SupersededReaper) logSweep(rep SupersededReapReport) {
	if rep.ReapedFiles > 0 || rep.JailsRemoved > 0 || len(rep.Errors) > 0 {
		log.Printf("vmctl: superseded reaper status=%s reaped_files=%d jails_removed=%d skipped=%d bytes_reclaimed=%d errors=%v",
			rep.Status, rep.ReapedFiles, rep.JailsRemoved, rep.SkippedFiles, rep.BytesReclaimed, rep.Errors)
	}
}

// ReapAll evaluates home (node-b) locally and every active enrolled remote site
// (node-a, ...) using authoritative placements and live target status.
func (r *SupersededReaper) ReapAll(ctx context.Context, dryRun bool) SupersededReapReport {
	minAge := clampSupersededMinAge(r.MinAge)
	rep := SupersededReapReport{
		Status:        "ok",
		DryRun:        dryRun,
		MinAgeSeconds: int64(minAge.Seconds()),
	}
	if r == nil || r.Placements == nil {
		rep.Status = "error"
		rep.Errors = append(rep.Errors, "placements store unavailable")
		return rep
	}
	placements, err := r.Placements.List(ctx)
	if err != nil {
		rep.Status = "error"
		rep.Errors = append(rep.Errors, fmt.Sprintf("list placements: %v", err))
		return rep
	}
	sites, err := r.Placements.Sites(ctx)
	if err != nil {
		rep.Status = "error"
		rep.Errors = append(rep.Errors, fmt.Sprintf("list sites: %v", err))
		return rep
	}
	siteMap := make(map[string]placement.Site, len(sites))
	for _, s := range sites {
		siteMap[s.ID] = s
	}

	placementByCID := make(map[string]placement.Placement, len(placements))
	placementsByVMID := make(map[string][]placement.Placement, len(placements))
	mcByCID := make(map[string]MoveComputer, len(placements))
	for _, p := range placements {
		placementByCID[p.ComputerID] = p
		if mc, ok := r.resolveMoveComputer(p.ComputerID); ok {
			mcByCID[p.ComputerID] = mc
			placementsByVMID[mc.VMID] = append(placementsByVMID[mc.VMID], p)
		}
	}

	targetCache := make(map[string]targetCheckResult)
	verifyTarget := func(p placement.Placement, mc MoveComputer) targetCheckResult {
		if res, ok := targetCache[p.ComputerID]; ok {
			return res
		}
		res := r.verifyTargetPlacement(ctx, p, mc, siteMap)
		targetCache[p.ComputerID] = res
		return res
	}

	// 1. Local host (home) scan across all vmIDs in StateDir and Jail dir.
	if r.HostController != nil {
		localVMIDs := r.discoverLocalVMIDs()
		for _, vmID := range localVMIDs {
			vmRep := r.reapLocalVM(vmID, minAge, dryRun, placementsByVMID, mcByCID, verifyTarget)
			if len(vmRep.Files) == 0 && (vmRep.JailAction == "" || vmRep.JailAction == "absent") && vmRep.SkipReason == "" {
				continue
			}
			rep.absorb(vmRep)
		}
	}

	// 2. Enrolled active remote sites: evaluate placed computers whose placement
	// lives on ANOTHER host (including home).
	for _, s := range sites {
		if s.ID == "" || s.ID == r.HomeID || s.State != placement.SiteActive {
			continue
		}
		if r.Endpoints == nil {
			rep.Errors = append(rep.Errors, fmt.Sprintf("site %s: no endpoint factory", s.ID))
			continue
		}
		ep, err := r.Endpoints(ctx, s.ID)
		if err != nil {
			rep.Errors = append(rep.Errors, fmt.Sprintf("site %s endpoint: %v", s.ID, err))
			continue
		}
		reaperEp, ok := ep.(supersededReapEndpoint)
		if !ok {
			rep.Errors = append(rep.Errors, fmt.Sprintf("site %s endpoint does not support reap_superseded", s.ID))
			continue
		}
		for _, p := range placements {
			if p.SiteID == "" || p.SiteID == s.ID {
				continue
			}
			if p.State != placement.StatePlaced || p.Stuck != "" || p.TargetSiteID != "" {
				continue
			}
			mc, ok := mcByCID[p.ComputerID]
			if !ok {
				continue
			}
			if len(placementsByVMID[mc.VMID]) > 1 {
				continue
			}
			tc := verifyTarget(p, mc)
			if !tc.verified {
				continue
			}
			vmRep, err := reaperEp.ReapSuperseded(ctx, mc, SiteReapSupersededRequest{
				VMID:             mc.VMID,
				PlacementSite:    p.SiteID,
				PlacementEpoch:   p.Epoch,
				TargetImageEpoch: tc.imageEpoch,
				TargetVerified:   true,
				DryRun:           dryRun,
				MinAgeSeconds:    int64(minAge.Seconds()),
			})
			if err != nil {
				rep.Errors = append(rep.Errors, fmt.Sprintf("site %s vm %s: %v", s.ID, mc.VMID, err))
				continue
			}
			if len(vmRep.Files) == 0 && (vmRep.JailAction == "" || vmRep.JailAction == "absent") && vmRep.SkipReason == "" {
				continue
			}
			rep.absorb(vmRep)
		}
	}
	return rep
}

func (rep *SupersededReapReport) absorb(vmRep SupersededVMReport) {
	rep.EvaluatedVMs++
	rep.EvaluatedFiles += len(vmRep.Files)
	rep.ReapedFiles += vmRep.ReapedCount
	rep.WouldReapFiles += vmRep.WouldReapCount
	rep.SkippedFiles += vmRep.SkippedCount
	if vmRep.JailAction == "removed" {
		rep.JailsRemoved++
	} else if vmRep.JailAction == "would_remove" {
		rep.WouldRemoveJails++
	}
	rep.BytesReclaimed += vmRep.BytesReclaimed
	rep.VMs = append(rep.VMs, vmRep)
}

func (r *SupersededReaper) discoverLocalVMIDs() []string {
	seen := map[string]struct{}{}
	addFromDir := func(root string) {
		if root == "" {
			return
		}
		entries, err := os.ReadDir(root)
		if err != nil {
			return
		}
		for _, e := range entries {
			name := e.Name()
			if !e.IsDir() || strings.HasPrefix(name, ".") || ValidVMID(name) != nil {
				continue
			}
			seen[name] = struct{}{}
		}
	}
	r.HostController.mu.Lock()
	stateDir := strings.TrimSpace(r.HostController.cfg.StateDir)
	r.HostController.mu.Unlock()
	addFromDir(stateDir)
	base, execName := r.HostController.jailConfig()
	if base != "" && execName != "" {
		addFromDir(filepath.Join(base, execName))
	}
	out := make([]string, 0, len(seen))
	for id := range seen {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

func (r *SupersededReaper) resolveMoveComputer(cid string) (MoveComputer, bool) {
	if r.Ownerships == nil {
		return MoveComputer{}, false
	}
	own := r.Ownerships.GetOwnershipByComputerID(cid)
	if own == nil || own.VMID == "" {
		return MoveComputer{}, false
	}
	cpu, mem := machineShapeForOwnership(own)
	return MoveComputer{
		ComputerID:        cid,
		VMID:              own.VMID,
		OwnerID:           own.UserID,
		DesktopID:         own.DesktopID,
		ComputerKind:      computerKindForOwnership(own),
		MachineCPUCount:   cpu,
		MachineMemSizeMib: mem,
	}, true
}

func (r *SupersededReaper) reapLocalVM(
	vmID string,
	minAge time.Duration,
	dryRun bool,
	placementsByVMID map[string][]placement.Placement,
	mcByCID map[string]MoveComputer,
	verifyTarget func(placement.Placement, MoveComputer) targetCheckResult,
) SupersededVMReport {
	dir := filepath.Join(r.HostController.images.root, vmID)
	cands, hasSup, _, _ := scanVMSupersededCandidates(dir)
	jailDir, hasJailCfg := r.HostController.vmJailDir(vmID)
	jailPresent := false
	if hasJailCfg {
		if _, err := os.Lstat(jailDir); err == nil {
			jailPresent = true
		}
	}
	if !hasSup && !jailPresent {
		return SupersededVMReport{}
	}

	ps := placementsByVMID[vmID]
	if len(ps) == 0 {
		if r.Ownerships != nil {
			if own := r.Ownerships.GetOwnershipByVMID(vmID); own != nil {
				return r.HostController.ReapSupersededVM(SupersededReapVMInput{
					VMID:       vmID,
					ComputerID: own.ComputerID,
					DryRun:     dryRun,
					MinAge:     minAge,
				})
			}
		}
		return r.HostController.ReapSupersededVM(SupersededReapVMInput{
			VMID:   vmID,
			DryRun: dryRun,
			MinAge: minAge,
		})
	}
	if len(ps) > 1 {
		rep := r.HostController.ReapSupersededVM(SupersededReapVMInput{
			VMID:   vmID,
			DryRun: dryRun,
			MinAge: minAge,
		})
		if rep.SkipReason == "" || rep.SkipReason == "computer_identity_unknown" {
			rep.SkipReason = "ambiguous_computer_vm_mapping"
		}
		_ = cands
		return rep
	}

	p := ps[0]
	if r.HomeID != "" && p.SiteID == r.HomeID {
		return SupersededVMReport{}
	}
	mc := mcByCID[p.ComputerID]
	tc := verifyTarget(p, mc)
	return r.HostController.ReapSupersededVM(SupersededReapVMInput{
		VMID:             vmID,
		ComputerID:       p.ComputerID,
		PlacementSite:    p.SiteID,
		PlacementEpoch:   p.Epoch,
		TargetImageEpoch: tc.imageEpoch,
		PlacementState:   p.State,
		PlacementStuck:   p.Stuck,
		TargetVerified:   tc.verified,
		DryRun:           dryRun,
		MinAge:           minAge,
	})
}

type targetCheckResult struct {
	verified   bool
	imageEpoch int64
	reason     string
}

func (r *SupersededReaper) verifyTargetPlacement(
	ctx context.Context,
	p placement.Placement,
	mc MoveComputer,
	sites map[string]placement.Site,
) targetCheckResult {
	if p.State != placement.StatePlaced {
		return targetCheckResult{reason: "placement_not_placed"}
	}
	if p.SiteID == "" {
		return targetCheckResult{reason: "placement_site_missing"}
	}
	if p.Stuck != "" {
		return targetCheckResult{reason: "placement_stuck"}
	}
	if p.TargetSiteID != "" {
		return targetCheckResult{reason: "move_target_pending"}
	}
	if r.Mover != nil && r.Mover.InFlight(p.ComputerID) {
		return targetCheckResult{reason: "move_in_flight"}
	}
	site, ok := sites[p.SiteID]
	if !ok || site.State != placement.SiteActive {
		return targetCheckResult{reason: "target_site_inactive"}
	}
	if r.Receipts != nil {
		rc, found, err := r.Receipts.Load(p.ComputerID)
		if err != nil {
			return targetCheckResult{reason: "move_receipt_unreadable"}
		}
		if found && (rc.Outcome == "in_progress" || rc.Outcome == "stuck") &&
			(rc.EpochMoving >= p.Epoch || rc.EpochFinal >= p.Epoch || rc.EpochBefore >= p.Epoch) {
			return targetCheckResult{reason: "move_receipt_incomplete_or_stuck"}
		}
	}
	if r.Endpoints == nil {
		return targetCheckResult{reason: "target_endpoint_factory_missing"}
	}
	ep, err := r.Endpoints(ctx, p.SiteID)
	if err != nil {
		return targetCheckResult{reason: "target_endpoint_unavailable"}
	}
	st, err := ep.Status(ctx, mc, p.Epoch)
	if err != nil {
		return targetCheckResult{reason: "target_status_unreachable"}
	}
	if st.Unknown {
		return targetCheckResult{reason: "target_status_unknown"}
	}
	if !st.Image.Present || st.Image.Superseded || st.Image.Moved != 0 || st.Image.AsideBeside != 0 {
		return targetCheckResult{reason: "target_image_not_live"}
	}
	if st.Image.Epoch > p.Epoch {
		return targetCheckResult{reason: "target_image_epoch_ahead"}
	}
	if st.Running && !st.Healthy {
		return targetCheckResult{reason: "target_running_unhealthy"}
	}
	if st.Running && st.StartedAtMove > p.Epoch {
		return targetCheckResult{reason: "target_started_epoch_ahead"}
	}
	return targetCheckResult{verified: true, imageEpoch: st.Image.Epoch}
}

func (s *SiteController) reapSuperseded(w http.ResponseWriter, r *http.Request, in SiteInstruction, body []byte) {
	var req SiteReapSupersededRequest
	if !decodeBody(w, body, &req) {
		return
	}
	if err := ValidVMID(req.VMID); err != nil {
		writeVMCTLJSON(w, http.StatusBadRequest, vmctlErrorResponse{Error: err.Error()})
		return
	}
	if err := checkVMID(in.ComputerID, req.VMID); err != nil {
		writeVMCTLJSON(w, http.StatusForbidden, vmctlErrorResponse{Error: err.Error(), Code: sc.CodePrincipalVMMismatch})
		return
	}
	if req.PlacementEpoch != in.PlacementEpoch || req.PlacementEpoch < 1 {
		writeVMCTLJSON(w, http.StatusBadRequest, vmctlErrorResponse{Error: "placement_epoch mismatch with signed instruction"})
		return
	}
	if req.PlacementSite == "" || req.PlacementSite == s.cfg.SiteID {
		writeVMCTLJSON(w, http.StatusConflict, vmctlErrorResponse{Error: fmt.Sprintf("refusing reap: placement_site %q is empty or matches this site %q", req.PlacementSite, s.cfg.SiteID)})
		return
	}
	var minAge time.Duration
	if req.MinAgeSeconds > 0 {
		minAge = time.Duration(req.MinAgeSeconds) * time.Second
	}
	rep := s.hc.ReapSupersededVM(SupersededReapVMInput{
		VMID:             req.VMID,
		ComputerID:       in.ComputerID,
		PlacementSite:    req.PlacementSite,
		PlacementEpoch:   req.PlacementEpoch,
		TargetImageEpoch: req.TargetImageEpoch,
		PlacementState:   placement.StatePlaced,
		TargetVerified:   req.TargetVerified,
		DryRun:           req.DryRun,
		MinAge:           minAge,
	})
	switch rep.SkipReason {
	case "computer_vm_mismatch":
		writeVMCTLJSON(w, http.StatusConflict, vmctlErrorResponse{Error: rep.SkipReason, Code: sc.CodePrincipalVMMismatch})
		return
	case "principal_vm_mismatch":
		writeVMCTLJSON(w, http.StatusForbidden, vmctlErrorResponse{Error: rep.SkipReason, Code: sc.CodePrincipalVMMismatch})
		return
	case "wrong_kind":
		writeVMCTLJSON(w, http.StatusForbidden, vmctlErrorResponse{Error: rep.SkipReason, Code: sc.CodeWrongKind})
		return
	case "stale_instruct":
		writeVMCTLJSON(w, http.StatusConflict, vmctlErrorResponse{Error: errStaleInstruct.Error()})
		return
	}
	writeVMCTLJSON(w, http.StatusOK, rep)
}

// ReapSuperseded calls POST /internal/site/reap-superseded on a remote site.
func (c *SiteClient) ReapSuperseded(ctx context.Context, mc MoveComputer, req SiteReapSupersededRequest) (SupersededVMReport, error) {
	if req.VMID == "" {
		req.VMID = mc.VMID
	}
	var out SupersededVMReport
	err := c.json(ctx, "reap_superseded", http.MethodPost, "/internal/site/reap-superseded", nil, mc, req.PlacementEpoch, req, &out)
	return out, err
}

// ReapSuperseded evaluates home's HostController directly.
func (e *LocalEndpoint) ReapSuperseded(_ context.Context, mc MoveComputer, req SiteReapSupersededRequest) (SupersededVMReport, error) {
	if e == nil || e.hc == nil {
		return SupersededVMReport{}, fmt.Errorf("local endpoint has no host controller")
	}
	vmID := req.VMID
	if vmID == "" {
		vmID = mc.VMID
	}
	var minAge time.Duration
	if req.MinAgeSeconds > 0 {
		minAge = time.Duration(req.MinAgeSeconds) * time.Second
	}
	return e.hc.ReapSupersededVM(SupersededReapVMInput{
		VMID:             vmID,
		ComputerID:       mc.ComputerID,
		PlacementSite:    req.PlacementSite,
		PlacementEpoch:   req.PlacementEpoch,
		TargetImageEpoch: req.TargetImageEpoch,
		PlacementState:   placement.StatePlaced,
		TargetVerified:   req.TargetVerified,
		DryRun:           req.DryRun,
		MinAge:           minAge,
	}), nil
}

// HandleReapSuperseded exposes internal-only read-only dry-run inspection (GET)
// and on-demand sweep (POST; supports ?dry_run=1 or JSON {"dry_run":true}).
func (h *Handler) HandleReapSuperseded(w http.ResponseWriter, r *http.Request) {
	if !isInternalCaller(r) {
		writeVMCTLJSON(w, http.StatusForbidden, vmctlErrorResponse{Error: "superseded reap is internal-only"})
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		writeVMCTLJSON(w, http.StatusMethodNotAllowed, vmctlErrorResponse{Error: "method not allowed"})
		return
	}
	reaper := h.supersededReaper()
	if reaper == nil {
		writeVMCTLJSON(w, http.StatusServiceUnavailable, vmctlErrorResponse{Error: "superseded reaper not configured"})
		return
	}
	dryRun := r.Method == http.MethodGet
	if !dryRun {
		q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("dry_run")))
		if q == "1" || q == "true" {
			dryRun = true
		} else if q != "" && q != "0" && q != "false" {
			writeVMCTLJSON(w, http.StatusBadRequest, vmctlErrorResponse{Error: "invalid dry_run query parameter"})
			return
		} else if r.Body != nil {
			var body struct {
				DryRun bool `json:"dry_run"`
			}
			dec := json.NewDecoder(io.LimitReader(r.Body, 4096))
			dec.DisallowUnknownFields()
			if err := dec.Decode(&body); err != nil && !errors.Is(err, io.EOF) {
				writeVMCTLJSON(w, http.StatusBadRequest, vmctlErrorResponse{Error: fmt.Sprintf("invalid request body: %v", err)})
				return
			}
			if body.DryRun {
				dryRun = true
			}
		}
	}
	rep := reaper.ReapAll(r.Context(), dryRun)
	status := http.StatusOK
	if rep.Status != "ok" {
		status = http.StatusInternalServerError
	}
	writeVMCTLJSON(w, status, rep)
}
