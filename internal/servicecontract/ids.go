package servicecontract

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

const (
	KindComputer = "computer"
	KindService  = "service"

	ServiceIDPrefix = "service:" // the canonical principal of a service: "service:<name>"
	ServiceVMPrefix = "service-" // its VM id and state directory: "service-<name>"

	// MaxComputerIDBytes is the width of placements.computer_id (VARCHAR(96)).
	MaxComputerIDBytes = 96
)

var (
	// ServiceNameRE: 2 to 31 characters, so "service-"+name is at most 39,
	// inside the jailer's 64 (vmmanager.validJailerID) and one path element.
	// The SQL CHECK of I0.9 carries the same expression; Go's `$` matches only
	// at the end of the text, so a trailing newline is refused.
	// OPEN POINT (lead): the expression allows a trailing hyphen and "--";
	// kept as the plan and SQL state it so the two cannot differ.
	ServiceNameRE = regexp.MustCompile(`^[a-z][a-z0-9-]{1,30}$`)
	// ReleaseIDRE is vmmanager's releaseIDPattern: the 32-character nix store
	// hash (the whole hash, not a prefix), no path separator possible.
	ReleaseIDRE = regexp.MustCompile(`^[0-9a-df-np-sv-z]{32}$`)
)

// IsServiceID reports whether id has the form of a service principal. It is
// a form test only (case-sensitive, as the SQL CHECK's left(computer_id, 8)
// is); ServiceName also validates the name.
func IsServiceID(id string) bool { return strings.HasPrefix(id, ServiceIDPrefix) }

// KindOfID (principals, the "service:" id space; VM ids and directories are
// VMIsService in vmmanager) is KindService for a service form, KindComputer otherwise. It is
// the ONLY place a kind is derived from an id.
func KindOfID(id string) string {
	if IsServiceID(id) {
		return KindService
	}
	return KindComputer
}

func checkName(name string) error {
	if !ServiceNameRE.MatchString(name) {
		return Refuse(CodeInvalidLaunch, "service name %q is not %s", clip(name), ServiceNameRE)
	}
	return nil
}

// ServiceID returns "service:"+name, or an error if name is not ServiceNameRE.
func ServiceID(name string) (string, error) {
	if err := checkName(name); err != nil {
		return "", err
	}
	return ServiceIDPrefix + name, nil
}

// ServiceName returns the name of a service id, or an error (wrong form or a
// name that is not ServiceNameRE).
func ServiceName(id string) (string, error) {
	if !IsServiceID(id) {
		return "", Refuse(CodeWrongKind, "%q is not a service id", clip(id))
	}
	name := strings.TrimPrefix(id, ServiceIDPrefix)
	if err := checkName(name); err != nil {
		return "", err
	}
	return name, nil
}

// ServiceVMID is THE derivation of a service's VM id and state directory from
// its name: "service-"+name. No other code builds this string. The result
// never begins "vm-" or "candidate-", so retention (which prunes those) and
// the computer VM id space cannot claim it, whatever the name.
func ServiceVMID(name string) (string, error) {
	if err := checkName(name); err != nil {
		return "", err
	}
	return ServiceVMPrefix + name, nil
}

// IsComputerID is the predicate for a computer id, and the ONE definition of
// what the route fence and the migration refuse. Computer ids are opaque to
// this package, so it refuses only what can never be one: empty; more than
// MaxComputerIDBytes BYTES; not UTF-8; a control character (below 0x20, or
// 0x7f); a leading or trailing ASCII space; or a prefix "service:" in ANY
// ASCII case (a confusable of the service form: stricter than the
// case-sensitive form test and the SQL CHECK, which would call "Service:x" a
// computer). Every clause is ASCII-only on purpose so that
// PlacementsKindPrecheckSQL can state exactly the same predicate in
// PostgreSQL (no Unicode folding or trimming on either side).
func IsComputerID(id string) bool {
	if id == "" || len(id) > MaxComputerIDBytes || !utf8.ValidString(id) {
		return false
	}
	for _, r := range id {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	if id[0] == ' ' || id[len(id)-1] == ' ' {
		return false
	}
	if len(id) >= len(ServiceIDPrefix) && asciiEqualFold(id[:len(ServiceIDPrefix)], ServiceIDPrefix) {
		return false
	}
	return true
}

// asciiEqualFold compares a to b folding only ASCII letters.
func asciiEqualFold(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		x, y := a[i], b[i]
		if 'A' <= x && x <= 'Z' {
			x += 'a' - 'A'
		}
		if 'A' <= y && y <= 'Z' {
			y += 'a' - 'A'
		}
		if x != y {
			return false
		}
	}
	return true
}

// CheckPrincipalVM is the one id-to-VM check for a SERVICE, and a refusal of a
// service/computer collision for a computer (revision 3, I0.1). It returns a
// typed principal_vm_mismatch:
//   - id is a service form: vmID must equal ServiceVMID(ServiceName(id));
//   - id is not a service form: it must be a computer id (IsComputerID) and
//     vmID must be non-empty and must not begin "service-".
//
// What it does NOT do: it does not tie a computer id to ITS VM id. Today that
// tie is home's signature over the body or query that names both and
// HostController.bind's first-binder-wins record. A computer instruction
// pairing id A with computer VM id B passes here.
// OPEN POINT (lead): the plan says only "vmID must not begin service-" for a
// computer; the stricter IsComputerID and non-empty checks are kept.
func CheckPrincipalVM(id, vmID string) error {
	mismatch := func(why string) error {
		return Refuse(CodePrincipalVMMismatch, "principal %q and VM id %q do not match: %s", clip(id), clip(vmID), why)
	}
	if IsServiceID(id) {
		name, err := ServiceName(id)
		if err != nil {
			return mismatch("not a valid service id")
		}
		want, err := ServiceVMID(name)
		if err != nil || vmID != want {
			return mismatch("a service's VM id is derived from its name")
		}
		return nil
	}
	if !IsComputerID(id) {
		return mismatch("not a computer id")
	}
	if vmID == "" || strings.HasPrefix(vmID, ServiceVMPrefix) {
		return mismatch("a computer's VM id is not a service VM id")
	}
	return nil
}

// clip bounds what a refusal echoes of caller input.
func clip(s string) string {
	if len(s) > 64 {
		s = s[:64] + "..."
	}
	return strings.ToValidUTF8(s, "?")
}

// CheckStoreName is the rule for the NAME argument of every ServiceStore
// method (placement.Store's service methods and FakeServiceStore): a bare
// name. A string of the service-id form is an id and not a name: wrong_kind
// (the caller confused kinds); anything else that is not ServiceNameRE is
// invalid_launch. A computer's id such as "computer-1" is name-shaped and
// is a valid name: a service row is addressed only by "service:"+name, so it
// can never reach a computer row.
func CheckStoreName(name string) error {
	if IsServiceID(name) {
		return Refuse(CodeWrongKind, "a store method takes a service name, not the id %q", clip(name))
	}
	return checkName(name)
}

// CheckComputerID is guardComputer's rule (internal/placement, S1): a computer
// row may be created or changed only for an id the route fence would accept.
// Anything that is not IsComputerID (a "service:" id in any ASCII case, an
// empty id, control characters, edge spaces, over 96 bytes) is wrong_kind, so
// no lookalike can be written that no route could then address.
func CheckComputerID(id string) error {
	if IsServiceID(id) || !IsComputerID(id) {
		return Refuse(CodeWrongKind, "%q is not a computer id", clip(id))
	}
	return nil
}
