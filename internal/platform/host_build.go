package platform

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/guestident"
	"github.com/yusefmosiah/go-choir/internal/hostbuild"
	"github.com/yusefmosiah/go-choir/internal/selfdevprotocol"
)

// ConfigureHostBuild wires the host build service (P5) to this handler's
// platform-control signer and platform-update blob store, and serves its
// routes. Call after ConfigureComputerEvents. The caller starts the worker.
func (h *Handler) ConfigureHostBuild(cfg hostbuild.Config) (*hostbuild.Service, error) {
	if h == nil || h.service == nil || h.checkpointAuthority == nil || h.checkpointAuthority.cas == nil {
		return nil, fmt.Errorf("host build: computer event authority must be configured first")
	}
	if h.service.store == nil || h.service.store.db == nil {
		return nil, fmt.Errorf("host build: the control database is required for admission")
	}
	cas := h.checkpointAuthority.cas
	// Admission (station SD1, section 5 of
	// docs/design/self-development-on-a-site-2026-12-09.md): the service calls
	// this inside Submit, and reports each ended job. The deployed base is
	// read from the service itself, once it exists.
	var svc *hostbuild.Service
	admission := newHostBuildAdmission(h.service.store.db, func() (string, string, error) {
		if svc == nil {
			return "", "", fmt.Errorf("host build service not yet constructed")
		}
		return svc.DeployedBase()
	})
	cfg.Admit = admission.admit
	cfg.OnTerminal = admission.onTerminal
	cfg.Sign = func(computerID, jobID, resultDigest string, at time.Time) (selfdevprotocol.AuthorityReceipt, error) {
		return selfdevprotocol.NewAuthorityReceipt(selfdevprotocol.ReceiptKindHostBuild, computerID, jobID, resultDigest, cas.issuer, cas.signingKey, at)
	}
	cfg.Store = h.storePlatformUpdateBlobFile
	built, err := hostbuild.New(cfg)
	if err != nil {
		return nil, err
	}
	svc = built
	if err := admission.closeActive(context.Background()); err != nil {
		log.Printf("host build admission: close rows left active by a restart: %v", err)
	}
	h.hostBuild = svc
	return svc, nil
}

// storePlatformUpdateBlobFile streams a file into
// sha256/platform-update/<digest>, verifying the digest as it copies. An
// existing blob is kept (content addressed).
func (h *Handler) storePlatformUpdateBlobFile(digest, source string) error {
	target, err := h.platformUpdateBlobPath(digest)
	if err != nil {
		return err
	}
	if info, statErr := os.Stat(target); statErr == nil && info.Mode().IsRegular() {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o750); err != nil {
		return err
	}
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := target + ".tmp-" + fmt.Sprintf("%d", time.Now().UnixNano())
	out, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o640)
	if err != nil {
		return err
	}
	hasher := sha256.New()
	if _, err := io.Copy(out, io.TeeReader(in, hasher)); err != nil {
		out.Close()
		os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	if hex.EncodeToString(hasher.Sum(nil)) != digest {
		os.Remove(tmp)
		return fmt.Errorf("blob digest mismatch")
	}
	return os.Rename(tmp, target)
}

// authorizeHostBuild verifies the computer capability for the build route and
// answers the failure itself (station SD1 of
// docs/design/self-development-on-a-site-2026-12-09.md). It is
// authorizeFileCAS without discarding the verdict: the capability verifier
// runs the epoch fence and the relayed-site check, and its typed errors are
// the answer. A placement that could not be read is a retriable 503 with
// Retry-After: 1 and never a 403 (a database blip is not a verdict, and a
// terminal 403 would spend the guest's pair); a stale epoch, a site mismatch,
// a missing placement and a start not allowed are the typed 403s. Any other
// failure is the bare 403 "computer capability required". It calls Authorize
// and not authorizeComputerEventEpoch, which first requires the event CAS and
// artifact store that this route does not need.
func (h *Handler) authorizeHostBuild(w http.ResponseWriter, r *http.Request, computerID, scope string) bool {
	if h == nil || strings.TrimSpace(computerID) == "" {
		writeJSON(w, http.StatusForbidden, apiError{Error: "computer capability required"})
		return false
	}
	if trustedInternalCaller(r) {
		return true
	}
	if h.eventAuth != nil {
		err := h.eventAuth.Authorize(r, computerID, scope)
		if err == nil {
			return true
		}
		if writeFenceRefusal(w, err) {
			return false
		}
	}
	writeJSON(w, http.StatusForbidden, apiError{Error: "computer capability required"})
	return false
}

