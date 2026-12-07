package handoff

import (
	"path/filepath"
	"strings"
	"testing"
)

// every place the system facts read comes from Roots (and RoleDir, which --role-dir sets): with all of them in a
// scratch tree no production default is among the paths, and with none set the defaults are exactly the old paths.
func TestSystemFactsReadOnlyTheirRoots(t *testing.T) {
	tmp := t.TempDir()
	f := NewSystemFacts(Roots{GoChoir: filepath.Join(tmp, "gc"), PGData: filepath.Join(tmp, "pg"), StatePlace: filepath.Join(tmp, "place"), MountInfo: filepath.Join(tmp, "mountinfo")})
	f.RoleDir = filepath.Join(tmp, "role")
	var paths []string
	paths = append(paths, f.Trees...)
	paths = append(paths, f.RecordFiles...)
	paths = append(paths, f.AsideGlobs...)
	paths = append(paths, f.PointNames...)
	for _, l := range f.RecordLinks {
		paths = append(paths, l.Name, l.Target)
	}
	paths = append(paths, f.StatePlace, f.MountInfo, f.RoleDir)
	if len(paths) < 20 {
		t.Fatalf("only %d paths", len(paths))
	}
	for _, p := range paths {
		if !strings.HasPrefix(filepath.Clean(p), tmp) && !strings.HasPrefix(filepath.Clean(filepath.Join(p, "..")), tmp) {
			t.Errorf("%s is not under the scratch root", p)
		}
		for _, bad := range []string{"/var/lib/", "/proc/"} {
			if strings.HasPrefix(p, bad) {
				t.Errorf("%s is a fixed production path", p)
			}
		}
	}
	d := DefaultSystemFacts()
	if d.Trees[0] != "/var/lib/postgresql/17" || d.Trees[1] != "/var/lib/go-choir/platform-artifacts" || d.StatePlace != "/var/lib/choir-state" ||
		d.MountInfo != "/proc/self/mountinfo" || d.RecordLinks[0].Name != "/var/lib/go-choir/gateway-files" || d.AsideGlobs[1] != "/var/lib/go-choir/.choir-aside-*" {
		t.Errorf("the production defaults changed: %+v", d)
	}
}

// the trees the facts name, by default and under a set root (the record directories come from internal/vmrecords)
func TestSystemFactsTreesUnderTheirRoots(t *testing.T) {
	has := func(f *SystemFacts, want string) bool {
		for _, p := range f.Trees {
			if p == want {
				return true
			}
		}
		return false
	}
	d := NewSystemFacts(Roots{})
	for _, w := range []string{"/var/lib/go-choir/vm-state/cold-moves", "/var/lib/go-choir/vm-state/receipts"} {
		if !has(d, w) {
			t.Errorf("the default trees lack %s: %v", w, d.Trees)
		}
	}
	s := NewSystemFacts(Roots{GoChoir: "/x/gc"})
	for _, w := range []string{"/x/gc/vm-state/cold-moves", "/x/gc/vm-state/receipts"} {
		if !has(s, w) {
			t.Errorf("the trees under a set root lack %s: %v", w, s.Trees)
		}
	}
	if has(s, "/var/lib/go-choir/vm-state/cold-moves") {
		t.Error("a set root still names the default cold-moves")
	}
}
