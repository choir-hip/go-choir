package vmctl

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/yusefmosiah/go-choir/internal/hostauth"
)

// Deploy refresh retry (CLAUDE.md "Restarts End Work (Crash) Or Resume It
// (Planned Update)": deploys leave busy computers "to their next idle
// moment"; docs/problems/always-busy-computer-never-updates-2026-10-15.md).
// Until this, a deferred computer waited for the next deploy. Every deferral
// is recorded here, and a vmctl sweep asks again until the computer takes the
// update. Bounds:
//   - a refreshed computer is forgotten: one refresh per deferral, so a
//     layered computer (which keeps serving its release commit) is never
//     refreshed again for the same target;
//   - a failed refresh is forgotten too (logged): retrying a refresh that
//     fails would be a kill loop; the next deploy records it again;
//   - held, divergent or vanished computers are forgotten, as the deploy
//     skips them; a computer stopped by idle, logout or an owner act boots the
//     current image when it next starts. A protected always-on computer
//     stopped by a failure or a vmctl restart is a rescue: it stays pending
//     while a live guest keeps it from booting, and the sweep boots it once
//     the wedge detector has ended that guest (deployRescue). The boot is one
//     per deploy target (GrantDeployRetry), so the sweep cannot loop it.

// DeployRefreshRetryInterval is how often the sweep asks deferred computers
// again. A guest refusal is cheap (a run count and two indexed lists), and a
// self-development apply that deferred a platform computer usually settles
// within minutes.
const DeployRefreshRetryInterval = time.Minute

// deployRefreshInFlightReason defers a second deploy refresh of a computer
// whose refresh is running; it is not recorded (the running one settles it).
const deployRefreshInFlightReason = "a deploy refresh of this computer is already in flight"

// deployRefreshAsksAgain ends the reason of a deferral the sweep retries. An
// operator's restart is not one of those.
const deployRefreshAsksAgain = "; the retry sweep asks again"

// deployRefreshPendingEntry is one deferred computer.
type deployRefreshPendingEntry struct {
	UserID          string    `json:"user_id"`
	DesktopID       string    `json:"desktop_id"`
	VMID            string    `json:"vm_id,omitempty"`
	ComputerID      string    `json:"computer_id,omitempty"`
	Target          string    `json:"target"`
	FirstDeferredAt time.Time `json:"first_deferred_at"`
	LastAttemptAt   time.Time `json:"last_attempt_at"`
	Attempts        int       `json:"attempts"`
	LastReason      string    `json:"last_reason,omitempty"`
	BusyAllowed     bool      `json:"busy_allowed,omitempty"`
	// Kind is "woke_behind" for a computer resumed from a snapshot onto a guest
	// release (D2 S4: resume, then update); empty for a deploy's deferral.
	// Release is the release it resumed onto. A deploy's refresh of the same
	// computer clears both (settle).
	Kind    string `json:"kind,omitempty"`
	Release string `json:"release,omitempty"`
	// GuestHoldsNewWork: the guest's last refusal said it holds new
	// engineering for this refresh, so it drains within a round; the sweep
	// asks it every minute instead of backing off, and the drained gap is
	// seen at once (docs/problems/self-opened-rounds-starve-the-deploy-refresh-2026-11-03.md).
	// The guest bounds each episode of the hold (a held round starts after
	// 20 minutes); an old guest omits the field and keeps the backoff.
	GuestHoldsNewWork bool `json:"guest_holds_new_work,omitempty"`
}

// A computer still deferred after deployRefreshRetryBackoffAfter attempts
// (about half an hour at the one-minute sweep) is refusing for a reason that
// does not clear by itself, such as a held rollback awaiting an owner act. It
// is asked with a gap that doubles from two minutes up to
// deployRefreshRetryMaxGap, so the act that clears the refusal still leads
// to an update. An entry lives deployRefreshPendingLifetime from its first
// deferral of its target: past it the sweep forgets it, logged, and the
// next deploy records the computer again if it still defers. Without the
// lifetime an entry that never cleared (a route that never joins, a user
// never idle, a refusal no act clears) was asked for ever
// (docs/problems/selfdev-waits-untyped-and-invisible-2026-11-04.md).
const (
	deployRefreshRetryBackoffAfter = 30
	deployRefreshRetryMaxGap       = time.Hour
	deployRefreshPendingLifetime   = 24 * time.Hour
)

