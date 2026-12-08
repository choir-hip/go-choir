package servicecontract

import (
	"errors"
	"fmt"
	"net/http"
)

// Typed refusal codes (I0.3). One string code, one HTTP status. A PRE-EFFECT
// refusal never boots, never writes a record and never raises an epoch. The
// one APPLIED failure is boot_failed (see Applied): the instruction was
// accepted, the epoch is raised and the record is kept `stopped`; a client that
// sees Applied(code) reads service_status before it retries, and a client that
// maps "typed code" to "nothing happened" is wrong.
const (
	CodeWrongKind              = "wrong_kind"
	CodePrincipalVMMismatch    = "principal_vm_mismatch"
	CodeInvalidLaunch          = "invalid_launch"
	CodeReachNotSupported      = "reach_not_supported"
	CodeServiceNotDeclared     = "service_not_declared"
	CodeServiceCeilingExceeded = "service_ceiling_exceeded"
	CodeServiceBudget          = "service_budget"
	CodeReleaseMissing         = "release_missing"
	CodeImageNotAService       = "image_not_a_service"
	CodeImageNameMismatch      = "image_name_mismatch"
	CodeLaunchDigestMismatch   = "launch_digest_mismatch"
	CodeStaleEpoch             = "stale_epoch"
	CodeBelowStopFloor         = "below_stop_floor"
	CodeBootEpochHeld          = "boot_epoch_held"
	CodeNotProvenDown          = "not_proven_down"
	// CodeDiskShrink means "the data image's size would change": slice 1
	// neither shrinks nor grows an image, so a launch whose disk_gib differs
	// from the existing image's, in either direction, is refused with it. (The
	// name is kept for the lanes already written against it.)
	CodeDiskShrink = "disk_shrink"
	// CodeImageCreateFailed: the data image could not be created (no space,
	// release copy, mkfs). PRE-EFFECT: no record is written, no epoch raised,
	// nothing is charged; retry the same start.
	CodeImageCreateFailed = "image_create_failed"
	CodeJailerRequired    = "jailer_required"
	CodeImageNotCurrent   = "image_not_current"
	// CodeSecretMissing (revision 7): the site's ceiling names a secret of the
	// service whose file is absent or fails the site's checks. PRE-EFFECT:
	// nothing booted, no record, no epoch raised. Home's supervisor treats it
	// as a wait. The detail names the secret and never any content.
	CodeSecretMissing     = "secret_missing"
	CodeAlreadyRunning    = "already_running"
	CodeRestartRequired   = "restart_required"
	CodeNothingToRestart  = "nothing_to_restart"
	CodeStarting          = "starting"
	CodeSiteChangeRefused = "site_change_refused" // home-side: the catalog moves a placed service

	// CodeKeptNotSupported is not in the I0.3 table: I0.12 names it for a
	// catalog row that asks for persistence "kept". It is a catalog-load
	// reason, never a site answer.
	CodeKeptNotSupported = "kept_not_supported"

	// CodeStoppedNotSupported: a catalog row with desired "stopped" (slice 1:
	// a service is stopped by removing its entry; the catalog is not an operator
	// and there is no operator epoch to end a floor).
	CodeStoppedNotSupported = "stopped_not_supported"

	// CodeBootFailed: the boot of an accepted start failed (jailer, VMM, health,
	// OOM score, record save). Not a refusal: the epoch was raised; see the
	// record rules in statemachine.go.
	CodeBootFailed = "boot_failed"
)

// RefusalTable is I0.3 as data: every code and its HTTP status. A test pins
// the table and every code constant to each other.
var RefusalTable = []struct {
	Code   string
	Status int
}{
	{CodeWrongKind, http.StatusForbidden},
	{CodePrincipalVMMismatch, http.StatusForbidden},
	{CodeInvalidLaunch, http.StatusBadRequest},
	{CodeReachNotSupported, http.StatusBadRequest},
	{CodeServiceNotDeclared, http.StatusForbidden},
	{CodeServiceCeilingExceeded, http.StatusForbidden},
	{CodeServiceBudget, http.StatusConflict},
	{CodeReleaseMissing, http.StatusConflict},
	{CodeImageNotAService, http.StatusConflict},
	{CodeImageNameMismatch, http.StatusConflict},
	{CodeLaunchDigestMismatch, http.StatusConflict},
	{CodeStaleEpoch, http.StatusConflict},
	{CodeBelowStopFloor, http.StatusConflict},
	{CodeBootEpochHeld, http.StatusConflict},
	{CodeNotProvenDown, http.StatusConflict},
	{CodeDiskShrink, http.StatusConflict},
	{CodeJailerRequired, http.StatusConflict},
	{CodeImageNotCurrent, http.StatusConflict},
	{CodeSecretMissing, http.StatusConflict},
	{CodeAlreadyRunning, http.StatusConflict},
	{CodeRestartRequired, http.StatusConflict},
	{CodeNothingToRestart, http.StatusConflict},
	{CodeStarting, http.StatusConflict},
	{CodeSiteChangeRefused, http.StatusConflict}, // plan: "n/a (home-side)"; 409 chosen
	{CodeKeptNotSupported, http.StatusBadRequest},
	{CodeStoppedNotSupported, http.StatusBadRequest},
	{CodeBootFailed, http.StatusInternalServerError},
	{CodeImageCreateFailed, http.StatusServiceUnavailable},
}

// Applied reports whether a code is an APPLIED failure: the instruction took
// effect (epoch raised, record written) and then failed. Only boot_failed is.
func Applied(code string) bool { return code == CodeBootFailed }

// StatusOf is the HTTP status of a code; 500 for a code not in the table (a
// bug, never a silent success).
func StatusOf(code string) int {
	for _, r := range RefusalTable {
		if r.Code == code {
			return r.Status
		}
	}
	return http.StatusInternalServerError
}

// Refusal is a typed refusal. It is an error; a site writes Code into
// vmctlErrorResponse.Code and Status as the HTTP status.
type Refusal struct {
	Code   string
	Status int
	Detail string
}

func (r *Refusal) Error() string { return r.Code + ": " + r.Detail }

// Refuse builds the refusal for code with its table status.
func Refuse(code, format string, args ...any) *Refusal {
	return &Refusal{Code: code, Status: StatusOf(code), Detail: fmt.Sprintf(format, args...)}
}

// CodeOf is the typed code of err, or "" when err is nil or not a Refusal.
func CodeOf(err error) string {
	var r *Refusal
	if errors.As(err, &r) {
		return r.Code
	}
	return ""
}
