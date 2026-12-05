package placement

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
)

// Issuance (station P2, review round 1). A credential is bound to the epoch
// the controller ADMITTED, passed by the issuer, never read from the
// placement at mint time: an issuer that is a step behind the placer would
// otherwise be handed a credential at the new epoch for a computer it no
// longer owns. The issuer is home's vmctl, the single writer of placements;
// it names the epoch and the site it admitted, and home checks both against
// the placement before anything is minted.

// Headers carry the admission, so a binary that does not know them ignores
// them (a JSON field would be refused by a strict decoder).
const (
	HeaderAdmittedEpoch = "X-Choir-Admitted-Epoch"
	HeaderAdmittedSite  = "X-Choir-Admitted-Site"
)

// Refusal codes beside RefusalCode.
const (
	RefusalCodeUnavailable = "placement_unavailable"
	RefusalCodeMissing     = "placement_missing"
	RefusalCodeSite        = "placement_site_mismatch"
	RefusalCodeStart       = "placement_start_not_allowed"
)

// ErrUnavailable matches a placement that could not be read. It is never a
// refusal of the writer: callers answer a retriable 503.
var ErrUnavailable = errors.New("placement unavailable")

type unavailableError struct{ err error }

func (e *unavailableError) Error() string        { return "placement unavailable: " + e.err.Error() }
func (e *unavailableError) Unwrap() error        { return e.err }
func (e *unavailableError) Is(target error) bool { return target == ErrUnavailable }

// Unavailable wraps a read failure as ErrUnavailable.
func Unavailable(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, ErrUnavailable) {
		return err
	}
	return &unavailableError{err: err}
}

// MissingError is a computer with no placement row on a route that serves a
// computer. With no row nothing proves no other site runs it.
type MissingError struct{ ComputerID string }

func (e *MissingError) Error() string { return "placement missing for computer " + e.ComputerID }

// SiteMismatchError is an admission on a site the placement does not name.
type SiteMismatchError struct{ ComputerID string }

func (e *SiteMismatchError) Error() string {
	return "placement site mismatch for computer " + e.ComputerID
}

// StartNotAllowedError is a placement whose state does not allow a start.
type StartNotAllowedError struct{ ComputerID, State string }

func (e *StartNotAllowedError) Error() string {
	return fmt.Sprintf("placement of computer %s is %s: a start is not allowed", e.ComputerID, e.State)
}

// Admission is what the issuer admitted. Present is false when the issuer sent
// none (a vmctl from before the fence, during a deploy).
type Admission struct {
	Present bool
	Epoch   int64
	Site    string
}

// Mark sets the admission headers on a request to home.
func (a Admission) Mark(req *http.Request) {
	if !a.Present {
		return
	}
	req.Header.Set(HeaderAdmittedEpoch, strconv.FormatInt(a.Epoch, 10))
	req.Header.Set(HeaderAdmittedSite, a.Site)
}

// AdmissionFromRequest reads the headers. Neither header is "not present"; one
// without the other, or a value that is not a positive epoch and a site, is an
// error: a malformed admission is never read as none.
func AdmissionFromRequest(r *http.Request) (Admission, error) {
	epoch := strings.TrimSpace(r.Header.Get(HeaderAdmittedEpoch))
	site := strings.TrimSpace(r.Header.Get(HeaderAdmittedSite))
	if epoch == "" && site == "" {
		return Admission{}, nil
	}
	n, err := strconv.ParseInt(epoch, 10, 64)
	if err != nil || n < LegacyEpoch || site == "" || len(site) > 64 {
		return Admission{}, fmt.Errorf("placement: malformed admission")
	}
	return Admission{Present: true, Epoch: n, Site: site}, nil
}

