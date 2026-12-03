// Package guestident is the one place that turns a request into a guest
// identity (station R1 of docs/design/multi-host-2026-12-02.md, relayed guest
// identity; docs/reference/COLD-MOVE.md "What home must accept from a relayed
// guest").
//
// A guest is one of two things at a home service:
//
//   - local: a computer on home's own host. It is known by the source address
//     of its connection, which the host's per-tap anti-spoof rule
//     (internal/vmmanager/hostfirewall.go, tapInputDropSpec) makes
//     unforgeable. Identity.Site is "".
//   - relayed: a computer on another site, whose call reached home through that
//     site's relay and home's ingress (internal/siterelay). It is known by the
//     pair (site, address): the ingress sets X-Choir-Relayed-Site and
//     X-Choir-Relayed-Guest after it has verified the site's signature, and
//     the address is the one the site's relay saw. Two sites hand out the same
//     address pools, so an address alone is never a key: every lookup of a
//     guest is by (site, address) (Identity.Key).
//
// How a service knows the pair is the ingress's and not a caller's. The
// ingress is the only process that dials the services from home's tunnel
// address (BindIP in internal/siterelay/ingress.go); the services read the
// pair only from a connection whose peer is that address (IngressIP). Who
// could present that peer address, and why none can forge it:
//
//   - a guest on home: its packets are dropped at its tap unless their source
//     is its own address (the anti-spoof rule above), so it cannot send from
//     the tunnel address; it is refused here (ErrForged) if it sends the
//     headers from its own;
//   - a guest or host on a site: its packets enter home over the tunnel, where
//     WireGuard accepts only the peer's own tunnel address as their source
//     and the fence admits nothing but the five ingress ports, never a
//     service's port, so a call from a site reaches a service only through the
//     ingress, which signs and rewrites it;
//   - a process on home: it can bind the tunnel address, but home's own
//     processes already hold home's authority (they could read the host
//     credential), and such a caller still has to name a (site, address) that
//     binds to a computer placed on that site (the lookups check it);
//   - the public internet: it reaches the proxy through the edge from loopback
//     with the headers it chose; a loopback peer is not the ingress, so the
//     headers are not believed (and the routes that refuse a relayed caller
//     see them present and refuse too, placement.Relayed).
//
// The address is configuration (EnvIngressIP, set by the seam module from its
// one homeAddress option); a test binary may set another with
// SetIngressIPForTest. A service with none configured believes no pair (fail
// closed): it never believes the headers from anyone else.
package guestident

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strings"
	"sync/atomic"
	"testing"
)

// The headers the ingress sets (internal/siterelay aliases these).
const (
	HeaderSite  = "X-Choir-Relayed-Site"
	HeaderGuest = "X-Choir-Relayed-Guest" // "<site>/<address>"
)

// EnvIngressIP names the ingress's source address: home's tunnel address. The
// seam module (nix/choir-site-seam.nix) sets it on every home service from its
// one option, homeAddress, which is also the address the ingress binds, so the
// two cannot differ. Unset, unparsable, loopback or unspecified means no
// ingress is configured and no connection is believed to be one: a relayed pair
// is never believed (fail closed). Loopback is a credential on Node B
// (docs/problems/loopback-is-a-credential-2026-10-14.md) and is never the
// ingress's address.
const EnvIngressIP = "CHOIR_RELAY_INGRESS_IP"

// ExampleIngressIP is the seam module's default homeAddress, for tests; no
// production path uses it.
const ExampleIngressIP = "10.66.0.1"

var (
	ingressIP  atomic.Pointer[net.IP]
	ingressSet atomic.Bool
)

var (
	// ErrForged: the relayed headers came on a connection that is not the
	// ingress's, from a peer that could be a guest.
	ErrForged = errors.New("relayed identity headers on a connection that is not the relay ingress")
	// ErrMalformed: the connection is the ingress's but the pair is absent,
	// inconsistent or not an address.
	ErrMalformed = errors.New("relayed identity is missing or malformed")
)

// PublicationRefusalCode is the refusal of the proxy's publication route for a
// guest on another site; the ingress door and the proxy both answer it.
const PublicationRefusalCode = "relayed_publication_unsupported"

