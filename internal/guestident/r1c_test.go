package guestident

import (
	"net"
	"testing"
)

// R1c failure list: the ingress address is never inside a guest pool (startup
// refusal); addresses have one spelling; the unset answer is cached.

func TestAConfiguredIngressInsideAGuestPoolIsRefused(t *testing.T) {
	for _, in := range []string{"10.200.0.1", "10.215.255.1", "172.16.0.1", "172.31.0.9"} {
		restore := SetIngressIPForTest(net.ParseIP(in))
		if err := ValidateConfigured(GuestPools...); err == nil {
			t.Errorf("%s is inside a guest pool and was accepted", in)
		}
		restore()
	}
	restore := SetIngressIPForTest(net.ParseIP("10.66.0.1"))
	defer restore()
	if err := ValidateConfigured(GuestPools...); err != nil {
		t.Errorf("10.66.0.1: %v", err)
	}
	restore2 := SetIngressIPForTest(nil)
	defer restore2()
	if err := ValidateConfigured(GuestPools...); err != nil {
		t.Errorf("no ingress configured: %v", err)
	}
	if err := ValidateConfigured("not-a-cidr"); err == nil {
		t.Error("a bad pool was accepted")
	}
}

func TestAddressesHaveOneSpelling(t *testing.T) {
	for in, want := range map[string]string{
		"10.200.0.2":                "10.200.0.2",
		"::ffff:10.200.0.2":         "10.200.0.2",
		"2001:0db8:0000:0000::0001": "2001:db8::1",
		"2001:DB8::1":               "2001:db8::1",
	} {
		got, ok := CanonicalAddress(in)
		if !ok || got != want {
			t.Errorf("CanonicalAddress(%q) = %q %v, want %q", in, got, ok, want)
		}
	}
	for _, bad := range []string{"", "10.200.0", "010.200.0.2", "fe80::1%eth0", "10.200.0.2/32", "x"} {
		if got, ok := CanonicalAddress(bad); ok {
			t.Errorf("CanonicalAddress(%q) = %q, want refused", bad, got)
		}
	}
	// Resolve gives the canonical spelling, so two spellings never make two guests.
	ing := ExampleIngressIP + ":1"
	a, err := Resolve(req(ing, map[string]string{HeaderSite: "site-a", HeaderGuest: "site-a/::ffff:10.200.0.2"}))
	if err != nil || a.Address != "10.200.0.2" || a.Key() != "site-a/10.200.0.2" {
		t.Fatalf("mapped relayed address: %+v %v", a, err)
	}
	l, err := Resolve(req("[::ffff:10.200.0.2]:5000", nil))
	if err != nil || l.Address != "10.200.0.2" {
		t.Fatalf("mapped local address: %+v %v", l, err)
	}
}

func TestTheUnsetAnswerIsCached(t *testing.T) {
	calls := 0
	old := lookupEnv
	lookupEnv = func(string) (string, bool) { calls++; return "", false }
	defer func() { lookupEnv = old; ingressIP.Store(nil); ingressSet.Store(false) }()
	ingressIP.Store(nil)
	ingressSet.Store(false)
	// A real service has no test default: simulate by a set-but-empty value.
	lookupEnv = func(string) (string, bool) { calls++; return "", true }
	for i := 0; i < 5; i++ {
		if IngressIP() != nil {
			t.Fatal("an empty value configured an ingress")
		}
	}
	if calls != 1 {
		t.Fatalf("the environment was read %d times, want once", calls)
	}
}
