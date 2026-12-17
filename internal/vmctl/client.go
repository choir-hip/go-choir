package vmctl

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/yusefmosiah/go-choir/internal/guestident"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/hostauth"
	"github.com/yusefmosiah/go-choir/internal/placement"
)

// Client is an HTTP client for the vmctl service. The proxy uses this
// client to resolve user VM ownership before routing requests.
type Client struct {
	baseURL    string
	httpClient *http.Client
}

const DefaultClientTimeout = 60 * time.Second

// ErrComputerLookupIdentityMismatch means vmctl returned a stable ComputerID
// other than the exact identity requested. Callers must classify it as denied
// authority, not as a retryable control-plane outage.
var ErrComputerLookupIdentityMismatch = errors.New("vmctl computer lookup identity mismatch")

// RecoveryRefusalError is the typed view of a structured 503 recovery refusal
// (durable recovery condition). It is deterministic for its inputs: callers
// must not retry it inside a transient retry window. It clears only when the
// recovery inputs change.
type RecoveryRefusalError struct {
	Reason            string
	Kind              string
	RetryAfterSeconds int
	Witness           *RecoveryInputWitness
}

func (e *RecoveryRefusalError) Error() string {
	if e == nil {
		return "vmctl client: resolve blocked"
	}
	reason := strings.TrimSpace(e.Reason)
	if reason == "" {
		reason = "computer recovery is blocked"
	}
	return fmt.Sprintf("vmctl client: resolve blocked (%s): %s", e.Kind, reason)
}

