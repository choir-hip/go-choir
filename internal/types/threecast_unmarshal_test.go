package types

import (
	"encoding/json"
	"testing"
)

func TestCastFactorUnmarshalStringAndObjectStrict(t *testing.T) {
	var tc ThreeCast
	raw := `{"schema_version":"choir.three_cast.v1","pastcast":"Earlier reporting established the baseline.","nowcast":{"summary":"Second source confirmed.","delta":"Added official text."}}`
	if err := json.Unmarshal([]byte(raw), &tc); err != nil {
		t.Fatalf("unmarshal string shorthand: %v", err)
	}
	if tc.Pastcast == nil || tc.Pastcast.Summary != "Earlier reporting established the baseline." {
		t.Fatalf("pastcast = %+v, want string summary", tc.Pastcast)
	}
	if tc.Nowcast == nil || tc.Nowcast.Summary != "Second source confirmed." || tc.Nowcast.Delta != "Added official text." {
		t.Fatalf("nowcast = %+v, want object fields", tc.Nowcast)
	}
	if err := ValidateThreeCast(&tc); err != nil {
		t.Fatalf("ValidateThreeCast: %v", err)
	}

	var bad CastFactor
	if err := json.Unmarshal([]byte(`{"summary":"ok","unknown_field":true}`), &bad); err == nil {
		t.Fatal("CastFactor accepted unknown JSON field")
	}
	for _, invalid := range []string{`123`, `true`, `["a"]`, `{"summary":"ok"}{"summary":"extra"}`} {
		var cf CastFactor
		if err := cf.UnmarshalJSON([]byte(invalid)); err == nil {
			t.Fatalf("CastFactor.UnmarshalJSON accepted invalid input %s", invalid)
		}
	}
	var nullCF CastFactor
	nullCF.Summary = "stale"
	if err := nullCF.UnmarshalJSON([]byte(`null`)); err != nil || nullCF.Summary != "" {
		t.Fatalf("null UnmarshalJSON = (%+v, %v), want zero value", nullCF, err)
	}
	var emptyCF CastFactor
	if err := json.Unmarshal([]byte(`""`), &emptyCF); err != nil || emptyCF.Summary != "" {
		t.Fatalf("empty string UnmarshalJSON = (%+v, %v), want empty summary", emptyCF, err)
	}
}
