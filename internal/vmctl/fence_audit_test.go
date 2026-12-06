package vmctl

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/vmrecords"
)

// The audit runs the new fence over what a live host already holds, read-only,
// and prints nothing identifying (this repository is public).

func writeState(t *testing.T, path string, st siteState) {
	t.Helper()
	raw, _ := json.Marshal(st)
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

func dirSnapshot(t *testing.T, dir string) string {
	t.Helper()
	var out []string
	_ = filepath.Walk(dir, func(p string, fi os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		b := []byte{}
		if fi.Mode().IsRegular() {
			b, _ = os.ReadFile(p)
		}
		out = append(out, p+"|"+fi.Mode().String()+"|"+fi.ModTime().Format(time.RFC3339Nano)+"|"+string(b))
		return nil
	})
	sort.Strings(out)
	return strings.Join(out, "\n")
}

func TestFenceAuditJudgesEveryRecordAndBoundPair(t *testing.T) {
	dir := t.TempDir()
	writeState(t, filepath.Join(dir, "host-ops-state.json"), siteState{
		Epochs: map[string]int64{"alice-computer-xyz": 3}, StopFloor: map[string]int64{},
		Bound: map[string]string{"vm-alice-1": "alice-computer-xyz", "vm-bob-2": "bob-computer-qrs", "service-secretname": "service:secretname", "vm-weird": "service:secretname"},
		VMs: map[string]*siteVMRecord{
			"vm-alice-1":         {ComputerID: "alice-computer-xyz", VMID: "vm-alice-1", Phase: "running"},                          // old record, no kind: ok
			"vm-bob-2":           {ComputerID: "bob-computer-qrs", VMID: "vm-bob-2", Kind: "computer", Phase: "stopped"},            // ok
			"service-secretname": {ComputerID: "service:secretname", VMID: "service-secretname", Kind: "service", Phase: "running"}, // ok (service)
			"vm-moved":           {ComputerID: "carol-computer", VMID: "vm-elsewhere", Phase: "running"},                            // refused: key differs
			"SERVICE-upper":      {ComputerID: "dave-computer", VMID: "SERVICE-upper", Phase: "running"},                            // refused: service-like, empty kind
			"vm-weird":           {ComputerID: "service:secretname", VMID: "vm-weird", Phase: "running"},                            // refused
		},
	})
	a, err := AuditFence(dir)
	if err != nil {
		t.Fatal(err)
	}
	if a.Records != 6 || a.Bound != 4 || a.Refused != 4 { // three records and one bound pair
		t.Fatalf("records %d refused %d, want 6 records, 4 pairs, 4 refused (3 records and 1 pair):\n%s", a.Records, a.Refused, strings.Join(a.Lines, "\n"))
	}
	all := strings.Join(a.Lines, "\n")
	for _, secret := range []string{"alice", "bob", "carol", "dave", "secretname", "xyz", "qrs", "vm-1", "vm-2", "elsewhere", "upper", "weird", "moved", dir} {
		if strings.Contains(all, secret) {
			t.Errorf("the audit printed an identifying string %q:\n%s", secret, all)
		}
	}
	if strings.Count(all, "verdict=REFUSED") != 4 || !strings.Contains(all, "verdict=ok") {
		t.Errorf("verdicts missing:\n%s", all)
	}
	// every refused line names a static reason
	for _, l := range a.Lines {
		if strings.Contains(l, "REFUSED") && !strings.Contains(l, "reason=") {
			t.Errorf("a refused line has no reason: %s", l)
		}
	}
}

func TestFenceAuditIsReadOnlyAndNeedsNoLock(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, ".site-instructions.json")
	writeState(t, f, siteState{Bound: map[string]string{"vm-a": "comp-a"}, VMs: map[string]*siteVMRecord{"vm-a": {ComputerID: "comp-a", VMID: "vm-a", Phase: "running"}}})
	_ = os.Mkdir(filepath.Join(dir, "vm-a"), 0o755)
	_ = os.Mkdir(filepath.Join(dir, "service-x"), 0o755)
	if err := os.Chmod(f, 0o400); err != nil {
		t.Fatal(err)
	}
	if os.Geteuid() != 0 {
		if err := os.Chmod(dir, 0o500); err != nil { // no create, no rename, no unlink in the directory
			t.Fatal(err)
		}
		defer os.Chmod(dir, 0o700)
	}
	before := dirSnapshot(t, dir)
	a, err := AuditFence(dir)
	if err != nil {
		t.Fatalf("the audit failed on a read-only directory: %v", err)
	}
	if a.Records != 1 || a.Refused != 0 {
		t.Fatalf("records %d refused %d", a.Records, a.Refused)
	}
	if after := dirSnapshot(t, dir); after != before {
		t.Fatalf("the audit changed the state directory:\n%s\n---\n%s", before, after)
	}
}

