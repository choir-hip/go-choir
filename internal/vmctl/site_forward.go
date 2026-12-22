package vmctl

import (
	"errors"
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"
	"time"

	sc "github.com/yusefmosiah/go-choir/internal/servicecontract"
	"github.com/yusefmosiah/go-choir/internal/siteforward"
)

// A browser's request for a computer that runs on this site arrives from home's
// proxy on /internal/site/forward/<guest path>, over the tunnel, signed with
// home's forwarding key (internal/siteforward). This is the site's one route that
// does not carry an instruction: it starts, stops and changes nothing; it only
// passes a request to a guest this site itself started, at the address this site
// recorded for it, and only when the computer runs here at exactly the epoch the
// request names.

// forwardMaxLife bounds how long one forwarded exchange may hold the connection:
// a little more than the proxy's own server write timeout (10m30s), which ends a
// long stream first. The server's default timeouts (120 s) are lifted for this
// route alone.
const forwardMaxLife = 11 * time.Minute

var (
	errForwardStale       = errors.New("the computer does not run here at that placement epoch")
	errForwardUnavailable = errors.New("the computer is not running here")
)

// GuestFor is the guest address of a computer this host runs at exactly the
// placement epoch: the host's own record, never the request's. errForwardStale
// says the record is not that of the epoch (nothing started here, another epoch,
// or a stop at or above it: a move back); errForwardUnavailable says the record
// is that of the epoch but the VM is not up.
func (h *HostController) GuestFor(computerID string, epoch int64) (string, error) {
	// A browser's forward is for a computer, never for a service: a service
	// principal, or a record that is not a consistent computer record, is not
	// proxied to.
	if sc.KindOfID(computerID) != sc.KindComputer {
		return "", errForwardStale
	}
	h.mu.Lock()
	var rec *siteVMRecord
	for id, r := range h.st.VMs {
		if r == nil {
			h.noteNilRecordLocked(id)
			continue
		}
		if kind, err := recordKind(id, r); err != nil || kind != sc.KindComputer {
			continue
		}
		if r.ComputerID == computerID && (rec == nil || r.PlacementEpoch > rec.PlacementEpoch) {
			c := *r
			rec = &c
		}
	}
	obeyed, floor := h.st.Epochs[computerID], h.st.StopFloor[computerID]
	h.mu.Unlock()
	if rec == nil || rec.PlacementEpoch != epoch || epoch < obeyed || epoch <= floor {
		return "", errForwardStale
	}
	if rec.Phase != "running" {
		return "", errForwardUnavailable
	}
	// The manager's word, with its stopped and hibernated entries not taken for
	// running (trackedUp), and the address it holds now.
	vm := h.trackedUp(rec.VMID)
	if vm == nil || vm.HostURL == "" {
		return "", errForwardUnavailable
	}
	return vm.HostURL, nil
}

func writeForwardRefusal(w http.ResponseWriter, status int, kind string, retry int) {
	if retry > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(retry))
	}
	if kind == siteforward.KindStale {
		w.Header().Set(siteforward.StaleHeader, "1")
	}
	msg := map[string]string{
		siteforward.KindForbidden:   "forbidden",
		siteforward.KindStale:       "computer is not placed on this site at that epoch",
		siteforward.KindUnavailable: "computer unavailable",
		siteforward.KindStarting:    "this site has just started; try again shortly",
		siteforward.KindBadPath:     "bad path",
	}[kind]
	body := map[string]any{"error": msg, "kind": kind}
	if retry > 0 {
		body["retry_after_seconds"] = retry
	}
	writeVMCTLJSON(w, status, body)
}

