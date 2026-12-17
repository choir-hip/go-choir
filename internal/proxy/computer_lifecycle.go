package proxy

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/hostauth"
	"github.com/yusefmosiah/go-choir/internal/platform"
	"github.com/yusefmosiah/go-choir/internal/routeledger"
	"github.com/yusefmosiah/go-choir/internal/vmctl"
)

func parseComputerLifecyclePath(path string) (computerID, action string, ok bool) {
	const prefix = "/api/computers/"
	if !strings.HasPrefix(path, prefix) {
		return "", "", false
	}
	parts := strings.Split(strings.TrimPrefix(path, prefix), "/")
	if len(parts) != 3 || parts[1] != "lifecycle" || (parts[2] != "status" && parts[2] != "start" && parts[2] != "stop" && parts[2] != "restart" && parts[2] != "refresh" && parts[2] != "recover" && parts[2] != "update") {
		return "", "", false
	}
	computerID, err := url.PathUnescape(parts[0])
	if err != nil || strings.TrimSpace(computerID) == "" {
		return "", "", false
	}
	return strings.TrimSpace(computerID), parts[2], true
}

func isComputerLifecyclePath(path string) bool {
	_, _, ok := parseComputerLifecyclePath(path)
	return ok
}

type resolvedComputerTarget struct {
	ComputerID  string
	UserID      string
	DesktopID   string
	VMID        string
	ComputerURL string
	State       string
	Epoch       int64
	// Held, HoldReason and HeldBy carry vmctl's hold on the computer. A
	// crash-loop hold (HeldBy vmctl.CrashLoopHeldBy) is cleared by the
	// owner's start and by nothing else.
	Held       bool
	HoldReason string
	HeldBy     string
}

type coldRecoveryRequest struct {
	IdempotencyKey string `json:"idempotency_key"`
}

func (h *Handler) resolveAuthorizedComputer(ctx context.Context, authResult *AuthResult, computerID string) (*resolvedComputerTarget, error) {
	if h.vmctlClient == nil {
		return nil, fmt.Errorf("computer ownership authority unavailable")
	}
	scoped, err := h.vmctlClient.LookupComputerContext(ctx, authResult.UserID, computerID)
	if err != nil || scoped == nil {
		return nil, err
	}
	return &resolvedComputerTarget{
		ComputerID: scoped.ComputerID, UserID: scoped.UserID, DesktopID: scoped.DesktopID, VMID: scoped.VMID,
		ComputerURL: scoped.ComputerURL, State: scoped.State, Epoch: scoped.Epoch,
		Held: scoped.Held, HoldReason: scoped.HoldReason, HeldBy: scoped.HeldBy,
	}, nil
}

