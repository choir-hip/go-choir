package vmctl

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
)

// The checksum of a computer's data image, as a move compares it.
//
// It was one SHA-256 over the file, read on one core: about 350 MiB a second
// on these hosts (no SHA extensions), so each of the three checksums of a
// move took a minute and a half for a 32 GiB image and would take six for the
// paper's, with the computer down throughout. The file is now hashed in
// pieces on several cores and the piece digests are hashed together:
//
//	"t1:" + hex( SHA-256( "choir-image-tree-v1\n" || be64(size) || be64(piece) ||
//	                      SHA-256(piece 0) || SHA-256(piece 1) || ... ) )
//
// (the piece size is part of the form: change it and the prefix together)
// with pieces of imageHashPiece bytes (the last one shorter; a file of size 0
// has none). It commits to every byte and to the size, as the plain hash did:
// two images have the same checksum only if they are the same bytes (up to
// SHA-256 collisions). The "t1:" prefix makes the two forms impossible to
// confuse: a checksum of one form never equals one of the other, so hosts on
// different versions refuse each other's images instead of accepting them.
const (
	imageHashPiece  = 4 << 20
	imageHashPrefix = "t1:"
	imageHashDomain = "choir-image-tree-v1\n"
)

// imageHashWorkers is how many cores hash at once; set once, never changed.
var imageHashWorkers = func() int {
	n := runtime.NumCPU()
	if n > 8 {
		n = 8
	}
	if n < 1 {
		n = 1
	}
	return n
}()

// zeroPiece is only read.
var (
	zeroPiece       = make([]byte, imageHashPiece)
	zeroPieceDigest = sha256.Sum256(zeroPiece)
)

// imageChecksum is the checksum of the file at path.
func imageChecksum(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return "", err
	}
	return imageChecksumOf(f, st.Size(), imageHashWorkers)
}

// imageChecksumOf hashes size bytes of r with the given number of workers.
// The result does not depend on the number of workers.
func imageChecksumOf(r io.ReaderAt, size int64, workers int) (string, error) {
	if size < 0 || size > 1<<50 {
		return "", errors.New("an image has no negative size and none above 1 PiB")
	}
	if workers < 1 {
		workers = 1
	}
	pieces := (size + imageHashPiece - 1) / imageHashPiece
	digests := make([]byte, pieces*sha256.Size)
	var next atomic.Int64
	var failed atomic.Bool
	var firstErr error
	var errOnce sync.Once
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			buf := make([]byte, imageHashPiece)
			for !failed.Load() {
				i := next.Add(1) - 1
				if i >= pieces {
					return
				}
				off := i * imageHashPiece
				n := int64(imageHashPiece)
				if rest := size - off; rest < n {
					n = rest
				}
				// Exactly n bytes: a file that ends early is an error, never
				// a shorter hash.
				if _, err := io.ReadFull(io.NewSectionReader(r, off, n), buf[:n]); err != nil {
					errOnce.Do(func() { firstErr = fmt.Errorf("read the image at %d: %w", off, err) })
					failed.Store(true)
					return
				}
				var d [sha256.Size]byte
				if n == imageHashPiece && bytes.Equal(buf, zeroPiece) {
					d = zeroPieceDigest // a hole: its digest is known
				} else {
					d = sha256.Sum256(buf[:n])
				}
				copy(digests[i*sha256.Size:], d[:])
			}
		}()
	}
	wg.Wait()
	if firstErr != nil {
		return "", firstErr
	}
	h := sha256.New()
	h.Write([]byte(imageHashDomain))
	var hdr [16]byte
	binary.BigEndian.PutUint64(hdr[:8], uint64(size))
	binary.BigEndian.PutUint64(hdr[8:], uint64(imageHashPiece))
	h.Write(hdr[:])
	h.Write(digests)
	return imageHashPrefix + hex.EncodeToString(h.Sum(nil)), nil
}

// imageMatches says whether the file at path has the checksum want, computed
// in the form want is written in. A checksum written before this form existed
// is the plain SHA-256 of the file (64 hex digits, no prefix): an install
// interrupted before the upgrade recorded one, and a host still on the old
// version sends one. Such a value is checked the old way, so it neither
// matches by accident nor fails for ever. Anything else matches nothing.
func imageMatches(path, want string) (bool, error) {
	switch {
	case strings.HasPrefix(want, imageHashPrefix):
		got, err := imageChecksum(path)
		return err == nil && got == want, err
	case isPlainSHA256(want):
		got, err := plainFileSHA256(path)
		return err == nil && got == want, err
	}
	return false, nil
}

// sameChecksumForm says whether two checksums are written in the same form.
func sameChecksumForm(a, b string) bool {
	return strings.HasPrefix(a, imageHashPrefix) == strings.HasPrefix(b, imageHashPrefix)
}

func isPlainSHA256(s string) bool {
	if len(s) != 2*sha256.Size {
		return false
	}
	for _, c := range s {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// plainFileSHA256 is the checksum as it was before: one SHA-256 of the file.
// Only imageMatches uses it, for a value recorded in that form.
func plainFileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.CopyBuffer(h, f, make([]byte, imageHashPiece)); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
