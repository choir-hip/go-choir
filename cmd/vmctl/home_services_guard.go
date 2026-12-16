package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	sc "github.com/yusefmosiah/go-choir/internal/servicecontract"
	"github.com/yusefmosiah/go-choir/internal/vmctl"
	"github.com/yusefmosiah/go-choir/internal/vmmanager"
	"github.com/yusefmosiah/go-choir/internal/vmrecords"
)

// HostProver is what the home-role guard needs to know of the processes on
// this host: the manager's own total scan and its own proof that a service is
// down (internal/vmmanager, the proof a site requires before it writes a
// service record stopped). *vmmanager.Manager implements it.
type HostProver interface {
	ScanVMMProcesses() (vmmanager.ProcessScan, error)
	ServiceNotRunning(name string) (bool, error)
}

// RefuseHomeWithServices is the role fence of slice 1 (build plan I0.7 item 9),
// narrowed by station S5b1 (design service-vm-worker-slice, section 10.2): a
// controller whose role is home refuses to start beside a service that runs or
// might run, and tolerates the traces of a service that is stopped and proven
// down. Nothing on home can start a service (the controller answers wrong_kind
// to a service start) and the reaper acts only on a live process. It returns an
// error naming the first thing found, or nil. It is called in main right after
// the role is resolved and before anything is served or reconciled. It deletes
// nothing and clears nothing: every trace stays where it is, and the manager's
// proof it asks for does not remove a witness.
//
// It decides from positive proof, never from an error read as absence:
//
//   - the process table: the manager's total scan (Firecracker and jailer
//     processes) must COMPLETE (a scan that errors, or is the zero ProcessScan,
//     refuses, and so does an absent /proc), and a process whose VM id begins
//     "service-" in any case refuses;
//   - for every service the host holds a trace of (a directory, a record, a
//     binding, an epoch or a floor), the manager's own proof of down
//     (ServiceNotRunning: the process table, the launch witness's pid, start
//     time and boot id, the pid file) must say down; alive or doubt refuses;
//   - stateDir: an entry "service-*" is tolerated only as a real directory
//     (not a file, not a symlink) whose name is "service-" and a valid service
//     name; anything else of that spelling, in any case, refuses;
//   - siteStatePath: the file is read with the site's own rules
//     (vmctl.ServiceTraces): only a consistent `stopped` service record, and
//     the binding, epoch and floor the writer leaves, are tolerated; anything
//     else of a service form, a null document, a parse or read error refuses
//     (a file that does not exist is empty; one that exists and cannot be read
//     refuses).
//
// To start as home a host that ran services: stop each service (a signed stop,
// which removes its catalog entry) and wait until its record says stopped. The
// guard cannot see a catalog entry that would start the service again, or an old
// controller that is still running: stop the service and the old controller
// before the role change (a named residual of S5b1).
func RefuseHomeWithServices(stateDir string, prover HostProver, siteStatePaths ...string) error {
	if prover == nil {
		return errors.New("a home vmctl has no process proof to show that no service VM runs")
	}
	scan, err := prover.ScanVMMProcesses()
	switch {
	case err != nil:
		return fmt.Errorf("a home vmctl cannot read the process table to prove no service VM runs: %w", err)
	case !scan.Scanned():
		return errors.New("a home vmctl has no completed process scan to show that no service VM runs")
	}
	names := map[string]bool{}
	activeHome := map[string]bool{}
	if stateDir != "" {
		entries, err := os.ReadDir(stateDir)
		switch {
		case err == nil:
			for _, e := range entries {
				if !vmctl.HasServiceVMPrefix(e.Name()) {
					continue
				}
				name := strings.TrimPrefix(e.Name(), sc.ServiceVMPrefix)
				if id, nerr := sc.ServiceVMID(name); !e.Type().IsDir() || nerr != nil || id != e.Name() || vmctl.ValidVMID(e.Name()) != nil {
					return fmt.Errorf("a home vmctl does not start while an unexpected service-like entry is in its VM state directory: %q is not a plain service directory; stop the service and move that entry away first", clip(e.Name()))
				}
				names[name] = true
			}
		case errors.Is(err, os.ErrNotExist):
		default:
			// including ENOTDIR: a state path that is not a directory is not "empty"
			return fmt.Errorf("a home vmctl cannot read its VM state directory to prove no service VM is here: %w", err)
		}
	}
	for _, siteStatePath := range siteStatePaths {
		if siteStatePath == "" {
			continue
		}
		raw, err := os.ReadFile(siteStatePath)
		switch {
		case errors.Is(err, os.ErrNotExist):
			// no file: no record
		case err != nil:
			return fmt.Errorf("a home vmctl cannot read its host state file to prove no service VM is recorded: %w", err)
		default:
			// Station S5b: home's own state file (host-ops-state.json) may hold
			// consistent running/starting records for home-placed services that
			// ReconcileServices will re-adopt. A site's state file
			// (.site-instructions.json) is NOT read by home's HostController, so
			// services recorded there must still be stopped and proven down.
			if filepath.Base(siteStatePath) == filepath.Base(vmrecords.HostOpsState(stateDir)) {
				active, stopped, err := vmctl.HomeServiceTraces(raw)
				if err != nil {
					return fmt.Errorf("a home vmctl does not start while its host state file holds a service in an inconsistent state: %w", err)
				}
				for _, n := range active {
					activeHome[n] = true
					names[n] = true
				}
				for _, n := range stopped {
					names[n] = true
				}
			} else {
				traced, err := vmctl.ServiceTraces(raw)
				if err != nil {
					return fmt.Errorf("a home vmctl does not start while its host state file holds a service in a state that is not proven stopped: %w; stop the service (a signed stop) and wait until its record says stopped", err)
				}
				for _, n := range traced {
					names[n] = true
				}
			}
		}
	}
	for _, id := range scan.IDs() {
		if !vmctl.HasServiceVMPrefix(id) {
			continue
		}
		name := strings.TrimPrefix(id, sc.ServiceVMPrefix)
		wantID, nerr := sc.ServiceVMID(name)
		if nerr == nil && wantID == id && activeHome[name] {
			// Consistent home-owned active service record: ReconcileServices
			// will re-adopt it and the reaper skip set protects it.
			continue
		}
		return fmt.Errorf("a home vmctl does not start while an unowned or stopped service VM runs on this host: %q is a live Firecracker or jailer process; stop the service (a signed stop) and wait until it is down", clip(id))
	}
	sorted := make([]string, 0, len(names))
	for n := range names {
		if activeHome[n] {
			continue
		}
		sorted = append(sorted, n)
	}
	sort.Strings(sorted)
	for _, n := range sorted {
		down, err := prover.ServiceNotRunning(n)
		switch {
		case err != nil:
			return fmt.Errorf("a home vmctl cannot prove service %q is down: %w", clip(n), err)
		case !down:
			return fmt.Errorf("a home vmctl does not start while service %q is running on this host; stop it (a signed stop) and wait until it is down", clip(n))
		}
	}
	return nil
}