func (h *Handler) HandleComputerLifecycle(w http.ResponseWriter, r *http.Request) {
	computerID, action, ok := parseComputerLifecyclePath(r.URL.Path)
	if !ok {
		writeJSON(w, http.StatusNotFound, errorResponse{Error: "not found"})
		return
	}
	if (action == "status" && r.Method != http.MethodGet) || (action != "status" && r.Method != http.MethodPost) {
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "method not allowed"})
		return
	}
	authResult, err := h.authenticate(r)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, errorResponse{Error: "authentication required"})
		return
	}
	if action == "update" {
		// The owner update restarts the owner's computer while runs are in
		// flight: an owner act. For update the only api-key gate is owner_acts
		// (exempt from the shared computer:lifecycle check; admin does not
		// grant it, and agent-minted keys never hold it).
		if !authorizeOwnerAct(w, authResult, "computer update") {
			return
		}
	} else if authResult.AuthMethod == "api_key" && !hasAPIKeyScope(authResult.Scopes, "admin") && !hasAPIKeyScope(authResult.Scopes, "computer:lifecycle") {
		writeJSON(w, http.StatusForbidden, errorResponse{Error: "missing exact computer:lifecycle scope"})
		return
	}
	var ownership *resolvedComputerTarget
	if authResult.AuthMethod == "api_key" {
		ownership, ok = h.requireAPIKeyComputerTarget(w, r, authResult, computerID, "")
		if !ok {
			return
		}
	}
	var request struct {
		IdempotencyKey string `json:"idempotency_key"`
	}
	if action != "status" {
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&request) != nil || strings.TrimSpace(request.IdempotencyKey) == "" {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "idempotency_key is required"})
			return
		}
	}
	if authResult.AuthMethod != "api_key" {
		ownership, err = h.resolveAuthorizedComputer(r.Context(), authResult, computerID)
		if err != nil || ownership == nil || ownership.ComputerID != computerID {
			writeJSON(w, http.StatusNotFound, errorResponse{Error: "computer not found"})
			return
		}
	}
	if action == "status" {
		state, epoch := ownership.State, ownership.Epoch
		held, holdReason, heldBy := ownership.Held, ownership.HoldReason, ownership.HeldBy
		status := map[string]any{
			"computer_id": ownership.ComputerID, "desktop_id": ownership.DesktopID,
			"state": state, "realization_epoch": epoch,
		}
		combined := h.fetchComputerStatus(r.Context(), authResult.UserID, ownership.ComputerID, ownership.DesktopID)
		if combined != nil {
			decision := h.evaluateCombinedStatus(combined)
			if decision.known {
				if decision.held {
					held, holdReason, heldBy = true, decision.holdReason, decision.heldBy
				}
				if decision.home {
					if decision.state != "" {
						state = decision.state
					}
					if decision.epoch != 0 {
						epoch = decision.epoch
					}
				} else if decision.remote {
					state = decision.state
					epoch = decision.epoch
					status["placement_state"] = decision.placementState
					if decision.siteID != "" {
						status["site_id"] = decision.siteID
					}
					if decision.placementEpoch != 0 {
						status["placement_epoch"] = decision.placementEpoch
					}
					status["site_observed"] = decision.siteObserved
					if decision.observationError != "" {
						status["observation_error"] = decision.observationError
					}
				}
				status["state"], status["realization_epoch"] = state, epoch
			}
		}
		if held {
			// A held computer says why (a crash loop reads "crash loop: 3
			// crashes in 30m"); `computer start` clears a crash-loop hold.
			status["held"] = true
			status["hold_reason"] = holdReason
			if heldBy != "" {
				status["held_by"] = heldBy
			}
		}
		writeJSON(w, http.StatusOK, status)
		return
	}
	commitmentBytes, _ := computerevent.CanonicalJSON(map[string]string{"computer_id": computerID, "action": action, "idempotency_key": strings.TrimSpace(request.IdempotencyKey)})
	control := platform.LifecycleControlRequest{
		Phase: "prepare", ComputerID: computerID, IdempotencyKey: strings.TrimSpace(request.IdempotencyKey),
		RequestCommitment: computerevent.DigestBytes(commitmentBytes), Action: action,
		PriorState: ownership.State, PriorEpoch: ownership.Epoch,
	}
	prepared, err := h.lifecycleControl(r, authResult.UserID, control)
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, errorResponse{Error: "lifecycle durable intent unavailable"})
		return
	}
	if prepared.Status == "completed" && prepared.Receipt != nil {
		writeJSON(w, http.StatusOK, prepared.Receipt)
		return
	}
	control.PriorState, control.PriorEpoch = prepared.PriorState, prepared.PriorEpoch
	opCtx, cancelOp := h.vmctlOpContext(vmctl.WithLifecycleCaller(r.Context(), "proxy.lifecycle."+action))
	defer cancelOp()
	switch action {
	case "start", "restart", "recover":
		// The owner's start: vmctl forgets the crash history and clears a
		// crash-loop hold before it starts the computer. A request wake
		// never carries this.
		opCtx = vmctl.WithOwnerStart(opCtx)
	}
	switch action {
	case "stop":
		if ownership.State != "stopped" {
			err = h.vmctlClient.StopDesktopContext(opCtx, ownership.UserID, ownership.DesktopID)
		}
	case "start":
		// A running computer held by the crash-loop bound (it healed after
		// its third crash) is cleared by the owner's start too.
		if ownership.State != "active" || ownership.HeldBy == vmctl.CrashLoopHeldBy {
			_, err = h.vmctlClient.ResolveDesktopContext(opCtx, ownership.UserID, ownership.DesktopID)
		}
	case "restart":
		// The owner's restart is an authorized reason to end the running
		// guest, so it always stops first, even when the ownership already
		// reads stopped: a guest vmctl lost track of after its own restart is
		// still running, and only stop ends it (with a destruction receipt).
		if ownership.Epoch <= control.PriorEpoch {
			if err = h.vmctlClient.StopDesktopContext(opCtx, ownership.UserID, ownership.DesktopID); err == nil {
				_, err = h.vmctlClient.ResolveDesktopContext(opCtx, ownership.UserID, ownership.DesktopID)
			}
		} else if ownership.State == "stopped" {
			_, err = h.vmctlClient.ResolveDesktopContext(opCtx, ownership.UserID, ownership.DesktopID)
		}
	case "refresh":
		_, err = h.vmctlClient.RefreshDesktopContext(opCtx, ownership.UserID, ownership.DesktopID)
	case "update":
		// The deploy-refresh path (marker-backed planned restart), never
		// /internal/vmctl/refresh. Only "refreshed" restarts and writes a
		// receipt; every other outcome answers here and leaves the intent row
		// as sibling failures do.
		var updated *vmctl.OwnerUpdateResult
		if updated, err = h.vmctlClient.OwnerUpdateContext(opCtx, ownership.UserID, ownership.DesktopID); err == nil {
			switch updated.Outcome {
			case "refreshed":
			case "current":
				writeJSON(w, http.StatusOK, map[string]any{"outcome": "current", "target": updated.Target})
				return
			default:
				reason := updated.ReasonCode
				if reason == "" {
					reason = updated.Reason
				}
				body := map[string]any{"outcome": updated.Outcome, "reason": reason}
				if updated.ReasonCode != "" {
					body["reason_code"] = updated.ReasonCode
				}
				if updated.Reason != "" {
					body["message"] = updated.Reason
				}
				if len(updated.Refusal) > 0 {
					body["detail"] = updated.Refusal
				}
				status := http.StatusConflict
				if updated.Outcome == "failed" {
					status = http.StatusInternalServerError
				}
				writeJSON(w, status, body)
				return
			}
		}
	case "recover":
		// Owner-directed recovery on the general product path (no per-user
		// special-casing): clear the maintenance hold (authorised, idempotent
		// when already unheld) then ensure the computer is started so the next
		// guest boot no longer injects RUNTIME_MAINTENANCE_HOLD=1. authz above
		// already guaranteed this ComputerID belongs to the caller.
		if err = h.vmctlClient.Unhold(opCtx, ownership.ComputerID); err != nil {
			break
		}
		if ownership.State != "active" {
			_, err = h.vmctlClient.ResolveDesktopContext(opCtx, ownership.UserID, ownership.DesktopID)
		}
	}
	if err != nil {
		if refusal := recoveryRefusalFromError(err); refusal != nil {
			writeRecoveryRefusalResponse(w, refusal)
			return
		}
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: "lifecycle actuation failed"})
		return
	}
	result, err := h.resolveAuthorizedComputer(r.Context(), authResult, computerID)
	if err != nil || result == nil || (action == "stop" && result.State != "stopped") ||
		(action != "stop" && result.State != "active") || (platform.OwnerVMLifecycleAdvancesEpoch(action) && result.Epoch <= control.PriorEpoch) {
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: "lifecycle resulting state was not observed"})
		return
	}
	control.Phase, control.ResultingState, control.ResultingEpoch = "complete", result.State, result.Epoch
	completed, err := h.lifecycleControl(r, authResult.UserID, control)
	if err != nil || completed.Receipt == nil {
		writeJSON(w, http.StatusServiceUnavailable, errorResponse{Error: "lifecycle receipt authority unavailable after observed actuation"})
		return
	}
	writeJSON(w, http.StatusCreated, completed.Receipt)
}

