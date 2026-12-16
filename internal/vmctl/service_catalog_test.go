package vmctl

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/placement"
)

// Failure list (S5a1, written before the code).
//
// The reading (F13): an unset variable, an absent file, an unreadable path, a
// corrupt or empty or oversized file, a bad top level (schema, a repeated key,
// an unknown top-level key) never panics, never exits, loads nothing and is
// reported by status; only a file that decoded is authoritative (a catalog with
// no entries is then a deliberate empty one). A bad row (unknown field, bad
// name, a `service:` name, over-bounds, kept, duplicate name, inactive site,
// secrets or host_ports) is skipped and reported; the other rows load. A nil
// site check loads nothing. The file is read once: a reading is a value and a
// later change of the file changes nothing.
// The sites read: a store that cannot list sites is an unavailable reading
// that yields no actions.

const catImage = "abcdfghijklmnpqrsvwxyz0123456789"

func catRow(name string) string {
	return `{"name":"` + name + `","image":"` + catImage + `","site":"node-a","vcpu":1,"mem_mib":256,"disk_gib":1,"guest_port":8085,"persistence":"cache","reach":{},"desired":"running"}`
}

func catFile(rows ...string) string {
	return `{"schema":1,"services":[` + strings.Join(rows, ",") + `]}`
}

func nodeAOnly(s string) bool { return s == "node-a" }

func writeCat(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "catalog.json")
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestCatalogUnsetAndAbsentAreEmptyAndNotAuthoritative(t *testing.T) {
	r := ReadServiceCatalog("", nodeAOnly)
	if r.Status != CatalogUnset || len(r.Entries) != 0 || r.Authoritative() || r.Err != nil {
		t.Fatalf("unset: %+v", r)
	}
	r = ReadServiceCatalog(filepath.Join(t.TempDir(), "nope.json"), nodeAOnly)
	if r.Status != CatalogAbsent || len(r.Entries) != 0 || r.Authoritative() || r.Err != nil {
		t.Fatalf("absent: %+v", r)
	}
}

func TestCatalogUnreadableCorruptEmptyOversizeLoadNothing(t *testing.T) {
	dir := t.TempDir()
	cases := map[string]struct {
		path string
		want string
	}{
		"directory":             {dir, CatalogUnreadable},
		"corrupt":               {writeCat(t, `{"schema":1,"services":[`), CatalogCorrupt},
		"empty":                 {writeCat(t, ``), CatalogCorrupt},
		"not object":            {writeCat(t, `[1,2]`), CatalogCorrupt},
		"wrong schema":          {writeCat(t, `{"schema":2,"services":[]}`), CatalogCorrupt},
		"repeated top key":      {writeCat(t, `{"schema":1,"schema":1,"services":[]}`), CatalogCorrupt},
		"repeated key in a row": {writeCat(t, catFile(strings.Replace(catRow("probe"), `"vcpu":1,`, `"vcpu":1,"vcpu":2,`, 1))), CatalogCorrupt},
		"unknown top key":       {writeCat(t, `{"schema":1,"services":[],"secrets":{}}`), CatalogCorrupt},
		"trailing data":         {writeCat(t, catFile()+` {}`), CatalogCorrupt},
		"oversize":              {writeCat(t, catFile(catRow("probe"))+strings.Repeat(" ", MaxServiceCatalogBytes)), CatalogCorrupt},
	}
	for name, c := range cases {
		r := ReadServiceCatalog(c.path, nodeAOnly)
		if r.Status != c.want || r.Err == nil || len(r.Entries) != 0 || r.Authoritative() {
			t.Errorf("%s: status %q err %v entries %d", name, r.Status, r.Err, len(r.Entries))
		}
		if !strings.Contains(r.Line(), c.want) {
			t.Errorf("%s: the status line does not say %q: %q", name, c.want, r.Line())
		}
	}
}

func TestCatalogValidFixtureAndDeliberateEmpty(t *testing.T) {
	r := ReadServiceCatalog(writeCat(t, catFile(catRow("probe"), catRow("second"))), nodeAOnly)
	if r.Status != CatalogOK || !r.Authoritative() || len(r.Entries) != 2 || len(r.Skipped) != 0 {
		t.Fatalf("%+v", r)
	}
	if r.Entries[0].Name != "probe" || r.Entries[1].Name != "second" {
		t.Fatalf("order not kept: %+v", r.Entries)
	}
	e := ReadServiceCatalog(writeCat(t, catFile()), nodeAOnly)
	if e.Status != CatalogOK || !e.Authoritative() || len(e.Entries) != 0 {
		t.Fatalf("a present catalog with no services is a deliberate empty one: %+v", e)
	}
}

