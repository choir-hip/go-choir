package vmctl

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"
)

// The hold for a planned switch of home (station B5 of
// docs/design/home-switch-remaining-path-2026-12-07.md, W1 of
// docs/design/planned-home-switch-2026-12-06.md).
//
// A switch stops every computer for a planned restart and leaves it down
// until home says so, and the switch program reads "complete" as "nothing
// runs and nothing can start". So the hold is not a check made before an
// act: it is a gate that every start passes THROUGH.
//
//   - A start (the registry's spawn, a first boot, the platform computer's first
//     boot, a mover act that starts a computer) calls BeginStart. BeginStart
//     checks the hold and counts the start as in flight in ONE critical section,
//     and the start calls the returned end when it is over.
//   - Set writes the hold in the SAME critical section, so every start is wholly
//     before it (counted, visible, and waited for) or wholly after it (refused).
//     Set then waits, bounded, for every counted start to end: only after that
//     does a status read of a computer mean what it says.
//
// The state is kept in memory and in the file: the file is the durable record
// (read once, when the hold is made, so a restart of vmctl is still held), the
// memory is what a start reads, so no start does I/O under the registry's lock.
// One vmctl process owns the file.
//
// What the hold is not: a setting that turns a feature off. It is set by an
// operator's act (Mover.StopAllForSwitch, or a home's first start on a host that
// was a site) and lifted by an operator's act (Release); a vmctl with no hold
// file behaves exactly as it did. The hold is in the records directory, so it
// travels with the state to the host that becomes home.

// ErrSwitchHold is why a start was refused: home is held for a planned switch.
var ErrSwitchHold = errors.New("home is held for a planned switch: no computer is started until the hold is released")

// ErrStopInProgress refuses a release while the switch's stop runs, and a second
// stop while one runs.
var ErrStopInProgress = errors.New("the switch's stop is in progress")

// switchDrainBound bounds how long Set waits for starts already in flight.
var switchDrainBound = 5 * time.Minute

// SwitchHoldRecord is the file's content.
type SwitchHoldRecord struct {
	Reason string    `json:"reason"`
	Since  time.Time `json:"since"`
}

// SwitchHold is the durable hold and the gate. A nil *SwitchHold is no hold at
// all (a registry or a mover that was never given one, as in a unit test): every
// method that asks is "not held", and BeginStart admits.
type SwitchHold struct {
	path string

	mu       sync.Mutex
	rec      *SwitchHoldRecord // held, with this record
	readErr  error             // the file could not be read: held, unreadable
	inflight int               // starts between BeginStart and their end
	stopping bool              // the switch's stop runs (BeginStop)
}

// NewSwitchHold returns the hold kept in the file at path, as the file stands
// now. A file that cannot be read or parsed is a hold that holds.
func NewSwitchHold(path string) *SwitchHold {
	h := &SwitchHold{path: strings.TrimSpace(path)}
	h.mu.Lock()
	h.rec, h.readErr = h.readFileLocked()
	h.mu.Unlock()
	return h
}

// readFileLocked is the file's record, or nil when there is none. An error is
// never "no hold".
func (h *SwitchHold) readFileLocked() (*SwitchHoldRecord, error) {
	if h.path == "" {
		return nil, nil
	}
	raw, err := os.ReadFile(h.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("the switch hold %s cannot be read: %w", h.path, err)
	}
	var rec SwitchHoldRecord
	if err := json.Unmarshal(raw, &rec); err != nil {
		return nil, fmt.Errorf("the switch hold %s cannot be parsed: %w", h.path, err)
	}
	if strings.TrimSpace(rec.Reason) == "" {
		return nil, fmt.Errorf("the switch hold %s names no reason", h.path)
	}
	return &rec, nil
}

