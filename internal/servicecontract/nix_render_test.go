package servicecontract

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Station S4: the catalog and the ceiling file as nix/choir-site.nix renders
// them for the probe service (scripts/fixtures/service-nix/catalog-ceiling, rendered by
// scripts/render-service-fixtures; scripts/test-service-image-eval.py re-runs
// that and fails when the checked-in text differs from what nix renders) go
// through the real strict decoders and the checks StartService makes.
func TestNixRenderedCatalogAndCeilingDecode(t *testing.T) {
	read := func(name string) []byte {
		data, err := os.ReadFile(filepath.Join("..", "..", "scripts", "fixtures", "service-nix", "catalog-ceiling", name))
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	rows, skipped, err := DecodeCatalog(read("service-catalog.json"), func(site string) bool { return site == "node-a" })
	if err != nil || len(skipped) != 0 || len(rows) != 1 {
		t.Fatalf("catalog: rows=%d skipped=%v err=%v", len(rows), skipped, err)
	}
	ceiling, err := DecodeCeiling(read("service-ceiling.json"))
	if err != nil {
		t.Fatalf("ceiling: %v", err)
	}
	row := rows[0]
	if row.Name != "probe" || row.Site != "node-a" {
		t.Fatalf("%+v", row)
	}
	declared, err := ceiling.Declared("probe")
	if err != nil {
		t.Fatal(err)
	}
	// the one declaration renders both: the site accepts exactly what home asks
	if declared.Image != row.Image {
		t.Fatalf("home asks for %s, the site's ceiling names %s", row.Image, declared.Image)
	}
	if err := declared.CheckImage(row.Launch()); err != nil {
		t.Fatalf("CheckImage: %v", err)
	}
	if err := declared.CheckSizes(row.Launch()); err != nil {
		t.Fatalf("CheckSizes: %v", err)
	}
	if err := ceiling.Allows(row.Launch()); err != nil {
		t.Fatalf("Allows: %v", err)
	}
}

// Revision 7: the probe declared with a reach and a secret (the fixture sets
// publicTcp out of order and nix renders it sorted): the real decoders accept
// both files, the site grants exactly what the row asks, and the secret's
// name is in the ceiling only.
func TestNixRenderedReachAndSecretDecode(t *testing.T) {
	read := func(name string) []byte {
		data, err := os.ReadFile(filepath.Join("..", "..", "scripts", "fixtures", "service-nix", "catalog-ceiling-reach", name))
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	rows, skipped, err := DecodeCatalog(read("service-catalog.json"), func(site string) bool { return site == "node-a" })
	if err != nil || len(skipped) != 0 || len(rows) != 1 {
		t.Fatalf("catalog: rows=%d skipped=%v err=%v", len(rows), skipped, err)
	}
	ceiling, err := DecodeCeiling(read("service-ceiling.json"))
	if err != nil {
		t.Fatalf("ceiling: %v", err)
	}
	l := rows[0].Launch()
	if !l.Reach.DNS || len(l.Reach.PublicTCP) != 2 || l.Reach.PublicTCP[0] != 80 || l.Reach.PublicTCP[1] != 443 {
		t.Fatalf("the row's reach: %+v", l.Reach)
	}
	if err := ceiling.Allows(l); err != nil {
		t.Fatalf("Allows: %v", err)
	}
	c, _ := ceiling.Declared("probe")
	if len(c.Secrets) != 1 || c.Secrets[0] != "podcast-api-key" || !c.Reach.Within(l.Reach) || !l.Reach.Within(c.Reach) {
		t.Fatalf("%+v", c)
	}
	if strings.Contains(string(read("service-catalog.json")), "podcast-api-key") {
		t.Error("a secret name reached home's catalog")
	}
}
