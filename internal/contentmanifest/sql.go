package contentmanifest

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

// ReferenceSchema names the compact body reference written into derived
// object storage in place of a revision body that is reconstructed from shared
// blocks. The reference carries no host path, offset or segment number; it is
// bound to one owner, computer, object and exact body digest.
const ReferenceSchema = "choir.content-manifest-reference.v1"

// SQLSchema contains the guest-store tables for immutable blocks and their
// manifests. They are ordinary derived tables inside the one state.db; no
// separate content database or filesystem side store is used by the store
// integration. There is no delete statement here: a logical retirement is a
// ledger decision, never an unlink.
const SQLSchema = `
CREATE TABLE IF NOT EXISTS content_blocks (
	owner_id    TEXT NOT NULL,
	computer_id TEXT NOT NULL DEFAULT '',
	sha256      TEXT NOT NULL,
	length      INTEGER NOT NULL,
	body        BLOB NOT NULL,
	PRIMARY KEY (owner_id, computer_id, sha256)
);
CREATE TABLE IF NOT EXISTS content_manifests (
	owner_id      TEXT NOT NULL,
	computer_id   TEXT NOT NULL DEFAULT '',
	manifest_key  TEXT NOT NULL,
	schema        TEXT NOT NULL,
	digest        TEXT NOT NULL,
	total_bytes   INTEGER NOT NULL,
	body_sha256   TEXT NOT NULL,
	manifest_json TEXT NOT NULL,
	PRIMARY KEY (owner_id, computer_id, manifest_key, digest)
);
`

// SQLRunner is the write surface of a SQLite transaction or handle.
type SQLRunner interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// SQLReader is the read surface needed to reconstruct a manifest.
type SQLReader interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// EnsureSQLSchema creates the guest content-sharing tables if absent. It is
// idempotent and does not alter canonical object rows.
func EnsureSQLSchema(ctx context.Context, db SQLRunner) error {
	if db == nil {
		return errors.New("content manifest: nil sql handle")
	}
	for _, stmt := range strings.Split(SQLSchema, ";\n") {
		stmt = strings.TrimSpace(stmt)
		if stmt == "" {
			continue
		}
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("content manifest: ensure sql schema: %w", err)
		}
	}
	return nil
}

// Reference is the compact immutable pointer stored in derived storage.
type Reference struct {
	Schema         string `json:"schema"`
	OwnerID        string `json:"owner_id"`
	ComputerID     string `json:"computer_id"`
	ManifestKey    string `json:"manifest_key"`
	ManifestDigest string `json:"manifest_digest"`
	BodySHA256     string `json:"body_sha256"`
	TotalBytes     int64  `json:"total_bytes"`
}

// Validate checks every binding field of a reference.
func (r Reference) Validate() error {
	if r.Schema != ReferenceSchema {
		return fmt.Errorf("content manifest: unsupported reference schema %q", r.Schema)
	}
	if strings.TrimSpace(r.OwnerID) == "" || strings.TrimSpace(r.OwnerID) != r.OwnerID {
		return errors.New("content manifest: reference owner is required")
	}
	if strings.TrimSpace(r.ComputerID) != r.ComputerID {
		return errors.New("content manifest: reference computer is malformed")
	}
	if strings.TrimSpace(r.ManifestKey) == "" || strings.ContainsRune(r.ManifestKey, '\x00') {
		return errors.New("content manifest: reference manifest key is required")
	}
	if !validDigest(r.ManifestDigest) {
		return errors.New("content manifest: reference manifest digest invalid")
	}
	if !validDigest(r.BodySHA256) {
		return errors.New("content manifest: reference body digest invalid")
	}
	if r.TotalBytes < 0 {
		return errors.New("content manifest: reference total bytes negative")
	}
	return nil
}

// Encode returns the canonical compact reference JSON.
func (r Reference) Encode() ([]byte, error) {
	if err := r.Validate(); err != nil {
		return nil, err
	}
	return json.Marshal(r)
}