// HandleHostBuilds serves
//
//	POST /internal/computers/selfdev-builds        submit (event:append)
//	GET  /internal/computers/selfdev-builds/<job>   read   (event:read)
//
// for the computer the capability binds. An unconfigured host builder
// answers 503 with the reason code host_builder_unconfigured, which the
// guest treats as a terminal build failure.
func (h *Handler) HandleHostBuilds(w http.ResponseWriter, r *http.Request) {
	rest := strings.Trim(strings.TrimPrefix(r.URL.Path, hostbuild.Route), "/")
	switch {
	case r.Method == http.MethodPost && rest == "":
		var request hostbuild.Request
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&request); err != nil {
			writeJSON(w, http.StatusBadRequest, apiError{Error: "invalid host build request"})
			return
		}
		if !h.authorizeHostBuild(w, r, request.ComputerID, "event:append") {
			return
		}
		if h.hostBuild == nil {
			writeJSON(w, http.StatusServiceUnavailable, apiError{Error: hostbuild.ReasonHostBuilderUnconfigured + ": this host has no build service configured"})
			return
		}
		job, err := h.hostBuild.Submit(guestident.RequestContext(r), request)
		var refusal *hostbuild.RefusalError
		var unavailable *hostbuild.UnavailableError
		switch {
		case errors.As(err, &refusal) && refusal.Retry:
			// queue_full / computer_busy / the admission bounds record no job;
			// the reason code leads the error.
			writeJSON(w, http.StatusTooManyRequests, apiError{Error: refusal.Error()})
			return
		case errors.As(err, &refusal):
			// A correctness refusal that no retry clears (a platform
			// computer): a terminal 400 with its reason code leading.
			writeJSON(w, http.StatusBadRequest, apiError{Error: refusal.Error()})
			return
		case err != nil && writeFenceRefusal(w, err):
			// A placement refusal caught under FOR SHARE inside admission
			// (site mismatch, missing placement, or unreadable placement):
			// typed 403 or retriable 503 with Retry-After.
			return
		case errors.As(err, &unavailable):
			// Admission could not be decided or recorded (a database blip):
			// retriable, and never a 403 or a 400.
			w.Header().Set("Retry-After", "1")
			writeJSON(w, http.StatusServiceUnavailable, apiError{Error: unavailable.Error()})
			return
		case err != nil:
			writeJSON(w, http.StatusBadRequest, apiError{Error: err.Error()})
			return
		}
		h.siteBaseMismatch.observe(guestident.RequestContext(r), job)
		writeJSON(w, http.StatusOK, job)
	case r.Method == http.MethodGet && computerevent.IsSHA256(rest):
		computerID := strings.TrimSpace(r.URL.Query().Get("computer_id"))
		if !h.authorizeHostBuild(w, r, computerID, "event:read") {
			return
		}
		if h.hostBuild == nil {
			writeJSON(w, http.StatusServiceUnavailable, apiError{Error: hostbuild.ReasonHostBuilderUnconfigured + ": this host has no build service configured"})
			return
		}
		job, ok := h.hostBuild.Get(computerID, rest)
		if !ok {
			writeJSON(w, http.StatusNotFound, apiError{Error: "host build job not found"})
			return
		}
		writeJSON(w, http.StatusOK, job)
	default:
		writeJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
	}
}
