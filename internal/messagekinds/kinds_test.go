package messagekinds

// G10 slice 1: every message kind is enumerated and held against the four
// checks of docs/learning-engine.md section 17. Yellow: tests and a table, no
// runtime behaviour.
//
// FAILURE LIST (written before the tests). Each is a way the enumeration is
// wrong or rots; the test beside it fails on it.
//
//  1. A new intent constant, directive subtype, request kind, record kind or
//     CommitmentRecord body is added and no row covers it.
//     TestEveryCodeKindHasARow (the code side is derived by go/ast over the
//     const declarations and by reflection over types.CommitmentRecord, not
//     listed by hand).
//  2. A kind is deleted from code and its row still covers it.
//     TestNoRowCoversAKindThatIsGone.
//  3. A row names a settler, carrier, return, trust or forecast symbol that no
//     longer exists (renamed or deleted).
//     TestEverySymbolExists (the symbol is looked up in the source of its
//     package, so an unexported symbol is named without importing it).
//  4. A row with a forecast names no settler field on its carrier, or claims a
//     settling class with no settler symbol, or names a settler class that does
//     not settle yet lists a settler symbol as passing.
//     TestRowShape.
//  5. A row with no possible settler carries a number, or a row whose settler
//     class is none claims a possible settler: pinned today (F09b, F20), so
//     TestRatchet fails on any new one and on the removal of a pin that is
//     still true. TestRowShape pins the consistency of the flag.
//  6. A row's recorded checks no longer match the code: the checks are derived
//     from the symbols it names (TestRatchet), and the claims that a thing has
//     no writer are probed in the source (TestProbes: a needle must occur in
//     exactly the named files, so a new writer or caller fails the row).
//  7. A pinned failure has been fixed and is still pinned (or a pin names a row
//     that does not exist). TestRatchet and TestRatchetPinsNameRows.
//  8. A new failure appears that is not pinned. TestRatchet.
//  9. The derivation silently returns nothing (a moved file, a renamed block).
//     TestCodeKeysAreDerived pins sentinel keys and a floor on each namespace.
// 10. A request kind exists in the materiality catalogue and not in the const
//     block, or the reverse. TestRequestKindsMatchTheCatalogue.
// 11. Two rows share an id.
//     TestRowShape.

import (
	"sort"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/types"
)

func TestCodeKeysAreDerived(t *testing.T) {
	keys, err := codeKeys()
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"intent:cast", "intent:job", "intent:object_retract", "request:lease_request", "directive:notice", "recordkind:disagreement", "body:Oped", "body:SubCall"} {
		if !keys[k] {
			t.Errorf("derived code keys lack the sentinel %q: the derivation no longer reads what it must", k)
		}
	}
	floor := map[string]int{"intent": 25, "request": 7, "directive": 6, "recordkind": 5, "body": 16}
	count := map[string]int{}
	for k := range keys {
		count[k[:strings.Index(k, ":")]]++
	}
	for ns, n := range floor {
		if count[ns] < n {
			t.Errorf("derived %d %s keys, want at least %d", count[ns], ns, n)
		}
	}
}

func TestRequestKindsMatchTheCatalogue(t *testing.T) {
	keys, err := codeKeys()
	if err != nil {
		t.Fatal(err)
	}
	cat := map[string]bool{}
	for _, e := range types.MaterialityCatalogue {
		cat["request:"+e.Kind] = true
		if !keys["request:"+e.Kind] {
			t.Errorf("catalogue kind %q is not in the request const block", e.Kind)
		}
	}
	for k := range keys {
		if strings.HasPrefix(k, "request:") && !cat[k] {
			t.Errorf("request kind %q has no materiality catalogue row", k)
		}
	}
}

func coveredKeys() map[string][]string {
	cov := map[string][]string{}
	for _, r := range rows {
		for _, k := range r.Covers {
			cov[k] = append(cov[k], r.ID)
		}
	}
	return cov
}

func TestEveryCodeKindHasARow(t *testing.T) {
	keys, err := codeKeys()
	if err != nil {
		t.Fatal(err)
	}
	cov := coveredKeys()
	var missing []string
	for k := range keys {
		if len(cov[k]) == 0 {
			missing = append(missing, k)
		}
	}
	sort.Strings(missing)
	for _, k := range missing {
		t.Errorf("message kind %q is declared in code and no row of table_test.go covers it: add a row (a kind with no number is an N row)", k)
	}
}

func TestNoRowCoversAKindThatIsGone(t *testing.T) {
	keys, err := codeKeys()
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		for _, k := range r.Covers {
			if !keys[k] {
				t.Errorf("row %s covers %q, which the code no longer declares: remove it from the row", r.ID, k)
			}
		}
	}
}

