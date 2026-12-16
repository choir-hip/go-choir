package vmmanager

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	sc "github.com/yusefmosiah/go-choir/internal/servicecontract"
)

func TestServiceTapPolicyWithHTTPIngress(t *testing.T) {
	tap := tapNameForVMID("service-matrix")
	guestIP := "172.16.42.2"
	healthPort := 8085

	t.Run("nil ingress preserves legacy single-sport rule", func(t *testing.T) {
		specs := serviceTapInputSpecsWithIngress(tap, guestIP, healthPort, 0)
		if len(specs) != 4 {
			t.Fatalf("want 4 INPUT rules, got %d: %v", len(specs), specs)
		}
		joined := strings.Join(specs[2], " ")
		if !strings.Contains(joined, "! --sport 8085") || strings.Contains(joined, "multiport") {
			t.Fatalf("unexpected rule 2 for nil ingress: %s", joined)
		}
	})

	t.Run("declared HTTP ingress opens only health and serving ports", func(t *testing.T) {
		fake := newFakeIPTables(t)
		hn := newFakeHostNet(t, fake, newFakeIP(nil))
		ing := &sc.ServiceHTTPIngress{GuestPort: 8008, HostPort: 18008}
		if err := hn.ensureServiceTapPolicy(tap, guestIP, healthPort, sc.ServiceReach{}, ing); err != nil {
			t.Fatalf("ensureServiceTapPolicy: %v", err)
		}
		inputRules := fake.rules("filter", "INPUT")
		fwdRules := fake.rules("filter", "FORWARD")
		var sawMultiport, sawAntiSpoof, sawNotEst, sawNotTCP, sawFwdInDrop, sawFwdOutDrop bool
		for _, s := range inputRules {
			if strings.Contains(s, "! -s 172.16.42.2/32") && strings.HasSuffix(s, "-j DROP") {
				sawAntiSpoof = true
			}
			if strings.Contains(s, "! --ctstate ESTABLISHED") && strings.HasSuffix(s, "-j DROP") {
				sawNotEst = true
			}
			if strings.Contains(s, "! -p tcp") && strings.HasSuffix(s, "-j DROP") {
				sawNotTCP = true
			}
			if strings.Contains(s, "-m multiport ! --sports 8008,8085") && strings.HasSuffix(s, "-j DROP") {
				sawMultiport = true
			}
		}
		for _, s := range fwdRules {
			if strings.Contains(s, "-i "+tap) && strings.HasSuffix(s, "-j DROP") {
				sawFwdInDrop = true
			}
			if strings.Contains(s, "-o "+tap) && strings.HasSuffix(s, "-j DROP") {
				sawFwdOutDrop = true
			}
		}
		if !sawAntiSpoof || !sawNotEst || !sawNotTCP || !sawMultiport || !sawFwdInDrop || !sawFwdOutDrop {
			t.Fatalf("missing expected tap rules: antiSpoof=%v notEst=%v notTCP=%v multiport=%v fwdIn=%v fwdOut=%v\nINPUT=%v\nFORWARD=%v",
				sawAntiSpoof, sawNotEst, sawNotTCP, sawMultiport, sawFwdInDrop, sawFwdOutDrop, inputRules, fwdRules)
		}

		// Packet-level verdicts: ESTABLISHED replies from 8085 (health) and 8008 (HTTP ingress) survive;
		// NEW connections, other TCP ports, UDP, ICMP, spoofed IPs, and FORWARD are all dropped.
		pkt := func(proto, sport, dport, state string) fakePacket {
			return fakePacket{in: tap, src: guestIP, dst: "172.16.42.1", proto: proto, sport: sport, dport: dport, state: state}
		}
		for _, allowed := range []fakePacket{
			pkt("tcp", "8085", "51234", "ESTABLISHED"),
			pkt("tcp", "8008", "51235", "ESTABLISHED"),
		} {
			if v := fake.verdict("INPUT", allowed); v == "DROP" {
				t.Errorf("expected reply %+v to pass INPUT, got DROP", allowed)
			}
		}
		for _, dropped := range []fakePacket{
			pkt("tcp", "8008", "51235", "NEW"),
			pkt("tcp", "8085", "51234", "NEW"),
			pkt("tcp", "8080", "51236", "ESTABLISHED"),
			pkt("tcp", "22", "51237", "ESTABLISHED"),
			pkt("udp", "8008", "53", "ESTABLISHED"),
			pkt("icmp", "", "", "ESTABLISHED"),
			{in: tap, src: "127.0.0.1", dst: "172.16.42.1", proto: "tcp", sport: "8008", dport: "51235", state: "ESTABLISHED"},
		} {
			if v := fake.verdict("INPUT", dropped); v != "DROP" {
				t.Errorf("expected packet %+v to be DROPPED on INPUT, got %s", dropped, v)
			}
		}
		if v := fake.verdict("FORWARD", pkt("tcp", "8008", "443", "ESTABLISHED")); v != "DROP" {
			t.Errorf("expected FORWARD from service tap to be DROPPED, got %s", v)
		}

		// Idempotent re-apply adds no duplicates.
		nBefore := len(inputRules)
		if err := hn.ensureServiceTapPolicy(tap, guestIP, healthPort, sc.ServiceReach{}, ing); err != nil {
			t.Fatalf("second ensureServiceTapPolicy: %v", err)
		}
		if len(fake.rules("filter", "INPUT")) != nBefore {
			t.Fatalf("re-apply duplicated INPUT rules: before=%d after=%d", nBefore, len(fake.rules("filter", "INPUT")))
		}
	})

	t.Run("port ordering normalized when serving port is above health port", func(t *testing.T) {
		specs := serviceTapInputSpecsWithIngress(tap, guestIP, healthPort, 9090)
		joined := strings.Join(specs[2], " ")
		if !strings.Contains(joined, "--sports 8085,9090") {
			t.Fatalf("expected sorted ports 8085,9090, got: %s", joined)
		}
	})

	t.Run("invalid ingress fails closed to total tap close", func(t *testing.T) {
		bad := &sc.ServiceHTTPIngress{GuestPort: healthPort, HostPort: 18008}
		rs := serviceTapPolicyWithIngress(tap, guestIP, healthPort, sc.ServiceReach{}, bad)
		if len(rs.input) != 1 {
			t.Fatalf("expected single total-close INPUT rule for colliding ingress port, got %v", rs.input)
		}
		joined := strings.Join(rs.input[0], " ")
		if !strings.Contains(joined, "-i "+tap) || !strings.HasSuffix(joined, "-j DROP") || strings.Contains(joined, "--sport") {
			t.Fatalf("unexpected total-close INPUT rule: %s", joined)
		}
		if len(rs.filterFwd) != 2 {
			t.Fatalf("expected FORWARD drop rules on total close, got %v", rs.filterFwd)
		}
	})
}

func pickFreeLoopbackPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port
}

func TestServiceIngressForwarderLoopbackLifecycle(t *testing.T) {
	backend1 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "backend-1:"+r.URL.Path)
	}))
	defer backend1.Close()
	backend2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "backend-2:"+r.URL.Path)
	}))
	defer backend2.Close()

	mgr := newServiceIngressManager()
	defer mgr.StopAll()

	hostPort := pickFreeLoopbackPort(t)
	if err := mgr.Ensure("service-matrix", hostPort, backend1.Listener.Addr().String()); err != nil {
		t.Fatalf("Ensure backend1: %v", err)
	}

	// Verify loopback-only binding.
	mgr.mu.Lock()
	fwd := mgr.byVM["service-matrix"]
	mgr.mu.Unlock()
	if fwd == nil {
		t.Fatal("forwarder not registered")
	}
	if addr := fwd.ln.Addr().(*net.TCPAddr); !addr.IP.Equal(net.ParseIP("127.0.0.1")) || addr.Port != hostPort {
		t.Fatalf("expected 127.0.0.1:%d, got %s", hostPort, addr)
	}

	client := &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	get := func(path string) string {
		t.Helper()
		resp, err := client.Get(fmt.Sprintf("http://127.0.0.1:%d%s", hostPort, path))
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		defer resp.Body.Close()
		b, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		return string(b)
	}

	if got := get("/_matrix/client/versions"); got != "backend-1:/_matrix/client/versions" {
		t.Fatalf("got %q, want backend-1", got)
	}

	// Another VM cannot steal the same hostPort.
	if err := mgr.Ensure("service-other", hostPort, backend2.Listener.Addr().String()); err == nil {
		t.Fatal("expected hostPort collision error across distinct VMs")
	}
	// Invalid ports and empty target refused.
	if err := mgr.Ensure("service-bad", 80, backend1.Listener.Addr().String()); err == nil {
		t.Fatal("expected error for privileged port")
	}
	if err := mgr.Ensure("service-bad", pickFreeLoopbackPort(t), ""); err == nil {
		t.Fatal("expected error for empty target")
	}

	// Open a persistent raw TCP connection to backend1, then retarget to backend2 (simulating guest IP change on relaunch).
	holdConn, err := net.DialTimeout("tcp4", fmt.Sprintf("127.0.0.1:%d", hostPort), time.Second)
	if err != nil {
		t.Fatalf("dial holdConn: %v", err)
	}
	defer holdConn.Close()

	if err := mgr.Ensure("service-matrix", hostPort, backend2.Listener.Addr().String()); err != nil {
		t.Fatalf("Ensure retarget backend2: %v", err)
	}
	// Listener must stay bound and immediately serve backend2.
	if got := get("/_matrix/client/versions"); got != "backend-2:/_matrix/client/versions" {
		t.Fatalf("after retarget got %q, want backend-2", got)
	}
	// Hold connection to old backend must be closed promptly.
	_ = holdConn.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, 1)
	if _, err := holdConn.Read(buf); err == nil {
		t.Fatal("expected stale connection to old backend to be closed on retarget")
	}

	// Stop closes listener cleanly; subsequent dials must fail.
	mgr.Stop("service-matrix")
	if conn, err := net.DialTimeout("tcp4", fmt.Sprintf("127.0.0.1:%d", hostPort), 300*time.Millisecond); err == nil {
		_ = conn.Close()
		t.Fatal("listener still accepting after Stop")
	}
}
