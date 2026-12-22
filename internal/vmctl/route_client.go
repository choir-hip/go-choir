package vmctl

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"strings"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/computerversion"
	"github.com/yusefmosiah/go-choir/internal/hostauth"
	"github.com/yusefmosiah/go-choir/internal/routeledger"
	"github.com/yusefmosiah/go-choir/internal/selfdevprotocol"
)

func (c *Client) ResolveComputerVersionRoute(ctx context.Context, routeSlotID string) (RouteResolution, error) {
	resolution, err := c.ResolveComputerVersionRouteOrAbsent(ctx, routeSlotID)
	if err != nil {
		return RouteResolution{}, err
	}
	if resolution.RouteAbsent {
		return RouteResolution{}, fmt.Errorf("vmctl client: immutable ComputerVersion route %s is absent", routeSlotID)
	}
	return resolution, nil
}

// ResolveComputerVersionRouteOrAbsent is the opt-in read used by ordinary
// bootstrap and status paths, where canonical route absence is authoritative.
func (c *Client) ResolveComputerVersionRouteOrAbsent(ctx context.Context, routeSlotID string) (RouteResolution, error) {
	if c == nil || c.httpClient == nil {
		return RouteResolution{}, fmt.Errorf("vmctl client: route client is not configured")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if _, _, err := routeledger.ParseRouteSlotID(routeSlotID); err != nil {
		return RouteResolution{}, err
	}
	endpoint := ResolveComputerVersionRouteEndpoint(c.baseURL) + "?route_slot_id=" + url.QueryEscape(routeSlotID)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return RouteResolution{}, fmt.Errorf("vmctl client: create ComputerVersion route request: %w", err)
	}
	hostauth.MarkInternal(req)
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return RouteResolution{}, fmt.Errorf("vmctl client: ComputerVersion route call failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return RouteResolution{}, fmt.Errorf("vmctl client: read ComputerVersion route response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		var errResp vmctlErrorResponse
		if err := json.Unmarshal(body, &errResp); err == nil && errResp.Error != "" {
			return RouteResolution{}, fmt.Errorf("vmctl client: ComputerVersion route resolution failed (status %d): %s", resp.StatusCode, errResp.Error)
		}
		return RouteResolution{}, fmt.Errorf("vmctl client: ComputerVersion route resolution failed with status %s", resp.Status)
	}
	var resolution RouteResolution
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&resolution); err != nil {
		return RouteResolution{}, fmt.Errorf("vmctl client: decode ComputerVersion route response: %w", err)
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return RouteResolution{}, fmt.Errorf("vmctl client: decode ComputerVersion route response: trailing content")
	}
	if err := validateRouteResolution(routeSlotID, resolution); err != nil {
		return RouteResolution{}, err
	}
	return resolution, nil
}

func validateRouteResolution(routeSlotID string, resolution RouteResolution) error {
	if resolution.RouteAbsent {
		if !reflect.DeepEqual(resolution.Slot, routeledger.Slot{}) ||
			!reflect.DeepEqual(resolution.LatestReceipt, routeledger.TransitionReceipt{}) ||
			resolution.TransitionReceipt != nil ||
			!reflect.DeepEqual(resolution.CodeClosure, computerversion.CodeClosure{}) ||
			!reflect.DeepEqual(resolution.ArtifactProgram, computerversion.ArtifactProgram{}) {
			return fmt.Errorf("vmctl client: route-absent response carried route authority")
		}
		return nil
	}
	if !resolution.Slot.Current.Valid() || resolution.Slot.ID != routeSlotID ||
		resolution.LatestReceipt.RouteSlotID != routeSlotID ||
		resolution.LatestReceipt.ID != resolution.Slot.LatestReceiptID ||
		resolution.LatestReceipt.CommittedGeneration != resolution.Slot.Generation ||
		!routeledger.SameVersion(resolution.Slot.Current, resolution.LatestReceipt.New) ||
		resolution.CodeClosure.Ref != resolution.Slot.Current.CodeRef ||
		resolution.ArtifactProgram.Ref != resolution.Slot.Current.ArtifactProgramRef {
		return fmt.Errorf("vmctl client: ComputerVersion route response failed authority joins")
	}
	if err := resolution.CodeClosure.Verify(); err != nil {
		return fmt.Errorf("vmctl client: ComputerVersion route CodeRef failed verification: %w", err)
	}
	if err := resolution.ArtifactProgram.Verify(); err != nil {
		return fmt.Errorf("vmctl client: ComputerVersion route ArtifactProgramRef failed verification: %w", err)
	}
	return nil
}

