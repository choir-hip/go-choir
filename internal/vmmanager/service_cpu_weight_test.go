package vmmanager

import (
	"strings"
	"testing"
)

// BV3, the per-service CPU weight (owner, 2026-12-09, option C of the builder
// design's Q5: a service gets 25 against a computer's 100). Failure list,
// written before the code:
//
//	W-1 a service VM's jailer line carries cpu.weight=25, the pinned value
//	    (fails if the constant moves, or if a service gets the global weight);
//	W-2 a computer's line is unchanged at the global weight (fails if the
//	    service weight leaks onto a computer);
//	W-3 the service form is told by the id's prefix and by its launch record
//	    (fails if only one witness is read);
//	W-4 a global weight under 25 wins: the service weight is a ceiling, never
//	    a raise (fails if a service could outweigh a computer);
//	W-5 a global weight of 0 (omitted) omits it for a service too: no property
//	    is invented for a host that asked for none.
func cpuWeightOf(args []string) string {
	for i, a := range args {
		if a == "--cgroup" && i+1 < len(args) && strings.HasPrefix(args[i+1], "cpu.weight=") {
			return args[i+1]
		}
	}
	return ""
}

func TestServiceCPUWeightIsPinnedAt25(t *testing.T) {
	if ServiceJailerCPUWeight != 25 {
		t.Fatalf("ServiceJailerCPUWeight = %d, the owner ruled 25 (2026-12-09)", ServiceJailerCPUWeight)
	}
	mgr, _ := jailedManager(t, t.TempDir())
	if got := cpuWeightOf(mgr.jailerArgs("service-builder", 900123, jailShape{MemMiB: 8192, VCPUs: 4}, nil)); got != "cpu.weight=25" {
		t.Fatalf("service weight = %q", got) // W-1
	}
	if got := cpuWeightOf(mgr.jailerArgs("vm-a", 900124, jailShape{MemMiB: 2048, VCPUs: 2}, nil)); got != "cpu.weight=100" {
		t.Fatalf("computer weight = %q", got) // W-2
	}
}

func TestServiceCPUWeightFollowsEitherKindWitness(t *testing.T) {
	mgr, _ := jailedManager(t, t.TempDir())
	// the name witness alone (no launch record yet)
	if got := cpuWeightOf(mgr.jailerArgs("service-probe", 900125, jailShape{}, nil)); got != "cpu.weight=25" {
		t.Fatalf("by id prefix: %q", got)
	}
	// the record witness alone: an id with no service prefix
	if err := mgr.storeLaunchRecord("odd-id", launchRecord{Kind: RecordKindService}); err != nil {
		t.Fatal(err)
	}
	if got := cpuWeightOf(mgr.jailerArgs("odd-id", 900126, jailShape{}, nil)); got != "cpu.weight=25" {
		t.Fatalf("by launch record: %q", got) // W-3
	}
}

func TestServiceCPUWeightIsACeilingAndOmitsWithTheGlobal(t *testing.T) {
	mgr, _ := jailedManager(t, t.TempDir())
	mgr.cfg.Jailer.CPUWeight = 10
	if got := cpuWeightOf(mgr.jailerArgs("service-builder", 900127, jailShape{}, nil)); got != "cpu.weight=10" {
		t.Fatalf("global 10: service weight = %q", got) // W-4
	}
	mgr.cfg.Jailer.CPUWeight = 0
	if got := cpuWeightOf(mgr.jailerArgs("service-builder", 900128, jailShape{}, nil)); got != "" {
		t.Fatalf("global 0: service weight = %q", got) // W-5
	}
}
