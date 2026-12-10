package proxy

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/hostauth"
)

// Host calls shared by the package routes: the owner's computer, the guest,
// and corpusd. (The software release routes these served first, P7, are
// deleted: docs/design/package-install-2026-11-04.md.)

const releaseReadScope = "computer:self_development:read"

const releasePublishScope = "computer:self_development:approve"

// ownedComputerRoute checks that the caller owns computerID and returns the
// request to read that computer on, the base URL to read it at, and the
// release to defer. A computer on this host is read at its own URL on r, as
// ever. A computer on a site (owner ruling R13: a computer's abilities do not
// depend on which server carries it) is read at its site's endpoint on r
// pinned to the placement it was resolved on, carrying the site route, so
// guestJSON sends the signed forward to exactly that computer at that epoch; a
// placement that moves under the reads cuts them. Neither path wakes the
// computer: an owner act on a computer that is not running is refused, as
// before.
func (h *Handler) ownedComputerRoute(w http.ResponseWriter, r *http.Request, authResult *AuthResult, computerID string) (*http.Request, string, func(), bool) {
	var (
		target *resolvedComputerTarget
		route  *computerRoute
		err    error
	)
	if authResult.AuthMethod == "api_key" {
		var ok bool
		target, ok = h.requireAPIKeyComputerTarget(w, r, authResult, computerID, "")
		if !ok {
			return nil, "", nil, false
		}
		route, err = h.resolveAPIKeyRoute(r.Context(), authResult, target, target.DesktopID, false)
	} else {
		target, err = h.resolveAuthorizedComputer(r.Context(), authResult, computerID)
		if err != nil || target == nil || target.ComputerID != computerID || target.UserID != authResult.UserID {
			writeJSON(w, http.StatusForbidden, errorResponse{Error: "computer ownership required"})
			return nil, "", nil, false
		}
		route, err = h.ownedComputerPlacement(r.Context(), target)
	}
	if err != nil {
		logComputerAuthorityFailure(r, computerID, target, err)
		writeAutoputerResolveFailure(w, http.StatusBadGateway, "computer authority unavailable", err)
		return nil, "", nil, false
	}
	if route.Site == nil {
		return r, route.URL, func() {}, true
	}
	fetchR, release, ref := h.beginRoute(r, route)
	if ref != nil {
		writeRouteRefusal(w, ref)
		return nil, "", nil, false
	}
	return fetchR, route.URL, release, true
}

// ownedComputerPlacement is the route to a computer the session's owner was
// just shown to own: its site when the placement names another site, else its
// own URL when it is active here. Home's registry keeps a row for a computer
// placed on a site (state hibernated, no address), so that row's state is read
// only after the placement says the computer is here.
func (h *Handler) ownedComputerPlacement(ctx context.Context, target *resolvedComputerTarget) (*computerRoute, error) {
	local := func(context.Context) (string, error) {
		if target.State != "active" || strings.TrimSpace(target.ComputerURL) == "" {
			return "", errAPIKeyRealizationUnavailable
		}
		return target.ComputerURL, nil
	}
	if h.vmctlClient == nil {
		url, err := local(ctx)
		if err != nil {
			return nil, err
		}
		return &computerRoute{URL: url}, nil
	}
	return h.routeThrough(ctx, target.UserID, target.DesktopID, target.ComputerID, local, true)
}

func (h *Handler) guestJSON(ctx context.Context, guestURL, method, path string, authResult *AuthResult, computerID string, body []byte) (int, []byte, error) {
	return h.guestJSONLimit(ctx, guestURL, method, path, authResult, computerID, body, 4<<20)
}

