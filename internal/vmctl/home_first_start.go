package vmctl

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/yusefmosiah/go-choir/internal/placement"
	sc "github.com/yusefmosiah/go-choir/internal/servicecontract"
	"github.com/yusefmosiah/go-choir/internal/vmrecords"
)

// Home's first start on a host that was a site (station B5, W9 of
// docs/design/planned-home-switch-2026-12-06.md).
//
// A site keeps what it did in its instruction state file
// (vmrecords.SiteInstructions): for each computer it ran, the boot number of its
// last boot. Home keeps its own records and has never read that file. A host
// that becomes home inherits computers whose images were booted under numbers
// home's registry did not count. Before home serves anything the first start:
//
//   - proves the file is this host's: the manager's state directory is NAMED by
//     the caller (never inferred), the file is looked for where a site keeps it and
//     where a home with a records directory would look, and a computer of it is
//     trusted only if its placement names THIS host's site (a record of a computer
//     that moved away long ago is left alone);
//   - refuses if any computer of the file is live on this host, whether or not an
//     ownership names it (home's reaper powers off a process no ownership names, and
//     a live computer is not one to cut off from its relay);
//   - raises the durable boot number of each computer placed here to the site's, so
//     no boot number at or below one the site used is ever issued for that VM (a
//     realization id and a credential key are made from it);
//   - forgets the relayed guest addresses of those computers, proven not running
//     anywhere (placed here, not live here);
//   - leaves a service's record alone: it is neither adopted as a computer nor
//     reaped (the service fence of S5b owns it);
//   - holds home (switch_hold.go) so the computers it found are started when the
//     operator says so, not by whoever asks first;
//   - writes its marker last. A second first start for the same file changes
//     nothing.
//
// Everything is raise-only or a delete of a stale row, so a first start that
// died part way is run again to the same end.

// bootEpochStore is the half of the VM manager the first start uses.
type bootEpochStore interface {
	StoredBootEpoch(vmID string) (int64, error)
	ReserveBootEpoch(vmID string, minimum int64) (int64, error)
}

// siteGuestForgetter is the placement store's release of a computer's relayed
// guest addresses.
type siteGuestForgetter interface {
	ReleaseSiteGuests(ctx context.Context, computerID string) error
}

// FormerSiteStart is what the first start reads and writes.
type FormerSiteStart struct {
	// StateDir is the manager's own VM state directory, named by the caller. Empty
	// is an error: a home that cannot say where its site's file would be cannot say
	// it was never a site.
	StateDir string
	// SiteID is this host's site id, the one the placements are read against.
	SiteID  string
	Manager bootEpochStore
	// Placements reads one computer's placement (placement.Store).
	Placements placementReader
	Ownership  func(vmID string) *VMOwnership
	// Live is the process table's VM ids. A nil map is "not scanned" (the manager
	// returns nil when /proc cannot be read and a non-nil empty map for a scan that
	// found none) and refuses the start. The typed form (vmmanager.ProcessScan, lane
	// home-guard-traces) replaces it when it is on this base.
	Live   func() (map[string][]int, error)
	Guests siteGuestForgetter
	Hold   *SwitchHold
	Now    func() time.Time
	Logf   func(format string, args ...any)
}

// placementReader is the placement store's read of one computer.
type placementReader interface {
	GetComputer(ctx context.Context, computerID string) (placement.Placement, error)
}

// FormerSiteReport is what the first start did.
type FormerSiteReport struct {
	// Former: a site's state file was there.
	Former bool `json:"former"`
	// Done: the marker named this file already, and nothing was read further.
	Done bool `json:"done,omitempty"`
	// Computers is how many computer records of the file are placed on this host.
	Computers int `json:"computers,omitempty"`
	// ElsewhereOrGone is how many computer records were left alone: their placement
	// names another site, is removed, or does not exist.
	ElsewhereOrGone int `json:"elsewhere_or_gone,omitempty"`
	// Raised maps a VM id to the boot number its durable counter was raised to.
	Raised map[string]int64 `json:"raised,omitempty"`
	// Unnamed lists computer records placed here that no ownership names (none of
	// them live).
	Unnamed []string `json:"unnamed,omitempty"`
	// Services is how many service records were left alone.
	Services int  `json:"services,omitempty"`
	Held     bool `json:"held,omitempty"`
}

type firstStartMarker struct {
	SiteFileSHA256 string    `json:"site_file_sha256"`
	At             time.Time `json:"at"`
}