// decodeRecoveryRefusal parses the structured 503 envelope. A non-503 or a
// body without a refusal kind returns nil so ordinary errors keep their path.
func decodeRecoveryRefusal(status int, body []byte, retryAfterHeader string) *RecoveryRefusalError {
	if status != http.StatusServiceUnavailable {
		return nil
	}
	var envelope struct {
		Error             string                `json:"error"`
		Reason            string                `json:"reason"`
		Kind              string                `json:"kind"`
		RetryAfterSeconds int                   `json:"retry_after_seconds"`
		Witness           *RecoveryInputWitness `json:"witness"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		return nil
	}
	kind := strings.TrimSpace(envelope.Kind)
	if kind == "" {
		return nil
	}
	retryAfter := envelope.RetryAfterSeconds
	if retryAfter <= 0 {
		if parsed, err := strconv.Atoi(strings.TrimSpace(retryAfterHeader)); err == nil {
			retryAfter = parsed
		}
	}
	if retryAfter <= 0 {
		retryAfter = recoveryRetryAfterSeconds
	}
	return &RecoveryRefusalError{
		Reason:            envelope.Reason,
		Kind:              kind,
		RetryAfterSeconds: retryAfter,
		Witness:           envelope.Witness,
	}
}

// NewClient creates a vmctl client pointing at the given base URL.
func NewClient(baseURL string) *Client {
	return NewClientWithTimeout(baseURL, DefaultClientTimeout)
}

// NewClientWithTimeout creates a vmctl client with an explicit request timeout.
func NewClientWithTimeout(baseURL string, timeout time.Duration) *Client {
	if timeout <= 0 {
		timeout = DefaultClientTimeout
	}
	return &Client{
		baseURL: baseURL,
		httpClient: &http.Client{
			Timeout: timeout,
		},
	}
}

// Resolve resolves or assigns a VM for the given user ID. Returns the
// ownership information including the autoputer URL where the user's VM
// is reachable (VAL-VM-001).
// LifecycleCallerHeader names the code that asked vmctl for a lifecycle call.
// vmctl logs it on every call that can stop, replace or delete a computer.
const LifecycleCallerHeader = "X-Choir-Lifecycle-Caller"

type lifecycleCallerKey struct{}

// WithLifecycleCaller tags ctx so the vmctl client names its caller.
func WithLifecycleCaller(ctx context.Context, caller string) context.Context {
	return context.WithValue(ctx, lifecycleCallerKey{}, caller)
}

type ownerStartKey struct{}

// WithOwnerStart marks a resolve as the owner's explicit start (`computer
// start`, restart, recover): vmctl clears the computer's crash history and a
// crash-loop hold before it starts the computer (crash_loop.go). Only a caller
// that has authorized the owner may set it.
func WithOwnerStart(ctx context.Context) context.Context {
	return context.WithValue(ctx, ownerStartKey{}, true)
}

func ownerStartFromContext(ctx context.Context) bool {
	owner, _ := ctx.Value(ownerStartKey{}).(bool)
	return owner
}

func setLifecycleCaller(req *http.Request) {
	if caller, ok := req.Context().Value(lifecycleCallerKey{}).(string); ok && strings.TrimSpace(caller) != "" {
		req.Header.Set(LifecycleCallerHeader, caller)
	}
}

func (c *Client) Resolve(userID string) (*resolveResponse, error) {
	return c.ResolveDesktop(userID, PrimaryDesktopID)
}

// ResolveDesktop resolves or assigns a VM for the given user/desktop pair.
func (c *Client) ResolveDesktop(userID, desktopID string) (*resolveResponse, error) {
	return c.ResolveDesktopContext(context.Background(), userID, desktopID)
}

// ResolveDesktopContext resolves or assigns a VM for the given user/desktop
// pair and cancels the vmctl request when ctx is done.
func (c *Client) ResolveDesktopContext(ctx context.Context, userID, desktopID string) (*resolveResponse, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	reqBody := resolveRequest{UserID: userID, DesktopID: normalizeDesktopID(desktopID), OwnerStart: ownerStartFromContext(ctx)}
	data, err := json.Marshal(reqBody)
	if err != nil {
		return nil, fmt.Errorf("vmctl client: marshal resolve request: %w", err)
	}

	endpoint := ResolveEndpoint(c.baseURL)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("vmctl client: create resolve request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	hostauth.MarkInternal(req)
	setLifecycleCaller(req)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("vmctl client: resolve call failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("vmctl client: read resolve response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		if refusal := decodeRecoveryRefusal(resp.StatusCode, body, resp.Header.Get("Retry-After")); refusal != nil {
			return nil, refusal
		}
		if elsewhere := decodePlacedElsewhere(resp.StatusCode, body); elsewhere != nil {
			return nil, elsewhere
		}
		var errResp vmctlErrorResponse
		if err := json.Unmarshal(body, &errResp); err == nil && errResp.Error != "" {
			return nil, fmt.Errorf("vmctl client: resolve failed: %s", errResp.Error)
		}
		return nil, fmt.Errorf("vmctl client: resolve failed with status %s", resp.Status)
	}

	var result resolveResponse
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, fmt.Errorf("vmctl client: decode resolve response: %w", err)
	}

	return &result, nil
}

// ColdRecover requests a recover_current transition for an owner-authorized,
// inactive computer. The caller supplies both optimistic concurrency values;
// vmctl independently re-derives owner, VM, and route authority.
func (c *Client) ColdRecover(ctx context.Context, computerID, expectedCanonicalHead string, expectedRouteGeneration uint64, idempotencyKey string) (*ColdRecoverResponse, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	requestBody := ColdRecoverRequest{
		ComputerID:              strings.TrimSpace(computerID),
		ExpectedCanonicalHead:   strings.TrimSpace(expectedCanonicalHead),
		ExpectedRouteGeneration: expectedRouteGeneration,
		IdempotencyKey:          strings.TrimSpace(idempotencyKey),
	}
	data, err := json.Marshal(requestBody)
	if err != nil {
		return nil, fmt.Errorf("vmctl client: marshal cold recovery request: %w", err)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, ColdRecoverEndpoint(c.baseURL, requestBody.ComputerID), bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("vmctl client: create cold recovery request: %w", err)
	}
	request.Header.Set("Content-Type", "application/json")
	hostauth.MarkInternal(request)
	setLifecycleCaller(request)
	response, err := c.httpClient.Do(request)
	if err != nil {
		return nil, fmt.Errorf("vmctl client: cold recovery call failed: %w", err)
	}
	defer func() { _ = response.Body.Close() }()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		return nil, fmt.Errorf("vmctl client: read cold recovery response: %w", err)
	}
	if response.StatusCode != http.StatusAccepted {
		var errorResponse vmctlErrorResponse
		if err := json.Unmarshal(body, &errorResponse); err == nil && errorResponse.Error != "" {
			return nil, fmt.Errorf("vmctl client: cold recovery failed: %s", errorResponse.Error)
		}
		return nil, fmt.Errorf("vmctl client: cold recovery failed with status %s", response.Status)
	}
	var result ColdRecoverResponse
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, fmt.Errorf("vmctl client: decode cold recovery response: %w", err)
	}
	return &result, nil
}