func (h *Handler) guestJSONLimit(ctx context.Context, guestURL, method, path string, authResult *AuthResult, computerID string, body []byte, limit int64) (int, []byte, error) {
	target, err := joinBasePath(guestURL, strings.SplitN(path, "?", 2)[0])
	if err != nil {
		return 0, nil, err
	}
	if parts := strings.SplitN(path, "?", 2); len(parts) == 2 {
		target += "?" + parts[1]
	}
	request, err := http.NewRequestWithContext(ctx, method, target, bytes.NewReader(body))
	if err != nil {
		return 0, nil, err
	}
	request.Header.Set("X-Authenticated-User", authResult.UserID)
	request.Header.Set("X-Authenticated-Computer", computerID)
	if authResult.Email != "" {
		request.Header.Set("X-Authenticated-Email", authResult.Email)
	}
	if len(authResult.Scopes) > 0 {
		request.Header.Set("X-Authenticated-Scopes", strings.Join(authResult.Scopes, ","))
	}
	client := h.autoputerHTTP
	if client == nil {
		client = http.DefaultClient
	}
	if siteRouteFrom(ctx) != nil {
		// A computer on a site (ownedComputerRoute): the signed forward, and a
		// redirect from the site is never followed.
		timeout := client.Timeout
		if timeout <= 0 {
			timeout = 30 * time.Second
		}
		client = &http.Client{Timeout: timeout, Transport: &siteTransport{h: h},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	response, err := client.Do(request)
	if err != nil {
		return 0, nil, err
	}
	defer func() { _ = response.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(response.Body, limit))
	return response.StatusCode, raw, err
}

func (h *Handler) corpusdCall(ctx context.Context, method, path, contentType string, body []byte) (int, []byte, error) {
	return h.corpusdCallHeaders(ctx, method, path, contentType, nil, body)
}

func (h *Handler) corpusdCallHeaders(ctx context.Context, method, path, contentType string, headers map[string]string, body []byte) (int, []byte, error) {
	base, err := joinBasePath(h.cfg.CorpusdURL, strings.SplitN(path, "?", 2)[0])
	if err != nil {
		return 0, nil, err
	}
	if parts := strings.SplitN(path, "?", 2); len(parts) == 2 && parts[1] != "" {
		base += "?" + parts[1]
	}
	request, err := http.NewRequestWithContext(ctx, method, base, bytes.NewReader(body))
	if err != nil {
		return 0, nil, err
	}
	if contentType != "" {
		request.Header.Set("Content-Type", contentType)
	}
	for name, value := range headers {
		request.Header.Set(name, value)
	}
	hostauth.MarkInternal(request)
	client := h.corpusd
	if client == nil {
		client = http.DefaultClient
	}
	response, err := client.Do(request)
	if err != nil {
		return 0, nil, fmt.Errorf("call corpusd: %w", err)
	}
	defer func() { _ = response.Body.Close() }()
	const callLimit = 4 << 20
	raw, err := io.ReadAll(io.LimitReader(response.Body, callLimit+1))
	if err == nil && len(raw) > callLimit {
		// A limit is an error, never a truncated 200.
		return 0, nil, fmt.Errorf("call corpusd: response over %d bytes", callLimit)
	}
	return response.StatusCode, raw, err
}

func (h *Handler) corpusdFetch(ctx context.Context, path string, limit int64) (int, string, []byte, error) {
	base, err := joinBasePath(h.cfg.CorpusdURL, strings.SplitN(path, "?", 2)[0])
	if err != nil {
		return 0, "", nil, err
	}
	if parts := strings.SplitN(path, "?", 2); len(parts) == 2 && parts[1] != "" {
		base += "?" + parts[1]
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, base, nil)
	if err != nil {
		return 0, "", nil, err
	}
	hostauth.MarkInternal(request)
	client := h.corpusd
	if client == nil {
		client = http.DefaultClient
	}
	response, err := client.Do(request)
	if err != nil {
		return 0, "", nil, fmt.Errorf("call corpusd: %w", err)
	}
	defer func() { _ = response.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if err == nil && int64(len(raw)) > limit {
		return 0, "", nil, fmt.Errorf("call corpusd: response over %d bytes", limit)
	}
	return response.StatusCode, response.Header.Get("Content-Type"), raw, err
}

func relayJSON(w http.ResponseWriter, status int, raw []byte) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(raw)
}