func (f *FormerSiteStart) logf(format string, args ...any) {
	if f.Logf != nil {
		f.Logf(format, args...)
	}
}

func (f *FormerSiteStart) now() time.Time {
	if f.Now != nil {
		return f.Now()
	}
	return time.Now()
}

// siteFile reads the site's instruction state file from where a site keeps it and
// where a home with a records directory would look. "Does not exist" in both is no
// file; any other read error refuses; two files that exist at two places refuse.
func (f *FormerSiteStart) siteFile() (raw []byte, path string, err error) {
	var found []string
	var data [][]byte
	seen := map[string]bool{}
	for _, p := range []string{vmrecords.SiteInstructions(f.StateDir), vmrecords.SiteInstructionsInStateDir(f.StateDir)} {
		if seen[p] {
			continue
		}
		seen[p] = true
		b, rerr := os.ReadFile(p)
		switch {
		case errors.Is(rerr, os.ErrNotExist) || errors.Is(rerr, syscall.ENOTDIR):
			continue
		case rerr != nil:
			return nil, "", fmt.Errorf("the first start of a home cannot read the site state file %s: %w", p, rerr)
		}
		found, data = append(found, p), append(data, b)
	}
	switch len(found) {
	case 0:
		return nil, "", nil
	case 1:
		return data[0], found[0], nil
	}
	return nil, "", fmt.Errorf("two site state files exist (%s and %s): which is this host's site's is an operator's decision", found[0], found[1])
}