func (h *Handler) lifecycleControl(r *http.Request, userID string, control platform.LifecycleControlRequest) (platform.LifecycleControlResult, error) {
	body, err := computerevent.CanonicalJSON(control)
	if err != nil {
		return platform.LifecycleControlResult{}, err
	}
	target, err := joinBasePath(h.cfg.CorpusdURL, "/internal/computers/lifecycle/control")
	if err != nil {
		return platform.LifecycleControlResult{}, err
	}
	upstream, err := http.NewRequestWithContext(r.Context(), http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return platform.LifecycleControlResult{}, err
	}
	upstream.Header.Set("Content-Type", "application/json")
	hostauth.MarkInternal(upstream)
	upstream.Header.Set("X-Authenticated-User", userID)
	response, err := h.corpusd.Do(upstream)
	if err != nil {
		return platform.LifecycleControlResult{}, err
	}
	defer response.Body.Close()
	var result platform.LifecycleControlResult
	if response.StatusCode != http.StatusOK && response.StatusCode != http.StatusCreated {
		return result, fmt.Errorf("lifecycle control status %d", response.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 256<<10)).Decode(&result); err != nil {
		return result, err
	}
	return result, nil
}

func computerLifecycleGuestComputerID(path, action string) (string, bool) {
	const prefix = "/api/computers/"
	suffix := "/lifecycle/" + action
	if !strings.HasPrefix(path, prefix) || !strings.HasSuffix(path, suffix) {
		return "", false
	}
	raw := strings.TrimSuffix(strings.TrimPrefix(path, prefix), suffix)
	if raw == "" || strings.Contains(raw, "/") {
		return "", false
	}
	computerID, err := url.PathUnescape(raw)
	if err != nil || strings.TrimSpace(computerID) == "" {
		return "", false
	}
	return strings.TrimSpace(computerID), true
}

