package vmmanager

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	sc "github.com/yusefmosiah/go-choir/internal/servicecontract"
)

// Failure list (written before the code), for ServiceConfig.Validate and
// ServiceLaunchRecord.Validate: a VM id that is not "service-"+Name (a
// computer's vm- id, another service's, empty, a path); a bad name; a bad
// image id; any bound outside I0.2; a non-zero reach; a launch digest that is
// empty, not 64 lowercase hex, or not the digest of the launch the other
// fields describe; a placement epoch below 1; a record with a boot epoch
// below 1; a record whose name does not match the directory it was read from.
// VMIsService: the directory name or the record's kind, whichever says so.

const goodImage = "abcdfghijklmnpqrsvwxyz0123456789"

func goodServiceConfig() ServiceConfig {
	l := sc.ServiceLaunch{Name: "probe", ImageID: goodImage, VCPU: 1, MemMiB: 256, DiskGiB: 1, GuestPort: 8085}
	return ServiceConfig{Name: "probe", ImageID: goodImage, VCPU: 1, MemMiB: 256, DiskGiB: 1, GuestPort: 8085, LaunchDigest: l.Digest(), PlacementEpoch: 2, BootEpoch: 1}
}

func TestServiceConfigValidate(t *testing.T) {
	c := goodServiceConfig()
	if err := c.Validate("service-probe"); err != nil {
		t.Fatal(err)
	}
	for why, c := range map[string]func(*ServiceConfig){
		"name":         func(c *ServiceConfig) { c.Name = "Probe" },
		"image":        func(c *ServiceConfig) { c.ImageID = "../x" },
		"vcpu":         func(c *ServiceConfig) { c.VCPU = 0 },
		"mem":          func(c *ServiceConfig) { c.MemMiB = 64 },
		"disk":         func(c *ServiceConfig) { c.DiskGiB = 1000 },
		"port":         func(c *ServiceConfig) { c.GuestPort = 80 },
		"reach":        func(c *ServiceConfig) { c.Reach.DNS = true },
		"digest empty": func(c *ServiceConfig) { c.LaunchDigest = "" },
		"digest upper": func(c *ServiceConfig) { c.LaunchDigest = strings.ToUpper(c.LaunchDigest) },
		"digest other": func(c *ServiceConfig) { c.LaunchDigest = strings.Repeat("0", 64) },
		"digest drift": func(c *ServiceConfig) { c.MemMiB = 300 }, // fields changed, digest not
		"epoch 0":      func(c *ServiceConfig) { c.PlacementEpoch = 0 },
		"boot 0":       func(c *ServiceConfig) { c.BootEpoch = 0 },
	} {
		x := goodServiceConfig()
		c(&x)
		if err := x.Validate("service-probe"); err == nil {
			t.Errorf("%s accepted", why)
		}
	}
	for _, vm := range []string{"", "vm-abc", "service-other", "service-", "service-probe/x", "candidate-probe", "service:probe", "Service-probe"} {
		if err := c.Validate(vm); err == nil {
			t.Errorf("VM id %q accepted for service probe", vm)
		}
	}
}

func TestServiceLaunchRecordValidateAndRoundTrip(t *testing.T) {
	c := goodServiceConfig()
	r := ServiceLaunchRecord{Name: c.Name, ImageID: c.ImageID, LaunchDigest: c.LaunchDigest, VCPU: c.VCPU, MemMiB: c.MemMiB, DiskGiB: c.DiskGiB,
		GuestPort: c.GuestPort, PlacementEpoch: 2, BootEpoch: 1}
	if err := r.Validate("service-probe"); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(c.Record(), r) {
		t.Errorf("Record() = %+v, want %+v", c.Record(), r)
	}
	raw, _ := json.Marshal(r)
	var back ServiceLaunchRecord
	if err := sc.DecodeStrict(raw, &back); err != nil {
		t.Fatal(err)
	}
	if err := back.Validate("service-probe"); err != nil {
		t.Fatal(err)
	}
	for why, mut := range map[string]func(*ServiceLaunchRecord){
		"boot 0":       func(r *ServiceLaunchRecord) { r.BootEpoch = 0 },
		"epoch 0":      func(r *ServiceLaunchRecord) { r.PlacementEpoch = 0 },
		"digest":       func(r *ServiceLaunchRecord) { r.LaunchDigest = "" },
		"name":         func(r *ServiceLaunchRecord) { r.Name = "other" },
		"reach":        func(r *ServiceLaunchRecord) { r.Reach.PublicTCP = []int{443} },
		"digest drift": func(r *ServiceLaunchRecord) { r.DiskGiB = 2 },
	} {
		x := r
		mut(&x)
		if x.Validate("service-probe") == nil {
			t.Errorf("%s accepted", why)
		}
	}
	// A record read from another service's directory is refused.
	if r.Validate("service-second") == nil || r.Validate("vm-abc") == nil {
		t.Error("a record in the wrong directory was accepted")
	}
}

func TestVMIsService(t *testing.T) {
	for _, c := range []struct {
		dir, kind string
		want      bool
	}{
		{"service-probe", "", true},
		{"service-probe", "computer", true}, // the directory says service: most restrictive wins
		{"vm-abc", "service", true},         // the record says service
		{"vm-abc", "", false},
		{"vm-abc", "computer", false},
		{"candidate-x", "", false},
		{"service-", "", true},
	} {
		if got := VMIsService(c.dir, c.kind); got != c.want {
			t.Errorf("VMIsService(%q,%q) = %v", c.dir, c.kind, got)
		}
	}
}