// CheckStart is THE predicate for "may a start on site S at this placement's
// epoch be issued credentials": the placement is not removed, and
//   - placed: it names S;
//   - moving (station M5): S is the move's TARGET. The source is refused from
//     the instant the row says moving: its epoch has already been bumped, so
//     its old credentials are fenced, and a new start there at the moving
//     epoch would be a second owner once the move completes at that same
//     epoch (CompleteMove does not bump it). The mover's own rollback first
//     writes `placed` on the source at a higher epoch;
//   - recovering: no start; it is being rebuilt, and credentials are issued
//     after it becomes placed.
//
// vmctl's gate (Admit), its credential admission (admissionFor), home's mint
// check (CheckAdmission) and the router's site-claim helpers all call it, so
// they cannot disagree. The change entry has the table state x operation.
func CheckStart(p Placement, site string) error {
	if p.State == StateRemoved {
		return &StaleEpochError{ComputerID: p.ComputerID, Presented: p.Epoch, Current: p.Epoch, Removed: true}
	}
	switch p.State {
	case StatePlaced:
		if p.SiteID != site {
			return &SiteMismatchError{ComputerID: p.ComputerID}
		}
		return nil
	case StateMoving:
		if p.TargetSiteID == "" || p.TargetSiteID != site {
			if p.SiteID != site {
				return &SiteMismatchError{ComputerID: p.ComputerID}
			}
			return &StartNotAllowedError{ComputerID: p.ComputerID, State: p.State}
		}
		return nil
	}
	if p.SiteID != site {
		return &SiteMismatchError{ComputerID: p.ComputerID}
	}
	return &StartNotAllowedError{ComputerID: p.ComputerID, State: p.State}
}

// CheckAdmission is home's check before it mints. found is whether a placement
// row exists. With an admission: the epoch must equal the placement's, and
// the admission's site, which is the site the start happens on, must be one
// CheckStart allows: the placement's site when placed, its target when moving. Without one, only a computer
// that has never moved (epoch 1) is served, so an issuer that predates the
// fence still works during a deploy and none can mint for a moved computer.
func CheckAdmission(p Placement, found bool, adm Admission) error {
	if !found {
		return &MissingError{ComputerID: p.ComputerID}
	}
	if p.State == StateRemoved {
		return &StaleEpochError{ComputerID: p.ComputerID, Presented: adm.Epoch, Current: p.Epoch, Removed: true}
	}
	if !adm.Present {
		if p.Epoch == LegacyEpoch && p.State == StatePlaced {
			return nil
		}
		return &StaleEpochError{ComputerID: p.ComputerID, Presented: LegacyEpoch, Current: p.Epoch}
	}
	if adm.Epoch != p.Epoch {
		return &StaleEpochError{ComputerID: p.ComputerID, Presented: adm.Epoch, Current: p.Epoch}
	}
	return CheckStart(p, adm.Site)
}

// RefusalWire is the wire body of any refusal in this package, or the zero
// value for an error that is not one.
func RefusalWire(err error) RefusalBody {
	var stale *StaleEpochError
	var missing *MissingError
	var site *SiteMismatchError
	var start *StartNotAllowedError
	switch {
	case errors.As(err, &stale):
		reason := ReasonCredentialBehind
		if stale.Removed {
			reason = ReasonRemoved
		}
		return RefusalBody{Error: ErrStalePlacementEpoch.Error(), Code: RefusalCode, Reason: reason}
	case errors.As(err, &missing):
		return RefusalBody{Error: "placement missing", Code: RefusalCodeMissing}
	case errors.As(err, &site):
		return RefusalBody{Error: "placement site mismatch", Code: RefusalCodeSite}
	case errors.As(err, &start):
		return RefusalBody{Error: "placement does not allow a start", Code: RefusalCodeStart}
	case errors.Is(err, ErrUnavailable):
		return RefusalBody{Error: "placement unavailable; retry shortly", Code: RefusalCodeUnavailable}
	}
	return RefusalBody{}
}

// RefusalStatus is the HTTP status of a refusal: a retriable 503 for an
// unavailable placement and never a 403 (a database blip is not a verdict on
// the writer), 403 for every verdict.
func RefusalStatus(err error) int {
	if errors.Is(err, ErrUnavailable) {
		return http.StatusServiceUnavailable
	}
	return http.StatusForbidden
}

// Relayed reports a request that came through another site's relay (station
// N2 sets X-Choir-Relayed-Site and -Guest on what it dials into home). The
// routes that admit a credential, import one or move an epoch are for home's
// own vmctl and refuse any such request, whatever else it carries.
func Relayed(r *http.Request) bool {
	for name := range r.Header {
		if strings.HasPrefix(http.CanonicalHeaderKey(name), "X-Choir-Relay") {
			return true
		}
	}
	return false
}
