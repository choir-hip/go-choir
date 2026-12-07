//go:build unix

package handoff

import (
	"strings"
	"testing"
)

const uuidCanon = "20ee8826-b49f-9f42-87e9-615d1dbe985c"

func TestCanonUUID(t *testing.T) {
	for _, c := range []struct {
		in   string
		want string
		ok   bool
	}{
		{uuidCanon, uuidCanon, true},
		{"20ee8826b49f9f4287e9615d1dbe985c", uuidCanon, true},
		{strings.ToUpper(uuidCanon), uuidCanon, true},
		{strings.ToUpper("20ee8826b49f9f4287e9615d1dbe985c"), uuidCanon, true},
		{"", "", false},
		{"20ee8826b49f9f4287e9615d1dbe985", "", false},   // 31 digits
		{"20ee8826b49f9f4287e9615d1dbe985cc", "", false}, // 33 digits
		{"20ee8826-b49f-9f42-87e9-615d1dbe985", "", false},
		{"20ee8826b49f-9f42-87e9-615d1dbe985c0", "", false}, // 36 long, dashes misplaced
		{"20ee8826-b49f-9f42-87e9-615d1dbe985g", "", false}, // not hex
		{"zz" + uuidCanon[2:], "", false},
		{" " + uuidCanon, "", false},
		{"w-uuid", "", false},
		{uuidCanon + "\n", uuidCanon, true}, // one trailing newline (a command's output)
		{uuidCanon + "\n\n", "", false},
		{"00000000-0000-0000-0000-000000000000", "", false}, // the all-zero uuid names nothing
		{"00000000000000000000000000000000", "", false},
	} {
		got, ok := CanonUUID(c.in)
		if ok != c.ok || got != c.want {
			t.Errorf("CanonUUID(%q) = %q, %v; want %q, %v", c.in, got, ok, c.want, c.ok)
		}
	}
	if !SameUUID("20ee8826b49f9f4287e9615d1dbe985c", uuidCanon) || SameUUID(uuidCanon, "0ee8826b49f9f4287e9615d1dbe985c0") {
		t.Error("SameUUID")
	}
	if !SameUUID("not-a-uuid", "not-a-uuid") || SameUUID("not-a-uuid", "x") {
		t.Error("SameUUID on non-uuids compares as written")
	}
}

// the Linux reader formats the 16 bytes the ioctl returns with this function: a fixed value, no ioctl
func TestFormatUUID(t *testing.T) {
	b := [16]byte{0x20, 0xee, 0x88, 0x26, 0xb4, 0x9f, 0x9f, 0x42, 0x87, 0xe9, 0x61, 0x5d, 0x1d, 0xbe, 0x98, 0x5c}
	if got := FormatUUID(b); got != uuidCanon {
		t.Fatalf("%s", got)
	}
	buf := make([]byte, 40)
	copy(buf[8:], b[:])
	if got := FormatUUID(uuidAt(buf, 8)); got != uuidCanon {
		t.Fatalf("uuidAt: %s", got)
	}
}

func TestIdentityIsEqualAcrossSpellings(t *testing.T) {
	// the tool read 32 digits (or the file on disk holds them), the program recorded the dashed form
	e := newVerbEnv(t)
	e.moving()
	e.f.at = SubvolInfo{UUID: "20ee8826b49f9f4287e9615d1dbe985c"}
	if err := e.set("B", `"`+strings.ToUpper(uuidCanon)+`"`); err != nil {
		t.Fatal(err)
	}
	if e.file().B != uuidCanon {
		t.Fatalf("B stored as %q", e.file().B)
	}
	if err := e.set("B", `"20ee8826b49f9f4287e9615d1dbe985c"`); err != nil {
		t.Errorf("the same B in the other spelling is done: %v", err)
	}
	if err := WriteClaim(e.s, tl, e.f, e.state); err != nil {
		t.Fatalf("the claim in B across spellings: %v", err)
	}
	// a file on disk holding the undashed form reads as the same identity
	f := *e.file()
	f.B = "20ee8826b49f9f4287e9615d1dbe985c"
	e.put(f)
	e.f.at = SubvolInfo{UUID: uuidCanon}
	if err := bindState(e.f, e.file(), e.state); err != nil {
		t.Fatalf("an undashed file on disk: %v", err)
	}
	// another subvolume is refused, and the message names B, not W
	e.f.at = SubvolInfo{UUID: "30ee8826-b49f-9f42-87e9-615d1dbe985c"}
	err := bindState(e.f, e.file(), e.state)
	if RefusalReason(err) != ReasonIdentity || !strings.Contains(err.Error(), "records B as") {
		t.Fatalf("%v", err)
	}
	// once W is recorded the message names W
	e.f.at = SubvolInfo{UUID: uuidCanon}
	if err := e.set("W", `"40ee8826b49f9f4287e9615d1dbe985c"`); err != nil {
		t.Fatal(err)
	}
	if err := bindState(e.f, e.file(), e.state); RefusalReason(err) != ReasonIdentity || !strings.Contains(err.Error(), "records W as") {
		t.Fatalf("%v", err)
	}
}

func TestSetRefusesWhatIsNoUUID(t *testing.T) {
	for _, field := range []string{"S0", "B", "W"} {
		for _, bad := range []string{`"w-uuid"`, `""`, `"20ee8826b49f9f4287e9615d1dbe985"`, `"20ee8826-b49f-9f42-87e9-615d1dbe985g"`, `5`} {
			e := newVerbEnv(t)
			e.moving()
			seq := e.s.Read().Seq
			if err := e.set(field, bad); RefusalReason(err) != ReasonBadValue {
				t.Errorf("set %s %s: %v", field, bad, err)
			}
			if e.s.Read().Seq != seq {
				t.Errorf("set %s %s stored something", field, bad)
			}
		}
	}
	e := newVerbEnv(t)
	e.committed()
	e.s.P.State = e.third()
	if _, err := Settle(e.s, tl, e.f, "not-a-uuid"); RefusalReason(err) != ReasonBadValue {
		t.Errorf("settle with a bad S1: %v", err)
	}
}

func TestSetRefusesTheZeroUUID(t *testing.T) {
	e := newVerbEnv(t)
	e.moving()
	for _, z := range []string{`"00000000-0000-0000-0000-000000000000"`, `"00000000000000000000000000000000"`} {
		if err := e.set("B", z); RefusalReason(err) != ReasonBadValue {
			t.Errorf("set B %s: %v", z, err)
		}
	}
	if err := e.set("B", `"`+uuidCanon+`\n"`); err != nil || e.file().B != uuidCanon {
		t.Errorf("a trailing newline: %v %q", err, e.file().B)
	}
}
