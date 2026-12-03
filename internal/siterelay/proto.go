// Package siterelay is the home seam of the multi-host design (station N2,
// docs/design/multi-host-2026-12-02.md section 1.1): the relay a site runs so
// that its guests reach the home's services at the five ports their kernel
// arguments already name, and the ingress home runs to receive what a relay
// sends over the private tunnel.
//
// Two halves, one wire format:
//
//   - The relay (a site that is not home) listens on 127.0.0.1 at the five
//     ports. The host's per-tap NAT already sends <tap host address>:<port>
//     to 127.0.0.1:<port> (internal/vmmanager hostfirewall.go), so the
//     guest's arguments and image do not change. The relay signs each request
//     with the site's key and forwards it to the ingress over the tunnel.
//   - The ingress (home) listens on the home's tunnel address only, at the
//     five ports plus IngressPortOffset. It verifies the signature, refuses a
//     site that is not active or whose key is not the enrolled one, strips
//     every relay header a guest could have supplied, sets the two headers it
//     has verified, and forwards to the service on the home's loopback from
//     the tunnel address, never from loopback itself (loopback is a
//     credential on Node B, docs/problems/loopback-is-a-credential-2026-10-14.md).
//
// What a relayed call is at home (station R1, written 2026-12-03; N2 left every
// service judging a caller by its source address, which for a relayed call is
// the tunnel address, no guest and no computer). Now:
//
//   - The ingress dials a service from its own tunnel address (BindIP) and sets
//     X-Choir-Relayed-Site and X-Choir-Relayed-Guest after verifying the
//     site's signature; StripRelayHeaders removes every header under the
//     X-Choir-Relay prefix (the ones a guest or a site could have set) from
//     the outgoing request first (ingress.go, the Rewrite function), so only
//     the two the ingress itself writes arrive.
//   - Each service (internal/server.NewServer, internal/guestident) believes
//     the pair only from a connection whose source is that tunnel address, and
//     refuses the same headers from any other guest. A relayed guest is the pair
//     (site, address); vmctl binds it to a computer only while that computer's
//     placement serves the site (placement.ServesRelayed), corpusd and the
//     gateway check the site against the placement behind every credential.
//   - The ingress relays only the routes of routes.go, per service, and refuses
//     the rest at the door.
//
// Not relayed on purpose: CONNECT, TRACE, and any request that asks to
// upgrade the connection. The five services' guest routes are plain HTTP
// request and response (server-sent events are a streamed response); the
// only WebSocket upgrader (internal/proxy/handlers.go:200) serves browsers on
// the public path, which does not come through a relay.
package siterelay

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/guestident"
)

// Ports are the five home services a guest's kernel arguments name
// (internal/vmmanager/manager.go: proxy 8082, vmctl 8083, gateway 8084,
// corpusd 8086, maild 8087). A test reads manager.go and fails if they differ.
var Ports = []int{8082, 8083, 8084, 8086, 8087}

// IngressPortOffset: home's services bind the wildcard address on several of
// these ports, so the ingress cannot share them on the tunnel address; it
// listens at port + offset. Only these five ports are open on the tunnel.
const IngressPortOffset = 10000

// IngressPort is the tunnel-side port for a service port.
func IngressPort(servicePort int) int { return servicePort + IngressPortOffset }

// Headers set by the relay and consumed (and removed) by the ingress.
const (
	HeaderSite      = "X-Choir-Relay-Site"
	HeaderKey       = "X-Choir-Relay-Key"
	HeaderTime      = "X-Choir-Relay-Time"
	HeaderNonce     = "X-Choir-Relay-Nonce"
	HeaderGuest     = "X-Choir-Relay-Guest"
	HeaderSignature = "X-Choir-Relay-Signature"
)