// deployRefreshRetryDue reports whether the sweep asks entry again at now.
func deployRefreshRetryDue(e deployRefreshPendingEntry, now time.Time) bool {
	if e.Attempts < deployRefreshRetryBackoffAfter || e.LastAttemptAt.IsZero() || e.GuestHoldsNewWork {
		return true
	}
	gap := deployRefreshRetryMaxGap
	if shift := e.Attempts - deployRefreshRetryBackoffAfter; shift < 6 {
		gap = min(2*time.Minute<<shift, deployRefreshRetryMaxGap)
	}
	return now.Sub(e.LastAttemptAt) >= gap
}

// retargetTo aims the entry at a different target. A new target is new work,
// not a refusal that "does not clear by itself": the attempt count and
// FirstDeferredAt restart, so the backoff counts refusals of one target only
// (problem 27: an always-busy arm carried 37 attempts across releases and
// waited an hour for each new one). An empty or equal target changes nothing.
func (e *deployRefreshPendingEntry) retargetTo(target string, now time.Time) {
	if target == "" || e.Target == target {
		return
	}
	if e.Attempts > 0 {
		log.Printf("vmctl: deploy refresh of %s re-targeted %s -> %s; attempts reset (was %d since %s)",
			e.VMID, e.Target, target, e.Attempts, e.FirstDeferredAt.Format(time.RFC3339))
	}
	e.Target = target
	e.Attempts = 0
	e.FirstDeferredAt = now
}

// deployRefreshKindWokeBehind marks the "resume, then update" entry. Only this
// kind waits for the user-idle gate.
const deployRefreshKindWokeBehind = "woke_behind"

// DefaultBehindRefreshIdle is how long a user must have been away before the
// sweep updates a computer that woke behind (VMCTL_BEHIND_REFRESH_IDLE).
const DefaultBehindRefreshIdle = 2 * time.Minute

// SetBehindRefresh configures the D2 "resume, then update" path: the user-idle
// gate (idle) and the clock (now; nil is time.Now), and registers the resume
// enroller on the registry. Called once from cmd/vmctl.
func (h *Handler) SetBehindRefresh(idle time.Duration, now func() time.Time) {
	if idle <= 0 {
		idle = DefaultBehindRefreshIdle
	}
	if now == nil {
		now = time.Now
	}
	h.behindMu.Lock()
	h.behindRefreshIdle, h.behindNow = idle, now
	h.behindMu.Unlock()
	h.registry.SetResumeEnroller(h.enrollResumed)
}

func (h *Handler) behindGate() (time.Duration, func() time.Time) {
	h.behindMu.Lock()
	defer h.behindMu.Unlock()
	idle, now := h.behindRefreshIdle, h.behindNow
	if idle <= 0 {
		idle = DefaultBehindRefreshIdle
	}
	if now == nil {
		now = time.Now
	}
	return idle, now
}

// enrollResumed adds a computer that resumed from a snapshot onto a guest
// release to the pending set. It does not depend on the validation-time
// "behind": a switch can repoint the current release between validation and
// the load, so the sweep resolves the current release itself. The target is
// only a placeholder (the pending loader drops an empty one). A computer that
// already has a deploy entry keeps it.
func (h *Handler) enrollResumed(own VMOwnership, release string) {
	if release == "" {
		return
	}
	_, commit := h.currentGuestRelease()
	target := commit
	if target == "" {
		target = release
	}
	_, now := h.behindGate()
	h.deployRefreshState().enroll(deployRefreshPendingEntry{
		UserID: own.UserID, DesktopID: normalizeDesktopID(own.DesktopID), VMID: own.VMID, ComputerID: own.ComputerID,
		Target: target, FirstDeferredAt: now().UTC(), LastAttemptAt: now().UTC(),
		LastReason: "resumed on release " + release, Kind: deployRefreshKindWokeBehind, Release: release,
	})
}

