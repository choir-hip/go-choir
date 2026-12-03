package guestident

import (
	"net"
	"testing"
)

// R1b: the ingress address is configuration (CHOIR_RELAY_INGRESS_IP, set by the
// seam module from its one homeAddress option), not a compiled-in default that
// can drift from it. With none configured, or one that is not usable, no
// connection is the ingress's: a relayed pair is never believed (fail closed).
func TestNoIngressConfiguredBelievesNoPair(t *testing.T) {
	restore := SetIngressIPForTest(nil)
	defer restore()
	if IngressIP() != nil {
		t.Fatalf("IngressIP = %v, want none", IngressIP())
	}
	r := req(ExampleIngressIP+":1", map[string]string{HeaderSite: "site-a", HeaderGuest: "site-a/10.200.0.2"})
	if id, err := Resolve(r); err != ErrForged {
		t.Fatalf("the would-be ingress with nothing configured: %+v %v, want ErrForged", id, err)
	}
}

func TestOnlyAUsableEnvironmentValueConfiguresTheIngress(t *testing.T) {
	for _, bad := range []string{"", "not-an-ip", "127.0.0.1", "::1", "0.0.0.0"} {
		t.Setenv(EnvIngressIP, bad)
		ingressIP.Store(nil)
		ingressSet.Store(false)
		if ip := IngressIP(); ip != nil {
			t.Errorf("%q configured the ingress as %v", bad, ip)
		}
	}
	t.Setenv(EnvIngressIP, "10.77.0.1")
	ingressIP.Store(nil)
	ingressSet.Store(false)
	if ip := IngressIP(); ip == nil || !ip.Equal(net.ParseIP("10.77.0.1")) {
		t.Fatalf("IngressIP = %v", ip)
	}
	t.Cleanup(func() { ingressIP.Store(nil); ingressSet.Store(false) })
}
