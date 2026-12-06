package stateship

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"
)

// A snapshot identifier is issued by this program only:
// ss-<UTC date>T<UTC time>Z-<8 lowercase hex>. It is also the name of the
// snapshot's directory on both hosts; no other string is ever used as a name.
var idRE = regexp.MustCompile(`^ss-[0-9]{8}T[0-9]{6}Z-[0-9a-f]{8}$`)

const maxArgLen = 64

// ValidID reports whether s has the identifier format. Existence in the
// program's own record is a separate check.
func ValidID(s string) bool { return len(s) <= maxArgLen && idRE.MatchString(s) }

func makeID(t time.Time, hex8 string) string {
	return "ss-" + t.UTC().Format("20060102T150405Z") + "-" + hex8
}

func newID(now time.Time, r io.Reader) (string, error) {
	if r == nil {
		r = rand.Reader
	}
	var b [4]byte
	if _, err := io.ReadFull(r, b[:]); err != nil {
		return "", err
	}
	return makeID(now, fmt.Sprintf("%08x", b)), nil
}

// idTime is the time inside an identifier.
func idTime(id string) (time.Time, error) {
	if !ValidID(id) {
		return time.Time{}, errors.New("not an identifier")
	}
	return time.Parse("20060102T150405Z", id[3:19])
}

// ParseSendArg parses the whole of SSH_ORIGINAL_COMMAND for send: exactly
// "none" or one identifier, nothing before or after.
func ParseSendArg(s string) (string, error) {
	if s == "none" {
		return s, nil
	}
	if !ValidID(s) {
		return "", errors.New("argument is neither none nor a snapshot identifier")
	}
	return s, nil
}

// ParseConfirmArg parses the whole of SSH_ORIGINAL_COMMAND for confirm: one
// identifier.
func ParseConfirmArg(s string) (string, error) {
	if !ValidID(s) {
		return "", errors.New("argument is not a snapshot identifier")
	}
	return s, nil
}

// ParseNoArg is for commands that take none (manifest).
func ParseNoArg(s string) error {
	if s != "" {
		return errors.New("this command takes no argument")
	}
	return nil
}

// safeQuote renders untrusted text for a log line: quoted, bounded, no raw
// control characters.
func safeQuote(s string) string {
	if len(s) > 80 {
		s = s[:80] + "..."
	}
	return strings.ToValidUTF8(fmt.Sprintf("%q", s), "?")
}

// mods are the words a caller may put before the argument of a source command.
// They are part of the exact grammar, in this order and each at most once:
//
//	final   the final pass of a planned switch: the freeze is overridden and the
//	        snapshot made or received is pinned
//	full    an operator's explicit leave for a full send from a source that has
//	        no confirmed history
type mods struct{ Final, Full bool }

// splitMods strips the leading words (full only where allowFull) and returns
// the rest, which the caller then parses with the strict grammar above.
func splitMods(s string, allowFull bool) (mods, string) {
	var m mods
	if rest, ok := strings.CutPrefix(s, "final "); ok {
		m.Final, s = true, rest
	}
	if allowFull {
		if rest, ok := strings.CutPrefix(s, "full "); ok {
			m.Full, s = true, rest
		}
	}
	return m, s
}

// prefix is the words to put before an argument (the inverse of splitMods).
func (m mods) prefix() string {
	p := ""
	if m.Final {
		p += "final "
	}
	if m.Full {
		p += "full "
	}
	return p
}
