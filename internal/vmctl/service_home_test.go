package vmctl

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/placement"
)

// NewServiceHome never fails and never exits, whatever the catalog is, and says
// what it found. With an unset variable it asks nothing of the store or the
// key.

type noSites struct{}

func (noSites) Site(context.Context, string) (placement.Site, error) {
	return placement.Site{}, fmt.Errorf("not used")
}
func (noSites) CheckEndpoint(string) error { return nil }

func TestServiceHomeReportsAndNeverFails(t *testing.T) {
	sites := func(context.Context) ([]placement.Site, error) {
		return []placement.Site{{ID: "node-a", State: placement.SiteActive}}, nil
	}
	cases := map[string]struct {
		path    string
		status  string
		loud    bool
		entries int
	}{
		"unset":   {"", CatalogUnset, false, 0},
		"absent":  {t.TempDir() + "/none.json", CatalogAbsent, false, 0},
		"corrupt": {writeCat(t, "{{"), CatalogCorrupt, true, 0},
		"ok":      {writeCat(t, catFile(catRow("probe"))), CatalogOK, false, 1},
	}
	for name, c := range cases {
		var lines []string
		h := NewServiceHome(context.Background(), c.path, sites, noSites{}, "node-b", nil, func(f string, a ...any) { lines = append(lines, fmt.Sprintf(f, a...)) })
		if h.Reading.Status != c.status || len(h.Reading.Entries) != c.entries || h.Endpoints == nil {
			t.Errorf("%s: %+v", name, h.Reading)
		}
		if len(lines) != 1 || !strings.Contains(lines[0], "status="+c.status) || strings.HasPrefix(lines[0], "<3>") != c.loud {
			t.Errorf("%s: log %q", name, lines)
		}
	}
	// Home's own host and a site with no key are refused by the factory, never reached.
	h := NewServiceHome(context.Background(), "", sites, noSites{}, "node-b", nil, nil)
	if _, err := h.Endpoints("node-b"); err == nil {
		t.Error("home's own host must be refused")
	}
	if _, err := h.Endpoints("node-a"); err == nil {
		t.Error("no key: no endpoint")
	}
}

func TestServiceHomeRetainsOnePlacer(t *testing.T) {
	h := NewServiceHome(context.Background(), "", func(context.Context) ([]placement.Site, error) { return nil, nil }, noSites{}, "node-b", nil, nil)
	a := h.Placer(NewFakeServiceStore(), nil)
	if b := h.Placer(NewFakeServiceStore(), nil); a != b {
		t.Fatal("every call must return the one placer, or its mutex serializes nothing")
	}
}