// currentGuestRelease asks the manager for the current release and its commit.
func (h *Handler) currentGuestRelease() (id, commit string) {
	reader, ok := h.registry.VMManagerHandle().(guestReleaseReader)
	if !ok || reader == nil {
		return "", ""
	}
	return reader.CurrentGuestReleaseInfo()
}

// instanceGuestRelease is the release the computer's live VM was launched
// from, "" when it is not running or launched legacy.
func (h *Handler) instanceGuestRelease(vmID string) string {
	reader, ok := h.registry.VMManagerHandle().(guestReleaseReader)
	if !ok || reader == nil {
		return ""
	}
	_, byVM := reader.GuestReleaseHealth()
	return byVM[vmID].GuestRelease
}

// enroll adds a woke_behind entry unless the computer is already pending.
func (t *deployRefreshTracker) enroll(entry deployRefreshPendingEntry) {
	key := ownershipKey(entry.UserID, entry.DesktopID)
	t.mu.Lock()
	defer t.mu.Unlock()
	if known, ok := t.pending[key]; ok {
		if known.Kind == deployRefreshKindWokeBehind {
			known.Release = entry.Release
			known.VMID, known.ComputerID = entry.VMID, entry.ComputerID
			t.pending[key] = known
			t.saveLocked()
		}
		return
	}
	t.pending[key] = entry
	t.saveLocked()
}

// setTarget moves a known entry to a newer target.
func (t *deployRefreshTracker) setTarget(userID, desktopID, target string, now time.Time) {
	key := ownershipKey(userID, normalizeDesktopID(desktopID))
	t.mu.Lock()
	defer t.mu.Unlock()
	if entry, ok := t.pending[key]; ok && entry.Target != target {
		entry.retargetTo(target, now)
		t.pending[key] = entry
		t.saveLocked()
	}
}

type deployRefreshTracker struct {
	mu       sync.Mutex
	path     string
	pending  map[string]deployRefreshPendingEntry
	inFlight map[string]struct{}
	// failed is the target of each computer's last failed deploy refresh
	// (in memory): the ring walk never re-enrolls a computer onto a target
	// whose refresh failed (no kill loop).
	failed map[string]string
	// restartedAt is when each computer's last operator restart in place
	// reached the guest and ended (restarted or failed), in memory like failed.
	restartedAt map[string]time.Time
	// restarting holds the computers with an operator restart in progress.
	restarting map[string]struct{}
}

func newDeployRefreshTracker() *deployRefreshTracker {
	return &deployRefreshTracker{pending: map[string]deployRefreshPendingEntry{}, inFlight: map[string]struct{}{}, failed: map[string]string{}, restartedAt: map[string]time.Time{}}
}

// pendingAndFailed reports whether the computer has a pending entry, and the
// target of its last failed refresh.
func (t *deployRefreshTracker) pendingAndFailed(userID, desktopID string) (bool, string) {
	key := ownershipKey(userID, normalizeDesktopID(desktopID))
	t.mu.Lock()
	defer t.mu.Unlock()
	_, pending := t.pending[key]
	return pending, t.failed[key]
}

// deferredBusy reports whether the computer's pending entry was asked by the
// sweep or a deploy and the guest deferred it (attempts reset on a new
// target, so a freshly enrolled entry is not deferred).
func (t *deployRefreshTracker) deferredBusy(userID, desktopID string) bool {
	key := ownershipKey(userID, normalizeDesktopID(desktopID))
	t.mu.Lock()
	defer t.mu.Unlock()
	e, ok := t.pending[key]
	return ok && e.Attempts > 0
}