// Run is the first start. An error means home must not start: nothing past the
// failing step was written, and the next run finishes it.
func (f *FormerSiteStart) Run(ctx context.Context) (FormerSiteReport, error) {
	rep := FormerSiteReport{}
	if strings.TrimSpace(f.StateDir) == "" {
		return rep, errors.New("the first start of a home is not told the manager's state directory: it cannot say whether this host was a site")
	}
	if strings.TrimSpace(f.SiteID) == "" {
		return rep, errors.New("the first start of a home is not told this host's site id")
	}
	raw, siteFile, err := f.siteFile()
	if err != nil {
		return rep, err
	}
	if raw == nil {
		return rep, nil // only "does not exist" means this host was never a site
	}
	rep.Former = true
	sum := sha256.Sum256(raw)
	digest := hex.EncodeToString(sum[:])

	markerPath := vmrecords.HomeFirstStart(f.StateDir)
	switch mraw, merr := os.ReadFile(markerPath); {
	case merr == nil:
		var m firstStartMarker
		if err := json.Unmarshal(mraw, &m); err != nil || m.SiteFileSHA256 == "" {
			return rep, fmt.Errorf("the first-start marker %s cannot be parsed (%v): home does not start until it is looked at", markerPath, err)
		}
		if m.SiteFileSHA256 == digest {
			rep.Done = true
			return rep, nil
		}
		// The site ran again since: its file is not the one made for.
	case errors.Is(merr, os.ErrNotExist):
	default:
		return rep, fmt.Errorf("the first-start marker %s cannot be read: %w", markerPath, merr)
	}

	var st siteState
	if err := json.Unmarshal(raw, &st); err != nil {
		return rep, fmt.Errorf("the site state file %s cannot be parsed: %w", siteFile, err)
	}
	if f.Manager == nil || f.Ownership == nil || f.Live == nil || f.Guests == nil || f.Placements == nil {
		return rep, errors.New("the first start of a home is given no manager, ownership view, process table, placement reader or placement store")
	}
	live, err := f.Live()
	if err != nil || live == nil {
		return rep, fmt.Errorf("the process table was not scanned, so no computer is proven not live (%v)", err)
	}

	// Pass 1 reads and refuses; nothing is written before every record is
	// understood.
	type item struct {
		vmID, computerID string
		boot             int64
	}
	var items []item
	ids := make([]string, 0, len(st.VMs))
	for id := range st.VMs {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		rec := st.VMs[id]
		if rec == nil {
			return rep, fmt.Errorf("the site state file holds a null record for %q: it is not skipped", clipID(id))
		}
		kind, err := recordKind(id, rec)
		if err != nil {
			return rep, fmt.Errorf("the site state file's record of %q is inconsistent: %w", clipID(id), err)
		}
		if kind != sc.KindComputer {
			rep.Services++
			f.logf("vmctl: first start of a home: the service record %q is left alone", clipID(id))
			continue
		}
		if err := ValidVMID(id); err != nil {
			return rep, err
		}
		if rec.BootEpoch < 0 || rec.BootEpoch >= moveBootFloorBound {
			return rep, fmt.Errorf("the site state file gives %q boot epoch %d: not a boot epoch", clipID(id), rec.BootEpoch)
		}
		if strings.TrimSpace(rec.ComputerID) == "" {
			return rep, fmt.Errorf("the site state file's record of %q names no computer", clipID(id))
		}
		// A live computer of the file refuses the start, whoever names it and
		// wherever it is placed: it is not one to cut off or to leave to the reaper.
		if len(live[id]) > 0 {
			return rep, fmt.Errorf("VM %q of the site state file runs on this host (pids %v): stop it first; the first start of a home does not run over a live computer", clipID(id), live[id])
		}
		// The file is trusted for a computer only if its placement names this host.
		p, perr := f.Placements.GetComputer(ctx, rec.ComputerID)
		switch {
		case errors.Is(perr, placement.ErrNotFound):
			rep.ElsewhereOrGone++
			continue
		case perr != nil:
			return rep, fmt.Errorf("the placement of %s cannot be read, so the site file is not trusted for it: %w", rec.ComputerID, perr)
		case p.SiteID != f.SiteID && p.TargetSiteID == f.SiteID && p.State != placement.StateRemoved:
			// A move to this host that did not finish: the site file may hold its
			// boot, and which host owns the computer is an operator's decision.
			return rep, fmt.Errorf("the computer %s has an unfinished move to this host (placement %s on %s, %q): resolve it before home starts", rec.ComputerID, p.State, p.SiteID, p.Stuck)
		case p.State == placement.StateRemoved || p.SiteID != f.SiteID:
			rep.ElsewhereOrGone++
			continue
		}
		if f.Ownership(id) == nil {
			rep.Unnamed = append(rep.Unnamed, id)
		}
		items = append(items, item{vmID: id, computerID: rec.ComputerID, boot: rec.BootEpoch})
	}
	rep.Computers = len(items)

	// Pass 2 writes, each step raise-only or idempotent.
	for _, it := range items {
		if it.boot > 0 {
			stored, err := f.Manager.StoredBootEpoch(it.vmID)
			if err != nil {
				return rep, fmt.Errorf("the boot epoch of %q cannot be read: %w", clipID(it.vmID), err)
			}
			if stored < it.boot {
				got, err := f.Manager.ReserveBootEpoch(it.vmID, it.boot)
				if err != nil {
					return rep, fmt.Errorf("the boot epoch of %q cannot be raised to %d: %w", clipID(it.vmID), it.boot, err)
				}
				if got < it.boot {
					return rep, fmt.Errorf("the boot epoch of %q was raised to %d, below the site's %d", clipID(it.vmID), got, it.boot)
				}
				if rep.Raised == nil {
					rep.Raised = map[string]int64{}
				}
				rep.Raised[it.vmID] = got
			}
			// The read back is the proof: a counter below the site's number is a
			// number that could be issued twice.
			after, err := f.Manager.StoredBootEpoch(it.vmID)
			if err != nil || after < it.boot {
				return rep, fmt.Errorf("the boot epoch of %q reads %d (%v) after the raise: below the site's %d", clipID(it.vmID), after, err, it.boot)
			}
		}
		// Placed here and not live here: proven running nowhere.
		if err := f.Guests.ReleaseSiteGuests(ctx, it.computerID); err != nil {
			return rep, fmt.Errorf("the relayed guest addresses of %s cannot be forgotten: %w", it.computerID, err)
		}
	}
	for _, id := range rep.Unnamed {
		f.logf("vmctl: first start of a home: computer record %q is named by no ownership (it is not running)", clipID(id))
	}

	// A host that was a site ends held whether or not any computer of the file is
	// placed on it: the computers the switch stopped are down on purpose, and a
	// home that serves un-held lets the watcher restart them. The marker below is
	// keyed to the file, so this is the only time it is decided.
	{
		if _, err := f.Hold.Set(ctx, "first start on a host that was a site: its computers start when home says so", f.now()); err != nil {
			return rep, fmt.Errorf("home cannot be held for its first start: %w", err)
		}
		rep.Held = true
	}
	if err := writeJSONAtomic(markerPath, firstStartMarker{SiteFileSHA256: digest, At: f.now().UTC()}); err != nil {
		return rep, fmt.Errorf("the first-start marker cannot be written: %w", err)
	}
	return rep, nil
}