func computerWorkspaceReplaceComputerID(path string) (string, bool) {
	return computerLifecycleGuestComputerID(path, "replace-workspace")
}

func computerRematerializeComputerID(path string) (string, bool) {
	return computerLifecycleGuestComputerID(path, "rematerialize-from-tape")
}

func computerRestoreComputerID(path string) (string, bool) {
	return computerLifecycleGuestComputerID(path, "restore")
}

func computerImportResidueSnapshotComputerID(path string) (string, bool) {
	return computerLifecycleGuestComputerID(path, "import-residue-snapshot")
}

func computerColdRecoverComputerID(path string) (string, bool) {
	return computerLifecycleGuestComputerID(path, "cold-recover")
}

func isComputerColdRecoverPath(path string) bool {
	_, ok := computerColdRecoverComputerID(path)
	return ok
}

func isComputerWorkspaceReplacePath(path string) bool {
	_, ok := computerWorkspaceReplaceComputerID(path)
	return ok
}

func isComputerRematerializePath(path string) bool {
	_, ok := computerRematerializeComputerID(path)
	return ok
}

func isComputerRestorePath(path string) bool {
	_, ok := computerRestoreComputerID(path)
	return ok
}

func isComputerImportResidueSnapshotPath(path string) bool {
	_, ok := computerImportResidueSnapshotComputerID(path)
	return ok
}
func (h *Handler) HandleComputerWorkspaceReplace(w http.ResponseWriter, r *http.Request) {
	computerID, ok := computerColdRecoverComputerID(r.URL.Path)
	coldRecoverRequest := ok
	if !ok {
		computerID, ok = computerWorkspaceReplaceComputerID(r.URL.Path)
	}
	if !ok {
		computerID, ok = computerRematerializeComputerID(r.URL.Path)
	}
	if !ok {
		computerID, ok = computerRestoreComputerID(r.URL.Path)
	}
	if !ok {
		computerID, ok = computerImportResidueSnapshotComputerID(r.URL.Path)
	}
	if !ok {
		writeJSON(w, http.StatusNotFound, errorResponse{Error: "not found"})
		return
	}
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "method not allowed"})
		return
	}
	authResult, err := h.authenticate(r)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, errorResponse{Error: "authentication required"})
		return
	}
	if authResult.AuthMethod == "api_key" {
		const requiredScope = "computer:lifecycle"
		if !hasAPIKeyScope(authResult.Scopes, "admin") && !hasAPIKeyScope(authResult.Scopes, requiredScope) {
			writeJSON(w, http.StatusForbidden, errorResponse{Error: "missing exact computer:lifecycle scope"})
			return
		}
	}
	// Restore and rematerialize-from-tape rewrite the computer's state from
	// a checkpoint or its tape: owner acts (auth-boundary-gaps F4).
	if isComputerRestorePath(r.URL.Path) && !authorizeOwnerAct(w, authResult, "computer restore") {
		return
	}
	if isComputerRematerializePath(r.URL.Path) && !authorizeOwnerAct(w, authResult, "computer rematerialize-from-tape") {
		return
	}

	var target *resolvedComputerTarget
	if authResult.AuthMethod == "api_key" {
		target, ok = h.requireAPIKeyComputerTarget(w, r, authResult, computerID, "")
		if !ok {
			return
		}
	} else {
		target, err = h.resolveAuthorizedComputer(r.Context(), authResult, computerID)
		if err != nil || target == nil || target.ComputerID != computerID || target.UserID != authResult.UserID {
			writeJSON(w, http.StatusForbidden, errorResponse{Error: "computer ownership required"})
			return
		}
	}
	if coldRecoverRequest {
		h.handleComputerColdRecover(w, r, authResult, target, "")
		return
	}

	// These acts rewrite guest state: they never wake. A computer on a site is
	// asked through the signed forward (owner ruling R13), pinned to its
	// placement, with the act's own client and timeout (restore and
	// rematerialize run for minutes).
	route, err := h.ownerActRoute(r.Context(), authResult, target, false)
	if err != nil {
		// A placement that refuses (the computer is moving, or recovering on
		// another site) is the answer; a cold recovery runs on this host's
		// vmctl, which does not carry a computer on a site.
		if routeRefusalFromError(err) == nil && isComputerRematerializePath(r.URL.Path) && coldRecoverOwnerAuthorized(r, authResult, target) {
			if r.Body != nil {
				body, readErr := io.ReadAll(io.LimitReader(r.Body, 1))
				if readErr != nil || len(body) != 0 {
					writeJSON(w, http.StatusBadRequest, errorResponse{Error: "cold recovery does not accept a checkpoint request"})
					return
				}
			}
			h.handleComputerColdRecover(w, r, authResult, target, fmt.Sprintf("owner-cold-recover:%s:%d", target.ComputerID, target.Epoch))
			return
		}
		writeAutoputerResolveFailure(w, http.StatusBadGateway, "computer authority unavailable", err)
		return
	}
	actR, release, ref := h.beginOwnerAct(r, route)
	if ref != nil {
		writeRouteRefusal(w, ref)
		return
	}
	defer release()

	targetURL, err := joinBasePath(route.URL, r.URL.Path)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: "failed to build workspace replace request"})
		return
	}
	u, err := url.Parse(targetURL)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: "failed to build workspace replace request"})
		return
	}
	u.RawQuery = r.URL.RawQuery
	maxBody := int64(64 << 10)
	if isComputerRematerializePath(r.URL.Path) || isComputerRestorePath(r.URL.Path) {
		maxBody = 1 << 20
	}
	upstream, err := http.NewRequestWithContext(actR.Context(), http.MethodPost, u.String(), http.MaxBytesReader(w, r.Body, maxBody))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid workspace replace request"})
		return
	}
	if contentType := r.Header.Get("Content-Type"); contentType != "" {
		upstream.Header.Set("Content-Type", contentType)
	}
	upstream.Header.Set("X-Authenticated-User", authResult.UserID)
	upstream.Header.Set("X-Authenticated-Computer", computerID)
	if authResult.Email != "" {
		upstream.Header.Set("X-Authenticated-Email", authResult.Email)
	}
	if len(authResult.Scopes) > 0 {
		upstream.Header.Set("X-Authenticated-Scopes", strings.Join(authResult.Scopes, ","))
	}
	client := h.autoputerHTTP
	// Residue import serializes a bounded projection batch (110s budget).
	// Checkpoint, restore, and rematerialize reconstruct/extract full Dolt state (~2m on staging),
	// matching replay completeness. Route them through replayAutoputerHTTP (10m on staging).
	if isComputerImportResidueSnapshotPath(r.URL.Path) && h.residueImportAutoputerHTTP != nil {
		client = h.residueImportAutoputerHTTP
	} else if (isComputerRestorePath(r.URL.Path) || isComputerRematerializePath(r.URL.Path)) && h.replayAutoputerHTTP != nil {
		client = h.replayAutoputerHTTP
	}
	client = h.clientForRoute(actR.Context(), client)
	if client.Timeout > 0 {
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(client.Timeout + 30*time.Second))
	}
	response, err := client.Do(upstream)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: "workspace replace authority unavailable"})
		return
	}
	defer func() { _ = response.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(response.Body, 4<<20))
	if err != nil {
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: "invalid workspace replace response"})
		return
	}
	if contentType := response.Header.Get("Content-Type"); contentType != "" {
		w.Header().Set("Content-Type", contentType)
	}
	w.WriteHeader(response.StatusCode)
	_, _ = w.Write(body)
}

