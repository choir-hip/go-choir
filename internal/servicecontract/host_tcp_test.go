package servicecontract

import (
	"errors"
	"testing"
)

func TestServiceReachHostTCPValidationWithinAndDigest(t *testing.T) {
	// Valid: 8082 alone or combined with DNS + PublicTCP.
	for _, r := range []ServiceReach{
		{HostTCP: []int{8082}},
		{DNS: true, PublicTCP: []int{80, 443}, HostTCP: []int{8082}},
	} {
		if err := r.Validate(); err != nil {
			t.Fatalf("expected valid reach %+v, got %v", r, err)
		}
		if r.IsZero() {
			t.Fatalf("reach %+v with HostTCP reported IsZero=true", r)
		}
	}

	// Refused: any port other than 8082, or duplicates.
	for name, r := range map[string]ServiceReach{
		"vmctl 8083": {HostTCP: []int{8083}},
		"corpusd":    {HostTCP: []int{8086}},
		"ssh 22":     {HostTCP: []int{22}},
		"duplicate":  {HostTCP: []int{8082, 8082}},
		"zero port":  {HostTCP: []int{0}},
	} {
		err := r.Validate()
		if err == nil {
			t.Fatalf("%s: expected refusal, got nil", name)
		}
		var ref *Refusal
		if !errors.As(err, &ref) || ref.Code != CodeReachNotSupported {
			t.Fatalf("%s: got %v, want reach_not_supported", name, err)
		}
	}

	// Within checks HostTCP subset.
	withHost := ServiceReach{DNS: true, PublicTCP: []int{80, 443}, HostTCP: []int{8082}}
	noHost := ServiceReach{DNS: true, PublicTCP: []int{80, 443}}
	if !withHost.Within(withHost) || !noHost.Within(withHost) {
		t.Fatal("Within refused valid subset")
	}
	if withHost.Within(noHost) {
		t.Fatal("Within accepted HostTCP not granted by ceiling")
	}

	// Digest is unchanged when HostTCP is empty, and changes when [8082] is set.
	l1 := ServiceLaunch{
		Name: "podcast-worker-b", ImageID: "abcdfghijklmnpqrsvwxyz0123456789",
		VCPU: 6, MemMiB: 4608, DiskGiB: 8, GuestPort: 8085,
		Reach: noHost,
	}
	l2 := l1
	l2.Reach.HostTCP = []int{}
	if l1.Digest() != l2.Digest() {
		t.Fatal("empty HostTCP changed canonical digest")
	}
	l3 := l1
	l3.Reach = withHost
	if l1.Digest() == l3.Digest() {
		t.Fatal("HostTCP [8082] did not affect canonical digest")
	}
}
