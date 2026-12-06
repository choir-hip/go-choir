package servicecontract

import (
	"errors"
	"strings"
	"testing"
)

// Failure list for the id functions (written before the code). Each of these
// must be refused, and none may panic:
//
//	names: "", one character, uppercase, leading digit, leading hyphen,
//	underscore, dot, "..", slash, backslash, space, NUL, a trailing newline,
//	accented and cyrillic and full-width letters, 32 characters, 100 characters
//	ids: wrong prefix case, double prefix, empty name, a computer-looking id
//	pairs: a service id with a computer's VM id, a computer id with a service VM
//	id, a service id with another service's VM id, "service-" with no name
//	collisions: a name that begins "vm-" or "candidate-" or "service-" must not
//	produce a VM id that a computer rule or retention rule would claim.

var hostileNames = []string{
	"", "a", "A", "Probe", "1probe", "-probe", "pro_be", "pro.be", ".", "..", "../x", "a/b", "a\\b",
	"a b", "a\x00b", "probe\n", "\nprobe", "probé", "пробе", "ｐｒｏｂｅ", "日本語名前",
	strings.Repeat("a", 32), strings.Repeat("a", 100), "a/../b", "pro\tbe",
}

func TestServiceNameRefusesHostileNames(t *testing.T) {
	for _, n := range hostileNames {
		if _, err := ServiceID(n); err == nil {
			t.Errorf("ServiceID(%q) accepted", n)
		}
		if _, err := ServiceVMID(n); err == nil {
			t.Errorf("ServiceVMID(%q) accepted", n)
		}
		if _, err := ServiceName(ServiceIDPrefix + n); err == nil {
			t.Errorf("ServiceName(service:%q) accepted", n)
		}
		var r *Refusal
		if _, err := ServiceID(n); !errors.As(err, &r) || r.Code != CodeInvalidLaunch {
			t.Errorf("ServiceID(%q) error %v is not a typed invalid_launch", n, err)
		}
	}
}

func TestServiceNameAcceptsGoodNames(t *testing.T) {
	for _, n := range []string{"ab", "probe", "a-b", "a1", "podcast-worker", "vm-abc", "service-x", "candidate-x", "a--b", "a-", strings.Repeat("a", 31)} {
		id, err := ServiceID(n)
		if err != nil {
			t.Fatalf("ServiceID(%q): %v", n, err)
		}
		if id != "service:"+n {
			t.Errorf("ServiceID(%q) = %q", n, id)
		}
		back, err := ServiceName(id)
		if err != nil || back != n {
			t.Errorf("ServiceName(%q) = %q, %v", id, back, err)
		}
		vm, err := ServiceVMID(n)
		if err != nil || vm != "service-"+n {
			t.Errorf("ServiceVMID(%q) = %q, %v", n, vm, err)
		}
		if strings.HasPrefix(vm, "vm-") || strings.HasPrefix(vm, "candidate-") {
			t.Errorf("service VM id %q would be claimed by a computer's retention rule", vm)
		}
		if err := CheckPrincipalVM(id, vm); err != nil {
			t.Errorf("CheckPrincipalVM(%q,%q): %v", id, vm, err)
		}
	}
}

func TestServiceNameRefusesBadIDs(t *testing.T) {
	for _, id := range []string{"", "service:", "Service:probe", "SERVICE:probe", "service:service:x", "service:Probe", "service: probe", "service:probe/x",
		"probe", "service-probe", "vm-abc", "computer-1", "service::probe", " service:probe", "service:probe "} {
		if _, err := ServiceName(id); err == nil {
			t.Errorf("ServiceName(%q) accepted", id)
		}
	}
}

func TestFormPredicates(t *testing.T) {
	if !IsServiceID("service:probe") || !IsServiceID("service:") || !IsServiceID("service:Ω") {
		t.Error("a service form is not recognised")
	}
	for _, id := range []string{"", "Service:probe", "service-probe", "xservice:probe", "vm-1"} {
		if IsServiceID(id) {
			t.Errorf("IsServiceID(%q)", id)
		}
	}
	if KindOfID("service:probe") != KindService || KindOfID("service:") != KindService || KindOfID("vm-1") != KindComputer || KindOfID("") != KindComputer {
		t.Error("KindOfID")
	}
}

