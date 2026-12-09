package types

import "testing"

func TestNoticeBodyKind(t *testing.T) {
	for _, k := range NoticeBodyKinds {
		if got, ok := NoticeBodyKind(`{"kind":"` + k + `"}`); !ok || got != k {
			t.Errorf("%s not recognised", k)
		}
	}
	if k, ok := NoticeBodyKind(`{"a":1,"kind":"delivery"}`); !ok || k != "delivery" {
		t.Error("a kind in second position is still the kind")
	}
	for _, b := range []string{``, `x`, `{}`, `{"kind":"other"}`, `{"kind":1}`, `[]`, `"delivery"`} {
		if _, ok := NoticeBodyKind(b); ok {
			t.Errorf("%q recognised as a kind", b)
		}
	}
}

func TestValidateNoticeBodyIgnoresNonNotices(t *testing.T) {
	rec := CommitmentRecord{Directive: &CommitmentDirective{Subtype: CommitmentDirectiveFeed, Body: `{"kind":"delivery"}`}}
	if err := ValidateNoticeBody(rec); err != nil {
		t.Fatalf("a feed is not a notice: %v", err)
	}
	if err := ValidateNoticeBody(CommitmentRecord{}); err != nil {
		t.Fatal(err)
	}
}
