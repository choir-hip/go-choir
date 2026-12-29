package contentmanifest

import (
	"bytes"
	"errors"
	"os"
	"testing"
)

// Failure list, written before implementation:
//   - rewrite a block for every revision even when the block is unchanged;
//   - accept missing or corrupt blocks during reconstruction;
//   - accept a tampered manifest digest or block length;
//   - require unbounded reads to reconstruct a manifest.

func TestContentSharingWritesOnlyNewBlocksAndVerifiesEveryRead(t *testing.T) {
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	para1 := []byte("paragraph one: the event opened in Tel Aviv and was corroborated.")
	para2 := []byte("paragraph two: an earlier Jerusalem incident remains a separate control.")
	para3 := []byte("paragraph three: later figures were corrected.")
	rev1, err := store.PutManifest([][]byte{para1, para2})
	if err != nil {
		t.Fatal(err)
	}
	if err := rev1.Validate(); err != nil {
		t.Fatal(err)
	}
	st1 := store.Stats()
	if st1.BlocksWritten != 2 || st1.DedupHits != 0 {
		t.Fatalf("rev1 stats = %+v", st1)
	}
	// A revision that shares paragraph two and adds one new paragraph writes
	// only the new block. Digest manifest is small relative to content.
	rev2, err := store.PutManifest([][]byte{para2, para1, para3})
	if err != nil {
		t.Fatal(err)
	}
	st2 := store.Stats()
	if st2.BlocksWritten != 3 || st2.DedupHits != 2 {
		t.Fatalf("rev2 stats = %+v (want 1 new block, 2 shared hits)", st2)
	}
	if len(rev2.Dependencies()) != 3 {
		t.Fatalf("manifest dependencies = %v", rev2.Dependencies())
	}
	for _, tc := range []struct {
		m    Manifest
		want []byte
	}{{rev1, append(append([]byte{}, para1...), para2...)}, {rev2, bytes.Join([][]byte{para2, para1, para3}, nil)}} {
		got, err := store.Read(tc.m)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, tc.want) {
			t.Fatalf("reconstructed content mismatch")
		}
	}
	// Missing block is unavailable, corrupt block is corrupt.
	missingPath := store.blockPath(rev2.Blocks[2].SHA256)
	if err := os.Remove(missingPath); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Read(rev2); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("missing block = %v", err)
	}
	// Tampering with a block file is refused.
	corruptPath := store.blockPath(rev2.Blocks[0].SHA256)
	if err := os.WriteFile(corruptPath, []byte("tampered"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Read(rev2); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("corrupt block = %v", err)
	}
	// Tampered manifest (digest or length) is refused before reading blocks.
	bad := rev1
	bad.Blocks = append([]Block(nil), rev1.Blocks...)
	bad.Blocks[0].Length++
	if err := bad.Validate(); err == nil {
		t.Fatal("tampered block length accepted")
	}
	bad = rev1
	bad.Digest = "0" + rev1.Digest[1:]
	if err := bad.Validate(); err == nil {
		t.Fatal("tampered manifest digest accepted")
	}
}
