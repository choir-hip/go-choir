package types

import (
	"strings"
	"testing"
	"time"
)

func TestSubbeatClaimBounds(t *testing.T) {
	a := SubbeatAttributedClaim{SpeakerEntityID: "A", SubjectEntityIDs: []string{"B"}, SourceCaptureIDs: []string{"c"}, Statement: "text", DomainTag: "domain", StatedAt: time.Now()}
	if !a.Valid() {
		t.Fatal(a)
	}
	for _, v := range []string{"", "  ", "x\n", "x owner_private:mail", strings.Repeat("x", 2049)} {
		x := a
		x.Statement = v
		if x.Valid() {
			t.Fatal("invalid text")
		}
	}
	a.SubjectEntityIDs = []string{""}
	if a.Valid() {
		t.Fatal("blank subject")
	}
	p := SubbeatResearchReport{AttributedClaims: make([]SubbeatAttributedClaim, 17), ClaimSettlements: make([]SubbeatClaimSettlement, 17)}
	if p.WithinBounds() {
		t.Fatal("proposal overflow")
	}
}