// Get is the hold as it stands: the record when held, nil when not. A hold that
// cannot be read comes back as an error; the caller treats it as held.
func (h *SwitchHold) Get() (*SwitchHoldRecord, error) {
	if h == nil {
		return nil, nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.readErr != nil {
		return nil, h.readErr
	}
	if h.rec == nil {
		return nil, nil
	}
	r := *h.rec
	return &r, nil
}

func (h *SwitchHold) checkLocked() error {
	if h.readErr != nil {
		return fmt.Errorf("%w (%v)", ErrSwitchHold, h.readErr)
	}
	if h.rec != nil {
		return fmt.Errorf("%w (since %s: %s)", ErrSwitchHold, h.rec.Since.UTC().Format(time.RFC3339), h.rec.Reason)
	}
	return nil
}

// Check is nil when home is not held, and an error wrapping ErrSwitchHold when it
// is, or when the hold cannot be read. It is advisory: a start that acts on it
// must pass BeginStart, which is the check made inside the gate.
func (h *SwitchHold) Check() error {
	if h == nil {
		return nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.checkLocked()
}

// BeginStart is the gate of a start. Under one lock it refuses if home is held
// and otherwise counts the start as in flight. The caller calls end when the
// start is over, whatever came of it. A nil hold admits and counts nothing.
func (h *SwitchHold) BeginStart() (end func(), err error) {
	if h == nil {
		return func() {}, nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := h.checkLocked(); err != nil {
		return nil, err
	}
	h.inflight++
	var once sync.Once
	return func() {
		once.Do(func() {
			h.mu.Lock()
			h.inflight--
			h.mu.Unlock()
		})
	}, nil
}

// InFlight is how many starts are between BeginStart and their end.
func (h *SwitchHold) InFlight() int {
	if h == nil {
		return 0
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.inflight
}

// Set holds home. The record is written, read back and made visible to every
// start under one lock; Set then waits for the starts counted before it. It
// returns an error if they do not end within the bound or ctx ends: the hold
// stays set (nothing new can start) and the caller does not call home quiescent.
// A hold that is already there is kept as it is (its reason and time); a record
// that cannot be read is replaced by a good one.
func (h *SwitchHold) Set(ctx context.Context, reason string, now time.Time) (already bool, err error) {
	if h == nil || h.path == "" {
		return false, errors.New("there is no place to keep the switch hold: home would not stay held across a restart")
	}
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return false, errors.New("a switch hold names its reason")
	}
	h.mu.Lock()
	if h.readErr == nil && h.rec != nil {
		already = true
	} else {
		rec := SwitchHoldRecord{Reason: reason, Since: now.UTC()}
		if err := writeJSONAtomic(h.path, rec); err != nil {
			h.mu.Unlock()
			return false, fmt.Errorf("the switch hold cannot be written: %w", err)
		}
		back, rerr := h.readFileLocked()
		if rerr != nil || back == nil || back.Reason != reason {
			h.mu.Unlock()
			return false, fmt.Errorf("the switch hold was written but does not read back (%v)", rerr)
		}
		h.rec, h.readErr = back, nil
	}
	h.mu.Unlock()
	return already, h.drain(ctx)
}

// drain waits, bounded, for every start in flight to end.
func (h *SwitchHold) drain(ctx context.Context) error {
	deadline := time.NewTimer(switchDrainBound)
	defer deadline.Stop()
	tick := time.NewTicker(25 * time.Millisecond)
	defer tick.Stop()
	for {
		if h.InFlight() == 0 {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("%d start(s) in flight did not end before the request ended: %w", h.InFlight(), ctx.Err())
		case <-deadline.C:
			return fmt.Errorf("%d start(s) in flight did not end within %s", h.InFlight(), switchDrainBound)
		case <-tick.C:
		}
	}
}

// BeginStop marks the switch's stop as running: a second stop and a release are
// refused until end is called.
func (h *SwitchHold) BeginStop() (end func(), err error) {
	if h == nil {
		return func() {}, nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.stopping {
		return nil, ErrStopInProgress
	}
	h.stopping = true
	return func() {
		h.mu.Lock()
		h.stopping = false
		h.mu.Unlock()
	}, nil
}

// Release lifts the hold: "home says so". It refuses while the switch's stop
// runs. It removes the record and reads the place back; was is whether there was
// one (an unreadable one counts).
func (h *SwitchHold) Release() (was bool, err error) { return h.release(false) }

// release is Release; ownsStop is the caller that holds BeginStop (the switch's
// own release, which raises the epochs first).
func (h *SwitchHold) release(ownsStop bool) (was bool, err error) {
	if h == nil || h.path == "" {
		return false, nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.stopping && !ownsStop {
		return false, ErrStopInProgress
	}
	rerr := os.Remove(h.path)
	switch {
	case rerr == nil:
		was = true
	case errors.Is(rerr, os.ErrNotExist):
	default:
		return false, fmt.Errorf("the switch hold cannot be removed: %w", rerr)
	}
	if _, err := os.Stat(h.path); err == nil || !errors.Is(err, os.ErrNotExist) {
		return was, fmt.Errorf("the switch hold is still there after its removal (%v)", err)
	}
	was = was || h.rec != nil || h.readErr != nil
	h.rec, h.readErr = nil, nil
	return was, nil
}

// SetSwitchHold gives the registry the hold its starts pass through. It is set
// once, at start, before anything is served or started; nil is no hold.
func (r *OwnershipRegistry) SetSwitchHold(h *SwitchHold) {
	r.mu.Lock()
	r.switchHold = h
	r.mu.Unlock()
}

// SwitchHoldHandle is the registry's hold (nil when none was given).
func (r *OwnershipRegistry) SwitchHoldHandle() *SwitchHold {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.switchHold
}

// checkSwitchHold is nil unless home is held for a planned switch: the advisory
// check made before a start spends anything (an epoch, a victim's hibernate, a
// retry). The gate itself is BeginStart, inside the start. It takes r.mu's read
// lock: it must not be called with r.mu held (a first boot, which holds it, calls
// BeginStart on the field directly).
func (r *OwnershipRegistry) checkSwitchHold() error {
	return r.SwitchHoldHandle().Check()
}

// DeployBusyAllowed is the deploy's busy policy for a computer: whether a stop
// for a planned restart may interrupt its running work (deployRefreshAllowsBusy,
// owner ruling 2026-10-15). The switch's stop asks the same question.
func (r *OwnershipRegistry) DeployBusyAllowed(computerID string) bool {
	own := r.GetOwnershipByComputerID(computerID)
	return own != nil && deployRefreshAllowsBusy(r.WarmnessClassForOwnership(own))
}
