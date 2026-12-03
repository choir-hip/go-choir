package placement

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

// The issuance rule (station P2, review round 1): a credential is bound to the
// epoch the controller ADMITTED, passed explicitly, never read from the
// placement at mint time. Home checks the admission against the placement
// before anything is minted. Failure list, before the code:
//  1. admitted epoch behind the placement's: typed stale refusal;
//  2. admitted epoch ahead of the placement's: refused (never mint for a
//     placement that has not happened);
//  3. admitted site is not the placement's site: typed site refusal;
//  4. a removed or recovering placement does not allow a start;
//  5. no row at all: a typed missing refusal, never "unfenced";
//  6. no admission is accepted only at epoch 1 (an old vmctl during a deploy)
//     and never for a moved computer;
//  7. the header form round-trips and a malformed one is an error, not "none".
func TestCheckAdmission(t *testing.T) {
	placed := func(epoch int64, site, state string) Placement {
		return Placement{ComputerID: "c", SiteID: site, Epoch: epoch, State: state}
	}
	cases := []struct {
		name  string
		p     Placement
		found bool
		adm   Admission
		want  string // "" ok, else the error class
	}{
		{"current epoch and site", placed(2, "node-a", StatePlaced), true, Admission{Present: true, Epoch: 2, Site: "node-a"}, ""},
		{"moving refuses the source (station M5: it is fenced from the moment the row says moving)", placed(2, "node-b", StateMoving), true, Admission{Present: true, Epoch: 2, Site: "node-b"}, "state"},
		{"moving admits the target at the moving epoch", Placement{ComputerID: "c", SiteID: "node-b", Epoch: 2, State: StateMoving, TargetSiteID: "node-a"}, true, Admission{Present: true, Epoch: 2, Site: "node-a"}, ""},
		{"moving refuses the target at another epoch", Placement{ComputerID: "c", SiteID: "node-b", Epoch: 2, State: StateMoving, TargetSiteID: "node-a"}, true, Admission{Present: true, Epoch: 1, Site: "node-a"}, "stale"},
		{"behind", placed(3, "node-a", StatePlaced), true, Admission{Present: true, Epoch: 2, Site: "node-a"}, "stale"},
		{"ahead", placed(2, "node-a", StatePlaced), true, Admission{Present: true, Epoch: 3, Site: "node-a"}, "stale"},
		{"other site", placed(2, "node-a", StatePlaced), true, Admission{Present: true, Epoch: 2, Site: "node-b"}, "site"},
		{"removed", placed(2, "node-a", StateRemoved), true, Admission{Present: true, Epoch: 2, Site: "node-a"}, "stale"},
		{"recovering", placed(2, "node-a", StateRecovering), true, Admission{Present: true, Epoch: 2, Site: "node-a"}, "state"},
		{"no row", Placement{}, false, Admission{Present: true, Epoch: 1, Site: "node-b"}, "missing"},
		{"no admission at epoch 1", placed(1, "node-b", StatePlaced), true, Admission{}, ""},
		{"no admission after a move", placed(2, "node-b", StatePlaced), true, Admission{}, "stale"},
		{"no admission, no row", Placement{}, false, Admission{}, "missing"},
	}
	for _, tc := range cases {
		err := CheckAdmission(tc.p, tc.found, tc.adm)
		var stale *StaleEpochError
		var site *SiteMismatchError
		var missing *MissingError
		var state *StartNotAllowedError
		got := ""
		switch {
		case err == nil:
		case errors.As(err, &stale):
			got = "stale"
		case errors.As(err, &site):
			got = "site"
		case errors.As(err, &missing):
			got = "missing"
		case errors.As(err, &state):
			got = "state"
		default:
			got = "other:" + err.Error()
		}
		if got != tc.want {
			t.Errorf("%s: got %q (%v), want %q", tc.name, got, err, tc.want)
		}
	}
}

func TestAdmissionHeaders(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/x", nil)
	Admission{Present: true, Epoch: 4, Site: "node-a"}.Mark(req)
	adm, err := AdmissionFromRequest(req)
	if err != nil || !adm.Present || adm.Epoch != 4 || adm.Site != "node-a" {
		t.Fatalf("round trip = %+v, %v", adm, err)
	}
	if adm, err := AdmissionFromRequest(httptest.NewRequest(http.MethodPost, "/x", nil)); err != nil || adm.Present {
		t.Fatalf("no headers = %+v, %v, want not present", adm, err)
	}
	for _, bad := range []struct{ epoch, site string }{{"abc", "node-a"}, {"0", "node-a"}, {"-2", "node-a"}, {"3", ""}, {"", "node-a"}} {
		r := httptest.NewRequest(http.MethodPost, "/x", nil)
		if bad.epoch != "" {
			r.Header.Set(HeaderAdmittedEpoch, bad.epoch)
		}
		if bad.site != "" {
			r.Header.Set(HeaderAdmittedSite, bad.site)
		}
		if adm, err := AdmissionFromRequest(r); err == nil {
			t.Errorf("malformed %+v read as %+v with no error", bad, adm)
		}
	}
}

