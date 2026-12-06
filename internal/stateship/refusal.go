package stateship

import (
	"errors"
	"fmt"
	"io"
	"strings"
)

// A source that refuses says so in-band: one fixed-form line on its stdout, in
// the place where a send stream's header would be (and as the whole output of
// confirm and manifest), so that it survives ssh forced commands and whatever
// is done with stderr:
//
//	stateship-refused 1 <code> <text>\n
//
// The replica reads it in place of the header, prints the code and the text,
// and exits with exitRefused.
const refusedMagic = "stateship-refused 1 "

// exitRefused is the replica's exit status when the source refused.
const exitRefused = 4

// exitFreezeUnreadable is `check`'s exit status when the freeze file's state cannot be read
// (distinct from a planned freeze, which exits 0): the unit fails and is alerted.
const exitFreezeUnreadable = 5

// The codes. A caller acts on the code; the text is for a person.
const (
	CodeNoHistory  = "no-history" // a full send from a source with no confirmed history: the operator's `pull -full`
	CodeFrozen     = "frozen"     // the host's freeze file exists
	CodeBusy       = "busy"       // another send or a lock is held
	CodeStanding   = "standing"   // a standing condition of the state subvolume fails
	CodeSpace      = "space"      // free space is below the floor
	CodeGrammar    = "grammar"    // the argument is not in the grammar
	CodeUnknownID  = "unknown-id" // confirm of an identifier the source never issued
	CodeSuperseded = "superseded" // confirm of a snapshot a newer confirmed one has superseded: nothing dropped
)

// Refusal is a typed refusal by the source.
type Refusal struct{ Code, Text string }

func (r *Refusal) Error() string {
	return fmt.Sprintf("the source refused (%s): %s", r.Code, r.Text)
}

func refuse(code, format string, a ...any) *Refusal {
	return &Refusal{Code: code, Text: fmt.Sprintf(format, a...)}
}

// line is the refusal as one line: no newline or control character, bounded.
func (r *Refusal) line() string {
	clean := func(s string, n int) string {
		s = strings.Map(func(c rune) rune {
			if c < 0x20 || c == 0x7f {
				return ' '
			}
			return c
		}, s)
		if len(s) > n {
			s = s[:n]
		}
		return strings.ToValidUTF8(s, "?")
	}
	return refusedMagic + clean(r.Code, 20) + " " + clean(r.Text, 180) + "\n"
}

// parseRefusal reads a refusal line (without its newline).
func parseRefusal(line string) (*Refusal, bool) {
	rest, ok := strings.CutPrefix(line, refusedMagic)
	if !ok {
		return nil, false
	}
	code, text, _ := strings.Cut(rest, " ")
	if code == "" {
		return nil, false
	}
	// the text is printed: no control character from a peer reaches a terminal
	clean := func(x string) string {
		return strings.Map(func(c rune) rune {
			if c < 0x20 || c == 0x7f {
				return ' '
			}
			return c
		}, x)
	}
	return &Refusal{Code: clean(code), Text: clean(text)}, true
}

// emitRefusal writes the refusal record if err is, or wraps, a Refusal.
func emitRefusal(w io.Writer, err error) {
	var ref *Refusal
	if errors.As(err, &ref) {
		_, _ = io.WriteString(w, ref.line())
	}
}

// refusalFrom turns the stdout of a failed source command into the source's
// refusal if it holds one, else into err.
func refusalFrom(stdout string, err error) error {
	first, _, _ := strings.Cut(stdout, "\n")
	if ref, ok := parseRefusal(first); ok {
		return ref
	}
	return err
}