// RefreshDesktopContext force-refreshes an existing user/desktop VM while
// preserving its persistent data image.
func (c *Client) RefreshDesktopContext(ctx context.Context, userID, desktopID string) (*resolveResponse, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	reqBody := resolveRequest{UserID: userID, DesktopID: normalizeDesktopID(desktopID)}
	data, err := json.Marshal(reqBody)
	if err != nil {
		return nil, fmt.Errorf("vmctl client: marshal refresh request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, RefreshEndpoint(c.baseURL), bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("vmctl client: create refresh request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	hostauth.MarkInternal(req)
	setLifecycleCaller(req)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("vmctl client: refresh call failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("vmctl client: read refresh response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		if refusal := decodeRecoveryRefusal(resp.StatusCode, body, resp.Header.Get("Retry-After")); refusal != nil {
			return nil, refusal
		}
		var errResp vmctlErrorResponse
		if err := json.Unmarshal(body, &errResp); err == nil && errResp.Error != "" {
			return nil, fmt.Errorf("vmctl client: refresh failed: %s", errResp.Error)
		}
		return nil, fmt.Errorf("vmctl client: refresh failed with status %s", resp.Status)
	}

	var result resolveResponse
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, fmt.Errorf("vmctl client: decode refresh response: %w", err)
	}
	return &result, nil
}

// Unhold clears the host-authoritative maintenance hold for a computer. The
// proxy is the trusted internal caller; public callers must authorise the exact
// ComputerID before reaching this. ClearHold is idempotent: it succeeds when
// the computer is not held.
func (c *Client) Unhold(ctx context.Context, computerID string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	reqBody := holdRequest{ComputerID: computerID}
	data, err := json.Marshal(reqBody)
	if err != nil {
		return fmt.Errorf("vmctl client: marshal unhold request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, UnholdEndpoint(c.baseURL), bytes.NewReader(data))
	if err != nil {
		return fmt.Errorf("vmctl client: create unhold request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	hostauth.MarkInternal(req)
	setLifecycleCaller(req)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("vmctl client: unhold call failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("vmctl client: read unhold response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		var errResp vmctlErrorResponse
		if err := json.Unmarshal(body, &errResp); err == nil && errResp.Error != "" {
			return fmt.Errorf("vmctl client: unhold failed: %s", errResp.Error)
		}
		return fmt.Errorf("vmctl client: unhold failed with status %s", resp.Status)
	}
	return nil
}

// Lookup returns the current ownership for a user without creating a VM.
// Returns nil if no ownership exists.
func (c *Client) Lookup(userID string) (*ownershipResponse, error) {
	return c.LookupDesktop(userID, PrimaryDesktopID)
}

// LookupDesktop returns the current ownership for a user/desktop pair without
// creating a VM. Returns nil if no ownership exists.
func (c *Client) LookupDesktop(userID, desktopID string) (*ownershipResponse, error) {
	return c.LookupDesktopContext(context.Background(), userID, desktopID)
}

// LookupDesktopContext returns the current ownership for a user/desktop pair
// and cancels the vmctl request when ctx is done.
func (c *Client) LookupDesktopContext(ctx context.Context, userID, desktopID string) (*ownershipResponse, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	endpoint := LookupEndpoint(c.baseURL) + "?user_id=" + url.QueryEscape(userID) + "&desktop_id=" + url.QueryEscape(normalizeDesktopID(desktopID))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("vmctl client: create lookup request: %w", err)
	}
	hostauth.MarkInternal(req)
	setLifecycleCaller(req)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("vmctl client: lookup call failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("vmctl client: read lookup response: %w", err)
	}

	if resp.StatusCode == http.StatusNotFound {
		return nil, nil
	}

	if resp.StatusCode != http.StatusOK {
		var errResp vmctlErrorResponse
		if err := json.Unmarshal(body, &errResp); err == nil && errResp.Error != "" {
			return nil, fmt.Errorf("vmctl client: lookup failed: %s", errResp.Error)
		}
		return nil, fmt.Errorf("vmctl client: lookup failed with status %s", resp.Status)
	}

	var result ownershipResponse
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, fmt.Errorf("vmctl client: decode lookup response: %w", err)
	}

	return &result, nil
}

func (c *Client) LookupComputerContext(ctx context.Context, userID, computerID string) (*ownershipResponse, error) {
	return c.lookupComputerContext(ctx, strings.TrimSpace(userID), computerID)
}

// TouchComputerActivity asks vmctl to move the idle clock of the computer a
// (user, computer) pair names. It reports whether the clock moved. It never
// wakes or resolves a computer; a non-active computer is left as it was.
func (c *Client) TouchComputerActivity(ctx context.Context, userID, computerID string) (bool, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	data, err := json.Marshal(touchRequest{UserID: strings.TrimSpace(userID), ComputerID: strings.TrimSpace(computerID)})
	if err != nil {
		return false, fmt.Errorf("vmctl client: marshal touch request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, TouchEndpoint(c.baseURL), bytes.NewReader(data))
	if err != nil {
		return false, fmt.Errorf("vmctl client: create touch request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	hostauth.MarkInternal(req)
	setLifecycleCaller(req)
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return false, fmt.Errorf("vmctl client: touch call failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return false, fmt.Errorf("vmctl client: read touch response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return false, fmt.Errorf("vmctl client: touch status %s", resp.Status)
	}
	var result touchResponse
	if err := json.Unmarshal(body, &result); err != nil {
		return false, fmt.Errorf("vmctl client: decode touch response: %w", err)
	}
	return result.Touched, nil
}

// LookupComputerByIDContext resolves an ownership by stable ComputerID without
// imposing a user-ID join. It is an internal control-plane primitive; public
// callers must authorize the exact ComputerID before using it.
func (c *Client) LookupComputerByIDContext(ctx context.Context, computerID string) (*ownershipResponse, error) {
	return c.lookupComputerContext(ctx, "", computerID)
}

func (c *Client) lookupComputerContext(ctx context.Context, userID, computerID string) (*ownershipResponse, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	computerID = strings.TrimSpace(computerID)
	query := url.Values{"computer_id": []string{computerID}}
	if userID != "" {
		query.Set("user_id", userID)
	}
	endpoint := LookupEndpoint(c.baseURL) + "?" + query.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("vmctl client: create computer lookup request: %w", err)
	}
	hostauth.MarkInternal(req)
	setLifecycleCaller(req)
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("vmctl client: computer lookup call failed: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusNotFound {
		return nil, nil
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("vmctl client: computer lookup status %s", resp.Status)
	}
	var result ownershipResponse
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, fmt.Errorf("vmctl client: decode computer lookup response: %w", err)
	}
	if result.ComputerID != computerID {
		return nil, fmt.Errorf("%w: requested %q", ErrComputerLookupIdentityMismatch, computerID)
	}
	return &result, nil
}

// ComputerStatusContext reads the combined status of one computer from home's
// vmctl. A legacy vmctl (or rolling-deploy predecessor) that does not serve the
// route answers 404: the caller degrades to its ownership row, so (nil, nil) is
// returned for that case, like the lookup routes.
func (c *Client) ComputerStatusContext(ctx context.Context, userID, computerID string) (*ComputerStatus, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	computerID = strings.TrimSpace(computerID)
	endpoint := strings.TrimRight(c.baseURL, "/") + "/internal/vmctl/computers/" + url.PathEscape(computerID) + "/status?user_id=" + url.QueryEscape(strings.TrimSpace(userID))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("vmctl client: create computer status request: %w", err)
	}
	hostauth.MarkInternal(req)
	setLifecycleCaller(req)
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("vmctl client: computer status call failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("vmctl client: read computer status response: %w", err)
	}
	if resp.StatusCode == http.StatusNotFound {
		return nil, nil
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("vmctl client: computer status failed with status %s", resp.Status)
	}
	var result ComputerStatus
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, fmt.Errorf("vmctl client: decode computer status response: %w", err)
	}
	return &result, nil
}

// ComputerStatusesContext reads the combined status of every interactive
// computer of a user from home's vmctl. A 404 from a legacy vmctl returns
// (nil, nil) so the caller degrades to its ownership rows.
func (c *Client) ComputerStatusesContext(ctx context.Context, userID string) ([]ComputerStatus, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	endpoint := strings.TrimRight(c.baseURL, "/") + "/internal/vmctl/computers/status?user_id=" + url.QueryEscape(strings.TrimSpace(userID))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("vmctl client: create computer statuses request: %w", err)
	}
	hostauth.MarkInternal(req)
	setLifecycleCaller(req)
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("vmctl client: computer statuses call failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, fmt.Errorf("vmctl client: read computer statuses response: %w", err)
	}
	if resp.StatusCode == http.StatusNotFound {
		return nil, nil
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("vmctl client: computer statuses failed with status %s", resp.Status)
	}
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) > 0 && trimmed[0] == '[' {
		var list []ComputerStatus
		if err := json.Unmarshal(trimmed, &list); err != nil {
			return nil, fmt.Errorf("vmctl client: decode computer statuses response: %w", err)
		}
		return list, nil
	}
	var result ComputerStatuses
	if err := json.Unmarshal(trimmed, &result); err != nil {
		return nil, fmt.Errorf("vmctl client: decode computer statuses response: %w", err)
	}
	return result.Computers, nil
}

// GuestOwnership is the live ownership bound to a guest tap source address.
// Found is false when the source does not belong to any current computer.
type GuestOwnership struct {
	Found       bool   `json:"found"`
	UserID      string `json:"user_id"`
	DesktopID   string `json:"desktop_id"`
	ComputerID  string `json:"computer_id"`
	ComputerURL string `json:"computer_url"`
	VMID        string `json:"vm_id"`
}

// LookupGuestContext resolves the ownership for a guest, by (site, address),
// without creating or modifying a VM. id is what guestident.Resolve answered:
// a local guest's address or a relayed guest's site and address.
func (c *Client) LookupGuestContext(ctx context.Context, id guestident.Identity) (*GuestOwnership, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	body, err := json.Marshal(map[string]string{"remote_addr": strings.TrimSpace(id.Address), "site": id.Site})
	if err != nil {
		return nil, fmt.Errorf("vmctl client: marshal guest lookup request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, LookupGuestEndpoint(c.baseURL), bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("vmctl client: create guest lookup request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	hostauth.MarkInternal(req)
	setLifecycleCaller(req)
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("vmctl client: guest lookup call failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("vmctl client: guest lookup failed with status %s", resp.Status)
	}
	var result GuestOwnership
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("vmctl client: decode guest lookup response: %w", err)
	}
	if !result.Found {
		return nil, nil
	}
	return &result, nil
}

// ListOwnershipsContext returns current ownership records for internal proxy
// inspection. Callers must filter the result before exposing it to users.
func (c *Client) ListOwnershipsContext(ctx context.Context) ([]ownershipResponse, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ListEndpoint(c.baseURL), nil)
	if err != nil {
		return nil, fmt.Errorf("vmctl client: create list request: %w", err)
	}
	hostauth.MarkInternal(req)
	setLifecycleCaller(req)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("vmctl client: list call failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("vmctl client: read list response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		var errResp vmctlErrorResponse
		if err := json.Unmarshal(body, &errResp); err == nil && errResp.Error != "" {
			return nil, fmt.Errorf("vmctl client: list failed: %s", errResp.Error)
		}
		return nil, fmt.Errorf("vmctl client: list failed with status %s", resp.Status)
	}

	var result struct {
		Ownerships []ownershipResponse `json:"ownerships"`
		Count      int                 `json:"count"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, fmt.Errorf("vmctl client: decode list response: %w", err)
	}
	return result.Ownerships, nil
}

// PulseSummaryContext returns the public-safe aggregate Pulse summary from
// vmctl. The response contains no raw user IDs or email addresses.
func (c *Client) PulseSummaryContext(ctx context.Context) (*PulseSummary, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, PulseEndpoint(c.baseURL), nil)
	if err != nil {
		return nil, fmt.Errorf("vmctl client: create pulse request: %w", err)
	}
	hostauth.MarkInternal(req)
	setLifecycleCaller(req)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("vmctl client: pulse call failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("vmctl client: read pulse response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		var errResp vmctlErrorResponse
		if err := json.Unmarshal(body, &errResp); err == nil && errResp.Error != "" {
			return nil, fmt.Errorf("vmctl client: pulse failed: %s", errResp.Error)
		}
		return nil, fmt.Errorf("vmctl client: pulse failed with status %s", resp.Status)
	}

	var result PulseSummary
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, fmt.Errorf("vmctl client: decode pulse response: %w", err)
	}
	return &result, nil
}

// Stop requests vmctl to stop the VM for the given user.
func (c *Client) Stop(userID string) error {
	return c.StopDesktop(userID, PrimaryDesktopID)
}

// Remove requests vmctl to remove the ownership for the given user.
func (c *Client) Remove(userID string) error {
	return c.RemoveDesktop(userID, PrimaryDesktopID)
}

// StopDesktop requests vmctl to stop the VM for the given user/desktop pair.
func (c *Client) StopDesktop(userID, desktopID string) error {
	return c.postAction(StopEndpoint(c.baseURL), userID, desktopID)
}

// StopDesktopContext is StopDesktop carrying ctx, so the stop names its
// lifecycle caller.
func (c *Client) StopDesktopContext(ctx context.Context, userID, desktopID string) error {
	return c.postActionContext(ctx, StopEndpoint(c.baseURL), userID, desktopID)
}

// RemoveDesktop requests vmctl to remove the ownership for the given
// user/desktop pair.
func (c *Client) RemoveDesktop(userID, desktopID string) error {
	return c.postAction(RemoveEndpoint(c.baseURL), userID, desktopID)
}

// postAction sends a POST request with a user_id/desktop_id body to the given
// endpoint.
func (c *Client) postAction(endpoint, userID, desktopID string) error {
	return c.postActionContext(context.Background(), endpoint, userID, desktopID)
}

func (c *Client) postActionContext(ctx context.Context, endpoint, userID, desktopID string) error {
	reqBody := resolveRequest{UserID: userID, DesktopID: normalizeDesktopID(desktopID)}
	data, err := json.Marshal(reqBody)
	if err != nil {
		return fmt.Errorf("vmctl client: marshal request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(data))
	if err != nil {
		return fmt.Errorf("vmctl client: create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	hostauth.MarkInternal(req)
	setLifecycleCaller(req)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("vmctl client: call failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.ReadAll(resp.Body) // drain body for connection reuse

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("vmctl client: action failed with status %s", resp.Status)
	}

	return nil
}

// PlacedElsewhereError is a resolve that vmctl answered with where the computer
// is instead of starting it: its placement names another site, or it is moving
// or recovering (station P3). Every caller that treats a resolve error as a
// refusal keeps doing so; the proxy's router reads the fields.
type PlacedElsewhereError struct {
	ComputerID   string
	SiteID       string
	Epoch        int64
	State        string
	TargetSiteID string
}

func (e *PlacedElsewhereError) Error() string {
	return fmt.Sprintf("vmctl client: computer %s is placed on %s (%s, epoch %d)", e.ComputerID, e.SiteID, e.State, e.Epoch)
}

func decodePlacedElsewhere(status int, body []byte) *PlacedElsewhereError {
	if status != http.StatusConflict {
		return nil
	}
	var answer placedElsewhereResponse
	if err := json.Unmarshal(body, &answer); err != nil || answer.Kind != PlacedElsewhereKind || answer.ComputerID == "" {
		return nil
	}
	return &PlacedElsewhereError{ComputerID: answer.ComputerID, SiteID: answer.SiteID, Epoch: answer.Epoch, State: answer.State, TargetSiteID: answer.TargetSiteID}
}

// maxPlacementsBody bounds a placements answer. A row is about 200 bytes, so
// 8 MiB holds some 40,000 computers; an answer over it is refused, not cut.
const maxPlacementsBody = 8 << 20

// PlacementSnapshot is the body of GET /internal/vmctl/placements.
type PlacementSnapshot struct {
	// SiteID is the id of the vmctl that serves this snapshot. Only home's vmctl
	// serves the endpoint (a site's has no placements route), so it is home's
	// id: the proxy's own site when PROXY_SITE_ID is unset. Every vmctl that
	// has served this endpoint sends it.
	SiteID     string                `json:"site_id"`
	Sites      []placement.Site      `json:"sites"`
	Placements []placement.Placement `json:"placements"`
}

// Placements reads every placement and site from the home's vmctl.
func (c *Client) Placements(ctx context.Context) (*PlacementSnapshot, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/internal/vmctl/placements", nil)
	if err != nil {
		return nil, fmt.Errorf("vmctl client: create placements request: %w", err)
	}
	hostauth.MarkInternal(req)
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("vmctl client: placements call failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxPlacementsBody+1))
	if err != nil {
		return nil, fmt.Errorf("vmctl client: read placements: %w", err)
	}
	if len(body) > maxPlacementsBody {
		return nil, fmt.Errorf("vmctl client: placements answer is over %d bytes", maxPlacementsBody)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("vmctl client: placements failed with status %s", resp.Status)
	}
	var snap PlacementSnapshot
	if err := json.Unmarshal(body, &snap); err != nil {
		return nil, fmt.Errorf("vmctl client: decode placements: %w", err)
	}
	return &snap, nil
}