func coldRecoverOwnerAuthorized(r *http.Request, authResult *AuthResult, target *resolvedComputerTarget) bool {
	if authResult == nil || target == nil || target.UserID != authResult.UserID || target.ComputerID == "" {
		return false
	}
	if authResult.AuthMethod == "cookie" {
		return true
	}
	return authResult.AuthMethod == "api_key" && strings.TrimSpace(r.Header.Get("X-Choir-Computer")) == target.ComputerID
}

func (h *Handler) handleComputerColdRecover(w http.ResponseWriter, r *http.Request, authResult *AuthResult, target *resolvedComputerTarget, idempotencyKey string) {
	if !coldRecoverOwnerAuthorized(r, authResult, target) {
		writeJSON(w, http.StatusForbidden, errorResponse{Error: "computer ownership required"})
		return
	}
	if strings.TrimSpace(idempotencyKey) == "" {
		var request coldRecoveryRequest
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&request); err != nil || decoder.Decode(&struct{}{}) != io.EOF {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "idempotency_key is required"})
			return
		}
		idempotencyKey = strings.TrimSpace(request.IdempotencyKey)
		if idempotencyKey == "" {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "idempotency_key is required"})
			return
		}
	}
	routeSlotID, err := routeledger.RouteSlotID(target.UserID, target.DesktopID)
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, errorResponse{Error: "immutable ComputerVersion route unavailable"})
		return
	}
	route, err := h.vmctlClient.ResolveComputerVersionRoute(r.Context(), routeSlotID)
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, errorResponse{Error: "immutable ComputerVersion route unavailable"})
		return
	}
	canonicalHead, err := h.corpusdCanonicalHead(r.Context(), target.ComputerID, authResult.UserID)
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, errorResponse{Error: "canonical event head unavailable"})
		return
	}
	recovery, err := h.vmctlClient.ColdRecover(vmctl.WithLifecycleCaller(r.Context(), "proxy.cold-recover"), target.ComputerID, canonicalHead, route.Slot.Generation, idempotencyKey)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: "cold recovery authority unavailable"})
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{
		"recovery":        map[string]string{"status": recovery.Status},
		"quarantine_path": recovery.QuarantinePath,
		"fencing_token":   recovery.FencingToken,
	})
}