func clip(s string) string {
	if len(s) > 64 {
		s = s[:64] + "..."
	}
	return strings.ToValidUTF8(s, "?")
}

// controllerStateDirs are the directories this host's home controller uses
// (vmStateDir "" means this process's environment): the manager's VM directory
// (VM_STATE_DIR, else the manager's default; where its service-* directories
// would be) and the registry's data-image directory, where the host guard keeps
// its state, computed by the registry itself from the same pressure settings as
// main. They are one directory in the deployed configuration and two only when
// reclaim is not configured (the registry then uses its compiled-in default,
// which is a directory the controller really uses). An existing but unreadable
// directory among them makes a home refuse to start (RefuseHomeWithServices
// cannot prove there is no service there); one that does not exist is empty.
// An explicit vmStateDir replaces VM_STATE_DIR in both. The boot guard and the
// audit's home-role line both use this one function.
func controllerStateDirs(vmStateDir string) []string {
	vmStateDir = strings.TrimSpace(vmStateDir)
	mgr := vmStateDir
	if mgr == "" {
		if v := strings.TrimSpace(os.Getenv("VM_STATE_DIR")); v != "" {
			mgr = v
		} else {
			mgr = vmmanager.LoadConfigFromEnv().StateDir
		}
	}
	reg := vmctl.NewOwnershipRegistry("")
	if cfg, ok := pressureReclaimConfigFromEnv(); ok {
		if vmStateDir != "" {
			cfg.StateDir = vmStateDir
		}
		reg.SetPressureReclaimConfig(cfg)
	}
	var dirs []string
	for _, d := range []string{mgr, reg.DataImageStateDir()} {
		if d = strings.TrimSpace(d); d == "" {
			continue
		}
		dup := false
		for _, x := range dirs {
			dup = dup || x == d
		}
		if !dup {
			dirs = append(dirs, d)
		}
	}
	return dirs
}

// proverFor is the manager's proof for one controller state directory (where
// its service directories and their launch witnesses are). A package variable
// so a test can stand a fake in for the host's process table.
var proverFor = func(stateDir string) HostProver {
	return vmmanager.NewManager(vmmanager.ManagerConfig{StateDir: stateDir})
}

// homeGuardFor is RefuseHomeWithServices over the two state files a controller
// keeps for one directory (where internal/vmrecords puts them). With no state
// directory it reads nothing: no path is built from the working directory.
func homeGuardFor(stateDir string) error {
	if strings.TrimSpace(stateDir) == "" {
		return nil
	}
	prover := proverFor(stateDir)
	// one pass: one process scan and one proof per traced service, over both files
	return RefuseHomeWithServices(stateDir, prover, vmrecords.HostOpsState(stateDir), vmrecords.SiteInstructions(stateDir))
}

// refuseHomeWithServicesIn is homeGuardFor over every directory given.
func refuseHomeWithServicesIn(dirs []string) error {
	for _, d := range dirs {
		if err := homeGuardFor(d); err != nil {
			return err
		}
	}
	return nil
}

// refuseHomeWithServicesOnThisHost reads this host's facts (the controller's
// state directories, the process table) and asks the guard.
func refuseHomeWithServicesOnThisHost() error {
	return refuseHomeWithServicesIn(controllerStateDirs(""))
}
