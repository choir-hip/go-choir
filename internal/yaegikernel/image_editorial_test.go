package yaegikernel

import (
	"strings"
	"testing"
)

func TestForecastImageRequiresExpectedFit(t *testing.T) {
	scope := &ChoirScope{}
	_, err := scope.ForecastImage(map[string]any{
		"stage":            "pre_view",
		"predicted_action": "select",
	})
	if err == nil || !strings.Contains(err.Error(), "expected_fit") {
		t.Fatalf("ForecastImage without expected_fit = %v, want expected_fit error", err)
	}
}