func (h *Handler) corpusdCanonicalHead(ctx context.Context, computerID, userID string) (string, error) {
	target, err := joinBasePath(h.cfg.CorpusdURL, "/internal/computers/events/head")
	if err != nil {
		return "", err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, target+"?computer_id="+url.QueryEscape(computerID), nil)
	if err != nil {
		return "", err
	}
	hostauth.MarkInternal(request)
	request.Header.Set("X-Authenticated-User", userID)
	response, err := h.corpusd.Do(request)
	if err != nil {
		return "", err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("corpusd event head status %d", response.StatusCode)
	}
	var head computerevent.Head
	decoder := json.NewDecoder(io.LimitReader(response.Body, 64<<10))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&head); err != nil || decoder.Decode(&struct{}{}) != io.EOF || !computerevent.IsSHA256(head.CanonicalEventHead) {
		return "", fmt.Errorf("invalid corpusd canonical event head")
	}
	return head.CanonicalEventHead, nil
}

func computerBootstrapChainComputerID(path string) (string, bool) {
	const prefix = "/api/computers/"
	const suffix = "/lifecycle/bootstrap-chain"
	if !strings.HasPrefix(path, prefix) || !strings.HasSuffix(path, suffix) {
		return "", false
	}
	raw := strings.TrimSuffix(strings.TrimPrefix(path, prefix), suffix)
	if raw == "" || strings.Contains(raw, "/") {
		return "", false
	}
	computerID, err := url.PathUnescape(raw)
	if err != nil || strings.TrimSpace(computerID) == "" {
		return "", false
	}
	return strings.TrimSpace(computerID), true
}