func (c *Client) ResolveComputerVersionInputs(ctx context.Context, version computerversion.ComputerVersion) (ComputerVersionInputs, error) {
	var inputs ComputerVersionInputs
	if !version.Valid() {
		return inputs, fmt.Errorf("vmctl client: invalid ComputerVersion")
	}
	if err := c.postComputerVersionControl(ctx, ResolveComputerVersionInputsEndpoint(c.baseURL), version, &inputs); err != nil {
		return ComputerVersionInputs{}, err
	}
	if inputs.CodeClosure.Ref != version.CodeRef || inputs.ArtifactProgram.Ref != version.ArtifactProgramRef ||
		inputs.CodeClosure.Verify() != nil || inputs.ArtifactProgram.Verify() != nil {
		return ComputerVersionInputs{}, fmt.Errorf("vmctl client: resolved immutable inputs failed authority joins")
	}
	return inputs, nil
}

func (c *Client) ApplySelfDevelopmentRouteProjection(ctx context.Context, request selfdevprotocol.ApplyRouteProjectionRequest) (RouteResolution, error) {
	var resolution RouteResolution
	if err := c.postComputerVersionControl(ctx, ApplySelfDevelopmentRouteProjectionEndpoint(c.baseURL), request, &resolution); err != nil {
		return RouteResolution{}, err
	}
	if err := validateRouteResolution(request.Projection.Command.RouteSlotID, resolution); err != nil {
		return RouteResolution{}, err
	}
	if resolution.TransitionReceipt == nil || !routeledger.ReceiptMatchesCommand(*resolution.TransitionReceipt, request.Projection.Command) {
		return RouteResolution{}, fmt.Errorf("vmctl client: self-development route receipt failed command join")
	}
	return resolution, nil
}

// ApplyPlatformFollowRouteProjection posts the signed projection to the
// platform-follow endpoint — the platform-update evidence class, gated to
// promote commands under the platform-follow scope.
func (c *Client) ApplyPlatformFollowRouteProjection(ctx context.Context, request selfdevprotocol.ApplyRouteProjectionRequest) (RouteResolution, error) {
	var resolution RouteResolution
	if err := c.postComputerVersionControl(ctx, ApplyPlatformFollowRouteProjectionEndpoint(c.baseURL), request, &resolution); err != nil {
		return RouteResolution{}, err
	}
	if err := validateRouteResolution(request.Projection.Command.RouteSlotID, resolution); err != nil {
		return RouteResolution{}, err
	}
	if resolution.TransitionReceipt == nil || !routeledger.ReceiptMatchesCommand(*resolution.TransitionReceipt, request.Projection.Command) {
		return RouteResolution{}, fmt.Errorf("vmctl client: platform-follow route receipt failed command join")
	}
	return resolution, nil
}