// PublicationRefusalMessage says why: the publish path fetches the document
// and revision from the computer, and home cannot reach a computer on another
// site.
const PublicationRefusalMessage = "publishing from a computer on another site is not supported yet: home fetches the document from the computer's own address and cannot reach a computer on another site"

// Refusal is the code of a refusal in a response body.
const RefusalCode = "relayed_identity_refused"

// Identity is who a guest is to a home service.
type Identity struct {
	// Site is "" for a guest on home, else the relaying site's id.
	Site string
	// Address is the guest's address on its own site's network (a bare IP);
	// "" for a caller that is not a guest on a tap (loopback, a socket).
	Address string
}

// Relayed reports a guest on another site.
func (i Identity) Relayed() bool { return i.Site != "" }

// Key is the one string a guest is keyed by in a pin or a map: the bare
// address for a local guest, "<site>/<address>" for a relayed one. A bare IP
// never contains "/", so no two sites' guests and no local guest share a key.
func (i Identity) Key() string {
	if i.Site == "" {
		return i.Address
	}
	return i.Site + "/" + i.Address
}

// LocalGuest reports a tap-sourced guest on home with an address.
func (i Identity) LocalGuest() bool { return i.Site == "" && i.Address != "" }

// IngressIP is the configured source address of the ingress, or nil. The
// answer, nil included, is taken once from the environment and kept: no lookup
// per request.
func IngressIP() net.IP {
	if ingressSet.Load() {
		if p := ingressIP.Load(); p != nil {
			return *p
		}
		return nil
	}
	raw, present := lookupEnv(EnvIngressIP)
	if !present && testing.Testing() {
		raw = ExampleIngressIP // a test binary with nothing configured
	}
	ip := net.ParseIP(strings.TrimSpace(raw))
	if ip != nil && (ip.IsLoopback() || ip.IsUnspecified()) {
		ip = nil
	}
	if ip != nil {
		ingressIP.Store(&ip)
	} else {
		ingressIP.Store(nil)
	}
	ingressSet.Store(true)
	return ip
}

// SetIngressIPForTest sets the ingress address in a test binary only; nil
// configures none. A test that runs a real ingress in-process on loopback sets
// it to loopback. Unset in a test binary, the ingress is ExampleIngressIP.
func SetIngressIPForTest(ip net.IP) (restore func()) {
	if !testing.Testing() {
		panic("guestident: SetIngressIPForTest outside a test binary")
	}
	oldP, oldSet := ingressIP.Load(), ingressSet.Load()
	if ip == nil {
		ingressIP.Store(nil)
	} else {
		ingressIP.Store(&ip)
	}
	ingressSet.Store(true)
	return func() { ingressIP.Store(oldP); ingressSet.Store(oldSet) }
}

// PeerHost is the host part of the connection's source address, "" for an
// in-process call or a unix socket.
func PeerHost(r *http.Request) string {
	addr := strings.TrimSpace(r.RemoteAddr)
	if addr == "" || addr == "@" || strings.HasPrefix(addr, "/") {
		return ""
	}
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		host = addr
	}
	return host
}

func fromIngress(r *http.Request) bool {
	ip := net.ParseIP(PeerHost(r))
	return ip != nil && ip.Equal(IngressIP())
}

func hasHeaders(r *http.Request) bool {
	return len(r.Header.Values(HeaderSite)) > 0 || len(r.Header.Values(HeaderGuest)) > 0
}

// Resolve is the one rule. It never reads the headers of a connection that is
// not the ingress's.
//
//   - peer is the ingress: the pair must be present, single-valued, the guest
//     "<site>/<address>" with the same site and an IP address; else
//     ErrMalformed. The identity is relayed.
//   - peer is anything else, with the headers present: a loopback, socket or
//     in-process peer is a host service that was handed a header it did not
//     write (the public path forwards what a browser sent): the headers are
//     ignored and the identity is local with no address. Any other peer is
//     a guest, or something on a network, setting a header it must not:
//     ErrForged.
//   - no headers: local. Address is the peer's host unless it is loopback, a
//     socket or in-process (then ""), as vmctl's guestRemoteAddrHost always
//     answered.
func Resolve(r *http.Request) (Identity, error) {
	if r == nil {
		return Identity{}, nil
	}
	peer := PeerHost(r)
	if fromIngress(r) {
		sites, guests := r.Header.Values(HeaderSite), r.Header.Values(HeaderGuest)
		if len(sites) != 1 || len(guests) != 1 {
			return Identity{}, ErrMalformed
		}
		site, guest := strings.TrimSpace(sites[0]), strings.TrimSpace(guests[0])
		raw, ok := strings.CutPrefix(guest, site+"/")
		addr, valid := CanonicalAddress(raw)
		if site == "" || !ok || len(site) > 64 || strings.Contains(site, "/") || !valid {
			return Identity{}, ErrMalformed
		}
		return Identity{Site: site, Address: addr}, nil
	}
	ip := net.ParseIP(peer)
	if peer == "" || (ip != nil && ip.IsLoopback()) {
		return Identity{}, nil
	}
	if hasHeaders(r) {
		return Identity{}, ErrForged
	}
	if addr, ok := CanonicalAddress(peer); ok {
		peer = addr
	}
	return Identity{Address: peer}, nil
}