// beginRestartInPlace atomically checks the operator restart's bound for the
// computer and reserves it: one lock holds the check, the other restart in
// progress and the stamp, so two concurrent calls cannot both pass. A second
// call while the first is running, or within minGap of the last restart, gets
// a non-empty refusal (restart_rate_bound for both; the concurrent case is
// the same bound, the first restart not yet over). finish(true) keeps the
// stamp (the guest was restarted or the restart failed); finish(false) gives
// the reservation back (nothing was restarted). A clock that went back allows
// the call.
func (t *deployRefreshTracker) beginRestartInPlace(userID, desktopID string, now time.Time, minGap time.Duration) (finish func(charged bool), refusal string) {
	key := ownershipKey(userID, normalizeDesktopID(desktopID))
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.restartedAt == nil {
		t.restartedAt = map[string]time.Time{}
	}
	if t.restarting == nil {
		t.restarting = map[string]struct{}{}
	}
	if _, running := t.restarting[key]; running {
		return nil, ownerReasonRestartRate
	}
	prev, had := t.restartedAt[key]
	if had && now.Sub(prev) < minGap && !now.Before(prev) {
		return nil, ownerReasonRestartRate
	}
	t.restarting[key] = struct{}{}
	t.restartedAt[key] = now
	return func(charged bool) {
		t.mu.Lock()
		defer t.mu.Unlock()
		delete(t.restarting, key)
		if charged {
			return
		}
		if had {
			t.restartedAt[key] = prev
		} else {
			delete(t.restartedAt, key)
		}
	}, ""
}

func (h *Handler) deployRefreshState() *deployRefreshTracker {
	h.deployRefreshMu.Lock()
	defer h.deployRefreshMu.Unlock()
	if h.deployRefreshTracker == nil {
		h.deployRefreshTracker = newDeployRefreshTracker()
	}
	return h.deployRefreshTracker
}

// SetDeployRefreshPendingPath makes the pending set durable at path and loads
// what an earlier vmctl left there. A missing file is an empty set.
func (h *Handler) SetDeployRefreshPendingPath(path string) error {
	t := h.deployRefreshState()
	t.mu.Lock()
	defer t.mu.Unlock()
	t.path = strings.TrimSpace(path)
	if t.path == "" {
		return nil
	}
	raw, err := os.ReadFile(t.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("deploy refresh pending: read %s: %w", t.path, err)
	}
	var entries []deployRefreshPendingEntry
	if err := json.Unmarshal(raw, &entries); err != nil {
		return fmt.Errorf("deploy refresh pending: decode %s: %w", t.path, err)
	}
	for _, entry := range entries {
		if entry.UserID == "" || entry.Target == "" {
			continue
		}
		entry.DesktopID = normalizeDesktopID(entry.DesktopID)
		t.pending[ownershipKey(entry.UserID, entry.DesktopID)] = entry
	}
	return nil
}

// deployRefreshInFlightFor reports whether a deploy refresh of the computer is
// running now.
func (h *Handler) deployRefreshInFlightFor(userID, desktopID string) bool {
	t := h.deployRefreshState()
	key := ownershipKey(userID, normalizeDesktopID(desktopID))
	t.mu.Lock()
	defer t.mu.Unlock()
	_, busy := t.inFlight[key]
	return busy
}

// begin takes the computer's in-flight slot; ok is false while another deploy
// refresh of it runs.
func (t *deployRefreshTracker) begin(userID, desktopID string) (release func(), ok bool) {
	key := ownershipKey(userID, normalizeDesktopID(desktopID))
	t.mu.Lock()
	defer t.mu.Unlock()
	if _, busy := t.inFlight[key]; busy {
		return func() {}, false
	}
	t.inFlight[key] = struct{}{}
	return func() {
		t.mu.Lock()
		delete(t.inFlight, key)
		t.mu.Unlock()
	}, true
}

