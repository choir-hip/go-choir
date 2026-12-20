package texturemedia

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/imageblob"
)

// Read-only media for the in-cell CheckWrite preview. Ways it can fail:
//   - a preview of {{image Files/...}} stores the image in the asset store
//     (the check must mutate no store);
//   - the read-only preview computes a different digest or dimensions than
//     the commit's writable media;
//   - the read-only path accepts a hole, symlink or non-image the commit
//     refuses (two validators drifting).
func TestReadOnlyImportImageValidatesWithoutStoring(t *testing.T) {
	root := t.TempDir()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 30, 20))); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "Reports"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "Reports", "chart.png"), buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "Reports", "notes.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	blobDir := filepath.Join(t.TempDir(), "blobs")
	readOnly := &Files{Images: imageblob.New(blobDir), FilesRoot: root, ReadOnly: true}
	digest, w, h, err := readOnly.ImportImage(ctx, "Reports/chart.png")
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(buf.Bytes())
	if digit := hex.EncodeToString(sum[:]); digest != digit || w != 30 || h != 20 {
		t.Fatalf("read-only digest %s %dx%d, want %s 30x20", digest, w, h, digit)
	}
	if readOnly.HasImage(digest) {
		t.Fatal("read-only preview stored the image in the asset store")
	}
	if _, err := os.Stat(filepath.Join(blobDir, "sha256", digest)); err == nil {
		t.Fatal("read-only preview wrote the image file")
	}
	for path, want := range map[string]string{
		"Reports/notes.txt":   "not usable as an image",
		"Reports/missing.png": "not in Files",
		"Reports":             "not a file",
		"../x.png":            "inside Files",
	} {
		if _, _, _, err := readOnly.ImportImage(ctx, path); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("read-only ImportImage(%q) = %v, want %q", path, err, want)
		}
	}

	writable := &Files{Images: imageblob.New(blobDir), FilesRoot: root}
	wDigest, wW, wH, err := writable.ImportImage(ctx, "Reports/chart.png")
	if err != nil {
		t.Fatal(err)
	}
	if wDigest != digest || wW != w || wH != h {
		t.Fatalf("writable digest %s %dx%d != read-only %s %dx%d", wDigest, wW, wH, digest, w, h)
	}
	if !writable.HasImage(digest) {
		t.Fatal("writable media did not store the image")
	}
	if _, err := os.Stat(filepath.Join(blobDir, "sha256", digest)); err != nil {
		t.Fatalf("writable media wrote no image file: %v", err)
	}
}
