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
//   - the script does not find the message it came from, also when values fill
//     it closely or it is wrapped in short pieces.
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
	if sig := cellSigOf(a); !deskCellSigRE.MatchString(sig) || len(sig) != 12 || a != b {
		t.Fatalf("lines %q and %q, want one signature of twelve words", a, b)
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
		{class: deskCellClassOK, sig: "aaaaaaaaaaaa"},
		{class: deskCellClassRuntime, reason: deskCellReasonOther, sig: "aaaaaaaaaaaa"},
		{class: deskCellClassReduceRefused, reason: deskCellReasonOther, sig: "aaaaaaaaaaaa reason=x"},
	} {
		if line := formatDeskCellLine(ev); strings.Contains(line, "sig=") {
			t.Errorf("%+v printed %q", ev, line)
		}
	}
}

// A value costs the signature its own word and no other; sixteen words are
// signed at most and four at least; and one word has one digit, so a word a
// refusal prints unquoted is not confirmed by a guess.
func TestASignatureHoldsOneDigitForEachWord(t *testing.T) {
	a, b := deskCellSig("the widget store is full"), deskCellSig("the widget vault is full")
	if len(a) != 5 || len(b) != 5 || a[:2] != b[:2] || a[2] == b[2] || a[3:] != b[3:] {
		t.Errorf("one changed word: %q and %q", a, b)
	}
	if got := deskCellSig("only three words"); got != "" {
		t.Errorf("three words are signed: %q", got)
	}
	if got := deskCellSig(strings.Repeat("word ", 17)); len(got) != 16 || !deskCellSigRE.MatchString(got) {
		t.Errorf("seventeen words: %q", got)
	}
}

func TestTheScriptFindsTheMessageASignatureCameFrom(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("no python3")
	}
	root := filepath.Join("..", "..")
	// Messages as the reducer would fill them, and the first line's start and
	// literal: values that all hold a digit; an intent kind, which is signed; a
	// value in every four words; a wrap; an unquoted value of several words;
	// words after a %q, which are not signed; a value that holds a quote mark,
	// so the sig ends inside the literal; and a message longer than the sig.
	var sigs, wants []string
	for _, c := range []struct{ msg, fit, literal string }{
		{"reduce: a Texture cell stages one turn, not two (tray-1, tray-2)", "9/9 words from word 1 ", "stages one turn, not two"},
		{"reduce: cast tray-1 missing destination desk", "4/5 words from word 1 ", "missing destination desk"},
		{"commit lifecycle act: caller run alpha is not bound to agent beta", "10/12 words from word 1 ", "caller run %s is not bound to agent %s"},
		{"queue durable lifecycle update: commit lifecycle act: store authority is unavailable", "7/11 words from word 5 ", "commit lifecycle act: store authority is unavailable"},
		{"reduce: Texture cast tray-1: owner_revision keep the harbor part is no revision on this computer", "7/14 words from word 4 ", "owner_revision %s is no revision on this computer"},
		{"reduce: shot verdict tray-1 decision \"maybe\" invalid", "4/4 words from word 1 ", "reduce: shot verdict %s decision %q invalid"},
		{"commit lifecycle act: caller run alpha \"beta\" is not bound to agent gamma", "5/6 words from word 1, cut ", "caller run %s"},
		{"reduce: Texture cast tray-1: the packet is 70000 bytes, with any owner words the runtime attached; a Cast to management carries at most 65536", "16/16 words from word 1 ", "the packet is %d bytes, with any owner words"},
	} {
		sigs, wants = append(sigs, deskCellSig(c.msg)), append(wants, c.fit+"|"+c.literal)
	}
	// One run for all of them: reading the source is the slow part.
	out, err := exec.Command(python, append([]string{filepath.Join(root, "scripts", "match-cell-sig")}, sigs...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("match-cell-sig: %v\n%s", err, out)
	}
	for i, sig := range sigs {
		_, hits, _ := strings.Cut(string(out), sig+": ")
		lines := strings.Split(hits, "\n")
		fit, literal, _ := strings.Cut(wants[i], "|")
		if len(lines) < 2 || !strings.HasPrefix(lines[1], "  "+fit) || !strings.Contains(lines[1], literal) {
			t.Errorf("%s: want first %q\n%s", sig, wants[i], strings.Join(lines[:min(len(lines), 6)], "\n"))
		}
	}
	// Two words fit almost any sig. And a literal whose later words are not in
	// the sig does not fit: this one ends at a fixed word, so it was not cut.
	for _, not := range []string{"\n  1/", "\n  2/"} {
		if strings.Contains(string(out), not) {
			t.Errorf("a chance fit is printed: %q", not)
		}
	}
	out, _ = exec.Command(python, filepath.Join(root, "scripts", "match-cell-sig"), deskCellSig("commit lifecycle act: caller run alpha is not bound")).CombinedOutput()
	for _, line := range strings.Split(string(out), "\n") {
		if strings.Contains(line, "caller run %s is not bound to agent %s") && !strings.Contains(line, ", cut ") {
			t.Errorf("a literal with words missing from the sig fits uncut: %s", line)
		}
	}
}
