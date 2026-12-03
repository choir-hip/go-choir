package computerevent

import "testing"

// The head receipt's field set, and the one tolerated variant: receipts
// corpusd signed on 2026-12-03 between the epoch fence's deploy and its fix
// carry placement_epoch and site as well. Those receipts are on tapes for good,
// so every verifier accepts exactly that variant and nothing else.
func TestEventHeadFieldsAcceptTheFixedSetAndTheOneFencedVariant(t *testing.T) {
	base := map[string]any{}
	for _, name := range EventHeadReceiptFields() {
		base[name] = "x"
	}
	if len(base) != 12 {
		t.Fatalf("the fixed set has %d names, want 12", len(base))
	}
	with := func(extra ...string) Receipt {
		fields := map[string]any{}
		for k, v := range base {
			fields[k] = v
		}
		for _, name := range extra {
			fields[name] = "y"
		}
		return Receipt{KindFields: fields}
	}
	if err := RequireEventHeadFields(with()); err != nil {
		t.Fatalf("the fixed set is refused: %v", err)
	}
	if err := RequireEventHeadFields(with("placement_epoch", "site")); err != nil {
		t.Fatalf("a receipt signed under the fence on 2026-12-03 is refused: %v", err)
	}
	for _, extra := range [][]string{{"placement_epoch"}, {"site"}, {"placement_epoch", "other"}, {"other"}, {"placement_epoch", "site", "other"}} {
		if err := RequireEventHeadFields(with(extra...)); err == nil {
			t.Fatalf("a receipt with extra fields %v is accepted", extra)
		}
	}
	missing := with()
	delete(missing.KindFields, "sequence")
	if err := RequireEventHeadFields(missing); err == nil {
		t.Fatal("a receipt missing a fixed field is accepted")
	}
	missing = with("placement_epoch", "site")
	delete(missing.KindFields, "sequence")
	if err := RequireEventHeadFields(missing); err == nil {
		t.Fatal("a fenced receipt missing a fixed field is accepted")
	}
}
