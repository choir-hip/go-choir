package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/vmctl"
)

const goodCeiling = `{"schema":1,"budget":{"mem_mib":1024,"disk_gib":16,"min_free_disk_gib":32,"min_free_mem_mib":4096},"services":{"probe":{"image":"abcdfghijklmnpqrsvwxyz0123456789","max_vcpu":1,"max_mem_mib":256,"max_disk_gib":1}}}`

// The ceiling is read at every call; a missing, unreadable or corrupt file is
// nil (nothing declared).
func TestServiceCeilingLoaderReadsEveryCallAndFailsClosed(t *testing.T) {
	p := filepath.Join(t.TempDir(), "ceiling.json")
	load := serviceCeilingLoader(func(string) string { return p })
	if load() != nil {
		t.Fatal("a missing file declared something")
	}
	if err := os.WriteFile(p, []byte(goodCeiling), 0o600); err != nil {
		t.Fatal(err)
	}
	if f := load(); f == nil || f.Services["probe"].MaxMemMiB != 256 {
		t.Fatalf("a good file: %+v", f)
	}
	if err := os.WriteFile(p, []byte(`{"schema":1,"budget":{"mem_mib":1,"disk_gib":1},"services":{},"extra":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if load() != nil {
		t.Fatal("a file with an unknown field declared something")
	}
	if err := os.WriteFile(p, []byte(`{"schema":1,"budg`), 0o600); err != nil {
		t.Fatal(err)
	}
	if load() != nil {
		t.Fatal("a half-written file declared something")
	}
	if err := os.Chmod(p, 0); err == nil && os.Getuid() != 0 {
		if load() != nil {
			t.Fatal("an unreadable file declared something")
		}
	}
}

// The mapping carries the VM id and Service and no computer field.
func TestServiceConfigMappingCarriesNoComputerField(t *testing.T) {
	cfg := vmctl.VMManagerConfig{VMID: "service-probe", Service: &vmctl.VMManagerService{Name: "probe", ImageID: "abcdfghijklmnpqrsvwxyz0123456789", VCPU: 1, MemMiB: 256, DiskGiB: 1, GuestPort: 8085, LaunchDigest: "d", PlacementEpoch: 2, BootEpoch: 3}}
	m := toManagerVMConfig(cfg)
	if m.VMID != "service-probe" || m.Service == nil || m.Service.BootEpoch != 3 || m.Service.PlacementEpoch != 2 || m.Service.Name != "probe" {
		t.Fatalf("%+v", m)
	}
	if m.GatewayToken != "" || m.ComputerCredentialEnvelope != "" || m.PersistentDir != "" || m.KernelImagePath != "" || m.ComputerID != "" || m.Epoch != 0 {
		t.Fatalf("a computer field leaked into a service config: %+v", m)
	}
}