// IsReference reports whether raw has the exact canonical reference prefix
// emitted by Encode. A normal revision body has no schema field, so this is a
// cheap discriminator that does not parse large inline bodies.
func IsReference(raw []byte) bool {
	return bytes.HasPrefix(raw, []byte(`{"schema":"`+ReferenceSchema+`"`))
}

// DecodeReference parses a stored body reference. found is false when raw is
// not a reference (an inline canonical body). A reference with a matching
// schema prefix but invalid fields is ErrCorrupt, never silently inline.
func DecodeReference(raw []byte) (ref Reference, found bool, err error) {
	if !IsReference(raw) {
		return Reference{}, false, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&ref); err != nil {
		return Reference{}, true, fmt.Errorf("%w: decode reference: %v", ErrCorrupt, err)
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return Reference{}, true, fmt.Errorf("%w: trailing bytes after reference", ErrCorrupt)
	}
	if err := ref.Validate(); err != nil {
		return Reference{}, true, fmt.Errorf("%w: %v", ErrCorrupt, err)
	}
	return ref, true, nil
}

// SQLPutBlock writes one immutable block once inside the caller's transaction.
// It returns shared=true when an identical verified block already existed in
// the same owner and computer scope. Identical digests in different owners or
// computers are separate rows; no cross-owner lookup exists.
func SQLPutBlock(ctx context.Context, tx SQLRunner, ownerID, computerID string, body []byte) (Block, bool, error) {
	if tx == nil {
		return Block{}, false, errors.New("content manifest: nil sql transaction")
	}
	if strings.TrimSpace(ownerID) == "" || strings.TrimSpace(ownerID) != ownerID {
		return Block{}, false, errors.New("content manifest: block owner is required")
	}
	if strings.TrimSpace(computerID) != computerID {
		return Block{}, false, errors.New("content manifest: block computer is malformed")
	}
	if len(body) > 64<<20 {
		return Block{}, false, fmt.Errorf("content manifest: block exceeds 64 MiB")
	}
	digest := shaHex(body)
	var existingLen int
	var existingBody []byte
	err := tx.QueryRowContext(ctx,
		`SELECT length, body FROM content_blocks WHERE owner_id = ? AND computer_id = ? AND sha256 = ?`,
		ownerID, computerID, digest).Scan(&existingLen, &existingBody)
	switch {
	case err == nil:
		if existingLen != len(body) || shaHex(existingBody) != digest {
			return Block{}, false, fmt.Errorf("%w: existing block %s differs", ErrConflict, digest)
		}
		return Block{SHA256: digest, Length: len(body)}, true, nil
	case !errors.Is(err, sql.ErrNoRows):
		return Block{}, false, fmt.Errorf("content manifest: read block %s: %w", digest, err)
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO content_blocks (owner_id, computer_id, sha256, length, body) VALUES (?, ?, ?, ?, ?)`,
		ownerID, computerID, digest, len(body), body); err != nil {
		return Block{}, false, fmt.Errorf("content manifest: insert block %s: %w", digest, err)
	}
	return Block{SHA256: digest, Length: len(body)}, false, nil
}

// PutStats reports what one SQLPutManifest wrote or reused.
type PutStats struct {
	BlocksWritten   int  `json:"blocks_written"`
	BlocksShared    int  `json:"blocks_shared"`
	ManifestWritten bool `json:"manifest_written"`
}

// SQLPutManifest writes every block once and records the ordered manifest in
// the caller's transaction. bodySHA256 is the digest of the complete original
// body the manifest reconstructs; it is part of the manifest row identity.
func SQLPutManifest(ctx context.Context, tx SQLRunner, ownerID, computerID, manifestKey, bodySHA256 string, blocks [][]byte) (Manifest, error) {
	m, _, err := SQLPutManifestStats(ctx, tx, ownerID, computerID, manifestKey, bodySHA256, blocks)
	return m, err
}

// SQLPutManifestStats is SQLPutManifest with write-once counters.
func SQLPutManifestStats(ctx context.Context, tx SQLRunner, ownerID, computerID, manifestKey, bodySHA256 string, blocks [][]byte) (Manifest, PutStats, error) {
	var stats PutStats
	if tx == nil {
		return Manifest{}, stats, errors.New("content manifest: nil sql transaction")
	}
	if strings.TrimSpace(ownerID) == "" || strings.TrimSpace(ownerID) != ownerID {
		return Manifest{}, stats, errors.New("content manifest: manifest owner is required")
	}
	if strings.TrimSpace(computerID) != computerID {
		return Manifest{}, stats, errors.New("content manifest: manifest computer is malformed")
	}
	if strings.TrimSpace(manifestKey) == "" || strings.ContainsRune(manifestKey, '\x00') {
		return Manifest{}, stats, errors.New("content manifest: manifest key is required")
	}
	if !validDigest(bodySHA256) {
		return Manifest{}, stats, errors.New("content manifest: manifest body digest invalid")
	}
	m := Manifest{Schema: ManifestSchema, Blocks: make([]Block, 0, len(blocks))}
	var total int64
	for i, body := range blocks {
		if len(body) > 64<<20 {
			return Manifest{}, stats, fmt.Errorf("content manifest: block %d exceeds 64 MiB", i)
		}
		b, shared, err := SQLPutBlock(ctx, tx, ownerID, computerID, body)
		if err != nil {
			return Manifest{}, stats, err
		}
		if shared {
			stats.BlocksShared++
		} else {
			stats.BlocksWritten++
		}
		m.Blocks = append(m.Blocks, b)
		total += int64(len(body))
	}
	m.TotalBytes = total
	d, err := m.canonicalDigest()
	if err != nil {
		return Manifest{}, stats, err
	}
	m.Digest = d
	if err := m.Validate(); err != nil {
		return Manifest{}, stats, err
	}
	raw, err := json.Marshal(m)
	if err != nil {
		return Manifest{}, stats, err
	}
	var existing string
	err = tx.QueryRowContext(ctx,
		`SELECT manifest_json FROM content_manifests WHERE owner_id = ? AND computer_id = ? AND manifest_key = ? AND digest = ?`,
		ownerID, computerID, manifestKey, m.Digest).Scan(&existing)
	switch {
	case err == nil:
		if existing != string(raw) {
			return Manifest{}, stats, fmt.Errorf("%w: existing manifest %s differs", ErrConflict, manifestKey)
		}
		return m, stats, nil
	case !errors.Is(err, sql.ErrNoRows):
		return Manifest{}, stats, fmt.Errorf("content manifest: read manifest %s: %w", manifestKey, err)
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO content_manifests (owner_id, computer_id, manifest_key, schema, digest, total_bytes, body_sha256, manifest_json)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		ownerID, computerID, manifestKey, m.Schema, m.Digest, m.TotalBytes, bodySHA256, string(raw)); err != nil {
		return Manifest{}, stats, fmt.Errorf("content manifest: insert manifest %s: %w", manifestKey, err)
	}
	stats.ManifestWritten = true
	return m, stats, nil
}

// SQLReadManifest reads one exact manifest row scoped to owner and computer.
// A missing row is ErrUnavailable; malformed or mismatched stored data is
// ErrCorrupt.
func SQLReadManifest(ctx context.Context, q SQLReader, ownerID, computerID, manifestKey, digest string) (Manifest, error) {
	if q == nil {
		return Manifest{}, errors.New("content manifest: nil sql handle")
	}
	if strings.TrimSpace(ownerID) == "" || strings.TrimSpace(computerID) != computerID ||
		strings.TrimSpace(manifestKey) == "" || !validDigest(digest) {
		return Manifest{}, fmt.Errorf("%w: invalid manifest lookup scope", ErrCorrupt)
	}
	raw, schema, storedDigest, total, bodySHA, err := sqlReadManifestRow(ctx, q, ownerID, computerID, manifestKey, digest)
	if err != nil {
		return Manifest{}, err
	}
	var m Manifest
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		return Manifest{}, fmt.Errorf("%w: decode manifest %s: %v", ErrCorrupt, manifestKey, err)
	}
	if err := m.Validate(); err != nil {
		return Manifest{}, fmt.Errorf("%w: manifest %s: %v", ErrCorrupt, manifestKey, err)
	}
	if schema != ManifestSchema || storedDigest != m.Digest || digest != m.Digest ||
		total != m.TotalBytes || !validDigest(bodySHA) {
		return Manifest{}, fmt.Errorf("%w: manifest %s row disagrees with its body", ErrCorrupt, manifestKey)
	}
	return m, nil
}

func sqlReadManifestRow(ctx context.Context, q SQLReader, ownerID, computerID, manifestKey, digest string) (raw, schema, storedDigest string, total int64, bodySHA string, err error) {
	err = q.QueryRowContext(ctx,
		`SELECT schema, digest, total_bytes, body_sha256, manifest_json
		 FROM content_manifests WHERE owner_id = ? AND computer_id = ? AND manifest_key = ? AND digest = ?`,
		ownerID, computerID, manifestKey, digest).Scan(&schema, &storedDigest, &total, &bodySHA, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		err = fmt.Errorf("%w: manifest %s", ErrUnavailable, manifestKey)
		return
	}
	if err != nil {
		err = fmt.Errorf("content manifest: read manifest %s: %w", manifestKey, err)
	}
	return
}

// SQLReconstruct reconstructs the exact bytes of one manifest from the blocks
// named by it only, verifying every block against its digest and length and
// verifying the reconstructed body digest when supplied. Missing blocks are
// ErrUnavailable; altered blocks/manifests are ErrCorrupt.
func SQLReconstruct(ctx context.Context, q SQLReader, ownerID, computerID, manifestKey, digest, bodySHA256 string) (Manifest, []byte, error) {
	if q == nil {
		return Manifest{}, nil, errors.New("content manifest: nil sql handle")
	}
	if strings.TrimSpace(ownerID) == "" || strings.TrimSpace(computerID) != computerID ||
		strings.TrimSpace(manifestKey) == "" || !validDigest(digest) {
		return Manifest{}, nil, fmt.Errorf("%w: invalid manifest lookup scope", ErrCorrupt)
	}
	raw, schema, storedDigest, total, storedBodySHA, err := sqlReadManifestRow(ctx, q, ownerID, computerID, manifestKey, digest)
	if err != nil {
		return Manifest{}, nil, err
	}
	var m Manifest
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		return Manifest{}, nil, fmt.Errorf("%w: decode manifest %s: %v", ErrCorrupt, manifestKey, err)
	}
	if err := m.Validate(); err != nil {
		return Manifest{}, nil, fmt.Errorf("%w: manifest %s: %v", ErrCorrupt, manifestKey, err)
	}
	if schema != ManifestSchema || storedDigest != m.Digest || digest != m.Digest || total != m.TotalBytes ||
		!validDigest(storedBodySHA) || (bodySHA256 != "" && storedBodySHA != bodySHA256) {
		return Manifest{}, nil, fmt.Errorf("%w: manifest %s row disagrees with its body", ErrCorrupt, manifestKey)
	}
	blocks := make(map[string][]byte, len(m.Blocks))
	for _, b := range m.Blocks {
		if _, ok := blocks[b.SHA256]; ok {
			continue
		}
		var (
			length int
			raw    []byte
		)
		err := q.QueryRowContext(ctx,
			`SELECT length, body FROM content_blocks WHERE owner_id = ? AND computer_id = ? AND sha256 = ?`,
			ownerID, computerID, b.SHA256).Scan(&length, &raw)
		if errors.Is(err, sql.ErrNoRows) {
			return Manifest{}, nil, fmt.Errorf("%w: block %s", ErrUnavailable, b.SHA256)
		}
		if err != nil {
			return Manifest{}, nil, fmt.Errorf("content manifest: read block %s: %w", b.SHA256, err)
		}
		if length != b.Length || len(raw) != b.Length || shaHex(raw) != b.SHA256 {
			return Manifest{}, nil, fmt.Errorf("%w: block %s", ErrCorrupt, b.SHA256)
		}
		blocks[b.SHA256] = raw
	}
	out, err := m.Reconstruct(blocks)
	if err != nil {
		return Manifest{}, nil, err
	}
	if bodySHA256 != "" {
		if !validDigest(bodySHA256) {
			return Manifest{}, nil, fmt.Errorf("%w: expected body digest invalid", ErrCorrupt)
		}
		if int64(len(out)) != m.TotalBytes || shaHex(out) != bodySHA256 {
			return Manifest{}, nil, fmt.Errorf("%w: reconstructed body digest mismatch", ErrCorrupt)
		}
	}
	return m, out, nil
}

// SplitRevisionBody splits a canonical revision body JSON into exact ordered
// byte segments at top-level document content-block and source-entity array
// element boundaries. Concatenating every segment in order equals raw byte for
// byte. Unchanged content blocks and entities therefore become the same
// immutable blocks across revisions; small separators are shared too.
func SplitRevisionBody(raw []byte) [][]byte {
	if len(raw) == 0 {
		return nil
	}
	paths := map[string]bool{
		"body_doc\x00doc\x00content": true,
		"source_entities":            true,
	}
	spans, ok := findJSONArrayElementSpans(raw, paths)
	if !ok || len(spans) == 0 {
		return [][]byte{append([]byte(nil), raw...)}
	}
	boundaries := map[int]bool{0: true, len(raw): true}
	for _, s := range spans {
		if s.start >= 0 && s.end <= len(raw) && s.start < s.end {
			boundaries[s.start] = true
			boundaries[s.end] = true
		}
	}
	points := make([]int, 0, len(boundaries))
	for p := range boundaries {
		points = append(points, p)
	}
	sortInts(points)
	out := make([][]byte, 0, len(points)-1)
	for i := 1; i < len(points); i++ {
		a, b := points[i-1], points[i]
		if b <= a {
			continue
		}
		out = append(out, append([]byte(nil), raw[a:b]...))
	}
	if len(out) == 0 {
		return [][]byte{append([]byte(nil), raw...)}
	}
	return out
}

type byteSpan struct{ start, end int }

func findJSONArrayElementSpans(raw []byte, targets map[string]bool) ([]byteSpan, bool) {
	if !json.Valid(raw) {
		return nil, false
	}
	s := jsonSpanScanner{raw: raw}
	var spans []byteSpan
	if _, err := s.walkValue(0, nil, targets, &spans); err != nil {
		return nil, false
	}
	return spans, true
}

type jsonSpanScanner struct {
	raw []byte
}

func (s *jsonSpanScanner) skipWS(i int) int {
	for i < len(s.raw) {
		switch s.raw[i] {
		case ' ', '\t', '\r', '\n':
			i++
		default:
			return i
		}
	}
	return i
}

func (s *jsonSpanScanner) walkValue(i int, path []string, targets map[string]bool, spans *[]byteSpan) (int, error) {
	i = s.skipWS(i)
	if i >= len(s.raw) {
		return 0, errors.New("unexpected end of json")
	}
	switch s.raw[i] {
	case '{':
		return s.walkObject(i, path, targets, spans)
	case '[':
		i++
		i = s.skipWS(i)
		if i < len(s.raw) && s.raw[i] == ']' {
			return i + 1, nil
		}
		for {
			i = s.skipWS(i)
			end, err := s.walkValue(i, path, targets, spans)
			if err != nil {
				return 0, err
			}
			i = s.skipWS(end)
			if i >= len(s.raw) {
				return 0, errors.New("unterminated array")
			}
			if s.raw[i] == ',' {
				i++
				continue
			}
			if s.raw[i] == ']' {
				return i + 1, nil
			}
			return 0, errors.New("malformed array")
		}
	default:
		return s.skipPrimitive(i)
	}
}

func (s *jsonSpanScanner) walkObject(i int, path []string, targets map[string]bool, spans *[]byteSpan) (int, error) {
	i++
	i = s.skipWS(i)
	if i < len(s.raw) && s.raw[i] == '}' {
		return i + 1, nil
	}
	for {
		i = s.skipWS(i)
		if i >= len(s.raw) || s.raw[i] != '"' {
			return 0, errors.New("object key required")
		}
		keyEnd, err := s.skipString(i)
		if err != nil {
			return 0, err
		}
		var key string
		if err := json.Unmarshal(s.raw[i:keyEnd], &key); err != nil {
			return 0, err
		}
		i = s.skipWS(keyEnd)
		if i >= len(s.raw) || s.raw[i] != ':' {
			return 0, errors.New("colon required")
		}
		i = s.skipWS(i + 1)
		child := append(append([]string(nil), path...), key)
		id := strings.Join(child, "\x00")
		if targets[id] && i < len(s.raw) && s.raw[i] == '[' {
			end, err := s.collectArraySpans(i, spans)
			if err != nil {
				return 0, err
			}
			i = end
		} else {
			end, err := s.walkValue(i, child, targets, spans)
			if err != nil {
				return 0, err
			}
			i = end
		}
		i = s.skipWS(i)
		if i >= len(s.raw) {
			return 0, errors.New("unterminated object")
		}
		if s.raw[i] == ',' {
			i++
			continue
		}
		if s.raw[i] == '}' {
			return i + 1, nil
		}
		return 0, errors.New("malformed object")
	}
}

func (s *jsonSpanScanner) collectArraySpans(i int, spans *[]byteSpan) (int, error) {
	i = s.skipWS(i)
	if i >= len(s.raw) || s.raw[i] != '[' {
		return 0, errors.New("array required")
	}
	i++
	i = s.skipWS(i)
	if i < len(s.raw) && s.raw[i] == ']' {
		return i + 1, nil
	}
	for {
		i = s.skipWS(i)
		start := i
		end, err := s.walkValue(i, nil, nil, nil)
		if err != nil {
			return 0, err
		}
		*spans = append(*spans, byteSpan{start: start, end: end})
		i = s.skipWS(end)
		if i >= len(s.raw) {
			return 0, errors.New("unterminated array")
		}
		if s.raw[i] == ',' {
			i++
			continue
		}
		if s.raw[i] == ']' {
			return i + 1, nil
		}
		return 0, errors.New("malformed array")
	}
}

func (s *jsonSpanScanner) skipString(i int) (int, error) {
	if i >= len(s.raw) || s.raw[i] != '"' {
		return 0, errors.New("string required")
	}
	for i++; i < len(s.raw); i++ {
		switch s.raw[i] {
		case '\\':
			i++
		case '"':
			return i + 1, nil
		}
	}
	return 0, errors.New("unterminated string")
}

func (s *jsonSpanScanner) skipPrimitive(i int) (int, error) {
	if i >= len(s.raw) {
		return 0, errors.New("value required")
	}
	if s.raw[i] == '"' {
		return s.skipString(i)
	}
	start := i
	for i < len(s.raw) {
		switch s.raw[i] {
		case ',', ']', '}', ' ', '\t', '\r', '\n':
			if i == start {
				return 0, errors.New("empty primitive")
			}
			return i, nil
		default:
			i++
		}
	}
	return i, nil
}

func sortInts(a []int) {
	for i := 1; i < len(a); i++ {
		for j := i; j > 0 && a[j] < a[j-1]; j-- {
			a[j], a[j-1] = a[j-1], a[j]
		}
	}
}