func TestCatalogBadRowsAreSkippedAndReportedOthersLoad(t *testing.T) {
	bad := map[string]string{
		"unknown field": strings.Replace(catRow("badfield"), `"desired"`, `"secrets":["x"],"desired"`, 1),
		"host_ports":    strings.Replace(catRow("hostports"), `"desired"`, `"host_ports":[80],"desired"`, 1),
		"bad name":      catRow("Bad_Name"),
		"service colon": catRow("service:probe"),
		"over vcpu":     strings.Replace(catRow("bigcpu"), `"vcpu":1`, `"vcpu":9`, 1),
		"over mem":      strings.Replace(catRow("bigmem"), `"mem_mib":256`, `"mem_mib":9000`, 1),
		"low port":      strings.Replace(catRow("lowport"), `"guest_port":8085`, `"guest_port":80`, 1),
		"kept":          strings.Replace(catRow("keptone"), `"cache"`, `"kept"`, 1),
		"inactive site": strings.Replace(catRow("elsewhere"), `"node-a"`, `"node-z"`, 1),
		"reach":         strings.Replace(catRow("reachy"), `"reach":{}`, `"reach":{"public_udp":[123]}`, 1),
		"bad image":     strings.Replace(catRow("badimage"), catImage, "short", 1),
		"bad desired":   strings.Replace(catRow("baddesired"), `"running"`, `"maybe"`, 1),
	}
	rows := []string{catRow("first")}
	var names []string
	for n, row := range bad {
		rows = append(rows, row)
		names = append(names, n)
	}
	rows = append(rows, catRow("last"), catRow("first")) // a duplicate name
	r := ReadServiceCatalog(writeCat(t, catFile(rows...)), nodeAOnly)
	if r.Status != CatalogOK || len(r.Entries) != 2 || r.Entries[0].Name != "first" || r.Entries[1].Name != "last" {
		t.Fatalf("good rows must load: %+v", r.Entries)
	}
	if len(r.Skipped) != len(bad)+1 {
		t.Fatalf("skipped %d, want %d: %+v (cases %v)", len(r.Skipped), len(bad)+1, r.Skipped, names)
	}
	if !strings.Contains(r.Line(), "skipped") {
		t.Fatalf("the line must say rows were skipped: %q", r.Line())
	}
}

func TestCatalogNilSiteCheckLoadsNothing(t *testing.T) {
	r := ReadServiceCatalog(writeCat(t, catFile(catRow("probe"))), nil)
	if len(r.Entries) != 0 || len(r.Skipped) != 1 {
		t.Fatalf("%+v", r)
	}
}

func TestCatalogFromStoreSites(t *testing.T) {
	p := writeCat(t, catFile(catRow("probe"), strings.Replace(catRow("far"), `"node-a"`, `"node-b"`, 1), strings.Replace(catRow("athome"), `"node-a"`, `"node-h"`, 1)))
	sites := func(context.Context) ([]placement.Site, error) {
		return []placement.Site{{ID: "node-a", State: placement.SiteActive}, {ID: "node-b", State: placement.SiteDraining}, {ID: "node-h", State: placement.SiteActive}}, nil
	}
	r := ReadServiceCatalogWithSites(context.Background(), p, "node-h", sites)
	if len(r.Entries) != 2 || r.Entries[0].Name != "probe" || r.Entries[1].Name != "athome" || len(r.Skipped) != 1 || r.Skipped[0].Name != "far" {
		t.Fatalf("every active site (including home, S5b) counts, draining is skipped: %+v", r)
	}
	failing := func(context.Context) ([]placement.Site, error) { return nil, errors.New("db down") }
	// A store that cannot list sites, for a file that decoded: nothing loads, it is said.
	r = ReadServiceCatalogWithSites(context.Background(), p, "node-h", failing)
	if r.Status != CatalogUnavailable || r.Err == nil || len(r.Entries) != 0 || r.Authoritative() {
		t.Fatalf("%+v", r)
	}
	// ... but it never masks the file's own status.
	for name, c := range map[string]struct{ path, want string }{
		"unset": {"", CatalogUnset}, "absent": {filepath.Join(t.TempDir(), "none.json"), CatalogAbsent},
		"corrupt": {writeCat(t, "{{"), CatalogCorrupt},
	} {
		asked := false
		r = ReadServiceCatalogWithSites(context.Background(), c.path, "node-h", func(context.Context) ([]placement.Site, error) { asked = true; return nil, errors.New("db down") })
		if r.Status != c.want || asked {
			t.Errorf("%s: %s asked=%v", name, r.Status, asked)
		}
	}
}

func TestCatalogRefusesDesiredStoppedAndNullServices(t *testing.T) {
	stopped := strings.Replace(catRow("halted"), `"running"`, `"stopped"`, 1)
	r := ReadServiceCatalog(writeCat(t, catFile(catRow("probe"), stopped)), nodeAOnly)
	if len(r.Entries) != 1 || len(r.Skipped) != 1 || r.Skipped[0].Code != "stopped_not_supported" {
		t.Fatalf("desired stopped is refused (remove the entry to stop): %+v %+v", r.Entries, r.Skipped)
	}
	if r := ReadServiceCatalog(writeCat(t, `{"schema":1,"services":null}`), nodeAOnly); r.Status != CatalogCorrupt {
		t.Fatalf("services null is a bad top level: %+v", r)
	}
	noReach := strings.Replace(catRow("probe"), `"reach":{},`, ``, 1)
	if r := ReadServiceCatalog(writeCat(t, catFile(noReach)), nodeAOnly); len(r.Entries) != 0 || len(r.Skipped) != 1 {
		t.Fatalf("a missing reach is a bad row: %+v", r)
	}
}
