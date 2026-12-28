package newsroom

import "testing"

func TestReceiptTrustPrecision(t *testing.T) {
	for _, v := range []float64{0.9434455345683108, 0.9434455345683107} {
		if got := receiptTrustValue(v); got != 0.94344553456831 {
			t.Fatalf("reported %g as %g", v, got)
		}
	}
	for _, v := range []float64{1, 1e-20, 1.000000000001} {
		if got := receiptTrustValue(v); got != v {
			t.Fatalf("lost meaningful precision %g => %g", v, got)
		}
	}
}