func rowSymbols(r row) []string {
	var s []string
	s = append(s, r.Carrier...)
	for _, x := range []string{r.Forecast, r.Named, r.Settler, r.Return, r.TrustReader} {
		if x != "" {
			s = append(s, x)
		}
	}
	return s
}

func TestEverySymbolExists(t *testing.T) {
	for _, r := range rows {
		for _, sym := range rowSymbols(r) {
			ok, err := symbolExists(sym)
			if err != nil {
				t.Errorf("row %s: %v", r.ID, err)
				continue
			}
			if !ok {
				t.Errorf("row %s names %q and the source has no such symbol: it was renamed or deleted; update the row", r.ID, sym)
			}
		}
	}
}

func TestRowShape(t *testing.T) {
	seen := map[string]bool{}
	valid := map[class]bool{hostRule: true, judgeService: true, thirdParty: true, ownerAct: true, senderClass: true, recipient: true, caller: true, noneClass: true}
	for _, r := range rows {
		if seen[r.ID] {
			t.Errorf("row id %s is used twice", r.ID)
		}
		seen[r.ID] = true
		if r.Forecast == "" {
			if r.Named != "" || r.Settler != "" || r.Return != "" || r.TrustReader != "" || r.SettlerClass != "" || r.NoPossibleSettler {
				t.Errorf("row %s carries no number and yet names a settler, return, reader or class: a message with no number has no checks", r.ID)
			}
			continue
		}
		if !valid[r.SettlerClass] {
			t.Errorf("row %s has settler class %q, not one of the closed set", r.ID, r.SettlerClass)
		}
		if settles[r.SettlerClass] && r.Settler == "" {
			t.Errorf("row %s has settler class %s and names no settler symbol: a forecast names its settler", r.ID, r.SettlerClass)
		}
		if r.NoPossibleSettler && r.SettlerClass != noneClass {
			t.Errorf("row %s says no settler is possible and gives class %s", r.ID, r.SettlerClass)
		}
	}
}

// failures derives a row's failing checks from what it names.
func failures(r row) []string {
	if r.Forecast == "" {
		return nil
	}
	if r.NoPossibleSettler {
		return []string{"no_settler_has_number"}
	}
	var f []string
	if !(settles[r.SettlerClass] && r.Settler != "") {
		f = append(f, "other_settles")
	}
	if r.Return == "" {
		f = append(f, "returns")
	}
	if r.TrustReader == "" {
		f = append(f, "trust")
	}
	if r.Named == "" {
		f = append(f, "names_settler")
	}
	return f
}

func TestRatchetPinsNameRows(t *testing.T) {
	ids := map[string]bool{}
	for _, r := range rows {
		ids[r.ID] = true
	}
	for id, fs := range pinned {
		if !ids[id] {
			t.Errorf("pin %s names no row", id)
		}
		if len(fs) == 0 {
			t.Errorf("pin %s is empty: remove the entry", id)
		}
	}
}

// TestRatchet: the table's failures are exactly the pinned list. A pinned
// failure that no longer holds fails (remove the pin in the change that fixed
// it); a failure that is not pinned fails (fix it or pin it with a reason).
func TestRatchet(t *testing.T) {
	for _, r := range rows {
		got := failures(r)
		want := pinned[r.ID]
		g, w := strings.Join(got, ","), strings.Join(want, ",")
		if g == w {
			continue
		}
		have, pin := map[string]bool{}, map[string]bool{}
		for _, x := range got {
			have[x] = true
		}
		for _, x := range want {
			pin[x] = true
		}
		for _, x := range got {
			if !pin[x] {
				t.Errorf("row %s (%s) fails %q and it is not pinned: fix it, or pin it", r.ID, r.Name, x)
			}
		}
		for _, x := range want {
			if !have[x] {
				t.Errorf("row %s (%s) no longer fails %q but is still pinned: remove it from pinned in this change", r.ID, r.Name, x)
			}
		}
	}
}

func TestProbes(t *testing.T) {
	for _, r := range rows {
		for _, p := range r.Probes {
			got, err := fileHits(p.Under, p.Needle)
			if err != nil {
				t.Errorf("row %s probe %q: %v", r.ID, p.What, err)
				continue
			}
			want := append([]string(nil), p.Files...)
			sort.Strings(want)
			if strings.Join(got, "\n") != strings.Join(want, "\n") {
				t.Errorf("row %s: %s: %q under %s occurs in %v, the row says %v; the code changed under the row, re-read it", r.ID, p.What, p.Needle, p.Under, got, want)
			}
		}
	}
}
