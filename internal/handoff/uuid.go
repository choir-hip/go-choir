package handoff

import (
	"encoding/hex"
	"strings"
)

// The one spelling of a uuid inside this package is the lowercase dashed 8-4-4-4-12 that btrfs-progs prints
// (`btrfs subvolume show`). The ioctl reader produces it, every input of a uuid is normalised to it, and every
// comparison is made on it, so a file that holds the 32-digit spelling reads as the same identity.

// FormatUUID is the canonical spelling of 16 bytes.
func FormatUUID(b [16]byte) string {
	h := hex.EncodeToString(b[:])
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:32]
}

// CanonUUID accepts 32 hex digits with or without the dashes in their places, in any case, and returns the
// canonical spelling; one trailing newline is trimmed; the all-zero uuid and anything else is not a uuid.
func CanonUUID(s string) (string, bool) {
	s = strings.TrimSuffix(s, "\n") // one trailing newline (the output of a command) is not part of the uuid
	d := s
	if len(s) == 36 {
		if s[8] != '-' || s[13] != '-' || s[18] != '-' || s[23] != '-' {
			return "", false
		}
		d = strings.ReplaceAll(s, "-", "")
	}
	if len(d) != 32 {
		return "", false
	}
	b, err := hex.DecodeString(d)
	if err != nil || len(b) != 16 {
		return "", false
	}
	var a [16]byte
	copy(a[:], b)
	if a == ([16]byte{}) {
		return "", false // the all-zero uuid names nothing: a subvolume that was never given one
	}
	return FormatUUID(a), true
}

// canonOr is the canonical spelling when s is a uuid, else s itself (a value that is no uuid compares as written).
func canonOr(s string) string {
	if c, ok := CanonUUID(s); ok {
		return c
	}
	return s
}

// SameUUID compares two identities on the canonical form.
func SameUUID(a, b string) bool { return canonOr(a) == canonOr(b) }

// uuidAt is the 16 bytes at off (the Linux reader's ioctl buffer).
func uuidAt(buf []byte, off int) (u [16]byte) { copy(u[:], buf[off:off+16]); return }
