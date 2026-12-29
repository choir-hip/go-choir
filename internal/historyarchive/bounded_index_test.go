package historyarchive

import (
	"os"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
)

func boundedTestLocator(seq uint64) Locator {
	hex64 := func(c byte) string { return strings.Repeat(string(c), 64) }
	return Locator{
		ComputerID: "computer-1", TapeSeq: seq, OpIndex: 0,
		EventID: "ev", EventKind: "projection_batch_recorded",
		EventDigest: hex64('a'), PayloadDigest: hex64('b'),
		EventReceiptDigest: hex64('c'), PayloadReceiptDigest: hex64('d'),
		MediaType:          computerevent.PrivateArtifactMediaType,
		PlaintextMediaType: computerevent.ProjectionBatchMediaType, PrivacyClass: "private",
	}
}

func uniqueDigest(seq uint64) string {
	// Lowercase SHA-256-shaped digest unique per sequence.
	const hexdigits = "0123456789abcdef"
	b := []byte(strings.Repeat("0", 64))
	value := seq
	for i := 63; i >= 0 && value > 0; i-- {
		b[i] = hexdigits[value%16]
		value /= 16
	}
	return string(b)
}

func TestBoundedIndexEvictsAndLoadsBoundedStream(t *testing.T) {
	secret := []byte(strings.Repeat("s", MinSecretBytes))
	ix, err := NewBoundedIndex(secret, 8)
	if err != nil {
		t.Fatal(err)
	}
	var firstToken, lastToken string
	for seq := uint64(1); seq <= 20; seq++ {
		digest := uniqueDigest(seq)
		loc := boundedTestLocator(seq)
		loc.EventDigest = digest
		token, err := ix.AddRecord("computer-1", digest, loc)
		if err != nil {
			t.Fatalf("add record %d: %v", seq, err)
		}
		if firstToken == "" {
			firstToken = token
		}
		lastToken = token
	}
	if ix.Len() != 8 {
		t.Fatalf("bounded index len = %d, want 8", ix.Len())
	}
	if _, err := ix.LookupLocator(firstToken, "computer-1"); err != ErrNotFound {
		t.Fatalf("evicted oldest locator lookup = %v, want ErrNotFound", err)
	}
	if _, err := ix.LookupLocator(lastToken, "computer-1"); err != nil {
		t.Fatalf("retained newest locator lookup: %v", err)
	}
	path := t.TempDir() + "/index.json"
	if err := ix.Save(path); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadBoundedIndex(path, secret, 5)
	if err != nil {
		t.Fatalf("LoadBoundedIndex: %v", err)
	}
	if loaded.Len() != 5 {
		t.Fatalf("loaded bounded len = %d, want 5", loaded.Len())
	}
	// A large saved index still loads bounded through the streaming decoder.
	large, err := NewIndex(secret)
	if err != nil {
		t.Fatal(err)
	}
	for seq := uint64(1); seq <= 40; seq++ {
		digest := uniqueDigest(seq)
		loc := boundedTestLocator(seq)
		loc.EventDigest = digest
		if _, err := large.AddRecord("computer-1", digest, loc); err != nil {
			t.Fatal(err)
		}
	}
	largePath := t.TempDir() + "/large.json"
	if err := large.Save(largePath); err != nil {
		t.Fatal(err)
	}
	bounded, err := LoadBoundedIndex(largePath, secret, 6)
	if err != nil {
		t.Fatalf("LoadBoundedIndex large: %v", err)
	}
	if bounded.Len() != 6 {
		t.Fatalf("large bounded len = %d, want 6", bounded.Len())
	}
	// Corrupt files are still refused, including content beyond the retained
	// bound? Corrupt JSON syntax is refused even when fewer entries are kept.
	badPath := t.TempDir() + "/bad.json"
	if err := os.WriteFile(badPath, []byte(`{"schema":"choir.host-history-index.v1","entries":{`), 0o640); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadBoundedIndex(badPath, secret, 6); err == nil {
		t.Fatal("LoadBoundedIndex accepted corrupt JSON")
	}
}
