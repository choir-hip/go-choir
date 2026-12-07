package servicecontract

import "net/http"

// SiteRoute is one row of the route and kind table (I0.4): a signed operation,
// the route that carries it, and the kind of principal it may act on.
type SiteRoute struct {
	Op      string // the signed SiteInstruction.Op
	Method  string
	Pattern string
	Kind    string // KindComputer or KindService
	// Station is the station that lands the route: "" for the sixteen that
	// exist today, "S2a" or "S2b" for the four service routes.
	Station string
}

// SiteRoutes is the default-deny table as data. SiteController.handle looks an
// operation up here before any handler runs (CheckOpKind): an operation that
// is not here is wrong_kind (the table holds exactly the registered
// operations). The forward
// (siteforward.Prefix) is not an instruction and is not in the table.
var SiteRoutes = []SiteRoute{
	{Op: "status", Method: http.MethodGet, Pattern: "/internal/site/status", Kind: KindComputer},
	{Op: "preflight", Method: http.MethodPost, Pattern: "/internal/site/preflight", Kind: KindComputer},
	{Op: "quiesce", Method: http.MethodPost, Pattern: "/internal/site/quiesce", Kind: KindComputer},
	{Op: "checksum", Method: http.MethodPost, Pattern: "/internal/site/checksum", Kind: KindComputer},
	{Op: "image_read", Method: http.MethodGet, Pattern: "/internal/site/image/read", Kind: KindComputer},
	{Op: "image_read_live", Method: http.MethodGet, Pattern: "/internal/site/image/read-live", Kind: KindComputer},
	{Op: "image_digests", Method: http.MethodGet, Pattern: "/internal/site/image/digests", Kind: KindComputer},
	{Op: "image_write_blocks", Method: http.MethodPut, Pattern: "/internal/site/image/write-blocks", Kind: KindComputer},
	{Op: "image_received", Method: http.MethodGet, Pattern: "/internal/site/image/received", Kind: KindComputer},
	{Op: "image_write", Method: http.MethodPut, Pattern: "/internal/site/image/write", Kind: KindComputer},
	{Op: "image_finish", Method: http.MethodPost, Pattern: "/internal/site/image/finish", Kind: KindComputer},
	{Op: "start", Method: http.MethodPost, Pattern: "/internal/site/start", Kind: KindComputer},
	{Op: "stop", Method: http.MethodPost, Pattern: "/internal/site/stop", Kind: KindComputer},
	{Op: "stop_for_restart", Method: http.MethodPost, Pattern: "/internal/site/stop-for-restart", Kind: KindComputer},
	{Op: "supersede", Method: http.MethodPost, Pattern: "/internal/site/supersede", Kind: KindComputer},
	{Op: "restore", Method: http.MethodPost, Pattern: "/internal/site/restore", Kind: KindComputer},
	// live: every VM id the site's process table shows (a read; the switch's stop
	// uses it to prove nothing runs that no placement names).
	{Op: "live", Method: http.MethodGet, Pattern: "/internal/site/live", Kind: KindComputer},

	// The service family (slice 1): the kind is the signed operation.
	{Op: "service_status", Method: http.MethodGet, Pattern: "/internal/site/service/status", Kind: KindService, Station: "S2a"},
	{Op: "service_start", Method: http.MethodPost, Pattern: "/internal/site/service/start", Kind: KindService, Station: "S2b"},
	{Op: "service_stop", Method: http.MethodPost, Pattern: "/internal/site/service/stop", Kind: KindService, Station: "S2b"},
	{Op: "service_restart", Method: http.MethodPost, Pattern: "/internal/site/service/restart", Kind: KindService, Station: "S2b"},
}

// KindOfOp is the kind the table gives an operation, and whether the table
// lists it at all (registered or denied by name).
func KindOfOp(op string) (string, bool) {
	for _, r := range SiteRoutes {
		if r.Op == op {
			return r.Kind, true
		}
	}
	return "", false
}

// CheckOpKind is what handle consults before any handler: default deny. An
// operation not in the table is wrong_kind; so is one whose id is not of the
// kind the table names (a service op needs the service form; a computer op
// needs IsComputerID). It reads nothing of the id but its form. The order of a
// service request's checks is: CheckOpKind, then the body's CheckInstruction,
// then the body's Validate (so a malformed id with a valid body name is
// principal_vm_mismatch, and a body that is itself malformed is invalid_launch).
func CheckOpKind(op, id string) error {
	for _, r := range SiteRoutes {
		if r.Op != op {
			continue
		}
		switch r.Kind {
		case KindService:
			// A service route needs the service FORM; the name is checked by
			// the body check (CheckInstruction) and CheckPrincipalVM.
			if !IsServiceID(id) {
				return Refuse(CodeWrongKind, "operation %q is for a service, not for %q", op, clip(id))
			}
		default:
			// A computer route needs a computer id STRICTLY (IsComputerID): the
			// lookalikes "Service:x", " service:x", "" and control characters are
			// refused, not classed as computers.
			if !IsComputerID(id) {
				return Refuse(CodeWrongKind, "operation %q is for a computer, not for %q", op, clip(id))
			}
		}
		return nil
	}
	return Refuse(CodeWrongKind, "operation %q is not in the route table", clip(op))
}
