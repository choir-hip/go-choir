// Package siteforward is the wire contract between home's proxy and a site's
// vmctl for a request that a browser sent to a computer that runs on that site.
//
// The proxy authenticates the person, sets the identity headers itself, and
// signs (site, computer, placement epoch, time, nonce, method, guest path,
// query, identity) with its forwarding key. The site's vmctl holds only the
// public half. It verifies the signature, the freshness and the nonce, then
// checks its own record: the computer runs HERE at exactly that epoch. Only then
// does it reach the guest, at the address its own record holds. Nothing in the
// request chooses where it goes.
//
// The forwarding key is not the instruction key (internal/vmctl, site_instruction.go):
// that one starts and stops computers and the proxy never holds it; this one can
// only reach a computer the site already runs at the epoch it names, as the
// person the proxy vouches for, which is what the proxy can already do locally.
package siteforward

import (
	"crypto/ed25519"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/yusefmosiah/go-choir/internal/hostauth"
	"github.com/yusefmosiah/go-choir/internal/placement"
)

// Prefix is where a site's vmctl serves forwards. The signed path is the guest's
// path, without it.
const Prefix = "/internal/site/forward"

const (
	HeaderSite      = "X-Choir-Site-Id"
	HeaderComputer  = "X-Choir-Site-Computer"
	HeaderEpoch     = "X-Choir-Site-Epoch"
	HeaderTime      = "X-Choir-Site-Time"
	HeaderNonce     = "X-Choir-Site-Nonce"
	HeaderKey       = "X-Choir-Site-Key"
	HeaderSignature = "X-Choir-Site-Signature"

	// StaleHeader is set on the 409 of a site that does not run the computer at
	// the signed epoch; home re-reads its placements.
	StaleHeader = "X-Choir-Site-Stale"

	// Skew is how far the site's clock and home's may differ.
	Skew = 30 * time.Second

	signContext = "choir-site-forward/v1"
)

// Typed kinds of a refusal (the `kind` of the answer).
const (
	KindForbidden   = "forbidden"
	KindStarting    = "site_starting"
	KindStale       = "route_stale"
	KindUnavailable = "computer_unavailable"
	KindBadPath     = "bad_path"
)

// Headers are the headers the signature adds. A client or a guest can set none of
// them: the proxy strips them on the way in and again before it signs.
var Headers = []string{HeaderSite, HeaderComputer, HeaderEpoch, HeaderTime, HeaderNonce, HeaderKey, HeaderSignature}

// StripFromGuest is every header removed before a request reaches a guest: the
// identity headers only the proxy may set (the proxy's clientIdentityHeaders),
// its carriers to the reverse proxy, the credentials a browser holds, the site
// headers above. The forwarding headers (X-Forwarded-For and the rest) pass as
// the proxy sent them, as they do to a local guest; the site derives its upstream
// from its own record and reads none of them. The proxy's
// tests check that this list covers its own.
var StripFromGuest = append([]string{
	"X-Authenticated-User", "X-Authenticated-Email", "X-Authenticated-Scopes", "X-Authenticated-Computer",
	"X-User-Id", "X-User-Name", "X-Forwarded-User", "X-Remote-User", "X-Auth-User", "X-Internal-Caller",
	hostauth.Header, hostauth.MarkerHeader, hostauth.IssuerHeader,
	"X-Internal-Updater", "X-Choir-Operator", "X-Choir-Operator-Token", "X-Choir-Platform-Operator",
	"X-Choir-Lifecycle-Caller", "X-Choir-Capsule",
	placement.HeaderAdmittedEpoch, placement.HeaderAdmittedSite, "X-Choir-Relayed-Site", "X-Choir-Relayed-Guest",
	"X-Proxy-Trusted-User", "X-Proxy-Trusted-Email", "X-Proxy-Trusted-Scopes", "X-Resolved-Autoputer-URL",
	"X-Proxy-Original-Escaped-Path", "X-Proxy-Original-Raw-Query", "X-Original-Path", "X-Original-RawQuery",
	"Authorization", "Cookie", "Proxy-Authorization", "Proxy-Connection",
}, Headers...)

// Canonical is the message that is signed.
func Canonical(site, computer string, epoch int64, ts, nonce, method, escapedPath, rawQuery string, h http.Header) []byte {
	return []byte(strings.Join([]string{
		signContext, site, computer, strconv.FormatInt(epoch, 10), ts, nonce,
		method, escapedPath, rawQuery,
		h.Get("X-Authenticated-User"), h.Get("X-Authenticated-Email"), h.Get("X-Authenticated-Scopes"),
	}, "\n"))
}

// Sign sets the site headers on h, signing the guest path (not the prefixed one).
func Sign(key ed25519.PrivateKey, keyID, site, computer string, epoch int64, method, escapedPath, rawQuery string, h http.Header, now time.Time, nonce string) {
	ts := strconv.FormatInt(now.Unix(), 10)
	sig := ed25519.Sign(key, Canonical(site, computer, epoch, ts, nonce, method, escapedPath, rawQuery, h))
	h.Set(HeaderSite, site)
	h.Set(HeaderComputer, computer)
	h.Set(HeaderEpoch, strconv.FormatInt(epoch, 10))
	h.Set(HeaderTime, ts)
	h.Set(HeaderNonce, nonce)
	if keyID != "" {
		h.Set(HeaderKey, keyID)
	}
	h.Set(HeaderSignature, base64.RawURLEncoding.EncodeToString(sig))
}

// Forward is a verified request: who it is for, at which epoch, and the guest path.
type Forward struct {
	ComputerID string
	Epoch      int64
	Path       string // escaped, without Prefix
	RawQuery   string
}

