package proxy

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/yusefmosiah/go-choir/internal/placement"
)

// The wire contract between the home's proxy and a site's edge (station P3).
//
// The home proxy authenticates the client, sets the identity headers itself,
// and signs (site, computer, epoch, time, nonce, method, path, query,
// identity) with its site key. The site's edge verifies the signature against
// the home's public key, checks the request is for it, checks the computer is
// placed on it at that epoch, and only then reaches the guest. A client or a
// guest can set none of these headers: the proxy strips them on the way in
// (clientIdentityHeaders) and again before it signs.

const (
	siteHdrSite      = "X-Choir-Site-Id"
	siteHdrComputer  = "X-Choir-Site-Computer"
	siteHdrEpoch     = "X-Choir-Site-Epoch"
	siteHdrTime      = "X-Choir-Site-Time"
	siteHdrNonce     = "X-Choir-Site-Nonce"
	siteHdrKey       = "X-Choir-Site-Key"
	siteHdrSignature = "X-Choir-Site-Signature"

	// siteStaleHeader is set by a site's edge on its 409 when the computer is
	// not placed on it at the signed epoch.
	siteStaleHeader = "X-Choir-Site-Stale"

	siteForwardContext = "choir-site-forward/v1"
	siteForwardSkew    = 30 * time.Second
)

var siteForwardHeaders = []string{
	siteHdrSite, siteHdrComputer, siteHdrEpoch, siteHdrTime, siteHdrNonce, siteHdrKey, siteHdrSignature,
}

func init() { clientIdentityHeaders = append(clientIdentityHeaders, siteForwardHeaders...) }

func scrubSiteHeaders(h http.Header) {
	for _, k := range siteForwardHeaders {
		h.Del(k)
	}
}

func siteCanonical(site, computer string, epoch int64, ts, nonce, method, escapedPath, rawQuery string, h http.Header) []byte {
	return []byte(strings.Join([]string{
		siteForwardContext, site, computer, strconv.FormatInt(epoch, 10), ts, nonce,
		method, escapedPath, rawQuery,
		h.Get("X-Authenticated-User"), h.Get("X-Authenticated-Email"), h.Get("X-Authenticated-Scopes"),
	}, "\n"))
}

// signSiteRequest sets the site headers on h.
func signSiteRequest(key ed25519.PrivateKey, keyID string, route *siteRoute, method, escapedPath, rawQuery string, h http.Header, now time.Time, nonce string) {
	ts := strconv.FormatInt(now.Unix(), 10)
	sig := ed25519.Sign(key, siteCanonical(route.SiteID, route.ComputerID, route.Epoch, ts, nonce, method, escapedPath, rawQuery, h))
	h.Set(siteHdrSite, route.SiteID)
	h.Set(siteHdrComputer, route.ComputerID)
	h.Set(siteHdrEpoch, strconv.FormatInt(route.Epoch, 10))
	h.Set(siteHdrTime, ts)
	h.Set(siteHdrNonce, nonce)
	if keyID != "" {
		h.Set(siteHdrKey, keyID)
	}
	h.Set(siteHdrSignature, base64.RawURLEncoding.EncodeToString(sig))
}

// SiteForward is a verified forwarded request.
type SiteForward struct {
	SiteID, ComputerID string
	Epoch              int64
	Nonce              string
}

var errSiteForward = errors.New("site forward refused")

// VerifySiteForward checks the signature, the freshness and that the request
// names site. It does not check the placement; the edge does.
func VerifySiteForward(home ed25519.PublicKey, site string, r *http.Request, now time.Time) (*SiteForward, error) {
	g := r.Header.Get
	epoch, err := strconv.ParseInt(g(siteHdrEpoch), 10, 64)
	if err != nil || epoch < 1 {
		return nil, fmt.Errorf("%w: epoch", errSiteForward)
	}
	secs, err := strconv.ParseInt(g(siteHdrTime), 10, 64)
	if err != nil {
		return nil, fmt.Errorf("%w: time", errSiteForward)
	}
	if d := now.Sub(time.Unix(secs, 0)); d > siteForwardSkew || d < -siteForwardSkew {
		return nil, fmt.Errorf("%w: stale timestamp", errSiteForward)
	}
	sig, err := base64.RawURLEncoding.DecodeString(g(siteHdrSignature))
	if err != nil || len(home) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("%w: signature", errSiteForward)
	}
	if g(siteHdrSite) != site || g(siteHdrComputer) == "" || g(siteHdrNonce) == "" {
		return nil, fmt.Errorf("%w: not for this site", errSiteForward)
	}
	msg := siteCanonical(g(siteHdrSite), g(siteHdrComputer), epoch, g(siteHdrTime), g(siteHdrNonce), r.Method, r.URL.EscapedPath(), r.URL.RawQuery, r.Header)
	if !ed25519.Verify(home, msg, sig) {
		return nil, fmt.Errorf("%w: bad signature", errSiteForward)
	}
	return &SiteForward{SiteID: site, ComputerID: g(siteHdrComputer), Epoch: epoch, Nonce: g(siteHdrNonce)}, nil
}

