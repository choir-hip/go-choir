package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"syscall"

	sc "github.com/yusefmosiah/go-choir/internal/servicecontract"
	"github.com/yusefmosiah/go-choir/internal/vmctl"
	"github.com/yusefmosiah/go-choir/internal/vmmanager"
	"github.com/yusefmosiah/go-choir/internal/vmrecords"
)

// RefuseHomeWithServices is the role fence of slice 1 (build plan I0.7 item 9):
// a controller whose role is home refuses to start while this host holds any
// trace of a service VM, because home's reaper, backup and start order know
// only computers (station S5b removes the refusal after teaching them). It
// returns an error naming the first thing found, or nil. It is called in main
// right after the role is resolved and before anything is served or reconciled.
//
//   - stateDir: a "service-*" entry in the VM state directory (a directory, or
//     anything else of that name);
//   - liveVMs: a live Firecracker process whose VM id begins "service-"; a nil
//     table (unreadable, or no process table on this machine) is no evidence;
//   - siteStatePath: a record in the host state file whose kind is service, or
//     that has a service VM id or a service principal (an inconsistent record is
//     a trace too). A file that does not exist is empty; one that exists and
//     cannot be read or parsed is refused (it cannot prove there is none).
//
// The cost, stated in the plan: flipping a site that runs a service to home
// needs the service stopped and its directory moved away first; the computers'
// guests keep running while vmctl is down.
func RefuseHomeWithServices(stateDir string, liveVMs map[string][]int, siteStatePath string) error {
	if stateDir != "" {
		entries, err := os.ReadDir(stateDir)
		switch {
		case err == nil:
			for _, e := range entries {
				if vmctl.HasServiceVMPrefix(e.Name()) {
					return fmt.Errorf("a home vmctl does not start while a service VM's state exists here: %q is in the VM state directory; stop the service and move that directory away first", clip(e.Name()))
				}
			}
		case errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOTDIR):
		default:
			return fmt.Errorf("a home vmctl cannot read its VM state directory to prove no service VM is here: %w", err)
		}
	}
	var ids []string
	for id := range liveVMs {
		if vmctl.HasServiceVMPrefix(id) {
			ids = append(ids, id)
		}
	}
	if len(ids) > 0 {
		sort.Strings(ids)
		return fmt.Errorf("a home vmctl does not start while a service VM runs on this host: %q is a live Firecracker process; stop it first", clip(ids[0]))
	}
	if siteStatePath != "" {
		raw, err := os.ReadFile(siteStatePath)
		switch {
		case errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOTDIR):
			return nil
		case err != nil:
			return fmt.Errorf("a home vmctl cannot read its host state file to prove no service VM is recorded: %w", err)
		}
		var st struct {
			VMs map[string]struct {
				ComputerID string `json:"computer_id"`
				VMID       string `json:"vm_id"`
				Kind       string `json:"kind"`
			} `json:"vms"`
			Bound     map[string]string `json:"bound"`
			Epochs    map[string]int64  `json:"epochs"`
			StopFloor map[string]int64  `json:"stop_floor"`
		}
		if err := json.Unmarshal(raw, &st); err != nil {
			return fmt.Errorf("a home vmctl cannot parse its host state file to prove no service VM is recorded: %w", err)
		}
		// the other maps keep a trace of a service with no record (a bound pair, a
		// high-water mark): the same rule on every key and value
		for vm, owner := range st.Bound {
			if vmctl.HasServiceVMPrefix(vm) || vmctl.HasServicePrincipalPrefix(owner) {
				return fmt.Errorf("a home vmctl does not start while its host state binds a service VM (%q); stop the service and remove the binding first", clip(vm))
			}
		}
		for _, m := range []map[string]int64{st.Epochs, st.StopFloor} {
			for id := range m {
				if vmctl.HasServicePrincipalPrefix(id) || vmctl.HasServiceVMPrefix(id) {
					return fmt.Errorf("a home vmctl does not start while its host state holds an epoch or floor of a service (%q); stop the service and remove it first", clip(id))
				}
			}
		}
		keys := make([]string, 0, len(st.VMs))
		for id := range st.VMs {
			keys = append(keys, id)
		}
		sort.Strings(keys)
		for _, id := range keys {
			r := st.VMs[id]
			if strings.EqualFold(r.Kind, sc.KindService) || vmctl.HasServiceVMPrefix(id) || vmctl.HasServiceVMPrefix(r.VMID) ||
				vmctl.HasServicePrincipalPrefix(r.ComputerID) {
				return fmt.Errorf("a home vmctl does not start while its host state holds a service VM record (%q); stop the service and remove the record first", clip(id))
			}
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

// homeGuardFor is RefuseHomeWithServices over the two state files a controller
// keeps for one directory (where internal/vmrecords puts them). With no state
// directory it reads nothing: no path is built from the working directory.
func homeGuardFor(stateDir string, live map[string][]int) error {
	if strings.TrimSpace(stateDir) == "" {
		return nil
	}
	for _, f := range []string{vmrecords.HostOpsState(stateDir), vmrecords.SiteInstructions(stateDir)} {
		if err := RefuseHomeWithServices(stateDir, live, f); err != nil {
			return err
		}
	}
	return nil
}

// refuseHomeWithServicesIn is homeGuardFor over every directory given.
func refuseHomeWithServicesIn(dirs []string, live map[string][]int) error {
	for _, d := range dirs {
		if err := homeGuardFor(d, live); err != nil {
			return err
		}
	}
	return nil
}

// refuseHomeWithServicesOnThisHost reads this host's facts (the controller's
// state directories and the process table) and asks the guard.
func refuseHomeWithServicesOnThisHost() error {
	live := vmmanager.NewManager(vmmanager.ManagerConfig{}).LiveFirecrackerVMs()
	return refuseHomeWithServicesIn(controllerStateDirs(""), live)
}
