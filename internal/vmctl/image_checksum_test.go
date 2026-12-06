package vmctl

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// referenceImageChecksum is the definition, written the plain way: one piece
// after another, no workers, no shortcut for zeros.
func referenceImageChecksum(b []byte) string {
	h := sha256.New()
	h.Write([]byte("choir-image-tree-v1\n"))
	var hdr [16]byte
	binary.BigEndian.PutUint64(hdr[:8], uint64(len(b)))
	binary.BigEndian.PutUint64(hdr[8:], uint64(4<<20))
	h.Write(hdr[:])
	for off := 0; off < len(b); off += 4 << 20 {
		end := off + 4<<20
		if end > len(b) {
			end = len(b)
		}
		d := sha256.Sum256(b[off:end])
		h.Write(d[:])
	}
	return "t1:" + hex.EncodeToString(h.Sum(nil))
}

func randomBytes(t *testing.T, n int) []byte {
	t.Helper()
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return b
}

// The checksum is the definition, for every shape of file and any number of
// workers: empty, one byte, around a piece boundary, several pieces, pieces
// of zeros (the shortcut), a short last piece of zeros.
func TestTheImageChecksumIsItsDefinitionForEveryShapeAndWorkerCount(t *testing.T) {
	const p = imageHashPiece
	withZeros := randomBytes(t, 5*p+777)
	copy(withZeros[p:3*p], make([]byte, 2*p)) // two whole pieces of zeros
	shapes := map[string][]byte{
		"empty":                  {},
		"one byte":               {7},
		"a piece less one":       randomBytes(t, p-1),
		"exactly a piece":        randomBytes(t, p),
		"a piece and one":        randomBytes(t, p+1),
		"several and a tail":     randomBytes(t, 3*p+12345),
		"with pieces of zeros":   withZeros,
		"all zeros, short tail":  make([]byte, 2*p+99),
		"all zeros, whole piece": make([]byte, p),
	}
	seen := map[string]string{}
	for name, b := range shapes {
		want := referenceImageChecksum(b)
		for _, workers := range []int{1, 2, 8, 0} {
			got, err := imageChecksumOf(bytes.NewReader(b), int64(len(b)), workers)
			if err != nil || got != want {
				t.Fatalf("%s with %d workers = %q, %v; want %q", name, workers, got, err, want)
			}
		}
		if !strings.HasPrefix(want, "t1:") || len(want) != 3+64 {
			t.Fatalf("%s: checksum %q is not t1: and 64 hex digits", name, want)
		}
		if other, dup := seen[want]; dup {
			t.Fatalf("%s and %s have the same checksum", name, other)
		}
		seen[want] = name
	}
}

