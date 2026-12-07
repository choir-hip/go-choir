package proxy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/guestident"
	"github.com/yusefmosiah/go-choir/internal/siteforward"
	"github.com/yusefmosiah/go-choir/internal/vmctl"
)

// Station P1 of docs/design/the-paper-on-a-site-2026-12-07.md: a computer
// placed on a site publishes. Home reads its document and revision through the
// signed forward (internal/siteforward), the way it serves the computer's
// desktop, instead of from an address it cannot dial.
//
// What the local fetch guarantees, and what this path keeps of each:
//
//   - WHICH COMPUTER. Locally the URL is vmctl's own record for the guest's tap
//     address, which a guest cannot forge (anti-spoofing). Here the computer is
//     the one vmctl binds to the relay's attested (site, address) pair
//     (boundProxyGuest -> guestident.Resolve, only from the ingress's address),
//     and the forward is signed by home for that computer's id at the epoch of
//     the placement row home read, to the endpoint of that row's site. The site
//     refuses the forward unless that computer runs there at that epoch.
//   - WHICH OWNER. The owner is the binding's, never a header or a body; every
//     read is made as that owner, and the document and revision must name it.
//   - WHICH DOCUMENT AND REVISION. The guest names only the ids; the document
//     and the revision the computer answers must carry exactly those ids and
//     the bound owner, and the revision must belong to the document.
//   - WHAT THE GUEST CAN FORGE. The text of its own document, as before. It
//     cannot make home read another computer (the id is signed by home), cannot
//     choose the owner or the mode, and a forged relay header from any peer but
//     the ingress is refused before any lookup.
//   - ONLY WHAT WAS SERVED IN FULL. A fetch that fails, times out, answers
//     non-2xx, is cut short, is larger than maxSiteFetchBytes or is not exactly
//     one JSON value is an error and the publication is not made; locally the
//     body is decoded the same way, without the size bound.
//
// What is not signed is what the site sends back (COLD-MOVE.md, "What verifies
// what"): home trusts it as the tunnel's one peer. A compromised site can
// therefore publish any text as any computer placed on it; it already runs
// those computers.

// maxSiteFetchBytes bounds one read of a computer on a site. A variable for
// tests only.
var maxSiteFetchBytes int64 = 16 << 20

// siteRouteFrom is the site route a request was pinned to, or nil for a
// computer on this host.
func siteRouteFrom(ctx context.Context) *siteRoute {
	route, _ := ctx.Value(siteRouteCtxKey{}).(*siteRoute)
	return route
}