// Headers the ingress sets on the request to a home service, after
// verification. Nothing else with the prefix reaches a service.
const (
	HeaderRelayedSite = guestident.HeaderSite
	// HeaderRelayedGuest is "<site>/<address>": the address the site saw the
	// guest at. Every site's guests come from the same pools as home's own, so
	// a bare address would collide with a home guest's; the site prefix
	// namespaces it. NO home service may treat it as a home guest address, or
	// compare it with an address it holds for a home computer. Every service
	// reads the two as a (site, address) pair, and only through
	// internal/guestident, which believes them only from a connection whose
	// peer is the ingress's source address (BindIP).
	HeaderRelayedGuest = guestident.HeaderGuest
)

const headerPrefix = "X-Choir-Relay"

// DefaultSkew is how far a request's time may be from home's clock.
const DefaultSkew = time.Minute

// StripRelayHeaders removes every header a guest could use to impersonate the
// relay or the ingress (any name under the prefix).
func StripRelayHeaders(h http.Header) {
	for k := range h {
		if strings.HasPrefix(http.CanonicalHeaderKey(k), headerPrefix) {
			delete(h, k)
		}
	}
	// A guest-supplied forwarding chain is not carried to home: Node B's
	// own guests reach services directly, and the relay adds nothing a
	// service would start to trust.
	h.Del("X-Forwarded-For")
	h.Del("X-Forwarded-Host")
	h.Del("X-Forwarded-Proto")
	h.Del("Forwarded")
	h.Del("X-Real-Ip")
}

// KeyID is the host key id a sites row holds for a site: "ed25519:" and the
// SHA-256 of the raw public key, in hex.
func KeyID(pub ed25519.PublicKey) string {
	sum := sha256.Sum256(pub)
	return "ed25519:" + hex.EncodeToString(sum[:])
}

// ParsePrivateKeyPEM reads the PKCS#8 Ed25519 key `openssl genpkey` writes.
func ParsePrivateKeyPEM(b []byte) (ed25519.PrivateKey, error) {
	block, _ := pem.Decode(b)
	if block == nil {
		return nil, errors.New("siterelay: private key is not PEM")
	}
	k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("siterelay: private key: %w", err)
	}
	priv, ok := k.(ed25519.PrivateKey)
	if !ok {
		return nil, errors.New("siterelay: private key is not Ed25519")
	}
	return priv, nil
}

// KeyIDFromPublicPEM is the host key id of the public key `openssl pkey
// -pubout` writes.
func KeyIDFromPublicPEM(b []byte) (string, error) {
	block, _ := pem.Decode(b)
	if block == nil {
		return "", errors.New("siterelay: public key is not PEM")
	}
	k, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return "", fmt.Errorf("siterelay: public key: %w", err)
	}
	pub, ok := k.(ed25519.PublicKey)
	if !ok {
		return "", errors.New("siterelay: public key is not Ed25519")
	}
	return KeyID(pub), nil
}

// canonical is the signed text: every field length-prefixed, so no value can
// be shifted into a neighbouring field. The service is the home service's own
// port, so a request signed for vmctl is useless at the gateway's door. What
// home routes on is all here: method and target (path and query). Host is not
// carried at all: the ingress sets it to the service's own address.
//
// The BODY is not covered. The signature says which site's key stands behind
// a request, over a channel, the tunnel, that already authenticates and
// encrypts every byte between the only two peers (WireGuard, two hosts, no
// hub), so nothing between the relay and the ingress can alter a body, and a
// site that signs a request is accountable for the body it sent. A topology
// with a hub or an untrusted hop would need a body digest here; a test pins
// this claim (TestBodyIsNotCoveredBySignatureAndThatIsTheStatedDesign).
// Loopback on a site is a signing oracle for any process there that can reach
// the relay's ports: one request, one signature, by design.
func canonical(site, keyB64 string, service int, ts, nonce, guest, method, target string) []byte {
	var b []byte
	for _, f := range []string{"choir-home-relay-v2", site, keyB64, strconv.Itoa(service), ts, nonce, guest, method, target} {
		b = append(b, strconv.Itoa(len(f))...)
		b = append(b, ':')
		b = append(b, f...)
		b = append(b, '\n')
	}
	return b
}

