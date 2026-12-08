package servicecontract

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

// Failure list, catalog (I0.12): bad top level (not an object, schema != 1,
// unknown top-level field, duplicate key, services not an array) loads
// nothing and returns an error; a row that fails Validate, has an unknown
// field (secrets, needs, host_ports), repeats a name, names persistence
// "kept" or anything but "cache", names a site that is not active, an empty
// site, a desired other than running/stopped is skipped and reported while
// the other rows load; an empty document with schema 1 is an empty catalog.

func row(name string) string {
	return `{"name":"` + name + `","image":"` + goodImage + `","site":"node-a","vcpu":1,"mem_mib":256,"disk_gib":1,"guest_port":8085,"persistence":"cache","reach":{},"desired":"running"}`
}

func doc(rows ...string) string {
	return `{"schema":1,"services":[` + strings.Join(rows, ",") + `]}`
}

func active(s string) bool { return s == "node-a" }

func TestDecodeCatalogGood(t *testing.T) {
	got, skipped, err := DecodeCatalog([]byte(doc(row("probe"), row("other"))), active)
	if err != nil || len(skipped) != 0 || len(got) != 2 {
		t.Fatalf("%v %v %v", got, skipped, err)
	}
	l := got[0].Launch()
	if l.Name != "probe" || l.ImageID != goodImage || l.VCPU != 1 || l.GuestPort != 8085 {
		t.Errorf("%+v", l)
	}
	if err := l.Validate(); err != nil {
		t.Error(err)
	}
	// An empty catalog, and a missing "services" key, are empty data.
	for _, d := range []string{doc(), `{"schema":1}`} {
		got, skipped, err := DecodeCatalog([]byte(d), active)
		if err != nil || len(got) != 0 || len(skipped) != 0 {
			t.Errorf("%s: %v %v %v", d, got, skipped, err)
		}
	}
}

func TestDecodeCatalogBadTopLevelLoadsNothing(t *testing.T) {
	for why, d := range map[string]string{
		"empty":            ``,
		"array":            `[]`,
		"schema 2":         `{"schema":2,"services":[]}`,
		"no schema":        `{"services":[]}`,
		"unknown top":      `{"schema":1,"services":[],"secrets":{}}`,
		"dup key":          `{"schema":1,"schema":1,"services":[]}`,
		"not an array":     `{"schema":1,"services":{}}`,
		"services null":    `{"schema":1,"services":null}`,
		"services scalar":  `{"schema":1,"services":1}`,
		"dup key fold":     `{"schema":1,"services":[],"SCHEMA":1}`,
		"dup key in a row": `{"schema":1,"services":[` + strings.Replace(row("a1"), `"vcpu":1`, `"vcpu":1,"vcpu":2`, 1) + `]}`,
		"trailing":         doc(row("probe")) + ` {}`,
	} {
		got, _, err := DecodeCatalog([]byte(d), active)
		if err == nil || len(got) != 0 {
			t.Errorf("%s: %v %v", why, got, err)
		}
	}
}

func TestDecodeCatalogSkipsBadRowsAndKeepsTheRest(t *testing.T) {
	rep := func(old, new string) string { return strings.Replace(row("bad"), old, new, 1) }
	bad := map[string]struct{ row, code string }{
		"unknown field": {rep(`"reach":{}`, `"reach":{},"secrets":["x"]`), CodeInvalidLaunch},
		"needs":         {rep(`"reach":{}`, `"reach":{},"needs":["platform_api"]`), CodeInvalidLaunch},
		"host ports":    {rep(`"reach":{}`, `"reach":{"host_ports":[8082]}`), CodeInvalidLaunch},
		"reach udp":     {rep(`"reach":{}`, `"reach":{"public_udp":[123]}`), CodeReachNotSupported},
		"reach port":    {rep(`"reach":{}`, `"reach":{"public_tcp":[22]}`), CodeReachNotSupported},
		"kept":          {rep(`"cache"`, `"kept"`), CodeKeptNotSupported},
		"other persist": {rep(`"cache"`, `"durable"`), CodeInvalidLaunch},
		"empty persist": {rep(`"persistence":"cache",`, ``), CodeInvalidLaunch},
		"inactive site": {rep(`"node-a"`, `"node-z"`), CodeInvalidLaunch},
		"empty site":    {rep(`"node-a"`, `""`), CodeInvalidLaunch},
		"bad desired":   {rep(`"running"`, `"paused"`), CodeInvalidLaunch},
		"empty desired": {rep(`,"desired":"running"`, ``), CodeInvalidLaunch},
		"vcpu 0":        {rep(`"vcpu":1`, `"vcpu":0`), CodeInvalidLaunch},
		"bad image":     {rep(goodImage, `../etc/passwd`), CodeInvalidLaunch},
		"bad name":      {strings.Replace(row("bad"), `"bad"`, `"Bad/../x"`, 1), CodeInvalidLaunch},
		"port 80":       {rep(`8085`, `80`), CodeInvalidLaunch},
		"not an object": {`"probe"`, CodeInvalidLaunch},
	}
	for why, c := range bad {
		got, skipped, err := DecodeCatalog([]byte(doc(row("good"), c.row)), active)
		if err != nil {
			t.Errorf("%s: fatal %v", why, err)
			continue
		}
		if len(got) != 1 || got[0].Name != "good" {
			t.Errorf("%s: loaded %+v", why, got)
		}
		if len(skipped) != 1 || skipped[0].Index != 1 || skipped[0].Code != c.code {
			t.Errorf("%s: skipped %+v, want index 1 code %s", why, skipped, c.code)
		}
	}
	// A repeated name skips the later row, never the earlier.
	got, skipped, err := DecodeCatalog([]byte(doc(row("probe"), row("probe"), row("other"))), active)
	if err != nil || len(got) != 2 || len(skipped) != 1 || skipped[0].Index != 1 {
		t.Errorf("dup name: %v %v %v", got, skipped, err)
	}
	// A nil activity check refuses every site: nothing is placed anywhere.
	got, skipped, _ = DecodeCatalog([]byte(doc(row("probe"))), nil)
	if len(got) != 0 || len(skipped) != 1 {
		t.Errorf("nil active: %v %v", got, skipped)
	}
}

// The I0.12 fixture decodes strictly and re-encodes to the same compact JSON.
func TestCatalogFixtureRoundTrips(t *testing.T) {
	fixture := `{ "schema": 1,
  "services": [
    { "name": "probe", "image": "` + goodImage + `", "site": "node-a",
      "vcpu": 1, "mem_mib": 256, "disk_gib": 1, "guest_port": 8085,
      "persistence": "cache", "reach": {}, "desired": "running" } ] }`
	var f CatalogFile
	if err := DecodeStrict([]byte(fixture), &f); err != nil {
		t.Fatal(err)
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, []byte(fixture)); err != nil {
		t.Fatal(err)
	}
	again, _ := json.Marshal(f)
	if string(again) != compact.String() {
		t.Errorf("re-encoded %s\nwant %s", again, compact.String())
	}
	if _, skipped, err := DecodeCatalog([]byte(fixture), active); err != nil || len(skipped) != 0 {
		t.Errorf("%v %v", skipped, err)
	}
}