func isComputerBootstrapChainPath(path string) bool {
	_, ok := computerBootstrapChainComputerID(path)
	return ok
}

func (h *Handler) HandleComputerBootstrapChain(w http.ResponseWriter, r *http.Request) {
	computerID, ok := computerBootstrapChainComputerID(r.URL.Path)
	if !ok {
		writeJSON(w, http.StatusNotFound, errorResponse{Error: "not found"})
		return
	}
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "method not allowed"})
		return
	}
	authResult, err := h.authenticate(r)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, errorResponse{Error: "authentication required"})
		return
	}
	if authResult.AuthMethod == "api_key" {
		const requiredScope = "computer:lifecycle"
		if !hasAPIKeyScope(authResult.Scopes, "admin") && !hasAPIKeyScope(authResult.Scopes, requiredScope) {
			writeJSON(w, http.StatusForbidden, errorResponse{Error: "missing exact computer:lifecycle scope"})
			return
		}
	}
	// Bootstrapping a computer's event chain is an owner act
	// (auth-boundary-gaps F4).
	if !authorizeOwnerAct(w, authResult, "computer bootstrap-chain") {
		return
	}

	var target *resolvedComputerTarget
	if authResult.AuthMethod == "api_key" {
		target, ok = h.requireAPIKeyComputerTarget(w, r, authResult, computerID, "")
		if !ok {
			return
		}
	} else {
		target, err = h.resolveAuthorizedComputer(r.Context(), authResult, computerID)
		if err != nil || target == nil || target.ComputerID != computerID || target.UserID != authResult.UserID {
			writeJSON(w, http.StatusForbidden, errorResponse{Error: "computer ownership required"})
			return
		}
	}

	route, err := h.ownerActRoute(r.Context(), authResult, target, false)
	if err != nil {
		writeAutoputerResolveFailure(w, http.StatusBadGateway, "computer authority unavailable", err)
		return
	}
	actR, release, ref := h.beginOwnerAct(r, route)
	if ref != nil {
		writeRouteRefusal(w, ref)
		return
	}
	defer release()

	targetURL, err := joinBasePath(route.URL, r.URL.Path)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: "failed to build chain bootstrap request"})
		return
	}
	u, err := url.Parse(targetURL)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: "failed to build chain bootstrap request"})
		return
	}
	u.RawQuery = r.URL.RawQuery
	upstream, err := http.NewRequestWithContext(actR.Context(), http.MethodPost, u.String(), http.MaxBytesReader(w, r.Body, 64<<10))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid chain bootstrap request"})
		return
	}
	if contentType := r.Header.Get("Content-Type"); contentType != "" {
		upstream.Header.Set("Content-Type", contentType)
	}
	upstream.Header.Set("X-Authenticated-User", authResult.UserID)
	upstream.Header.Set("X-Authenticated-Computer", computerID)
	if authResult.Email != "" {
		upstream.Header.Set("X-Authenticated-Email", authResult.Email)
	}
	if len(authResult.Scopes) > 0 {
		upstream.Header.Set("X-Authenticated-Scopes", strings.Join(authResult.Scopes, ","))
	}
	client := h.clientForRoute(actR.Context(), h.autoputerHTTP)
	response, err := client.Do(upstream)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: "chain bootstrap authority unavailable"})
		return
	}
	defer func() { _ = response.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(response.Body, 4<<20))
	if err != nil {
		writeJSON(w, http.StatusBadGateway, errorResponse{Error: "invalid chain bootstrap response"})
		return
	}
	if contentType := response.Header.Get("Content-Type"); contentType != "" {
		w.Header().Set("Content-Type", contentType)
	}
	w.WriteHeader(response.StatusCode)
	_, _ = w.Write(body)
}