func TestUnavailableAndMissingAreTypedAndDistinct(t *testing.T) {
	u := Unavailable(errors.New("conn refused"))
	if !errors.Is(u, ErrUnavailable) || errors.Is(u, ErrStalePlacementEpoch) {
		t.Fatalf("unavailable = %v", u)
	}
	if w := RefusalWire(u); w.Code != RefusalCodeUnavailable {
		t.Fatalf("wire = %+v", w)
	}
	m := &MissingError{ComputerID: "c"}
	if w := RefusalWire(m); w.Code != RefusalCodeMissing || errors.Is(m, ErrStalePlacementEpoch) {
		t.Fatalf("missing wire = %+v", w)
	}
	if w := RefusalWire(&SiteMismatchError{ComputerID: "c"}); w.Code != RefusalCodeSite {
		t.Fatalf("site wire = %+v", w)
	}
	// No epoch in any refusal body: the typed code is the whole answer.
	for _, err := range []error{CheckEpochForTest(), m, u} {
		w := RefusalWire(err)
		if w.Reason == "" && w.Code == RefusalCode {
			t.Fatalf("stale refusal without a reason: %+v", w)
		}
	}
}

func CheckEpochForTest() error {
	return CheckEpoch(Placement{ComputerID: "c", Epoch: 4, State: StatePlaced}, 2)
}

// CheckStart is the one predicate for "a start on site S at this epoch may be
// issued credentials": placed on the placement's own site, or moving and the
// site is the move's target; nothing else (the source of a move is refused).
func TestCheckStartTable(t *testing.T) {
	for _, tc := range []struct {
		state, site string
		want        string
	}{
		{StatePlaced, "node-b", ""},
		{StateMoving, "node-b", "state"},
		{StateRecovering, "node-b", "state"},
		{StateRemoved, "node-b", "stale"},
		{StatePlaced, "node-a", "site"},
		{StateMoving, "node-a", "site"},
		{StateRecovering, "node-a", "site"},
		{StateRemoved, "node-a", "stale"},
	} {
		p := Placement{ComputerID: "c", SiteID: "node-b", Epoch: 1, State: tc.state}
		err := CheckStart(p, tc.site)
		var stale *StaleEpochError
		var site *SiteMismatchError
		var state *StartNotAllowedError
		got := ""
		switch {
		case err == nil:
		case errors.As(err, &stale):
			got = "stale"
		case errors.As(err, &site):
			got = "site"
		case errors.As(err, &state):
			got = "state"
		}
		if got != tc.want {
			t.Errorf("%s on %s: %q, want %q", tc.state, tc.site, got, tc.want)
		}
		// Home's mint check agrees, for the admitted epoch and site.
		adm := Admission{Present: true, Epoch: 1, Site: tc.site}
		if (CheckAdmission(p, true, adm) == nil) != (tc.want == "") {
			t.Errorf("CheckAdmission and CheckStart disagree for %s on %s", tc.state, tc.site)
		}
	}
}

// The target of a move may start at the moving epoch; no other site may.
func TestCheckStartMovingAdmitsOnlyTheTarget(t *testing.T) {
	p := Placement{ComputerID: "c", SiteID: "node-b", Epoch: 2, State: StateMoving, TargetSiteID: "node-a"}
	if err := CheckStart(p, "node-a"); err != nil {
		t.Fatalf("the target is refused: %v", err)
	}
	var state *StartNotAllowedError
	if err := CheckStart(p, "node-b"); !errors.As(err, &state) {
		t.Fatalf("the source is not refused as not-allowed: %v", err)
	}
	var site *SiteMismatchError
	if err := CheckStart(p, "node-c"); !errors.As(err, &site) {
		t.Fatalf("a third site is not refused as a mismatch: %v", err)
	}
}

func TestRelayedRequestsAreRecognised(t *testing.T) {
	r := httptest.NewRequest(http.MethodPost, "/x", nil)
	if Relayed(r) {
		t.Fatal("a plain request reads as relayed")
	}
	r.Header.Set("x-choir-relayed-site", "node-a")
	if !Relayed(r) {
		t.Fatal("a relayed request is not recognised")
	}
}