// settle records a deploy refresh's outcome: deferred keeps (or adds) the
// computer, anything else forgets it.
func (t *deployRefreshTracker) settle(req deployRefreshRequest, resp deployRefreshResponse, now time.Time, keepKind bool) {
	key := ownershipKey(req.UserID, normalizeDesktopID(req.DesktopID))
	t.mu.Lock()
	defer t.mu.Unlock()
	entry, known := t.pending[key]
	switch resp.Outcome {
	case deployRefreshFailed:
		t.failed[key] = req.Target
	case deployRefreshRefreshed:
		delete(t.failed, key)
	}
	if resp.Outcome != deployRefreshDeferred {
		if known {
			delete(t.pending, key)
			t.saveLocked()
		}
		return
	}
	if !known {
		entry = deployRefreshPendingEntry{UserID: req.UserID, DesktopID: normalizeDesktopID(req.DesktopID), FirstDeferredAt: now}
	}
	// A deploy's refresh of a computer that woke behind replaces the entry:
	// its kind (and so the user-idle gate) goes; only the retry sweep keeps it.
	if !keepKind {
		entry.Kind, entry.Release = "", ""
	}
	entry.retargetTo(req.Target, now)
	entry.Target = req.Target
	entry.VMID, entry.ComputerID = resp.VMID, resp.ComputerID
	entry.LastAttemptAt, entry.LastReason, entry.BusyAllowed = now, resp.Reason, resp.BusyAllowed
	entry.GuestHoldsNewWork = resp.GuestHoldsNewWork
	entry.Attempts++
	if entry.Attempts == deployRefreshRetryBackoffAfter {
		log.Printf("vmctl: deploy refresh of %s to %s still deferred after %d attempts since %s: %q; asking with a growing gap up to %s",
			entry.VMID, entry.Target, entry.Attempts, entry.FirstDeferredAt.Format(time.RFC3339), entry.LastReason, deployRefreshRetryMaxGap)
	}
	t.pending[key] = entry
	t.saveLocked()
}

func (t *deployRefreshTracker) forget(userID, desktopID string) {
	key := ownershipKey(userID, normalizeDesktopID(desktopID))
	t.mu.Lock()
	defer t.mu.Unlock()
	if _, known := t.pending[key]; known {
		delete(t.pending, key)
		t.saveLocked()
	}
}

func (t *deployRefreshTracker) list() []deployRefreshPendingEntry {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]deployRefreshPendingEntry, 0, len(t.pending))
	for _, entry := range t.pending {
		out = append(out, entry)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].FirstDeferredAt.Equal(out[j].FirstDeferredAt) {
			return out[i].FirstDeferredAt.Before(out[j].FirstDeferredAt)
		}
		return ownershipKey(out[i].UserID, out[i].DesktopID) < ownershipKey(out[j].UserID, out[j].DesktopID)
	})
	return out
}

// saveLocked writes the pending set atomically. A write failure is logged:
// the in-memory set still drives the sweep, and the next deploy re-records
// every deferral.
func (t *deployRefreshTracker) saveLocked() {
	if t.path == "" {
		return
	}
	entries := make([]deployRefreshPendingEntry, 0, len(t.pending))
	for _, entry := range t.pending {
		entries = append(entries, entry)
	}
	raw, err := json.MarshalIndent(entries, "", "  ")
	if err == nil {
		err = writeFileDurably(t.path, raw)
	}
	if err != nil {
		log.Printf("vmctl: deploy refresh pending: save %s: %v", t.path, err)
	}
}

func writeFileDurably(path string, raw []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(raw); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	if dir, err := os.Open(filepath.Dir(path)); err == nil {
		_ = dir.Sync()
		_ = dir.Close()
	}
	return nil
}

func (h *Handler) pendingDeployRefreshes() []deployRefreshPendingEntry {
	return h.deployRefreshState().list()
}