func TestFenceAuditAbsentAndBrokenFiles(t *testing.T) {
	dir := t.TempDir()
	a, err := AuditFence(dir)
	if err != nil || a.Records != 0 || a.Refused != 0 {
		t.Fatalf("an empty directory: %+v %v", a, err)
	}
	if _, err := AuditFence(filepath.Join(dir, "nope")); err == nil {
		t.Fatal("a state directory that does not exist is an error")
	}
	if err := os.WriteFile(filepath.Join(dir, "host-ops-state.json"), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := AuditFence(dir); err == nil {
		t.Fatal("an unparseable state file is an error (the controller would refuse it too)")
	}
}

// One list of fixture states drives the audit, bind (through Touch, which runs
// vmDir first) and a real route; their refusal sets must be equal. A check
// added to bind or vmDir and not to the audit makes a fixture disagree.
type auditFixture struct {
	name  string
	key   string
	rec   siteVMRecord
	owner string // Bound[key], "" for none
}

func auditFixtures() []auditFixture {
	long := "vm-" + strings.Repeat("a", 126) // 129 bytes
	return []auditFixture{
		{"old record without kind", "vm-1", siteVMRecord{ComputerID: "c1", VMID: "vm-1"}, "c1"},
		{"explicit computer", "vm-2", siteVMRecord{ComputerID: "c2", VMID: "vm-2", Kind: "computer"}, "c2"},
		{"record with no bound entry", "vm-3", siteVMRecord{ComputerID: "c3", VMID: "vm-3"}, ""},
		{"bound to another principal", "vm-4", siteVMRecord{ComputerID: "c4", VMID: "vm-4"}, "c-other"},
		{"key with a control byte", "vm-\x01x", siteVMRecord{ComputerID: "c5", VMID: "vm-\x01x"}, "c5"},
		{"key of 129 bytes", long, siteVMRecord{ComputerID: "c6", VMID: long}, "c6"},
		{"key of 128 bytes", long[:128], siteVMRecord{ComputerID: "c6b", VMID: long[:128]}, "c6b"},
		{"key with a space", "vm 7", siteVMRecord{ComputerID: "c7", VMID: "vm 7"}, "c7"},
		{"key with a separator", "a/b", siteVMRecord{ComputerID: "c8", VMID: "a/b"}, "c8"},
		{"hidden key", ".hidden", siteVMRecord{ComputerID: "c9", VMID: ".hidden"}, "c9"},
		{"key with a separator, no bound entry", "a/b9", siteVMRecord{ComputerID: "c8b", VMID: "a/b9"}, ""},
		{"hidden key, no bound entry", ".hidden9", siteVMRecord{ComputerID: "c9b", VMID: ".hidden9"}, ""},
		{"key differs from the record's VM id", "vm-10", siteVMRecord{ComputerID: "c10", VMID: "vm-elsewhere"}, "c10"},
		{"upper-case service-like key", "SERVICE-up", siteVMRecord{ComputerID: "c11", VMID: "SERVICE-up"}, "c11"},
		{"empty kind under a service key", "service-x", siteVMRecord{ComputerID: "c12", VMID: "service-x"}, "c12"},
		{"service principal on a computer key", "vm-13", siteVMRecord{ComputerID: "Service:q", VMID: "vm-13"}, "Service:q"},
		{"unknown kind", "vm-14", siteVMRecord{ComputerID: "c14", VMID: "vm-14", Kind: "robot"}, "c14"},
		{"consistent service record", "service-probe", siteVMRecord{ComputerID: "service:probe", VMID: "service-probe", Kind: "service"}, "service:probe"},
	}
}

func TestFenceAuditAgreesWithBindAndRoutes(t *testing.T) {
	dir := t.TempDir()
	file := vmrecords.HostOpsState(dir)
	st := siteState{VMs: map[string]*siteVMRecord{}, Bound: map[string]string{}}
	for _, f := range auditFixtures() {
		rec := f.rec
		st.VMs[f.key] = &rec
		if f.owner != "" {
			st.Bound[f.key] = f.owner
		}
	}
	writeState(t, file, st)
	a, err := AuditFence(dir)
	if err != nil {
		t.Fatal(err)
	}
	// bind's side: a controller loaded from the same file, asked as the
	// record's own principal (Touch is vmDir then bind, as every route is).
	work := t.TempDir()
	wfile := vmrecords.HostOpsState(work)
	raw, _ := os.ReadFile(file)
	_ = os.WriteFile(wfile, raw, 0o600)
	hc, err := newHostController(HostConfig{Label: "t", StateDir: t.TempDir(), StateFile: func() string { return wfile }, Host: func() SiteHost { return newFakeSiteHost() }})
	if err != nil {
		t.Fatal(err)
	}
	// a real route's side: a site controller on its own copy of the same file
	rf := newSiteFixtureWithState(t, raw)
	// refused (kind, key) pairs from the audit's own entries: a record line and
	// a bound line of one key never mask each other
	refusedPair := map[string]bool{}
	for _, e := range a.Entries {
		if e.Refused {
			refusedPair[e.Kind+"|"+e.Key] = true
		}
	}
	for _, f := range auditFixtures() {
		auditRefuses := refusedPair["record|"+f.key]
		touchRefuses := hc.Touch(f.key, f.rec.ComputerID) != nil
		if auditRefuses != touchRefuses {
			t.Errorf("%s: the audit refuses=%v, vmDir+bind refuse=%v", f.name, auditRefuses, touchRefuses)
		}
		if sc := f.rec.ComputerID; !strings.HasPrefix(strings.ToLower(sc), "service:") {
			status, ans := rf.call("GET", "/internal/site/status?vm_id="+url.QueryEscape(f.key), "", rf.signed("status", f.rec.ComputerID, 1, "node-a", ""))
			if routeRefuses := status != http.StatusOK; auditRefuses != routeRefuses {
				t.Errorf("%s: the audit refuses=%v, the real route answered %d %s", f.name, auditRefuses, status, ans)
			}
		}
	}
	// a bound pair is judged by vmDir and checkVMID alone: its own refusals
	for _, f := range auditFixtures() {
		if f.owner == "" {
			continue
		}
		want := ValidVMID(f.key) != nil || checkVMID(f.owner, f.key) != nil
		if got := refusedPair["bound|"+f.key]; got != want {
			t.Errorf("%s: the audit's bound line refuses=%v, the name and pair rules say %v", f.name, got, want)
		}
	}
	if a.Refused == 0 || len(a.RefusedKeys) == 0 {
		t.Fatal("the fixture list refused nothing: the comparison is vacuous")
	}
}

// The one VM-id name predicate: the same refusals from vmDir, the audit and
// the registry's ordinary start (it must not admit what Start then refuses).
func TestValidVMIDIsOneRuleForVMDirAndOrdinaryStart(t *testing.T) {
	f := newSiteFixture(t)
	for _, id := range []string{"vm-\x01x", strings.Repeat("a", 129), "a/b", "/", "..", ".h", "a b", ""} {
		if ValidVMID(id) == nil {
			t.Errorf("ValidVMID(%q) accepted", clipID(id))
		}
		if _, err := f.ctl.images.vmDir(id); err == nil {
			t.Errorf("vmDir(%q) accepted", clipID(id))
		}
		if end, err := f.ctl.hc.BeginOrdinaryStart(id, func() (string, int64, error) { return "c1", 1, nil }); err == nil {
			end()
			t.Errorf("an ordinary start admitted %q, which Start refuses", clipID(id))
		}
	}
	for _, id := range []string{"vm-abc", strings.Repeat("a", 128), "a.b"} {
		if err := ValidVMID(id); err != nil {
			t.Errorf("ValidVMID(%q) = %v", id, err)
		}
	}
}

func TestFenceAuditEntriesCarryIDsOnlyForTheOperator(t *testing.T) {
	dir := t.TempDir()
	writeState(t, vmrecords.HostOpsState(dir), siteState{VMs: map[string]*siteVMRecord{"service-x": {ComputerID: "someone-secret", VMID: "service-x"}}})
	a, err := AuditFence(dir)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.Join(a.Lines, "\n"), "someone-secret") {
		t.Fatal("an id is in the public lines")
	}
	found := false
	for _, e := range a.Entries {
		if e.Refused && e.Key == "service-x" && e.Principal == "someone-secret" {
			found = true
		}
	}
	if !found {
		t.Fatalf("the refused entry does not carry its key and principal for --ids: %+v", a.Entries)
	}
}
