// Package contentmanifest stores immutable content blocks once by SHA-256 and
// describes each revision or document as an ordered manifest of block
// digests. Two revisions that share blocks store each shared block once; a
// manifest is small and immutable. This is guest-side content sharing, not a
// host authority and not a deletion mechanism.
package contentmanifest

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	ManifestSchema = "choir.content-manifest.v1"
)

var (
	ErrCorrupt     = errors.New("content manifest: block digest or bytes corrupt")
	ErrUnavailable = errors.New("content manifest: block unavailable")
	ErrConflict    = errors.New("content manifest: conflicting bytes for digest")
)

// Block is one immutable content block reference. Length is in bytes.
type Block struct {
	SHA256 string `json:"sha256"`
	Length int    `json:"length"`
}

// Manifest is an ordered list of content blocks plus a digest over the
// canonical manifest body. It carries no host path, offset or secret.
type Manifest struct {
	Schema     string  `json:"schema"`
	Blocks     []Block `json:"blocks"`
	TotalBytes int64   `json:"total_bytes"`
	Digest     string  `json:"digest"`
}

func (m Manifest) Validate() error {
	if m.Schema != ManifestSchema {
		return fmt.Errorf("content manifest: unsupported schema %q", m.Schema)
	}
	var total int64
	for i, b := range m.Blocks {
		if !validDigest(b.SHA256) {
			return fmt.Errorf("content manifest: block %d digest invalid", i)
		}
		if b.Length < 0 {
			return fmt.Errorf("content manifest: block %d length negative", i)
		}
		total += int64(b.Length)
	}
	if total != m.TotalBytes {
		return fmt.Errorf("content manifest: total bytes %d != block sum %d", m.TotalBytes, total)
	}
	d, err := m.canonicalDigest()
	if err != nil {
		return err
	}
	if d != m.Digest {
		return fmt.Errorf("content manifest: manifest digest mismatch")
	}
	return nil
}

func (m Manifest) canonicalDigest() (string, error) {
	copy := m
	copy.Digest = ""
	raw, err := json.Marshal(copy)
	if err != nil {
		return "", err
	}
	return shaHex(raw), nil
}

// Dependencies returns the sorted unique block digests this manifest retains.
func (m Manifest) Dependencies() []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(m.Blocks))
	for _, b := range m.Blocks {
		if !seen[b.SHA256] {
			seen[b.SHA256] = true
			out = append(out, b.SHA256)
		}
	}
	sortStrings(out)
	return out
}

// Reconstruct concatenates the blocks from a map of digest -> bytes after
// verifying every digest and length. A missing block is ErrUnavailable and a
// wrong digest/length is ErrCorrupt.
func (m Manifest) Reconstruct(blocks map[string][]byte) ([]byte, error) {
	if err := m.Validate(); err != nil {
		return nil, err
	}
	var out []byte
	for i, b := range m.Blocks {
		raw, ok := blocks[b.SHA256]
		if !ok {
			return nil, fmt.Errorf("%w: block %d %s", ErrUnavailable, i, b.SHA256)
		}
		if len(raw) != b.Length || shaHex(raw) != b.SHA256 {
			return nil, fmt.Errorf("%w: block %d %s", ErrCorrupt, i, b.SHA256)
		}
		out = append(out, raw...)
	}
	return out, nil
}

// Store is a local content-addressed block store. It writes immutable blocks
// once under blocks/<first2>/<sha256>, reads and verifies them, and exposes
// counters of writes versus shared hits. It has no delete method.
type Store struct {
	dir       string
	written   int
	dedupHit  int
	readBlock int
}

func Open(dir string) (*Store, error) {
	if strings.TrimSpace(dir) == "" {
		return nil, errors.New("content manifest: store directory is required")
	}
	if err := os.MkdirAll(filepath.Join(dir, "blocks"), 0o750); err != nil {
		return nil, err
	}
	return &Store{dir: dir}, nil
}

func (s *Store) blockPath(digest string) string {
	return filepath.Join(s.dir, "blocks", digest[:2], digest)
}

func (s *Store) PutBlock(body []byte) (Block, error) {
	if s == nil {
		return Block{}, errors.New("content manifest: nil store")
	}
	digest := shaHex(body)
	path := s.blockPath(digest)
	if existing, err := os.ReadFile(path); err == nil {
		if shaHex(existing) != digest {
			return Block{}, fmt.Errorf("%w: existing block %s differs", ErrConflict, digest)
		}
		s.dedupHit++
		return Block{SHA256: digest, Length: len(body)}, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return Block{}, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return Block{}, err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".block-*.tmp")
	if err != nil {
		return Block{}, err
	}
	tmpName := tmp.Name()
	ok := false
	defer func() {
		if !ok {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(body); err != nil {
		_ = tmp.Close()
		return Block{}, err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return Block{}, err
	}
	if err := tmp.Close(); err != nil {
		return Block{}, err
	}
	if err := os.Chmod(tmpName, 0o640); err != nil {
		return Block{}, err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return Block{}, err
	}
	ok = true
	s.written++
	return Block{SHA256: digest, Length: len(body)}, nil
}

// PutManifest stores each block once and returns the immutable manifest.
func (s *Store) PutManifest(blocks [][]byte) (Manifest, error) {
	m := Manifest{Schema: ManifestSchema, Blocks: make([]Block, 0, len(blocks))}
	var total int64
	for i, body := range blocks {
		if len(body) > 64<<20 {
			return Manifest{}, fmt.Errorf("content manifest: block %d exceeds 64 MiB", i)
		}
		b, err := s.PutBlock(body)
		if err != nil {
			return Manifest{}, err
		}
		m.Blocks = append(m.Blocks, b)
		total += int64(len(body))
	}
	m.TotalBytes = total
	d, err := m.canonicalDigest()
	if err != nil {
		return Manifest{}, err
	}
	m.Digest = d
	return m, nil
}

// Read reconstructs the content of a manifest from the block store, verifying
// every block. It has no wildcard or unbounded scan: only the blocks named by
// the manifest are read.
func (s *Store) Read(m Manifest) ([]byte, error) {
	if s == nil {
		return nil, errors.New("content manifest: nil store")
	}
	if err := m.Validate(); err != nil {
		return nil, err
	}
	blocks := make(map[string][]byte, len(m.Blocks))
	for _, b := range m.Blocks {
		if _, ok := blocks[b.SHA256]; ok {
			continue
		}
		raw, err := os.ReadFile(s.blockPath(b.SHA256))
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil, fmt.Errorf("%w: block %s", ErrUnavailable, b.SHA256)
			}
			return nil, err
		}
		if len(raw) != b.Length || shaHex(raw) != b.SHA256 {
			return nil, fmt.Errorf("%w: block %s", ErrCorrupt, b.SHA256)
		}
		s.readBlock++
		blocks[b.SHA256] = raw
	}
	return m.Reconstruct(blocks)
}

// Verify checks that every named block exists and verifies.
func (s *Store) Verify(m Manifest) error {
	_, err := s.Read(m)
	return err
}

// Stats reports block writes, shared-block hits and physical block reads.
type Stats struct {
	BlocksWritten int `json:"blocks_written"`
	DedupHits     int `json:"dedup_hits"`
	BlocksRead    int `json:"blocks_read"`
}

func (s *Store) Stats() Stats {
	if s == nil {
		return Stats{}
	}
	return Stats{BlocksWritten: s.written, DedupHits: s.dedupHit, BlocksRead: s.readBlock}
}

func shaHex(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func validDigest(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

func sortStrings(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}
