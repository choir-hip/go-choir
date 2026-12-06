package vmmanager

import (
	"os"
	"path/filepath"
	"testing"

	sc "github.com/yusefmosiah/go-choir/internal/servicecontract"
)

// Station S4: the text files nix/service-images.nix writes into an image
// (scripts/fixtures/service-nix/release, rendered by scripts/render-service-fixtures,
// which scripts/test-service-image-eval.py re-runs and compares so the checked-in
// text cannot drift from nix) go through the manager's own resolver. The
// binary files are stand-ins and installed.json is what the materialize script
// writes; everything the resolver parses is nix's.
func TestNixRenderedImageIsAcceptedByTheManager(t *testing.T) {
	f := newSvcFixture(t)
	const id = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" // the id the fixtures are rendered under
	writeServiceRelease(t, f.releases, id, "")    // binaries, installed.json; its own text files are replaced below
	dir := filepath.Join(f.releases, id)
	for _, name := range []string{"service.json", "release.json", "build.json", "kernel-params", "guest-image-manifest"} {
		data, err := os.ReadFile(filepath.Join("..", "..", "scripts", "fixtures", "service-nix", "release", name))
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, name)
		_ = os.Remove(path)
		if err := os.WriteFile(path, data, 0o444); err != nil {
			t.Fatal(err)
		}
	}
	svc := svcConfig("probe", id, 1).Service
	rel, err := f.mgr.serviceReleaseFor(*svc)
	if err != nil {
		t.Fatalf("the manager refuses the image nix renders: %v", err)
	}
	if rel.ID != id || rel.Layered || len(rel.Tools) != 0 || rel.KernelParams == "" {
		t.Fatalf("%+v", rel)
	}
	// and it is for that service only
	other := svcConfig("other", id, 1).Service
	if _, err := f.mgr.serviceReleaseFor(*other); refusalCode(err) != sc.CodeImageNameMismatch {
		t.Fatalf("the image of probe served another service: %v", err)
	}
}
