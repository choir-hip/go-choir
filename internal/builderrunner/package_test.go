package builderrunner

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// BV3 failure list, the image's inputs:
//
//	P-1 the package imports only the standard library, so the service image's
//	    source set is this directory alone (nix/services/builder-go-dirs.txt)
//	P-2 that file lists exactly internal/builderrunner (a package that grew an
//	    import of another directory would be a build failure, late)
func TestPackageImportsOnlyTheStandardLibrary(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", "-f", "{{.ImportPath}}", ".").CombinedOutput()
	if err != nil {
		t.Fatalf("go list: %v\n%s", err, out)
	}
	for _, p := range strings.Fields(string(out)) {
		if strings.Contains(p, "go-choir") && !strings.HasSuffix(p, "/internal/builderrunner") {
			t.Errorf("imports %s: add its directory to nix/services/builder-go-dirs.txt or drop the import", p) // P-1
		}
		if strings.Contains(strings.Split(p, "/")[0], ".") && !strings.Contains(p, "go-choir") {
			t.Errorf("imports a third-party package %s", p)
		}
	}
	raw, err := os.ReadFile("../../nix/services/builder-go-dirs.txt")
	if err != nil {
		t.Fatal(err)
	}
	var dirs []string
	for _, l := range strings.Split(string(raw), "\n") {
		if l = strings.TrimSpace(strings.SplitN(l, "#", 2)[0]); l != "" {
			dirs = append(dirs, l)
		}
	}
	if len(dirs) != 1 || dirs[0] != "internal/builderrunner" {
		t.Fatalf("builder-go-dirs.txt lists %v", dirs) // P-2
	}
}