// It commits to every byte, to the order of the pieces and to the size.
func TestTheImageChecksumChangesWithAnyByteTheOrderAndTheSize(t *testing.T) {
	const p = imageHashPiece
	b := randomBytes(t, 3*p+100)
	sum := func(x []byte) string {
		s, err := imageChecksumOf(bytes.NewReader(x), int64(len(x)), 4)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	base := sum(b)
	for _, at := range []int{0, p - 1, p, 2*p + 5, len(b) - 1} {
		c := append([]byte(nil), b...)
		c[at] ^= 1
		if sum(c) == base {
			t.Fatalf("a flipped bit at %d did not change the checksum", at)
		}
	}
	swapped := append([]byte(nil), b...)
	copy(swapped[:p], b[p:2*p])
	copy(swapped[p:2*p], b[:p])
	if sum(swapped) == base {
		t.Fatal("two pieces swapped did not change the checksum")
	}
	if sum(b[:len(b)-1]) == base || sum(append(append([]byte(nil), b...), 0)) == base {
		t.Fatal("a byte fewer or a zero byte more did not change the checksum")
	}
	// Zeros of different lengths differ (the size is in the checksum).
	if sum(make([]byte, p)) == sum(make([]byte, 2*p)) {
		t.Fatal("one piece of zeros and two have the same checksum")
	}
	// It is never the plain SHA-256 of the file: the two forms cannot be confused.
	plain := sha256.Sum256(b)
	if base == hex.EncodeToString(plain[:]) {
		t.Fatal("the checksum is the plain hash")
	}
}

// A file that ends before the size it was said to have is an error, not a
// checksum of what was there.
func TestTheImageChecksumRefusesAShortRead(t *testing.T) {
	b := randomBytes(t, imageHashPiece+10)
	if s, err := imageChecksumOf(bytes.NewReader(b), int64(len(b))+1, 2); err == nil {
		t.Fatalf("a file shorter than its size got checksum %q", s)
	}
	if s, err := imageChecksumOf(bytes.NewReader(b), 1<<62, 2); err == nil {
		t.Fatalf("an absurd size got checksum %q", s)
	}
	if s, err := imageChecksumOf(bytes.NewReader(b), -1, 2); err == nil {
		t.Fatalf("a negative size got checksum %q", s)
	}
}

// From a file on disk, a sparse one included, it is the same as from memory.
func TestTheImageChecksumOfAFileOnDisk(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.img")
	b := randomBytes(t, imageHashPiece+4096)
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(path, 4*imageHashPiece); err != nil { // a hole after the data
		t.Fatal(err)
	}
	full := append(b, make([]byte, 4*imageHashPiece-len(b))...)
	got, err := imageChecksum(path)
	if err != nil || got != referenceImageChecksum(full) {
		t.Fatalf("checksum of the file = %q, %v; want %q", got, err, referenceImageChecksum(full))
	}
	if _, err := imageChecksum(filepath.Join(t.TempDir(), "absent")); err == nil {
		t.Fatal("a file that is not there has a checksum")
	}
}

// A checksum recorded in the old form (plain SHA-256) is checked the old way:
// the right file matches, a wrong one does not, and neither form matches the
// other's value or a malformed one.
func TestAChecksumIsCheckedInTheFormItWasWrittenIn(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.img")
	b := randomBytes(t, imageHashPiece+17)
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	plain := sha256.Sum256(b)
	old, now := hex.EncodeToString(plain[:]), referenceImageChecksum(b)
	otherPlain := sha256.Sum256([]byte("x"))
	for want, match := range map[string]bool{
		now: true, old: true,
		referenceImageChecksum([]byte("x")): false,
		hex.EncodeToString(otherPlain[:]):   false,
		"t1:" + old:                         false,
		strings.TrimPrefix(now, "t1:"):      false,
		"":                                  false,
		"t2:" + old:                         false,
		strings.ToUpper(old):                false,
	} {
		got, err := imageMatches(path, want)
		if err != nil || got != match {
			t.Fatalf("imageMatches(%q) = %v, %v; want %v", want, got, err, match)
		}
	}
	if !sameChecksumForm(now, now) || !sameChecksumForm(old, old) || sameChecksumForm(old, now) {
		t.Fatal("sameChecksumForm does not tell the forms apart")
	}
}

// An image sent by a host on the old version, with the old form of checksum,
// is still verified and installed; a wrong one of that form is refused.
func TestFinishVerifiesAnImageAgainstAChecksumOfTheOldForm(t *testing.T) {
	plain := sha256.Sum256([]byte("abcd"))
	s := newImageStore(t.TempDir())
	if err := s.WriteChunk("v", 1, 4, 0, []byte("abcd"), false, 0); err != nil {
		t.Fatal(err)
	}
	if err := s.Finish("v", 1, 4, hex.EncodeToString(plain[:])); err != nil {
		t.Fatalf("an image with its old-form checksum was refused: %v", err)
	}
	wrong := sha256.Sum256([]byte("abce"))
	s2 := newImageStore(t.TempDir())
	if err := s2.WriteChunk("v", 1, 4, 0, []byte("abcd"), false, 0); err != nil {
		t.Fatal(err)
	}
	if err := s2.Finish("v", 1, 4, hex.EncodeToString(wrong[:])); err != ErrChecksumMismatch {
		t.Fatalf("a wrong old-form checksum = %v, want a mismatch", err)
	}
}

// An install that the old version left half done (the image renamed into
// place, the intent still on disk with an old-form checksum) resumes after the
// upgrade; with the wrong image under the name it is still refused.
func TestAnInstallInterruptedBeforeTheUpgradeResumes(t *testing.T) {
	for _, content := range []string{"abcd", "abce"} {
		s := newImageStore(t.TempDir())
		dir, err := s.vmDir("v")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, imageFile), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		plain := sha256.Sum256([]byte("abcd"))
		if err := writeJSONAtomic(filepath.Join(dir, installMeta), installState{Epoch: 3, Size: 4, SHA256: hex.EncodeToString(plain[:])}); err != nil {
			t.Fatal(err)
		}
		s.mu.Lock()
		err = s.recoverInstallLocked(dir)
		s.mu.Unlock()
		if content == "abcd" {
			if err != nil {
				t.Fatalf("the interrupted install did not resume: %v", err)
			}
			if info, ierr := s.Info("v"); ierr != nil || !info.Present || info.Epoch != 3 {
				t.Fatalf("after the resume the image is %+v, %v", info, ierr)
			}
			// The mover, now on the new form, repeats the finish: the image is
			// the one it sent, so that is a success and the record is in its
			// form (the move compares the record with its own value).
			now := fileSumOf([]byte("abcd"))
			if err := s.Finish("v", 3, 4, now); err != nil {
				t.Fatalf("a finish repeated in the new form after the resume: %v", err)
			}
			if info, _ := s.Info("v"); info.SHA256 != now {
				t.Fatalf("the verified record is %q, want the caller's %q", info.SHA256, now)
			}
			// A finish for another image at the same epoch and size is refused
			// and changes nothing.
			if err := s.Finish("v", 3, 4, fileSumOf([]byte("abce"))); err == nil {
				t.Fatal("a finish for a different image was a success")
			}
			if info, _ := s.Info("v"); info.SHA256 != now {
				t.Fatalf("a refused finish changed the record to %q", info.SHA256)
			}
		} else if err == nil {
			t.Fatal("an install resumed over an image that is not the verified one")
		}
	}
}
