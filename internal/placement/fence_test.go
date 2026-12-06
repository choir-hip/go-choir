package placement

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

// The epoch fence's pure rule (station P2). Written before the code:
//  1. a presented epoch below the placement's is stale, typed and
//     distinguishable from every other refusal;
//  2. the current epoch passes;
//  3. an epoch of 0 or less is a record from before epochs existed and is
//     epoch 1, explicitly;
//  4. a removed computer admits no writer at any epoch;
//  5. the refusal names the computer and both epochs and nothing else.
func TestCheckEpoch(t *testing.T) {
	placed := func(epoch int64) Placement {
		return Placement{ComputerID: "computer-a", SiteID: DefaultHomeSiteID, Epoch: epoch, State: StatePlaced}
	}
	cases := []struct {
		name      string
		p         Placement
		presented int64
		stale     bool
	}{
		{"current", placed(3), 3, false},
		{"first epoch", placed(1), 1, false},
		{"below", placed(3), 2, true},
		{"far below", placed(9), 1, true},
		{"legacy zero at epoch 1", placed(1), 0, false},
		{"legacy zero after a move", placed(2), 0, true},
		{"negative is legacy", placed(1), -4, false},
		{"moving keeps the source's epoch", Placement{ComputerID: "computer-a", SiteID: DefaultHomeSiteID, Epoch: 2, State: StateMoving, TargetSiteID: "node-a"}, 2, false},
		{"recovering at the current epoch", Placement{ComputerID: "computer-a", SiteID: "node-a", Epoch: 3, State: StateRecovering}, 3, false},
		{"removed at the same epoch", Placement{ComputerID: "computer-a", SiteID: DefaultHomeSiteID, Epoch: 2, State: StateRemoved}, 2, true},
	}
	for _, tc := range cases {
		err := CheckEpoch(tc.p, tc.presented)
		if tc.stale != (err != nil) {
			t.Errorf("%s: err = %v, want stale=%v", tc.name, err, tc.stale)
			continue
		}
		if err == nil {
			continue
		}
		var stale *StaleEpochError
		if !errors.As(err, &stale) || !errors.Is(err, ErrStalePlacementEpoch) {
			t.Errorf("%s: %v is not a typed stale-epoch refusal", tc.name, err)
			continue
		}
		if stale.ComputerID != "computer-a" || stale.Current != tc.p.Epoch || stale.Presented != EffectiveEpoch(tc.presented) {
			t.Errorf("%s: refusal = %+v", tc.name, stale)
		}
	}
}

// A refusal is never one of the store's own errors: a caller that tests for a
// lost compare-and-swap must not mistake it for a stale writer, and the
// reverse.
func TestStaleEpochIsNotACASLoss(t *testing.T) {
	err := CheckEpoch(Placement{ComputerID: "c", Epoch: 2, State: StatePlaced}, 1)
	if errors.Is(err, ErrStale) || errors.Is(err, ErrNotFound) || errors.Is(err, ErrInvalid) {
		t.Fatalf("stale epoch refusal %v matches a store error", err)
	}
	if errors.Is(ErrStale, ErrStalePlacementEpoch) {
		t.Fatal("a lost placement CAS matches the stale-writer refusal")
	}
}

func TestRefusalWireForm(t *testing.T) {
	err := CheckEpoch(Placement{ComputerID: "computer-a", Epoch: 4, State: StatePlaced}, 2)
	w := RefusalWire(err)
	if w.Code != RefusalCode || w.Error != "stale placement epoch" || w.Reason != ReasonCredentialBehind {
		t.Fatalf("wire = %+v", w)
	}
	// The body is an oracle for nothing: no epoch, no computer.
	raw, _ := json.Marshal(w)
	for _, leak := range []string{"computer-a", "4", "2"} {
		if strings.Contains(string(raw), `"`+leak+`"`) || strings.Contains(string(raw), ":"+leak+",") {
			t.Fatalf("refusal body leaks %q: %s", leak, raw)
		}
	}
	if w := RefusalWire(CheckEpoch(Placement{ComputerID: "c", Epoch: 2, State: StateRemoved}, 2)); w.Reason != ReasonRemoved {
		t.Fatalf("removed wire = %+v", w)
	}
	if w := RefusalWire(errors.New("other")); w.Code != "" {
		t.Fatalf("a different error produced a refusal body: %+v", w)
	}
}