// trackedDeployRefresh runs one deploy refresh and records its outcome in the
// pending set. An "already in flight" deferral is not recorded: the refresh
// in flight settles the computer.
func (h *Handler) trackedDeployRefresh(ctx context.Context, req deployRefreshRequest, caller string) (deployRefreshResponse, int) {
	resp, status := h.deployRefresh(ctx, req)
	log.Printf("vmctl: deploy refresh caller=%s user=%s desktop=%s vm=%s target=%s outcome=%s planned_restart=%v busy_allowed=%v reason=%q",
		caller, req.UserID, req.DesktopID, resp.VMID, req.Target, resp.Outcome, resp.PlannedRestart, resp.BusyAllowed, resp.Reason)
	if resp.Outcome == deployRefreshDeferred && resp.Reason == deployRefreshInFlightReason {
		return resp, status
	}
	// An operator's restart happens now or not at all: a deferred one is never
	// queued, because the sweep could only make an ordinary refresh of it, at a
	// time nobody chose. The operator is told and asks again. An entry a deploy
	// left for the computer stays as it was.
	if resp.Outcome == deployRefreshDeferred && req.RestartInPlace {
		if why, found := strings.CutSuffix(resp.Reason, deployRefreshAsksAgain); found {
			resp.Reason = why + "; nothing was restarted, ask again"
		}
		return resp, status
	}
	if resp.Outcome == deployRefreshFailed {
		log.Printf("vmctl: deploy refresh of %s failed; not retried until the next deploy: %s", resp.VMID, resp.Reason)
	}
	h.deployRefreshState().settle(req, resp, time.Now().UTC(), caller == "retry-sweep")
	return resp, status
}

// SweepDeployRefreshPending asks every deferred computer again, one at a
// time.
func (h *Handler) SweepDeployRefreshPending(ctx context.Context) {
	// A planned host stop is hibernating computers: no refresh may mark a
	// guest (a marker would be captured) or boot a rescue (S5).
	if h.registry.hostStopping.Load() {
		return
	}
	for _, entry := range h.pendingDeployRefreshes() {
		if ctx.Err() != nil {
			return
		}
		// A vmctl the deploy is about to replace starts no refresh
		// (release_hold.go). Checked before each entry: one refresh takes
		// minutes, and the link can move while it runs.
		if h.standDownForReplacement() {
			return
		}
		own := h.registry.GetOwnershipForDesktop(entry.UserID, entry.DesktopID)
		if own == nil {
			log.Printf("vmctl: deploy refresh retry: user=%s desktop=%s has no computer; forgotten", entry.UserID, entry.DesktopID)
			h.deployRefreshState().forget(entry.UserID, entry.DesktopID)
			continue
		}
		if !deployRefreshRetryDue(entry, time.Now().UTC()) {
			continue
		}
		eligible := !own.IsHeld() && own.State == VMStateActive && own.DivergenceStatus != "divergent"
		// A protected computer stopped by a failure or a vmctl restart is a
		// rescue: it stays pending until the sweep boots it on the target.
		// A rescue has no lifetime: no later deploy is sure to come for it
		// (review r1, Devin F4).
		rescue := h.registry.deployRescueEligible(own)
		// The sweep's clock is the behind gate's (time.Now unless a test sets it).
		if _, clock := h.behindGate(); !rescue && !entry.FirstDeferredAt.IsZero() && clock().Sub(entry.FirstDeferredAt) > deployRefreshPendingLifetime {
			log.Printf("vmctl: deploy refresh retry: %s (user=%s desktop=%s) still pending for %s after %d attempts since %s (last: %q); forgotten past its lifetime %s, the next deploy records it again",
				entry.VMID, entry.UserID, entry.DesktopID, entry.Target, entry.Attempts, entry.FirstDeferredAt.Format(time.RFC3339), entry.LastReason, deployRefreshPendingLifetime)
			h.deployRefreshState().forget(entry.UserID, entry.DesktopID)
			continue
		}
		// A computer that woke behind: resolve the current release now (a
		// switch may have moved it since validation), forget one that is not
		// behind, and aim the refresh at the current release's commit.
		if entry.Kind == deployRefreshKindWokeBehind && eligible {
			// The release this computer launches now: a computer the ring walk
			// holds on an earlier release is not behind it (ring_walk.go).
			// A computer on another id with the same guest content is not
			// behind either.
			currentID, commit := h.guestReleaseFor(stableComputerID(own.UserID, own.DesktopID, own.ComputerID))
			if currentID != "" {
				if running := h.instanceGuestRelease(own.VMID); (running != "" && running == currentID) || h.runsLaunchContentUnderAnotherID(own) {
					log.Printf("vmctl: deploy refresh retry: %s runs the current release %s or its content; forgotten", own.VMID, currentID)
					h.deployRefreshState().forget(entry.UserID, entry.DesktopID)
					continue
				}
				if commit != "" && commit != entry.Target {
					entry.Target = commit
					h.deployRefreshState().setTarget(entry.UserID, entry.DesktopID, commit, time.Now().UTC())
				}
			}
		}
		if eligible {
			if served := h.servedCommit(ctx, *own); served != "" && served == entry.Target {
				log.Printf("vmctl: deploy refresh retry: %s already serves %s; forgotten", own.VMID, entry.Target)
				h.deployRefreshState().forget(entry.UserID, entry.DesktopID)
				continue
			} else if served != "" && h.ringGate(own, entry.Target) == "" && h.runsLaunchContentUnderAnotherID(own) {
				// It answers, its ring is open, and a refresh would boot the
				// guest it already runs. A guest that does not answer is not
				// excused: the restart may be what heals it.
				log.Printf("vmctl: deploy refresh retry: %s serves %s, whose guest content is the current release's; forgotten", own.VMID, served)
				h.deployRefreshState().forget(entry.UserID, entry.DesktopID)
				continue
			}
		}
		// The route is checked after the served commit: a computer that
		// took its update by another path is forgotten even while its
		// route refuses (it had been kept, and asked every minute).
		if eligible || rescue {
			if err := h.requireComputerVersionRoute(ctx, entry.UserID, entry.DesktopID); err != nil {
				log.Printf("vmctl: deploy refresh retry: user=%s desktop=%s route refused, kept: %v", entry.UserID, entry.DesktopID, err)
				continue
			}
		}
		// The user-idle gate holds only the "resume, then update" entry: a
		// person who has just woken their computer would otherwise get a cold
		// boot within a minute. A deploy's refresh is never held by it.
		if entry.Kind == deployRefreshKindWokeBehind && eligible {
			idle, now := h.behindGate()
			if !own.LastActiveAt.IsZero() && now().Sub(own.LastActiveAt) < idle {
				continue
			}
		}
		// Ineligible computers go through the same path, which answers
		// "skipped" without contacting the guest and forgets them.
		h.trackedDeployRefresh(ctx, deployRefreshRequest{UserID: entry.UserID, DesktopID: entry.DesktopID, Target: entry.Target}, "retry-sweep")
	}
}

