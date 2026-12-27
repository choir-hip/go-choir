// Package historyarchive is the host-side, disposable opaque index for guest
// history. The guest holds only an opaque handle; a host lookup takes that
// handle and a computer id, resolves a physical locator inside the host index,
// reads the sealed tape artifacts and verifies their signed pin receipts. The
// host index maps opaque handle -> locator only; it holds no logical identity,
// private key, guest path or private decryption authority. Re-segmentation and
// cold tiering change only locators and tape locations; they never change the
// opaque handle.
package historyarchive

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/yusefmosiah/go-choir/internal/historycatalog"
)

const (
	IndexSchemaName = "choir.host-history-index.v1"
	MinSecretBytes  = 32
)

var (
	ErrNotFound    = errors.New("history archive: opaque handle not found")
	ErrForbidden   = errors.New("history archive: handle not valid for this computer")
	ErrUnavailable = errors.New("history archive: tape record unavailable")
	ErrCorrupt     = errors.New("history archive: tape record or receipt corrupt")
	ErrConflict    = errors.New("history archive: conflicting seed for opaque handle")
)

var (
	shaRE  = regexp.MustCompile(`^[0-9a-f]{64}$`)
	kindRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/@-]{0,127}$`)
)

// Locator carries the canonical tape position and digests returned to the
// guest for verification. Host file paths and byte offsets stay on the host.
type Locator struct {
	ComputerID           string `json:"computer_id"`
	TapeSeq              uint64 `json:"tape_seq"`
	OpIndex              int    `json:"op_index"`
	EventID              string `json:"event_id"`
	EventKind            string `json:"event_kind"`
	EventDigest          string `json:"event_digest"`
	PayloadDigest        string `json:"payload_digest"`
	EventReceiptDigest   string `json:"event_receipt_digest"`
	PayloadReceiptDigest string `json:"payload_receipt_digest"`
	MediaType            string `json:"media_type"`
	PlaintextMediaType   string `json:"plaintext_media_type,omitempty"`
	PrivacyClass         string `json:"privacy_class"`
}

func (l Locator) Validate() error {
	if strings.TrimSpace(l.ComputerID) == "" || strings.TrimSpace(l.EventID) == "" || strings.TrimSpace(l.EventKind) == "" || strings.TrimSpace(l.MediaType) == "" || strings.TrimSpace(l.PrivacyClass) == "" {
		return errors.New("history archive: locator identity fields are required")
	}
	if l.TapeSeq == 0 || l.OpIndex < 0 {
		return errors.New("history archive: locator ordinal is invalid")
	}
	if l.PrivacyClass == "private" && strings.TrimSpace(l.PlaintextMediaType) == "" {
		return errors.New("history archive: private locator needs its plaintext media type")
	}
	for name, v := range map[string]string{
		"event_digest": l.EventDigest, "payload_digest": l.PayloadDigest,
		"event_receipt_digest": l.EventReceiptDigest, "payload_receipt_digest": l.PayloadReceiptDigest,
	} {
		if !shaRE.MatchString(v) {
			return fmt.Errorf("history archive: locator %s must be lowercase SHA-256", name)
		}
	}
	return nil
}

// Seed is one host-index build input. IdentityKey is used only to derive the
// opaque handle; it is not stored in the index. The locator is stored.
type Seed struct {
	ComputerID  string                   `json:"computer_id"`
	IdentityKey string                   `json:"identity_key"`
	Ordinal     historycatalog.OpOrdinal `json:"ordinal"`
	Locator     Locator                  `json:"locator"`
}

func (s Seed) Validate() error {
	if strings.TrimSpace(s.ComputerID) == "" || strings.TrimSpace(s.IdentityKey) == "" {
		return errors.New("history archive: seed computer and identity key are required")
	}
	if err := s.Ordinal.Validate(); err != nil {
		return err
	}
	if err := s.Locator.Validate(); err != nil {
		return err
	}
	if s.Locator.ComputerID != s.ComputerID {
		return errors.New("history archive: seed locator computer does not match")
	}
	if s.Locator.TapeSeq != s.Ordinal.TapeSeq || s.Locator.OpIndex != s.Ordinal.OpIndex {
		return errors.New("history archive: seed locator ordinal does not match")
	}
	return nil
}

// DeriveOpaqueHandle returns the stable opaque handle for one logical
// identity and ordinal under the host index secret. It is base64url of
// HMAC-SHA256 and carries no readable path, segment number or offset.
func DeriveOpaqueHandle(secret []byte, computerID, identityKey string, ordinal historycatalog.OpOrdinal) (string, error) {
	if len(secret) < MinSecretBytes {
		return "", fmt.Errorf("history archive: index secret must be at least %d bytes", MinSecretBytes)
	}
	if strings.TrimSpace(computerID) == "" || strings.TrimSpace(identityKey) == "" {
		return "", errors.New("history archive: computer and identity key are required")
	}
	if err := ordinal.Validate(); err != nil {
		return "", err
	}
	mac := hmac.New(sha256.New, secret)
	fmt.Fprintf(mac, "choir.history.opaque.v1\x00%s\x00%s\x00%d:%d", computerID, identityKey, ordinal.TapeSeq, ordinal.OpIndex)
	token := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	if !historycatalog.ValidOpaqueHandle(token) {
		return "", errors.New("history archive: derived handle failed opaque validation")
	}
	return token, nil
}

// RecordHandle returns the stable, path-free, segment-free opaque token for
// one canonical tape event (shared by all of its op ordinals). It is derived
// from the event's content digest only: the guest already holds that digest on
// its signed receipt, and the host needs no logical identity to resolve it.
// Re-segmentation, sealing and cold tiering never change it, and a lost host
// index resolves the same token deterministically.
func RecordHandle(eventDigest string) (string, error) {
	if !shaRE.MatchString(eventDigest) {
		return "", errors.New("history archive: record handle needs a lowercase SHA-256 event digest")
	}
	raw, err := hex.DecodeString(eventDigest)
	if err != nil || len(raw) != 32 {
		return "", errors.New("history archive: record handle digest is invalid")
	}
	body := append([]byte{1}, raw...)
	token := base64.RawURLEncoding.EncodeToString(body)
	if !historycatalog.ValidOpaqueHandle(token) {
		return "", errors.New("history archive: derived record handle failed opaque validation")
	}
	return token, nil
}

// RecordDigestFromHandle reverses RecordHandle's versioned token so a host
// with a lost disposable index can rebuild the locator from the event digest
// and the canonical append receipt. A token not in this format is not one of
// these handles.
func RecordDigestFromHandle(token string) (string, bool) {
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(raw) != 33 || raw[0] != 1 {
		return "", false
	}
	return hex.EncodeToString(raw[1:]), true
}

type indexFile struct {
	Schema  string             `json:"schema"`
	Entries map[string]Locator `json:"entries"`
}

// Index is the host-side opaque handle -> locator map. It holds no logical
// identity after AddSeed and no private authority. A bounded index keeps a
// fixed maximum number of locators in insertion order; the host uses it so a
// long stream of history lookups cannot retain every locator unboundedly.
type Index struct {
	mu     sync.RWMutex
	secret []byte
	m      map[string]Locator
	order  []string
	max    int
}

func NewIndex(secret []byte) (*Index, error) {
	return NewBoundedIndex(secret, 0)
}

// NewBoundedIndex creates an index that retains at most max locators (0 means
// unbounded, used by deterministic rebuild tests). When full, the oldest
// inserted locator is evicted; a later lookup resolves it again from the
// canonical append receipt and tape.
func NewBoundedIndex(secret []byte, max int) (*Index, error) {
	if len(secret) < MinSecretBytes {
		return nil, fmt.Errorf("history archive: index secret must be at least %d bytes", MinSecretBytes)
	}
	if max < 0 {
		max = 0
	}
	return &Index{secret: append([]byte(nil), secret...), m: map[string]Locator{}, max: max}, nil
}

// SetMaxEntries bounds an index after load, evicting oldest retained
// locators beyond max.
func (ix *Index) SetMaxEntries(max int) {
	if ix == nil {
		return
	}
	if max < 0 {
		max = 0
	}
	ix.mu.Lock()
	defer ix.mu.Unlock()
	ix.max = max
	ix.evictLocked()
}

func (ix *Index) evictLocked() {
	if ix.max <= 0 || len(ix.m) <= ix.max {
		return
	}
	for len(ix.m) > ix.max && len(ix.order) > 0 {
		oldest := ix.order[0]
		ix.order = ix.order[1:]
		delete(ix.m, oldest)
	}
	// Keep order in sync with the map if a loaded/test index bypassed
	// putLocked.
	if len(ix.m) > ix.max {
		for token := range ix.m {
			if len(ix.m) <= ix.max {
				break
			}
			delete(ix.m, token)
		}
		ix.order = ix.order[:0]
		for token := range ix.m {
			ix.order = append(ix.order, token)
		}
	}
}

func (ix *Index) putLocked(token string, loc Locator) error {
	if existing, ok := ix.m[token]; ok {
		if existing != loc {
			return fmt.Errorf("%w: %s", ErrConflict, token[:8])
		}
		return nil
	}
	ix.m[token] = loc
	ix.order = append(ix.order, token)
	ix.evictLocked()
	return nil
}

// AddSeed derives the opaque handle from seed identity+ordinal and stores the
// locator under it. The identity key is discarded; only the handle remains.
func (ix *Index) AddSeed(seed Seed) (string, error) {
	if ix == nil {
		return "", errors.New("history archive: nil index")
	}
	if err := seed.Validate(); err != nil {
		return "", err
	}
	token, err := DeriveOpaqueHandle(ix.secret, seed.ComputerID, seed.IdentityKey, seed.Ordinal)
	if err != nil {
		return "", err
	}
	ix.mu.Lock()
	defer ix.mu.Unlock()
	if err := ix.putLocked(token, seed.Locator); err != nil {
		return "", err
	}
	return token, nil
}

// AddLocator stores one host locator under an already-derived opaque token.
// It is used by the production host lookup, whose token is derived from the
// event digest by RecordHandle; conflict and opaque-token checks are identical
// to AddSeed. The index still stores no logical identity.
func (ix *Index) AddLocator(computerID, token string, loc Locator) error {
	if ix == nil {
		return errors.New("history archive: nil index")
	}
	if strings.TrimSpace(computerID) == "" || !historycatalog.ValidOpaqueHandle(token) {
		return errors.New("history archive: computer and opaque handle are required")
	}
	if err := loc.Validate(); err != nil {
		return err
	}
	if loc.ComputerID != computerID {
		return ErrForbidden
	}
	ix.mu.Lock()
	defer ix.mu.Unlock()
	return ix.putLocked(token, loc)
}

// AddRecord derives the production record handle for eventDigest and stores
// the event-level locator under it.
func (ix *Index) AddRecord(computerID, eventDigest string, loc Locator) (string, error) {
	token, err := RecordHandle(eventDigest)
	if err != nil {
		return "", err
	}
	if loc.ComputerID != computerID || loc.EventDigest != eventDigest {
		return "", errors.New("history archive: record locator does not match its handle")
	}
	if err := ix.AddLocator(computerID, token, loc); err != nil {
		return "", err
	}
	return token, nil
}

// LookupLocator resolves a token for one computer. A token for another
// computer is forbidden; an unknown token is opaque not-found.
func (ix *Index) LookupLocator(token, computerID string) (Locator, error) {
	if ix == nil {
		return Locator{}, ErrUnavailable
	}
	if !historycatalog.ValidOpaqueHandle(token) {
		return Locator{}, ErrNotFound
	}
	ix.mu.RLock()
	loc, ok := ix.m[token]
	ix.mu.RUnlock()
	if !ok {
		return Locator{}, ErrNotFound
	}
	if loc.ComputerID != computerID {
		return Locator{}, ErrForbidden
	}
	return loc, nil
}

func (ix *Index) Len() int {
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	return len(ix.m)
}

// Save writes the index atomically. It writes only opaque handles and
// host locators; nothing in the file is guest private content.
func (ix *Index) Save(path string) error {
	if ix == nil {
		return errors.New("history archive: nil index")
	}
	path = strings.TrimSpace(path)
	if path == "" {
		return errors.New("history archive: index path is required")
	}
	ix.mu.RLock()
	entries := make(map[string]Locator, len(ix.m))
	for k, v := range ix.m {
		entries[k] = v
	}
	ix.mu.RUnlock()
	raw, err := json.MarshalIndent(indexFile{Schema: IndexSchemaName, Entries: entries}, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".history-index-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	ok := false
	defer func() {
		if !ok {
			_ = os.Remove(name)
		}
	}()
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(name, 0o640); err != nil {
		return err
	}
	if err := os.Rename(name, path); err != nil {
		return err
	}
	ok = true
	return nil
}

// LoadIndex reads a host index saved by Save. An unreadable or wrong-schema
// index is an error, never an empty index.
func LoadIndex(path string, secret []byte) (*Index, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var file indexFile
	if err := dec.Decode(&file); err != nil {
		return nil, fmt.Errorf("history archive: decode index: %w", err)
	}
	if file.Schema != IndexSchemaName {
		return nil, fmt.Errorf("history archive: unsupported index schema %q", file.Schema)
	}
	ix, err := NewIndex(secret)
	if err != nil {
		return nil, err
	}
	tokens := make([]string, 0, len(file.Entries))
	for token := range file.Entries {
		tokens = append(tokens, token)
	}
	sort.Strings(tokens)
	for _, token := range tokens {
		loc := file.Entries[token]
		if !historycatalog.ValidOpaqueHandle(token) {
			return nil, fmt.Errorf("history archive: index has invalid handle")
		}
		if err := loc.Validate(); err != nil {
			return nil, err
		}
		if err := ix.putLocked(token, loc); err != nil {
			return nil, err
		}
	}
	return ix, nil
}

// LoadBoundedIndex is LoadIndex with a hard retained-entry bound. It streams
// the file entry by entry, validates every handle and locator (so corruption
// is still refused), and retains at most max locators instead of loading an
// arbitrarily large old file into memory. The file's entries are visited in
// their stored order.
func LoadBoundedIndex(path string, secret []byte, max int) (*Index, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	ix, err := NewBoundedIndex(secret, max)
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	tok, err := dec.Token()
	if err != nil {
		return nil, fmt.Errorf("history archive: decode index: %w", err)
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '{' {
		return nil, fmt.Errorf("history archive: index is not a JSON object")
	}
	seenSchema, seenEntries := false, false
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return nil, fmt.Errorf("history archive: decode index key: %w", err)
		}
		key, ok := keyTok.(string)
		if !ok {
			return nil, fmt.Errorf("history archive: index key is not a string")
		}
		switch key {
		case "schema":
			var schema string
			if err := dec.Decode(&schema); err != nil {
				return nil, fmt.Errorf("history archive: decode index schema: %w", err)
			}
			if schema != IndexSchemaName {
				return nil, fmt.Errorf("history archive: unsupported index schema %q", schema)
			}
			seenSchema = true
		case "entries":
			if seenEntries {
				return nil, fmt.Errorf("history archive: duplicate entries field")
			}
			seenEntries = true
			entriesTok, err := dec.Token()
			if err != nil {
				return nil, fmt.Errorf("history archive: decode index entries: %w", err)
			}
			if delim, ok := entriesTok.(json.Delim); !ok || delim != '{' {
				return nil, fmt.Errorf("history archive: index entries is not an object")
			}
			for dec.More() {
				handleTok, err := dec.Token()
				if err != nil {
					return nil, fmt.Errorf("history archive: decode index handle: %w", err)
				}
				handle, ok := handleTok.(string)
				if !ok || !historycatalog.ValidOpaqueHandle(handle) {
					return nil, fmt.Errorf("history archive: index has invalid handle")
				}
				var loc Locator
				if err := dec.Decode(&loc); err != nil {
					return nil, fmt.Errorf("history archive: decode index locator: %w", err)
				}
				if err := loc.Validate(); err != nil {
					return nil, err
				}
				if max <= 0 || len(ix.m) < max {
					if err := ix.putLocked(handle, loc); err != nil {
						return nil, err
					}
				}
			}
			endTok, err := dec.Token()
			if err != nil {
				return nil, fmt.Errorf("history archive: decode index entries end: %w", err)
			}
			if delim, ok := endTok.(json.Delim); !ok || delim != '}' {
				return nil, fmt.Errorf("history archive: index entries object is not closed")
			}
		default:
			return nil, fmt.Errorf("history archive: unknown index field %q", key)
		}
	}
	endTok, err := dec.Token()
	if err != nil {
		return nil, fmt.Errorf("history archive: decode index end: %w", err)
	}
	if delim, ok := endTok.(json.Delim); !ok || delim != '}' {
		return nil, fmt.Errorf("history archive: index object is not closed")
	}
	if !seenSchema || !seenEntries {
		return nil, fmt.Errorf("history archive: index is missing schema or entries")
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, fmt.Errorf("history archive: trailing index content")
	}
	return ix, nil
}

// Rebuild builds a fresh index from seeds. It is used when the host index is
// lost; it is deterministic and produces the same opaque handles. It refuses
// an invalid seed and never merges into an existing index.
func RebuildIndex(secret []byte, seeds []Seed) (*Index, error) {
	ix, err := NewIndex(secret)
	if err != nil {
		return nil, err
	}
	for _, seed := range seeds {
		if _, err := ix.AddSeed(seed); err != nil {
			return nil, err
		}
	}
	return ix, nil
}

func digestBytes(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}