// Signer signs requests with a site's key.
type Signer struct {
	SiteID string
	Key    ed25519.PrivateKey
	Now    func() time.Time // nil: time.Now
}

// Sign sets the relay headers on req for a home service, replacing any the
// request carried. req.RequestURI (or, for a client request, the URL's
// RequestURI) is what is signed; guest is the guest's source address as the
// site saw it.
func (s Signer) Sign(req *http.Request, service int, guest string) {
	StripRelayHeaders(req.Header)
	now := time.Now
	if s.Now != nil {
		now = s.Now
	}
	nonce := newNonce()
	ts := strconv.FormatInt(now().Unix(), 10)
	pub := s.Key.Public().(ed25519.PublicKey)
	keyB64 := base64.RawURLEncoding.EncodeToString(pub)
	sig := ed25519.Sign(s.Key, canonical(s.SiteID, keyB64, service, ts, nonce, guest, req.Method, requestTarget(req)))
	req.Header.Set(HeaderSite, s.SiteID)
	req.Header.Set(HeaderKey, keyB64)
	req.Header.Set(HeaderTime, ts)
	req.Header.Set(HeaderNonce, nonce)
	req.Header.Set(HeaderGuest, guest)
	req.Header.Set(HeaderSignature, base64.RawURLEncoding.EncodeToString(sig))
}

func requestTarget(req *http.Request) string {
	if req.RequestURI != "" {
		return req.RequestURI
	}
	return req.URL.RequestURI()
}

// Verified is what a good signature establishes.
type Verified struct {
	Site  string
	KeyID string
	Guest string
	Nonce string
	Time  time.Time
}

var (
	errMissing = errors.New("relay headers are missing")
	errBad     = errors.New("relay signature is not valid")
	errClock   = errors.New("relay request time is outside the allowed skew")
)

// VerifyHeaders checks the headers of req for the home service `service`
// against `now`. It proves the request was signed by the key it names; the
// caller must still check that key is the site's enrolled key and that the
// site is active.
func VerifyHeaders(req *http.Request, service int, now time.Time, skew time.Duration) (Verified, error) {
	h := req.Header
	site, keyB64, ts, nonce, guest, sigB64 := h.Get(HeaderSite), h.Get(HeaderKey), h.Get(HeaderTime), h.Get(HeaderNonce), h.Get(HeaderGuest), h.Get(HeaderSignature)
	if site == "" || keyB64 == "" || ts == "" || nonce == "" || sigB64 == "" {
		return Verified{}, errMissing
	}
	// The guest is an address, nothing else: it ends up in a header at home.
	if net.ParseIP(guest) == nil {
		return Verified{}, errBad
	}
	secs, err := strconv.ParseInt(ts, 10, 64)
	if err != nil {
		return Verified{}, errBad
	}
	t := time.Unix(secs, 0)
	if d := now.Sub(t); d > skew || d < -skew {
		return Verified{}, errClock
	}
	raw, err := base64.RawURLEncoding.DecodeString(keyB64)
	if err != nil || len(raw) != ed25519.PublicKeySize {
		return Verified{}, errBad
	}
	sig, err := base64.RawURLEncoding.DecodeString(sigB64)
	if err != nil || len(sig) != ed25519.SignatureSize {
		return Verified{}, errBad
	}
	pub := ed25519.PublicKey(raw)
	if !ed25519.Verify(pub, canonical(site, keyB64, service, ts, nonce, guest, req.Method, requestTarget(req)), sig) {
		return Verified{}, errBad
	}
	return Verified{Site: site, KeyID: KeyID(pub), Guest: guest, Nonce: nonce, Time: t}, nil
}

func newNonce() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic("siterelay: no randomness: " + err.Error())
	}
	return base64.RawURLEncoding.EncodeToString(b)
}