// autoputerClient is the client for reading a computer: plain for a computer on
// this host (exactly the client the publish path always used), and, when the
// request carries a site route, one whose transport is the signed forward. A
// redirect from a site is never followed: it is not a 2xx.
func (h *Handler) autoputerClient(ctx context.Context, timeout time.Duration) *http.Client {
	if siteRouteFrom(ctx) == nil {
		return &http.Client{Timeout: timeout}
	}
	return &http.Client{
		Timeout:       timeout,
		Transport:     &siteTransport{h: h},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// autoputerStatusError is a computer's non-2xx answer to a read. For a site
// the body is guest text: it is logged capped to one line.
type autoputerStatusError struct {
	Status int
	Body   string
	Import bool // the answer to the source import, not a read
	Site   bool
}

func (e *autoputerStatusError) Error() string {
	what, body := "autoputer status", e.Body
	if e.Import {
		what = "autoputer import status"
	}
	if e.Site {
		body = oneLineCapped(body, 200)
	}
	return fmt.Sprintf("%s %d: %s", what, e.Status, body)
}

// oneLineCapped is s on one line of at most n runes: control characters and
// runs of space are one space.
func oneLineCapped(s string, n int) string {
	out := make([]rune, 0, n)
	space := false
	for _, r := range s {
		if r < 0x20 || r == 0x7f || r == ' ' {
			space = len(out) > 0
			continue
		}
		if space {
			out = append(out, ' ')
			space = false
		}
		if len(out) >= n {
			return string(out) + "..."
		}
		out = append(out, r)
	}
	return string(out)
}

// maxSiteSourceReads is how many source snapshots one publish of a computer on a
// site reads through the forward (each is a read of up to maxSiteFetchBytes). A
// variable for tests only.
var maxSiteSourceReads = 32

// relayedReadDeadline bounds all the reads of one relayed publish together, so
// that the guest, whose own deadline is two minutes, is answered with a typed
// status and the publication to corpusd has the rest. A variable for tests only.
var relayedReadDeadline = 90 * time.Second

// siteTransient reports whether a failed read of a computer on a site failed
// for the site's or the forward's sake and not by the computer's own answer: a
// transport error, a cut or a deadline, or a 503 (stale, not up, starting). A
// tolerated read that fails so is not published around, it is retried; one the
// computer answered (a 404, a 500, an answer too large or not the JSON asked
// for) is the computer's own, and is tolerated as it is for a computer on this
// host, with the omission logged (and, for a source snapshot, recorded in the
// version as the entity's import_failed or bounded status).
func siteTransient(fetchR *http.Request, err error) bool {
	if err == nil || siteRouteFrom(fetchR.Context()) == nil {
		return false
	}
	var st *autoputerStatusError
	switch {
	case errors.As(err, &st):
		return st.Status == http.StatusServiceUnavailable
	case errors.Is(err, errSiteResponseTooLarge), errors.Is(err, errSiteResponseInvalid):
		return false
	}
	return true
}

// validPublishID is an id that names one thing in a path: no separator, no dot
// segment, no escape, no control character.
func validPublishID(id string) bool {
	if id == "" || id == "." || id == ".." || len(id) > 256 {
		return false
	}
	for _, r := range id {
		if r < 0x20 || r == 0x7f || r == '/' || r == '\\' || r == '%' || r == '?' || r == '#' {
			return false
		}
	}
	return true
}

var (
	errSiteResponseTooLarge = errors.New("the site's answer is larger than the bound")
	errSiteResponseInvalid  = errors.New("the site's answer is not exactly one JSON value of the expected shape")
)

// decodeSiteJSON reads a whole answer within the bound and decodes it as
// exactly one JSON value into out. A read that fails part way (the answer was
// cut short) is a transport error and is returned as it is, so the caller can
// tell it from an answer that arrived whole and is wrong.
func decodeSiteJSON(body io.Reader, out any) error {
	data, err := io.ReadAll(io.LimitReader(body, maxSiteFetchBytes+1))
	if err != nil {
		return fmt.Errorf("read autoputer response: %w", err)
	}
	if int64(len(data)) > maxSiteFetchBytes {
		return errSiteResponseTooLarge
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(out); err != nil {
		if errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) {
			// Ended inside, or before, the value: the answer was cut, not wrong.
			return fmt.Errorf("read autoputer response: %w", io.ErrUnexpectedEOF)
		}
		return fmt.Errorf("%w: %v", errSiteResponseInvalid, err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return fmt.Errorf("%w: trailing data", errSiteResponseInvalid)
	}
	return nil
}

// writePublishFetchError answers a failed read of the computer. For a computer
// on this host it is the 502 it always was. For a computer on a site the
// answer is typed, and the guest's queue retries exactly the statuses that can
// pass (502, 503, 504, a timeout: internal/agentcore/story_entities_source.go):
//
//   - the placement moved under the read (the pin cut it), the site holds
//     another epoch (the transport's route_stale), or the site says the
//     computer is not up: 503 with Retry-After, retried;
//   - any other answer or failure of the forward, and a body cut short: 502,
//     retried twice and then a gap, as a local fetch that fails;
//   - an answer that arrived whole and is too large or is well-formed JSON of
//     the wrong shape (or not JSON at all): 422, never retried (the same
//     answer would come again). An answer that ends inside its JSON is a cut,
//     a 502.
//
// Nothing is published in any of these.
func writePublishFetchError(w http.ResponseWriter, fetchR *http.Request, err error, msg string) {
	if siteRouteFrom(fetchR.Context()) == nil {
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: msg})
		return
	}
	if ref := cutCause(fetchR.Context()); ref != nil {
		writeRouteRefusal(w, ref)
		return
	}
	var st *autoputerStatusError
	switch {
	case errors.Is(err, errSiteResponseTooLarge):
		writeJSON(w, http.StatusUnprocessableEntity, errorResponse{Error: msg + ": the computer's answer is larger than home reads", Kind: "site_response_too_large"})
	case errors.Is(err, errSiteResponseInvalid):
		writeJSON(w, http.StatusUnprocessableEntity, errorResponse{Error: msg + ": the computer's answer is not the JSON that was asked for", Kind: "site_response_invalid"})
	case errors.As(err, &st) && st.Status == http.StatusServiceUnavailable:
		ref := &routeRefusal{Kind: "site_unavailable", Message: "The computer's site could not serve the read. Please retry.", RetryAfterSeconds: 5}
		var body struct {
			Kind  string `json:"kind"`
			Retry int    `json:"retry_after_seconds"`
		}
		// Only kinds this code and the site's forward define are echoed; what
		// else a computer answers is not a kind.
		if json.Unmarshal([]byte(st.Body), &body) == nil {
			switch body.Kind {
			case routeKindStale, routeKindMoving, siteforward.KindUnavailable, siteforward.KindStarting:
				ref.Kind = body.Kind
			}
			if body.Retry > 0 && body.Retry <= 60 {
				ref.RetryAfterSeconds = body.Retry
			}
		}
		writeRouteRefusal(w, ref)
	case errors.As(err, &st):
		writeJSON(w, http.StatusBadGateway, errorResponse{
			Error: fmt.Sprintf("%s: the site answered %d to the signed forward (a site on a build without it, or one that does not accept home's key, answers 404 or 403)", msg, st.Status),
			Kind:  "site_fetch_failed", UpstreamStatus: st.Status,
		})
	default:
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: msg + ": the computer's site could not be reached through the signed forward", Kind: "site_fetch_failed"})
	}
}

