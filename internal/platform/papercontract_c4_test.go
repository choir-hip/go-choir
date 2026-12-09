//go:build papercontract

package platform

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/sectionlist"
)

// Paper contract C4: what the scores-file loader does today to the rows and
// the age the front-order overlay design leans on (T2 rev5 "Loader", close 6).
func TestPaperContractC4LoaderDropsSectionOnlyRowsAndStaleFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "front-importance.json")
	raw := `{"version":1,"scores":{
	  "pub-scored":{"revision":1,"importance":7,"promo":false,"section":"tech_ai"},
	  "pub-section-only":{"revision":1,"importance":0,"promo":true,"section":"world"}}}`
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	c := &frontImportanceCache{path: path}
	now := time.Now()
	got := c.load(now)
	if _, ok := got["pub-scored"]; !ok {
		t.Fatalf("a row with importance 7 was dropped: %v", got)
	}
	if _, ok := got["pub-section-only"]; ok {
		t.Fatalf("section-only row survived; the design's loader change is already there")
	}
	t.Logf("DIFFERS holds: a promo/section row with importance 0 is dropped at load (publication_front_importance.go loadWithList)")

	// Older than frontImportanceMaxAge: the whole file is ignored, sections,
	// switcher and promo included, once the importance timer is removed.
	old := now.Add(-frontImportanceMaxAge - time.Hour)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	c2 := &frontImportanceCache{path: path}
	if scores, list := c2.loadWithList(now); scores != nil || list != nil {
		t.Fatalf("a %s-old file was read", now.Sub(old))
	}
	t.Logf("a file older than %s is ignored whole: with the timer cut (close 6), sections and promo vanish after 24h", frontImportanceMaxAge)
}

// The same file with a section list and a scored promo row: fresh, the list,
// the switcher entries and the promo row are all read; past the age the whole
// file is ignored, so sections, switcher and promo vanish together.
func TestPaperContractC4StaleFileDropsSectionListAndPromo(t *testing.T) {
	house := sectionlist.House()
	pub := house.Published()
	sec := house.Sections[0]
	scores := map[string]any{
		"pub-promo": map[string]any{"revision": 1, "importance": 6, "promo": true, "section_p": map[string]float64{sectionlist.Hash(sec.Question): 1.0}},
	}
	raw, err := json.Marshal(map[string]any{"version": 1, "scores": scores, "section_list": pub})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "front-importance.json")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	fresh := &frontImportanceCache{path: path}
	rows, list := fresh.loadWithList(now)
	if list == nil || len(list.Entries) != len(house.Sections) || len(list.Entries) == 0 {
		t.Fatalf("fresh file: section list = %+v", list)
	}
	row, ok := rows["pub-promo"]
	if !ok || !row.Promo || len(row.Sections) == 0 {
		t.Fatalf("fresh file: promo row = %+v (present %v), want promo with resolved sections", row, ok)
	}
	old := now.Add(-frontImportanceMaxAge - time.Hour)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	stale := &frontImportanceCache{path: path}
	rows, list = stale.loadWithList(now)
	if rows != nil || list != nil {
		t.Fatalf("a %s-old file was read: rows %v list %+v", now.Sub(old), rows, list)
	}
	if got := stale.sectionList(now); got != nil {
		t.Fatalf("sectionList after the age = %+v", got)
	}
}

// FrontStory carries no computer id, so close 5's "the computer that
// publishes the paper" has no key on the row the overlay holds.
func TestPaperContractC4FrontStoryHasNoComputerID(t *testing.T) {
	rt := reflect.TypeOf(FrontStory{})
	for i := 0; i < rt.NumField(); i++ {
		if n := strings.ToLower(rt.Field(i).Name); strings.Contains(n, "computer") {
			t.Fatalf("FrontStory carries %s; the overlay can key front_order by computer", rt.Field(i).Name)
		}
	}
	t.Logf("FrontStory has %d fields and none names a computer", rt.NumField())
}
