package vmctl

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"syscall"

	sc "github.com/yusefmosiah/go-choir/internal/servicecontract"
	"github.com/yusefmosiah/go-choir/internal/vmrecords"
)

// AuditEntry is one judged record or bound pair. Key and Principal are the ids
// in clear: they are for the operator on the host (--ids) and never in Lines.
type AuditEntry struct {
	LineIndex int // index into FenceAudit.Lines
	Line      string
	Kind      string // "record" or "bound"
	Key       string
	Principal string
	Refused   bool
}

// FenceAudit is the result of AuditFence.
type FenceAudit struct {
	Lines       []string        // one per record and per bound pair, then a summary; no id appears in clear
	Entries     []AuditEntry    // the same, with ids
	RefusedKeys map[string]bool // VM ids a record or bound pair of which the fence refuses
	Records     int             // records read
	Bound       int             // bound pairs read
	Refused     int             // records and bound pairs the new fence would refuse
}

// AuditFence runs the site fence over what a host already holds, exactly as the
// handlers would, and writes nothing.
//
// Read-only and lock-free, and how that is known: it opens files only through
// os.ReadFile and os.ReadDir (O_RDONLY), never constructs a HostController
// (whose constructor creates the directory and renames held images), takes no
// flock or any lock, and does not touch the process table. The running
// controller writes its state file by write-to-temp-then-rename
// (writeJSONAtomic) and takes no file lock, so a concurrent read sees a whole
// old or a whole new file; a test runs it on a 0500 directory with a 0400
// file and requires every name, mode, mtime and byte to be unchanged.
//
// For each record: recordKind (the consistency rule), checkVMID with the
// record's own principal (what bind runs), and the kind the principal's form
// implies. For each bound pair: checkVMID. A state directory that is not a
// directory is an error; a missing state file is an empty one; an unparseable
// one is an error (the controller would refuse to start on it too). Ids never
// appear in the lines: a kind and an 8-hex hash prefix.
func AuditFence(dir string) (*FenceAudit, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("fence audit: the state directory cannot be read: %w", err)
	}
	a := &FenceAudit{RefusedKeys: map[string]bool{}}
	dirs, serviceLike := 0, 0
	for _, e := range entries {
		if e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
			dirs++
			if HasServiceVMPrefix(e.Name()) {
				serviceLike++
			}
		}
	}
	// The two state files a controller keeps, where internal/vmrecords says they
	// are (VMCTL_RECORDS_DIR, when set in this process's environment, else the
	// state directory): home's own and the one a site keeps.
	for i, path := range []string{vmrecords.HostOpsState(dir), vmrecords.SiteInstructions(dir)} {
		name := "home"
		if i == 1 {
			name = "site"
		}
		var st siteState
		if err := readJSON(path, &st); err != nil {
			if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
				a.Lines = append(a.Lines, fmt.Sprintf("file=%s absent", fileLabel(name)))
				continue
			}
			return nil, fmt.Errorf("fence audit: %s cannot be read: %w", fileLabel(name), err)
		}
		label := fileLabel(name)
		ids := make([]string, 0, len(st.VMs))
		for id := range st.VMs {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		for _, id := range ids {
			rec := st.VMs[id]
			if rec == nil {
				continue
			}
			a.Records++
			verdict := "ok"
			kind, kerr := recordKind(id, rec)
			owner, bound := st.Bound[id]
			switch {
			case ValidVMID(id) != nil:
				verdict = "REFUSED code=http-400 reason=vm-id-name"
			case kerr != nil:
				var rf *recordFault
				reason := "inconsistent"
				if errors.As(kerr, &rf) {
					reason = rf.Reason
				}
				verdict = "REFUSED code=wrong_kind reason=" + reason
			default:
				if err := checkVMID(rec.ComputerID, id); err != nil {
					verdict = "REFUSED code=" + sc.CodeOf(err) + " reason=principal-vm-pair"
				} else if kind != sc.KindOfID(rec.ComputerID) {
					verdict = "REFUSED code=wrong_kind reason=kind-differs-from-principal"
				} else if bound && owner != rec.ComputerID {
					verdict = "REFUSED code=http-403 reason=bound-to-another-principal"
				}
			}
			refused := strings.HasPrefix(verdict, "REFUSED")
			if refused {
				a.Refused++
				a.RefusedKeys[id] = true
			}
			if kerr != nil {
				kind = "?"
			}
			line := fmt.Sprintf("file=%s record key=%s kind=%s principal=%s phase=%s verdict=%s",
				label, tag(id), kind, tag(rec.ComputerID)+"/"+formOf(rec.ComputerID), safePhase(rec.Phase), verdict)
			a.Lines = append(a.Lines, line)
			a.Entries = append(a.Entries, AuditEntry{LineIndex: len(a.Lines) - 1, Line: line, Kind: "record", Key: id, Principal: rec.ComputerID, Refused: refused})
		}
		bids := make([]string, 0, len(st.Bound))
		for id := range st.Bound {
			bids = append(bids, id)
		}
		sort.Strings(bids)
		for _, id := range bids {
			owner := st.Bound[id]
			a.Bound++
			verdict := "ok"
			if ValidVMID(id) != nil {
				verdict = "REFUSED code=http-400 reason=vm-id-name"
			} else if err := checkVMID(owner, id); err != nil {
				verdict = "REFUSED code=" + sc.CodeOf(err) + " reason=principal-vm-pair"
			}
			refused := strings.HasPrefix(verdict, "REFUSED")
			if refused {
				a.Refused++
				a.RefusedKeys[id] = true
			}
			line := fmt.Sprintf("file=%s bound vm=%s owner=%s verdict=%s", label, tag(id), tag(owner)+"/"+formOf(owner), verdict)
			a.Lines = append(a.Lines, line)
			a.Entries = append(a.Entries, AuditEntry{LineIndex: len(a.Lines) - 1, Line: line, Kind: "bound", Key: id, Principal: owner, Refused: refused})
		}
	}
	a.Lines = append(a.Lines, fmt.Sprintf("summary records=%d bound=%d refused=%d state_dirs=%d service_like_dirs=%d", a.Records, a.Bound, a.Refused, dirs, serviceLike))
	return a, nil
}

func fileLabel(name string) string { return name + "-state" }

// tag is a short hash of an id: stable across runs so two lines about one id
// can be matched, and not reversible by reading the output.
func tag(id string) string {
	sum := sha256.Sum256([]byte(id))
	return "h:" + hex.EncodeToString(sum[:4])
}

// formOf is the form of a principal, never its text.
func formOf(id string) string {
	switch {
	case id == "":
		return "empty"
	case sc.IsServiceID(id):
		return "service-form"
	case !sc.IsComputerID(id):
		return "invalid"
	}
	return "computer-form"
}

func safePhase(p string) string {
	switch p {
	case "starting", "running", "stopped":
		return p
	}
	return "other"
}