func TestIsComputerID(t *testing.T) {
	for _, id := range []string{"computer-1", "vm-abc", "u_1:desktop-2", "service-probe", "a", "ſervice:x" /* ASCII-only fold, as the SQL precheck */, "a b", "\u00a0x", "\u00a0"} {
		if !IsComputerID(id) {
			t.Errorf("IsComputerID(%q) = false", id)
		}
	}
	for _, id := range []string{"", "service:probe", "service:", "Service:probe", "SERVICE:x", " service:x", "x ", "a\x00b", "a\nb", "a\x7fb", strings.Repeat("a", 97), strings.Repeat("é", 49), "a\xffb"} {
		if IsComputerID(id) {
			t.Errorf("IsComputerID(%q) = true", id)
		}
	}
	if !IsComputerID(strings.Repeat("a", 96)) {
		t.Error("96 bytes is the column width and is allowed")
	}
}

func TestCheckPrincipalVM(t *testing.T) {
	cases := []struct {
		id, vm string
		ok     bool
	}{
		{"service:probe", "service-probe", true},
		{"service:probe", "service-other", false},
		{"service:probe", "vm-abc", false},
		{"service:probe", "", false},
		{"service:probe", "service-", false},
		{"service:probe", "service-probe/../x", false},
		{"service:probe", "service-probe\n", false},
		{"service:vm-abc", "service-vm-abc", true},
		{"service:vm-abc", "vm-abc", false},
		{"service:Probe", "service-Probe", false},
		{"service:", "service-", false},
		{"computer-1", "vm-abc", true},
		{"computer-1", "service-probe", false},
		{"computer-1", "service-", false},
		{"computer-1", "candidate-x", true},
		{"service-probe", "vm-abc", true},
		{"", "vm-abc", false},
		{"computer-1", "", false},
		{"Service:probe", "vm-abc", false},
	}
	for _, c := range cases {
		err := CheckPrincipalVM(c.id, c.vm)
		if (err == nil) != c.ok {
			t.Errorf("CheckPrincipalVM(%q,%q) = %v, want ok=%v", c.id, c.vm, err, c.ok)
			continue
		}
		if err != nil {
			var r *Refusal
			if !errors.As(err, &r) || r.Code != CodePrincipalVMMismatch || r.Status != 403 {
				t.Errorf("CheckPrincipalVM(%q,%q) = %v, not a typed principal_vm_mismatch/403", c.id, c.vm, err)
			}
		}
	}
}

func TestCheckStoreName(t *testing.T) {
	for _, n := range []string{"probe", "computer-1", "vm-abc", "a-b"} {
		if err := CheckStoreName(n); err != nil {
			t.Errorf("%q: %v", n, err)
		}
	}
	for n, code := range map[string]string{"service:probe": CodeWrongKind, "service:": CodeWrongKind, "": CodeInvalidLaunch, "Probe": CodeInvalidLaunch,
		"../x": CodeInvalidLaunch, "Service:probe": CodeInvalidLaunch, "a/b": CodeInvalidLaunch} {
		if got := CodeOf(CheckStoreName(n)); got != code {
			t.Errorf("%q: %q, want %q", n, got, code)
		}
	}
}

func TestCheckComputerID(t *testing.T) {
	for _, id := range []string{"computer-1", "vm-abc", "u_1:d", "service-probe"} {
		if err := CheckComputerID(id); err != nil {
			t.Errorf("%q: %v", id, err)
		}
	}
	for _, id := range []string{"service:probe", "Service:x", " service:x", "", "a\x00b", "x ", strings.Repeat("a", 97)} {
		if CodeOf(CheckComputerID(id)) != CodeWrongKind {
			t.Errorf("%q accepted as a computer", id)
		}
	}
}
