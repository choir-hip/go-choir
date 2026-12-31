package yaegikernel

import (
	"strings"
	"testing"
)

func TestWorkingCastPacket(t *testing.T) {
	good := packetStart + `"working_cast":{"schema_version":"choir.working_cast.v1","prior_belief_ref":"a",` + newsCast + `}}`
	if _, err := checkReportPacket(good); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{
		strings.Replace(good, "settlement_rule", "unknown", 1),
		strings.Replace(good, "Check port bulletin", "", 1),
		strings.Replace(good, "0.7", "0.99", 1),
		strings.Replace(good, "Closed", " ", 1),
		strings.Replace(good, "completed", "open", 1),
		strings.Replace(good, "choir.three_cast.v1", "wrong", 1),
		strings.Replace(good, "prior_belief_ref", "missing", 1),
		strings.Replace(good, packetStart, beatDecisionShape[:len(beatDecisionShape)-1]+",", 1),
		strings.Replace(good, packetStart, frontDecisionShape[:len(frontDecisionShape)-1]+",", 1),
	} {
		if _, err := checkReportPacket(bad); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
}