func (c *Client) postComputerVersionControl(ctx context.Context, endpoint string, input, output any) error {
	if c == nil || c.httpClient == nil {
		return fmt.Errorf("vmctl client: route client is not configured")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	payload, err := json.Marshal(input)
	if err != nil {
		return fmt.Errorf("vmctl client: encode ComputerVersion control request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return fmt.Errorf("vmctl client: create ComputerVersion control request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	hostauth.MarkInternal(req)
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("vmctl client: ComputerVersion control call failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("vmctl client: read ComputerVersion control response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		var errResp vmctlErrorResponse
		if err := json.Unmarshal(body, &errResp); err == nil && errResp.Error != "" {
			if resp.StatusCode == http.StatusForbidden && errResp.Code == computerevent.ServiceRestrictedCode {
				return fmt.Errorf("vmctl client: ComputerVersion control failed (status %d): %s: %w", resp.StatusCode, errResp.Error, computerevent.ErrServiceRestricted)
			}
			return fmt.Errorf("vmctl client: ComputerVersion control failed (status %d): %s", resp.StatusCode, errResp.Error)
		}
		return fmt.Errorf("vmctl client: ComputerVersion control failed with status %s", resp.Status)
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(output); err != nil {
		return fmt.Errorf("vmctl client: decode ComputerVersion control response: %w", err)
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return fmt.Errorf("vmctl client: decode ComputerVersion control response: trailing content")
	}
	return nil
}

// ProbeRouteProjectionRelay asks a ComputerVersion route-projection endpoint a
// deliberately invalid request naming the guest's own computerID. It changes
// nothing on the route ledger: a non-internal caller must first pass the real
// vmctl handler's guest binding (bindRequestToGuestComputer on
// projection.computer_id), so the request carries computerID instead of an
// empty one that would be refused with an untyped 403 before validation. The
// relay either refuses the route at its door with the typed service_restricted
// answer (ErrServiceRestricted), or carries the request to the vmctl handler,
// which answers a 400 with a JSON error body (a recognizable validation
// rejection) after binding because the rest of the request is invalid. A 2xx
// also proves the route was served. Nothing else lifts the site placement's
// refusal: a 404, a non-JSON 403, a 5xx or a relay refusal from a proxy does
// not show the relay carries route projection to vmctl. The refusal lifts only
// when the relay begins serving route projection, without adding route
// projection to the relay's allowlist.
func (c *Client) ProbeRouteProjectionRelay(ctx context.Context, computerID string, platformFollow bool) (int, error) {
	if c == nil || c.httpClient == nil {
		return 0, fmt.Errorf("vmctl client: route client is not configured")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	computerID = strings.TrimSpace(computerID)
	if computerID == "" {
		return 0, fmt.Errorf("vmctl client: route projection probe requires a computer id")
	}
	probeRequest := struct {
		Projection struct {
			ComputerID string `json:"computer_id"`
		} `json:"projection"`
	}{}
	probeRequest.Projection.ComputerID = computerID
	payload, err := json.Marshal(probeRequest)
	if err != nil {
		return 0, fmt.Errorf("vmctl client: encode route projection probe: %w", err)
	}
	endpoint := ApplySelfDevelopmentRouteProjectionEndpoint(c.baseURL)
	if platformFollow {
		endpoint = ApplyPlatformFollowRouteProjectionEndpoint(c.baseURL)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return 0, fmt.Errorf("vmctl client: create route projection probe: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	hostauth.MarkInternal(req)
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return 0, fmt.Errorf("vmctl client: route projection probe call failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 16<<10))
	if err != nil {
		return resp.StatusCode, fmt.Errorf("vmctl client: read route projection probe response: %w", err)
	}
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return resp.StatusCode, nil
	}
	if resp.StatusCode == http.StatusBadRequest {
		var errResp vmctlErrorResponse
		if json.Unmarshal(body, &errResp) == nil && strings.TrimSpace(errResp.Error) != "" {
			// The real route-projection handler's validation rejection:
			// vmctl was reached.
			return resp.StatusCode, nil
		}
		return resp.StatusCode, fmt.Errorf("vmctl client: route projection probe got a 400 without the handler's JSON error; the relay did not carry it to vmctl (body %q)", strings.TrimSpace(string(body)))
	}
	if resp.StatusCode == http.StatusForbidden {
		var errResp vmctlErrorResponse
		if json.Unmarshal(body, &errResp) == nil {
			if errResp.Code == computerevent.ServiceRestrictedCode {
				return resp.StatusCode, fmt.Errorf("vmctl client: route projection probe refused: %s: %w", errResp.Error, computerevent.ErrServiceRestricted)
			}
			// The relay's other refusals (unsigned, inactive site, key
			// mismatch, unavailable registry) are typed with a code.
			if errResp.Code != "" {
				return resp.StatusCode, fmt.Errorf("vmctl client: route projection probe refused by the relay (%s): %s", errResp.Code, errResp.Error)
			}
		}
		return resp.StatusCode, fmt.Errorf("vmctl client: route projection probe got an untyped 403; it does not prove the relay carries route projection to vmctl (body %q)", strings.TrimSpace(string(body)))
	}
	return resp.StatusCode, fmt.Errorf("vmctl client: route projection probe was not answered by the vmctl route-projection handler (status %d): %s", resp.StatusCode, strings.TrimSpace(string(body)))
}