// relayedComputerRoute is the route to the computer a relayed guest is bound
// to: its site, from the placement home reads, and nothing the guest names. It
// serves only a computer placed (not moving, not recovering, not removed) on
// the very site the pair came from, whose site is active and reachable; any
// other reading is a typed refusal and nothing is sent. The placement view is
// read once synchronously when it is not fresh or disagrees with the binding
// (vmctl's binding is the authority and the view lags it), and once only.
func (h *Handler) relayedComputerRoute(ctx context.Context, id guestident.Identity, own *vmctl.GuestOwnership) (*computerRoute, *routeRefusal) {
	if own == nil || strings.TrimSpace(own.ComputerID) == "" || strings.TrimSpace(own.UserID) == "" || !id.Relayed() {
		return nil, &routeRefusal{Kind: routeKindPlacementError, Message: "This computer's placement is not consistent. Please try again shortly.", RetryAfterSeconds: 5}
	}
	rt := h.placementRouter()
	computerID := strings.TrimSpace(own.ComputerID)
	rt.view.touch()
	refreshed := false
	for {
		dec, ok := rt.known(own.UserID, own.DesktopID, computerID)
		if ok {
			switch dec.kind {
			case decHold:
				return nil, movingRefusal(5)
			case decRefuse:
				return nil, dec.refusal
			case decRemote:
				if dec.site != nil && dec.want != nil && dec.site.ComputerID == computerID && dec.site.SiteID == id.Site {
					return &computerRoute{URL: dec.site.Endpoint, Site: dec.site, Want: dec.want}, nil
				}
			}
			// decProceed (home, or removed) or another site than the pair's:
			// the view and the binding disagree.
		}
		if refreshed {
			if !ok {
				return nil, &routeRefusal{Kind: routeKindStale, Message: "This computer's placement is being read. Please retry.", RetryAfterSeconds: 2}
			}
			return nil, &routeRefusal{Kind: routeKindPlacementError, Message: "This computer's placement is not consistent. Please try again shortly.", RetryAfterSeconds: 5}
		}
		refreshed = true
		rctx, cancel := context.WithTimeout(ctx, placementViewReadTime)
		_ = rt.view.refresh(rctx)
		cancel()
	}
}

// readsComplete is the declaration that every read of a publish is done and
// none was cut. Only readsCompleted makes one with vouched set, and the post to
// corpusd refuses one without it, so the post cannot be reached by a path that
// skipped the decision.
type readsComplete struct{ vouched bool }

// readsCompleted is the one decision, taken after the last read of any kind
// and immediately before the post: the placement the reads were pinned to must
// not have moved. A cut is the typed retryable refusal and nothing is posted.
// For a computer on this host nothing cuts a read and this is always complete.
func readsCompleted(fetchR *http.Request) (readsComplete, *routeRefusal) {
	if ref := cutCause(fetchR.Context()); ref != nil {
		return readsComplete{}, ref
	}
	return readsComplete{vouched: true}, nil
}
