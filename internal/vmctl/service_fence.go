package vmctl

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"path/filepath"
	"strings"

	sc "github.com/yusefmosiah/go-choir/internal/servicecontract"
)

// The fence between users' computers and platform services on a site (build
// plan station S2a, I0.1, I0.4, I0.7.7). Three pieces, none of which boots
// anything:
//
//   - the route and kind table (servicecontract.SiteRoutes), consulted by
//     SiteController.handle before any handler runs (default deny);
//   - servicecontract.CheckPrincipalVM, called by HostController.bind, the one
//     funnel of every route that reaches a VM directory, record or process;
//   - the kind of a VM's record (recordKind): an empty kind is a computer, and a
//     record whose kind, VM id and key disagree fails closed for that VM only.

// errServicesNotBuilt is what the four service routes answer in this build:
// they are registered and their instruction is verified like any other, but
// nothing starts (station S2b makes them real). The contract names no code for
// it (I0.3), so the strictest existing one is used: wrong_kind, 403.
const servicesNotBuilt = "service VMs are not implemented in this build"

// refusalErr carries a typed refusal as a hostError with its table status.
func refusalErr(err error) error {
	var r *sc.Refusal
	if asRefusal(err, &r) {
		return &hostError{Status: r.Status, Msg: r.Detail, Code: r.Code}
	}
	return hErr(http.StatusInternalServerError, err, "")
}

func asRefusal(err error, r **sc.Refusal) bool { return errors.As(err, r) }

// HasServiceVMPrefix is the ONE case rule for a VM id or directory name: a name
// that begins "service-" in any ASCII case is service-like (the contract's own
// test is case-sensitive; a filesystem or a lookalike need not be). The home
// guard, recordKind, HoldAll, BeginOrdinaryStart and the audit all call it.
func HasServiceVMPrefix(s string) bool {
	return len(s) >= len(sc.ServiceVMPrefix) && strings.EqualFold(s[:len(sc.ServiceVMPrefix)], sc.ServiceVMPrefix)
}

// HasServicePrincipalPrefix is the same rule for a principal: "service:" in any
// ASCII case.
func HasServicePrincipalPrefix(s string) bool {
	return len(s) >= len(sc.ServiceIDPrefix) && strings.EqualFold(s[:len(sc.ServiceIDPrefix)], sc.ServiceIDPrefix)
}

// MaxVMIDBytes bounds a VM id: one path element, far inside a file name limit.
// The contract grammar (IsComputerID, 96 bytes, no control byte) is for a
// PRINCIPAL; it says nothing of a VM id, so this layer owns the VM id's name
// rule, and everything that takes a VM id calls ValidVMID.
const MaxVMIDBytes = 128

// ValidVMID is the one name rule of a VM id and of its state directory: not
// empty, at most 128 bytes, no separator, no whitespace or control byte, not
// "." or "..", not hidden. imageStore.vmDir, the registry's ordinary start and
// the audit all call it; a name it refuses is refused by every handler.
func ValidVMID(id string) error {
	bad := func() error { return fmt.Errorf("invalid VM id %q", clipID(id)) }
	if id == "" || len(id) > MaxVMIDBytes || id == "." || id == ".." || strings.HasPrefix(id, ".") {
		return bad()
	}
	if strings.ContainsRune(id, '/') || strings.ContainsRune(id, filepath.Separator) || strings.ContainsAny(id, " \t\r\n") {
		return bad()
	}
	for _, r := range id {
		if r < 0x20 || r == 0x7f {
			return bad()
		}
	}
	if filepath.Base(id) != id {
		return bad()
	}
	return nil
}

// recordFault is why a record is inconsistent: Reason is a static, id-free
// string (the audit prints it); Detail is for the log.
type recordFault struct{ Reason, Detail string }

func (e *recordFault) Error() string { return e.Reason + ": " + e.Detail }

func fault(reason, format string, args ...any) error {
	return &recordFault{Reason: reason, Detail: fmt.Sprintf(format, args...)}
}

// writeRefusal answers a typed refusal: its status, its code.
func writeRefusal(w http.ResponseWriter, err error) {
	var r *sc.Refusal
	if asRefusal(err, &r) {
		writeVMCTLJSON(w, r.Status, vmctlErrorResponse{Error: r.Detail, Code: r.Code})
		return
	}
	log.Printf("vmctl: an untyped error reached a service refusal: %v", err)
	writeVMCTLJSON(w, http.StatusInternalServerError, vmctlErrorResponse{Error: "internal error"})
}

// clipID bounds what a log line or refusal echoes of a caller-supplied id.
func clipID(s string) string {
	if len(s) > 64 {
		s = s[:64] + "..."
	}
	return strings.ToValidUTF8(s, "?")
}

// recordKind is the kind of the record kept under key id (the VM id, the
// directory name), or an error when the record is inconsistent:
//
//   - an empty kind is a computer (a record written before the service VM kind);
//   - any other kind than computer or service is inconsistent;
//   - a record whose own VM id is set and differs from its key is inconsistent;
//   - a computer record may not have a service VM id or a service principal;
//   - a service record's principal and VM id must satisfy CheckPrincipalVM.
//
// So an empty-kind record whose VM id begins "service-" is inconsistent and
// fails closed (I0.7.7). It reads nothing but the record.
func recordKind(id string, rec *siteVMRecord) (string, error) {
	if rec.VMID != "" && rec.VMID != id {
		return "", fault("vm-id-differs-from-key", "record names VM %q under key %q", clipID(rec.VMID), clipID(id))
	}
	kind := rec.Kind
	if kind == "" {
		kind = sc.KindComputer
	}
	switch kind {
	case sc.KindComputer:
		if HasServiceVMPrefix(id) {
			return "", fault("computer-record-under-service-vm-id", "a computer record under a service VM id")
		}
		if sc.KindOfID(rec.ComputerID) != sc.KindComputer || HasServicePrincipalPrefix(rec.ComputerID) {
			return "", fault("computer-record-with-service-principal", "a computer record with a service principal")
		}
	case sc.KindService:
		if err := sc.CheckPrincipalVM(rec.ComputerID, id); err != nil || !sc.IsServiceID(rec.ComputerID) {
			return "", fault("service-record-principal-vm-mismatch", "a service record whose principal and VM id do not match")
		}
	default:
		return "", fault("unknown-kind", "unknown kind %q", clipID(kind))
	}
	return kind, nil
}

// StatusFor is Status for the instruction's principal: it adds the kind of the
// principal and the highest placement epoch this host has obeyed for it
// (I0.5), the record and the epoch read under one lock. The site's adapters use
// it; Status is unchanged.
func (h *HostController) StatusFor(vmID, computerID string) EndpointStatus {
	return h.statusOf(vmID, computerID, true)
}

// checkVMID is sc.CheckPrincipalVM plus one stricter rule of this layer: the
// contract's computer rule refuses a VM id beginning "service-" in lower case
// only, so a lookalike ("SERVICE-x") passes it. On a case-insensitive
// filesystem that would be a service's directory; here no computer VM id may
// begin "service-" in any ASCII case.
func checkVMID(computerID, vmID string) error {
	if err := sc.CheckPrincipalVM(computerID, vmID); err != nil {
		return err
	}
	if !sc.IsServiceID(computerID) && HasServiceVMPrefix(vmID) {
		return sc.Refuse(sc.CodePrincipalVMMismatch, "a computer's VM id is not a service VM id")
	}
	return nil
}