type ctxKey struct{}

// WithIdentity stores the identity a request resolved to.
func WithIdentity(ctx context.Context, id Identity) context.Context {
	return context.WithValue(ctx, ctxKey{}, id)
}

// FromContext is the identity Middleware stored; ok is false when none was.
func FromContext(ctx context.Context) (Identity, bool) {
	id, ok := ctx.Value(ctxKey{}).(Identity)
	return id, ok
}

// RequestContext is r's context carrying its identity: the one Middleware
// stored, else the one Resolve answers now. A check that has only a context
// (the epoch fence's site check) takes it from here when it can reach the
// request, so it does not depend on the wrapper having run; a request whose pair
// does not resolve carries none (the wrapper refuses it, and a caller that
// reached a handler without the wrapper gets no relayed standing).
func RequestContext(r *http.Request) context.Context {
	if _, ok := FromContext(r.Context()); ok {
		return r.Context()
	}
	if id, err := Resolve(r); err == nil {
		return WithIdentity(r.Context(), id)
	}
	return r.Context()
}

// Middleware resolves every request once, refuses a forged or malformed pair
// with a typed 403 before any route runs, and stores the identity in the
// request context for the checks that have only a context (the epoch fence's
// site check). internal/server.NewServer wraps every service in it.
func Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, err := Resolve(r)
		if err != nil {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("X-Choir-Refusal", RefusalCode)
			w.WriteHeader(http.StatusForbidden)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "relayed identity refused", "code": RefusalCode})
			return
		}
		next.ServeHTTP(w, r.WithContext(WithIdentity(r.Context(), id)))
	})
}

// GuestPools are the address blocks guests are given (vmmanager's allocator;
// the seam module's guestPools). The ingress address is never inside one.
var GuestPools = []string{"10.200.0.0/13", "10.208.0.0/13", "172.16.0.0/12"}

// ValidateConfigured is the startup check: a configured ingress address inside
// any pool is an error (a guest could then hold the address the services trust
// as the ingress's), and so is a pool that is not a CIDR block. With no ingress
// configured there is nothing to refuse.
func ValidateConfigured(pools ...string) error {
	var blocks []netip.Prefix
	for _, p := range pools {
		b, err := netip.ParsePrefix(p)
		if err != nil {
			return fmt.Errorf("guestident: guest pool %q is not a CIDR block: %w", p, err)
		}
		blocks = append(blocks, b.Masked())
	}
	ip := IngressIP()
	if ip == nil {
		return nil
	}
	addr, ok := netip.AddrFromSlice(ip)
	if !ok {
		return fmt.Errorf("guestident: the ingress address %v is not usable", ip)
	}
	addr = addr.Unmap()
	for _, b := range blocks {
		if b.Contains(addr) {
			return fmt.Errorf("guestident: the ingress address %s is inside the guest pool %s: a guest could hold it", addr, b)
		}
	}
	return nil
}

// CanonicalAddress is the one spelling of an IP address: IPv4-mapped IPv6 is
// IPv4, IPv6 is lower-case and compressed, and a zone, leading zeros, a prefix
// length or anything that is not a bare address is refused.
func CanonicalAddress(s string) (string, bool) {
	a, err := netip.ParseAddr(strings.TrimSpace(s))
	if err != nil || a.Zone() != "" {
		return "", false
	}
	return a.Unmap().String(), true
}

var lookupEnv = os.LookupEnv