// Refusal is a request the verifier will not pass. Every cryptographic or
// request-shape refusal is the same bare 403 (no oracle for a guesser).
type Refusal struct {
	Status     int
	Kind       string
	RetryAfter int
}

var forbidden = &Refusal{Status: http.StatusForbidden, Kind: KindForbidden}

// Verifier is a site's side. A verifier with no key refuses everything.
type Verifier struct {
	pub    ed25519.PublicKey
	siteID string
	// Now defaults to time.Now.
	Now func() time.Time
	// NotBefore refuses a request signed before this moment plus the skew: the
	// nonces are in memory only, so a restart forgets them, and a request captured
	// before it must not be replayable after it.
	NotBefore time.Time

	seen *nonceSet
}

// NewVerifier returns the verifier of the site siteID for requests signed by pub.
func NewVerifier(pub ed25519.PublicKey, siteID string) *Verifier {
	return &Verifier{pub: pub, siteID: siteID, Now: time.Now, seen: &nonceSet{max: 65536, m: map[string]time.Time{}}}
}

// Verify checks the signature, the freshness, the site and the nonce of r, whose
// path must be under Prefix. It does not check the placement: the site does.
func (v *Verifier) Verify(r *http.Request) (*Forward, *Refusal) {
	if v == nil || len(v.pub) != ed25519.PublicKeySize || v.siteID == "" {
		return nil, forbidden
	}
	g := r.Header.Get
	epoch, err := strconv.ParseInt(g(HeaderEpoch), 10, 64)
	if err != nil || epoch < 1 {
		return nil, forbidden
	}
	secs, err := strconv.ParseInt(g(HeaderTime), 10, 64)
	if err != nil {
		return nil, forbidden
	}
	now := v.Now()
	if d := now.Sub(time.Unix(secs, 0)); d > Skew || d < -Skew {
		return nil, forbidden
	}
	sig, err := base64.RawURLEncoding.DecodeString(g(HeaderSignature))
	if err != nil || g(HeaderSite) != v.siteID || g(HeaderComputer) == "" || g(HeaderNonce) == "" {
		return nil, forbidden
	}
	escaped := r.URL.EscapedPath()
	if escaped != Prefix && !strings.HasPrefix(escaped, Prefix+"/") {
		return nil, forbidden
	}
	guestPath := strings.TrimPrefix(escaped, Prefix)
	msg := Canonical(g(HeaderSite), g(HeaderComputer), epoch, g(HeaderTime), g(HeaderNonce), r.Method, guestPath, r.URL.RawQuery, r.Header)
	if !ed25519.Verify(v.pub, msg, sig) {
		return nil, forbidden
	}
	// Past this point the proxy signed it: a path it should not have signed is a
	// refusal of the shape, not of the person.
	if !cleanGuestPath(guestPath) {
		return nil, &Refusal{Status: http.StatusBadRequest, Kind: KindBadPath}
	}
	if !v.NotBefore.IsZero() && secs <= v.NotBefore.Add(Skew).Unix() {
		return nil, &Refusal{Status: http.StatusServiceUnavailable, Kind: KindStarting, RetryAfter: int(Skew / time.Second)}
	}
	if !v.seen.add(g(HeaderNonce), now, 2*Skew) {
		return nil, forbidden
	}
	return &Forward{ComputerID: g(HeaderComputer), Epoch: epoch, Path: guestPath, RawQuery: r.URL.RawQuery}, nil
}

// cleanGuestPath is true for an absolute path with no dot segment, decoded or not.
func cleanGuestPath(p string) bool {
	if !strings.HasPrefix(p, "/") || strings.ContainsAny(p, "\\\x00") {
		return false
	}
	low := strings.ToLower(p)
	for _, seg := range strings.Split(low, "/") {
		switch seg {
		case ".", "..", "%2e", "%2e%2e", ".%2e", "%2e.":
			return false
		}
	}
	return true
}

// LoadSigningKey reads the proxy's forwarding key: a PKCS#8 PEM Ed25519 key.
func LoadSigningKey(raw []byte) (ed25519.PrivateKey, error) {
	block, _ := pem.Decode(raw)
	if block == nil || block.Type != "PRIVATE KEY" {
		return nil, errors.New("not a PEM PKCS#8 private key")
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, err
	}
	key, ok := parsed.(ed25519.PrivateKey)
	if !ok {
		return nil, errors.New("not an Ed25519 key")
	}
	return key, nil
}

// nonceSet remembers the nonces of the window. Expired ones are dropped from
// the front on every add, so the cost of an add does not grow with the set and
// a full set means max live nonces inside one window, not a stale backlog.
type nonceSet struct {
	mu    sync.Mutex
	max   int
	m     map[string]time.Time
	order []nonceAt
}

type nonceAt struct {
	nonce string
	at    time.Time
}

func (s *nonceSet) add(nonce string, now time.Time, window time.Duration) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for len(s.order) > 0 && now.Sub(s.order[0].at) > window {
		if t, ok := s.m[s.order[0].nonce]; ok && t.Equal(s.order[0].at) {
			delete(s.m, s.order[0].nonce)
		}
		s.order = s.order[1:]
	}
	if len(s.order) == 0 {
		s.order = nil
	}
	if _, ok := s.m[nonce]; ok {
		return false
	}
	if len(s.m) >= s.max {
		return false // max live nonces inside one window: refuse rather than forget
	}
	s.m[nonce] = now
	s.order = append(s.order, nonceAt{nonce, now})
	return true
}
