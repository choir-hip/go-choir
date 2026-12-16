package vmctl

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	sc "github.com/yusefmosiah/go-choir/internal/servicecontract"
)

// ServiceTraces reads a host state file (the bytes of host-ops-state.json or
// .site-instructions.json) with the site's own types and rules and answers for
// the home-role start guard (station S5b1): the names of the services the file
// holds a trace of, every one of them provably stopped on paper, or an error
// naming the first thing that is not.
//
// It accepts exactly what the writer leaves behind for a service that was
// stopped (StopService, RestartService, a failed boot whose process was proven
// down): a service record that serviceRecordProblem calls consistent, in phase
// `stopped`, with no host URL; and a binding, an epoch and a stop floor of a
// service in the one form the writer writes them (the principal "service:<name>"
// for the epoch and the floor; the VM id "service-<name>" bound to that
// principal). Anything else of a service form is an error: a running or
// starting record, a record of any other phase, a null record, a record that
// does not describe its launch, a computer record under a service id or with a
// service principal, a service-like key in any other case or form, a negative
// number. A document that is not an object (JSON null, an array) is an error.
//
// A record is the file's claim; whether the process is gone is decided by the
// caller from the process table and the manager's witness, never from here.
func ServiceTraces(raw []byte) ([]string, error) {
	active, stopped, err := parseServiceTraces(raw, false)
	if err != nil {
		return nil, err
	}
	_ = active
	return stopped, nil
}

// HomeServiceTraces reads home's own host state file (host-ops-state.json) for
// station S5b: consistent running (with host_url), starting, and stopped
// service records are all accepted (home now runs and re-adopts its own
// services), while every malformed, null, inconsistent, or mismatched record
// still fails closed. active names services with a consistent running or
// starting record (which may legitimately have a live process to re-adopt);
// stopped names every other traced service (which must be proven down).
func HomeServiceTraces(raw []byte) (active, stopped []string, err error) {
	return parseServiceTraces(raw, true)
}

func parseServiceTraces(raw []byte, allowActive bool) (activeOut, stoppedOut []string, err error) {
	var st *siteState
	if err := json.Unmarshal(raw, &st); err != nil {
		return nil, nil, fmt.Errorf("the state file cannot be parsed: %w", err)
	}
	if st == nil {
		return nil, nil, fmt.Errorf("the state file is JSON null, not a state")
	}
	names := map[string]bool{}
	active := map[string]bool{}
	addPrincipal := func(what, id string) error {
		if !strings.HasPrefix(id, sc.ServiceIDPrefix) {
			return fmt.Errorf("%s %q is a service-like name in a form the site does not write", what, clipID(id))
		}
		name, err := sc.ServiceName(id)
		if err != nil {
			return fmt.Errorf("%s %q is not a valid service principal", what, clipID(id))
		}
		names[name] = true
		return nil
	}
	bkeys := make([]string, 0, len(st.Bound))
	for vm := range st.Bound {
		bkeys = append(bkeys, vm)
	}
	sort.Strings(bkeys)
	for _, vm := range bkeys {
		owner := st.Bound[vm]
		if !HasServiceVMPrefix(vm) && !HasServicePrincipalPrefix(owner) {
			continue
		}
		if err := addPrincipal("the owner of binding "+clipID(vm), owner); err != nil {
			return nil, nil, err
		}
		if ValidVMID(vm) != nil || checkVMID(owner, vm) != nil {
			return nil, nil, fmt.Errorf("the binding of VM %q does not match its owner", clipID(vm))
		}
	}
	for _, w := range []struct {
		what string
		m    map[string]int64
	}{{"epoch", st.Epochs}, {"stop floor", st.StopFloor}} {
		what, m := w.what, w.m
		keys := make([]string, 0, len(m))
		for id := range m {
			keys = append(keys, id)
		}
		sort.Strings(keys)
		for _, id := range keys {
			if !HasServicePrincipalPrefix(id) && !HasServiceVMPrefix(id) {
				continue
			}
			if err := addPrincipal("the "+what+" key", id); err != nil {
				return nil, nil, err
			}
			if m[id] < 0 {
				return nil, nil, fmt.Errorf("the %s of %q is negative", what, clipID(id))
			}
		}
	}
	keys := make([]string, 0, len(st.VMs))
	for id := range st.VMs {
		keys = append(keys, id)
	}
	sort.Strings(keys)
	for _, id := range keys {
		rec := st.VMs[id]
		if rec == nil {
			if HasServiceVMPrefix(id) {
				return nil, nil, fmt.Errorf("the record of VM %q is null: it cannot be proven stopped", clipID(id))
			}
			continue // a computer's null record is not a service's concern
		}
		if !(strings.EqualFold(rec.Kind, sc.KindService) || HasServiceVMPrefix(id) || HasServiceVMPrefix(rec.VMID) || HasServicePrincipalPrefix(rec.ComputerID)) {
			continue
		}
		if !allowActive && (rec.Phase == sc.PhaseRunning || rec.Phase == sc.PhaseStarting) {
			return nil, nil, fmt.Errorf("service VM %q is recorded %s", clipID(id), rec.Phase)
		}
		if err := addPrincipal("the principal of record "+clipID(id), rec.ComputerID); err != nil {
			return nil, nil, err
		}
		name, _ := sc.ServiceName(rec.ComputerID)
		if why := serviceRecordProblem(rec.ComputerID, id, name, rec); why != "" {
			return nil, nil, fmt.Errorf("the record of VM %q is not a consistent service record: %s", clipID(id), why)
		}
		if rec.Service != nil {
			if verr := rec.Service.Launch.Validate(); verr != nil {
				return nil, nil, fmt.Errorf("the launch in the record of VM %q is not valid: %v", clipID(id), verr)
			}
		}
		if want, werr := sc.ServiceVMID(name); werr != nil || rec.VMID != id || id != want || ValidVMID(id) != nil || rec.Kind != sc.KindService {
			return nil, nil, fmt.Errorf("the record of VM %q does not agree with its key", clipID(id))
		}
		if rec.PlacementEpoch < 1 || rec.BootEpoch < 1 {
			return nil, nil, fmt.Errorf("the record of VM %q has an epoch below 1 (placement %d, boot %d): the writer cannot have written it", clipID(id), rec.PlacementEpoch, rec.BootEpoch)
		}
		switch rec.Phase {
		case sc.PhaseStopped:
			if rec.HostURL != "" {
				return nil, nil, fmt.Errorf("the record of VM %q is not stopped (phase %q)", clipID(id), clipID(rec.Phase))
			}
		case sc.PhaseRunning:
			if !allowActive || rec.HostURL == "" {
				return nil, nil, fmt.Errorf("the record of VM %q is running without a host URL", clipID(id))
			}
			active[name] = true
		case sc.PhaseStarting:
			if !allowActive {
				return nil, nil, fmt.Errorf("service VM %q is recorded %s", clipID(id), rec.Phase)
			}
			active[name] = true
		default:
			return nil, nil, fmt.Errorf("the record of VM %q is not stopped (phase %q)", clipID(id), clipID(rec.Phase))
		}
	}
	for n := range active {
		activeOut = append(activeOut, n)
	}
	sort.Strings(activeOut)
	for n := range names {
		if !active[n] {
			stoppedOut = append(stoppedOut, n)
		}
	}
	sort.Strings(stoppedOut)
	return activeOut, stoppedOut, nil
}
