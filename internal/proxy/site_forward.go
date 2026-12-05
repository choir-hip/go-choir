package proxy

import (
	"crypto/ed25519"
	"net/http"
	"time"

	"github.com/yusefmosiah/go-choir/internal/siteforward"
)

// The wire contract between the home's proxy and a site's vmctl is
// internal/siteforward. The proxy authenticates the client, sets the identity
// headers itself, and signs (site, computer, epoch, time, nonce, method, path,
// query, identity) with its forwarding key; the site verifies, checks its own
// record of the computer, and only then reaches the guest. A client or a guest
// can set none of the site headers: the proxy strips them on the way in
// (clientIdentityHeaders) and again before it signs.

const (
	siteHdrComputer  = siteforward.HeaderComputer
	siteHdrSignature = siteforward.HeaderSignature

	// siteStaleHeader is set by a site on its 409 when the computer is not placed
	// on it at the signed epoch.
	siteStaleHeader = siteforward.StaleHeader
)

var siteForwardHeaders = siteforward.Headers

func init() { clientIdentityHeaders = append(clientIdentityHeaders, siteForwardHeaders...) }

func scrubSiteHeaders(h http.Header) {
	for _, k := range siteForwardHeaders {
		h.Del(k)
	}
}

// signSiteRequest sets the site headers on h; escapedPath is the guest's path.
func signSiteRequest(key ed25519.PrivateKey, keyID string, route *siteRoute, method, escapedPath, rawQuery string, h http.Header, now time.Time, nonce string) {
	siteforward.Sign(key, keyID, route.SiteID, route.ComputerID, route.Epoch, method, escapedPath, rawQuery, h, now, nonce)
}
