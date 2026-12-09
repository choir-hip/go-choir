package builderjit

import (
	"os/exec"
	"strings"
	"testing"
)

// J-10 the package imports only the standard library: the host unit's source set is this directory and
// cmd/builder-jit, so an unrelated Go commit does not move the host unit's package.
func TestPackageImportsOnlyTheStandardLibrary(t *testing.T) {
	out, err := exec.Command("go", "list", "-mod=mod", "-deps", "-f", "{{.ImportPath}}", ".").CombinedOutput()
	if err != nil {
		t.Fatalf("go list: %v\n%s", err, out)
	}
	for _, p := range strings.Fields(string(out)) {
		if strings.Contains(strings.Split(p, "/")[0], ".") && !strings.HasSuffix(p, "/internal/builderjit") {
			t.Errorf("imports %s", p)
		}
	}
}
