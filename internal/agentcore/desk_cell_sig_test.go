package agentcore

import (
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Ways the signature of an unknown refusal could be wrong, written first:
//   - it carries the message, or changes with a story's quoted words or an id;
//   - it is printed for a refusal whose code is known, or for an ok cell;
//   - a forged value breaks the log line;
//   - the script does not find the message it came from.
func refusedLine(msg string) string {
	o := deskCellOutcome{resultError: msg, evalErr: errors.New(msg), reduceRefused: true}
	d := classifyDeskCellFailureDetail(o, deskCellClassReduceRefused, "texture")
	return formatDeskCellLine(deskCellTelemetryEvent{runID: "r", desk: "texture", role: "texture", class: deskCellClassReduceRefused, reason: d.reason, verb: d.verb, sig: d.sig})
}

func cellSigOf(line string) string {
	_, sig, _ := strings.Cut(line, " sig=")
	return sig
}

func TestAnUnknownRefusalIsNamedByHashesOfItsFixedWords(t *testing.T) {
	const fixed = "reduce: persist tray-%N: the widget store has no room left for this turn: %Q"
	msg := func(n, q string) string {
		return strings.NewReplacer("%N", n, "%Q", q).Replace(fixed)
	}
	a, b := refusedLine(msg("1", `"Senator resigns"`)), refusedLine(msg("22", `"another story"`))
	if sig := cellSigOf(a); !deskCellSigRE.MatchString(sig) || strings.Count(sig, ".") != 2 || a != b {
		t.Fatalf("lines %q and %q, want one signature of three hashes", a, b)
	}
	if strings.Contains(a, "widget") || strings.Contains(a, "Senator") {
		t.Fatalf("the line carries the message: %q", a)
	}
	if other := refusedLine("reduce: persist tray-1: something else is wrong with this turn"); cellSigOf(other) == cellSigOf(a) {
		t.Fatal("two messages, one signature")
	}
	if known := refusedLine("choir: Done refused: the round was rejected"); strings.Contains(known, "sig=") {
		t.Fatalf("a known refusal is signed: %q", known)
	}
	for _, ev := range []deskCellTelemetryEvent{
		{class: deskCellClassOK, sig: "aaaaaa"},
		{class: deskCellClassRuntime, reason: deskCellReasonOther, sig: "aaaaaa"},
		{class: deskCellClassReduceRefused, reason: deskCellReasonOther, sig: "aaaaaa reason=x"},
	} {
		if line := formatDeskCellLine(ev); strings.Contains(line, "sig=") {
			t.Errorf("%+v printed %q", ev, line)
		}
	}
}

func TestTheScriptFindsTheMessageASignatureCameFrom(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("no python3")
	}
	root := filepath.Join("..", "..")
	// Real refusals as a cell would get them: one whose values all hold a
	// digit, and one whose first value is an intent kind, which is signed.
	for msg, file := range map[string]string{
		"reduce: a Texture cell stages one turn, not two (tray-1, tray-2)": "texture_dispatch_fold.go",
		"reduce: cast tray-1 missing destination desk":                     "rlm_reduce.go",
	} {
		sig := deskCellSig(msg)
		out, err := exec.Command(python, filepath.Join(root, "scripts", "match-cell-sig"), sig).CombinedOutput()
		if err != nil || !strings.Contains(string(out), file) {
			t.Errorf("match-cell-sig %s (%s): %v\n%s", sig, msg, err, out)
		}
	}
}
