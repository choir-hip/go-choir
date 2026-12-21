package proxy

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strconv"
	"strings"

	"github.com/yusefmosiah/go-choir/internal/vmctl"
)

// Free-tier admission (docs/definitions/choir-free-tier-and-onboarding-2026-12-21.md,
// station O1). A cloud computer is a Firecracker VM on the host. A public
// sign-up is the free tier (auth users.computer_entitled = 0) and gets none:
// the proxy asks the auth store before it asks vmctl to create one, and
// refuses with a typed answer instead of starting a VM.
//
// What the gate decides: only whether a computer may be CREATED. An account
// with a computer already (a lookup finds one) is never refused here, so an
// owner, the paper, a drill or reviewer account, or a revoked entitlement on
// an account that has a computer, keeps resolving, waking and routing as it
// did. Public Autopaper, account status and account deletion do not resolve a
// user's computer and never reach this.
//
// Failure modes written before the code:
//
//	A1 a free account's request starts a VM (the gate runs before every
//	   resolve that can create: resolveComputerURLOnce and the compute-status
//	   recovery create; vmctl is not asked)
//	A2 an existing computer is refused (the lookup that finds one lets the
//	   request through; the gate only refuses when there is none)
//	A3 an unreadable entitlement admits (any error from the store, or from the
//	   lookup that would show an existing computer, refuses: 503, never a VM)
//	A4 a refusal is retried as a transient vmctl error (the error text carries
//	   none of isTransientVMCTLResolveError's markers, and the typed error is
//	   returned before that test)
//	A5 the platform's own computer is gated (it is not an auth account; it is
//	   exempt by id)
//	A6 a free account's owner-wide key polls /api/compute/status and a
//	   background create is started for it every 30 seconds (the status read
//	   asks the gate first and starts nothing)

// Machine-readable codes for the two refusals.
const (
	cloudComputerNotEntitledCode       = "cloud_computer_not_entitled"
	computerEntitlementUnavailableCode = "computer_entitlement_unavailable"
)

// computerEntitlementReader is the one question the gate asks the auth store.
type computerEntitlementReader interface {
	ComputerEntitled(userID string) (bool, error)
}

// ComputerNotEntitledError is the refusal to create a computer for an account
// that has none. Unreadable is true when the refusal is because the answer
// could not be read, not because the answer was no.
type ComputerNotEntitledError struct {
	UserID     string
	Unreadable bool
	cause      error
}

func (e *ComputerNotEntitledError) Error() string {
	if e.Unreadable {
		return "cloud computer entitlement unavailable"
	}
	return "cloud computer not entitled"
}

func (e *ComputerNotEntitledError) Unwrap() error { return e.cause }

func computerNotEntitledFromError(err error) *ComputerNotEntitledError {
	var ne *ComputerNotEntitledError
	if errors.As(err, &ne) {
		return ne
	}
	return nil
}

func (h *Handler) computerEntitlementReader() computerEntitlementReader {
	if h.authStore != nil {
		return h.authStore
	}
	if r, ok := h.apiKeyValidator.(computerEntitlementReader); ok {
		return r
	}
	return nil
}

// admitComputerCreation reports nil when a resolve for (userID, desktopID) may
// go to vmctl, which creates a computer when there is none. With no auth store
// to ask (a test or a deployment with no auth database) it admits, as every
// resolve did before.
func (h *Handler) admitComputerCreation(ctx context.Context, userID, desktopID string) error {
	reader := h.computerEntitlementReader()
	if reader == nil || strings.TrimSpace(userID) == "" {
		return nil
	}
	if userID == vmctl.UniversalWirePlatformOwnerID {
		return nil
	}
	entitled, readErr := reader.ComputerEntitled(userID)
	if readErr == nil && entitled {
		return nil
	}
	// Not entitled, or unreadable: a computer that exists is still served.
	if h.vmctlClient == nil {
		return &ComputerNotEntitledError{UserID: userID, Unreadable: readErr != nil, cause: readErr}
	}
	own, lookupErr := h.vmctlClient.LookupDesktopContext(ctx, userID, desktopID)
	if lookupErr != nil {
		log.Printf("proxy: computer entitlement: lookup for user=%s failed, refusing creation: %v", userID, lookupErr)
		return &ComputerNotEntitledError{UserID: userID, Unreadable: true, cause: lookupErr}
	}
	if own != nil {
		return nil
	}
	if readErr != nil {
		log.Printf("proxy: computer entitlement: unreadable for user=%s, refusing creation: %v", userID, readErr)
		return &ComputerNotEntitledError{UserID: userID, Unreadable: true, cause: readErr}
	}
	return &ComputerNotEntitledError{UserID: userID}
}

// writeComputerNotEntitled renders the refusal: 403 with the machine-readable
// code for the free tier, 503 with Retry-After when the answer was unreadable.
func writeComputerNotEntitled(w http.ResponseWriter, ne *ComputerNotEntitledError) {
	if ne.Unreadable {
		w.Header().Set("Retry-After", strconv.Itoa(30))
		writeJSON(w, http.StatusServiceUnavailable, errorResponse{
			Error: "Your Choir computer is unavailable right now. Please try again shortly.",
			Code:  computerEntitlementUnavailableCode, RetryAfterSeconds: 30,
		})
		return
	}
	writeJSON(w, http.StatusForbidden, errorResponse{
		Error: "A cloud Choir computer is not part of this account yet. Everything else in Autoradio keeps working on your phone.",
		Code:  cloudComputerNotEntitledCode,
	})
}