// forward verifies the proxy's signature, checks this host's own record and
// reverse-proxies to the guest.
func (s *SiteController) forward(w http.ResponseWriter, r *http.Request) {
	fwd, ref := s.cfg.Forward.Verify(r)
	if ref != nil {
		if ref.Kind != siteforward.KindForbidden {
			log.Printf("vmctl: site %s refused a forward: %s", s.cfg.SiteID, ref.Kind)
		}
		writeForwardRefusal(w, ref.Status, ref.Kind, ref.RetryAfter)
		return
	}
	guest, err := s.hc.GuestFor(fwd.ComputerID, fwd.Epoch)
	switch {
	case errors.Is(err, errForwardStale):
		writeForwardRefusal(w, http.StatusConflict, siteforward.KindStale, 0)
		return
	case err != nil:
		writeForwardRefusal(w, http.StatusServiceUnavailable, siteforward.KindUnavailable, 5)
		return
	}
	target, err := url.Parse(guest)
	if err != nil || target.Scheme != "http" || target.Host == "" {
		writeForwardRefusal(w, http.StatusServiceUnavailable, siteforward.KindUnavailable, 5)
		return
	}
	escaped := fwd.Path
	decoded, err := url.PathUnescape(escaped)
	if err != nil {
		writeForwardRefusal(w, http.StatusBadRequest, siteforward.KindBadPath, 0)
		return
	}
	// A stream or an upgraded connection outlives the server's default timeouts
	// (this listener has one server for the instructed routes too); the bound is
	// the route's own. A writer that cannot say so is left as it is.
	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Time{})
	_ = rc.SetWriteDeadline(time.Now().Add(forwardMaxLife))
	// A guest may answer while the request body is still being passed to it.
	// By default an HTTP/1 server closes the unread body before the first byte
	// of an answer, under the transport still reading it: the guest connection
	// is torn down and home reads a cut answer (unexpected EOF).
	_ = rc.EnableFullDuplex()

	rp := &httputil.ReverseProxy{
		FlushInterval: -1,
		Transport:     forwardTransport,
		Rewrite: func(pr *httputil.ProxyRequest) {
			out, in := pr.Out, pr.In
			// The upstream is this host's record; nothing in the request names it.
			out.URL.Scheme, out.URL.Host, out.Host = target.Scheme, target.Host, target.Host
			out.URL.Path, out.URL.RawPath, out.URL.RawQuery = decoded, escaped, fwd.RawQuery
			if escaped == (&url.URL{Path: decoded}).EscapedPath() {
				out.URL.RawPath = ""
			}
			user, email, scopes := in.Header.Get("X-Authenticated-User"), in.Header.Get("X-Authenticated-Email"), in.Header.Get("X-Authenticated-Scopes")
			bound := in.Header.Get("X-Authenticated-Computer") == fwd.ComputerID
			for _, k := range siteforward.StripFromGuest {
				out.Header.Del(k)
			}
			out.Header.Set("X-Authenticated-User", user)
			// Home's owner acts on a computer reach its /api/computers/<id>/
			// routes, which answer only a request bound to that computer
			// (owner ruling R13: the same acts as on home). The binding passes
			// only as the computer this forward is signed for and is sent to,
			// so it can name nothing the signature does not.
			if bound {
				out.Header.Set("X-Authenticated-Computer", fwd.ComputerID)
			}
			if email != "" {
				out.Header.Set("X-Authenticated-Email", email)
			}
			if scopes != "" {
				out.Header.Set("X-Authenticated-Scopes", scopes)
			}
			// The forwarding headers pass as the proxy sent them, as to a local
			// guest; this hop adds none of its own.
			for _, k := range []string{"X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto", "X-Forwarded-Port", "Forwarded"} {
				if v := in.Header.Values(k); len(v) > 0 {
					out.Header[k] = append([]string(nil), v...)
				}
			}
		},
		// A guest does not speak for the site: only this file's own refusals set a
		// site header (the stale one in particular), and nothing a guest sets reaches
		// home.
		ModifyResponse: func(resp *http.Response) error {
			for k := range resp.Header {
				if strings.HasPrefix(strings.ToLower(k), "x-choir-site-") {
					resp.Header.Del(k)
				}
			}
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) {
			writeVMCTLJSON(w, http.StatusBadGateway, map[string]string{"error": "upstream unavailable"})
		},
	}
	rp.ServeHTTP(w, r)
}

// forwardTransport reaches a guest directly: no proxy from the environment, no
// h2 upgrade attempt.
var forwardTransport = func() http.RoundTripper {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.Proxy = nil
	t.ForceAttemptHTTP2 = false
	return t
}()