// StartDeployRefreshRetry runs the sweep every interval until ctx ends.
func (h *Handler) StartDeployRefreshRetry(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = DeployRefreshRetryInterval
	}
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				// The ring walk first: it enrolls the computers of a ring it
				// opens, or a rollback's returns, and the sweep refreshes them.
				h.TickRingWalk(ctx)
				h.SweepDeployRefreshPending(ctx)
			}
		}
	}()
}

func (h *Handler) servedCommit(ctx context.Context, own VMOwnership) string {
	if h.guestServedCommit != nil {
		return h.guestServedCommit(ctx, own)
	}
	return httpGuestServedCommit(ctx, own)
}

// httpGuestServedCommit reads build.commit from the guest's /health (what CI
// compares after a refresh). Any failure answers "", which never matches a
// target.
func httpGuestServedCommit(ctx context.Context, own VMOwnership) string {
	base := strings.TrimRight(strings.TrimSpace(own.ComputerURL), "/")
	if base == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/health", nil)
	if err != nil {
		return ""
	}
	hostauth.MarkInternal(req)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return ""
	}
	var health struct {
		Build struct {
			Commit string `json:"commit"`
		} `json:"build"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&health); err != nil {
		return ""
	}
	return strings.TrimSpace(health.Build.Commit)
}