// SitePlacements is what a site's edge asks of its own record of placements.
type SitePlacements interface {
	Placement(ctx context.Context, computerID string) (placement.Placement, error)
}

// SiteEdgeConfig configures a site's edge.
type SiteEdgeConfig struct {
	SiteID      string
	HomeKey     ed25519.PublicKey
	Placements  SitePlacements
	GuestURL    func(ctx context.Context, computerID string) (string, error)
	Now         func() time.Time
	NonceWindow time.Duration
}

// NewSiteEdge is the handler a site serves for the home's forwarded requests.
// It reaches a guest only for a verified request, for a computer placed on this
// site, in state placed, at the epoch the home signed.
func NewSiteEdge(cfg SiteEdgeConfig) http.Handler {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	seen := &nonceSet{max: 65536, m: map[string]time.Time{}}
	window := cfg.NonceWindow
	if window <= 0 {
		window = 2 * siteForwardSkew
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fwd, err := VerifySiteForward(cfg.HomeKey, cfg.SiteID, r, cfg.Now())
		if err != nil {
			writeJSON(w, http.StatusForbidden, errorResponse{Error: "forbidden"})
			return
		}
		if !seen.add(fwd.Nonce, cfg.Now(), window) {
			writeJSON(w, http.StatusForbidden, errorResponse{Error: "forbidden"})
			return
		}
		p, err := cfg.Placements.Placement(r.Context(), fwd.ComputerID)
		if err != nil {
			w.Header().Set("Retry-After", "5")
			writeJSON(w, http.StatusServiceUnavailable, errorResponse{Error: "placement unavailable", Kind: "placement_unavailable", RetryAfterSeconds: 5})
			return
		}
		if p.SiteID != cfg.SiteID || p.State != placement.StatePlaced || p.Epoch != fwd.Epoch {
			w.Header().Set(siteStaleHeader, "1")
			writeJSON(w, http.StatusConflict, errorResponse{Error: "computer is not placed on this site at that epoch", Kind: routeKindStale})
			return
		}
		guest, err := cfg.GuestURL(r.Context(), fwd.ComputerID)
		if err != nil {
			w.Header().Set("Retry-After", "5")
			writeJSON(w, http.StatusServiceUnavailable, errorResponse{Error: "computer unavailable", Kind: "computer_unavailable", RetryAfterSeconds: 5})
			return
		}
		target, err := url.Parse(guest)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, errorResponse{Error: "bad guest address"})
			return
		}
		rp := &httputil.ReverseProxy{
			FlushInterval: -1,
			Director: func(out *http.Request) {
				out.URL.Scheme, out.URL.Host, out.Host = target.Scheme, target.Host, target.Host
				// Only the identity the home signed goes on; every other
				// identity a request could carry is dropped.
				user, email, scopes := out.Header.Get("X-Authenticated-User"), out.Header.Get("X-Authenticated-Email"), out.Header.Get("X-Authenticated-Scopes")
				for _, hdr := range clientIdentityHeaders {
					out.Header.Del(hdr)
				}
				out.Header.Del("Authorization")
				out.Header.Del("Cookie")
				out.Header.Set("X-Authenticated-User", user)
				if email != "" {
					out.Header.Set("X-Authenticated-Email", email)
				}
				if scopes != "" {
					out.Header.Set("X-Authenticated-Scopes", scopes)
				}
			},
			ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) {
				writeJSON(w, http.StatusBadGateway, errorResponse{Error: "upstream unavailable"})
			},
		}
		rp.ServeHTTP(w, r)
	})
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
