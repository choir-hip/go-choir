// Package coldpack archives logical guest objects, independent of SQLite's
// physical body codec. A v1 stream starts with a JSON provenance line, then
// repeats a JSON header line, exactly body_bytes raw JSON bytes and LF.
// Metadata is a string to preserve even insignificant JSON whitespace.
package coldpack

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"time"
	"unicode/utf8"

	"github.com/klauspost/compress/zstd"
	og "github.com/yusefmosiah/go-choir/internal/objectgraph"
)

const (
	schema        = "choir.guest_cold_pack.v1"
	maxLogical    = 96 << 20 // room for a 64 MiB objectgraph body and headers
	maxCompressed = 100 << 20
	maxRecords    = 100000
)

type Manifest struct {
	SchemaVersion      string        `json:"schema_version"`
	ComputerID         string        `json:"computer_id"`
	OwnerID            string        `json:"owner_id"`
	ObjectKind         og.ObjectKind `json:"object_kind"`
	PackID             string        `json:"pack_id"`
	UncompressedSHA256 string        `json:"uncompressed_sha256"`
	ObjectCount        int           `json:"object_count"`
	LogicalBytes       int           `json:"logical_bytes"`
	CompressedBytes    int           `json:"compressed_bytes"`
	MinUpdatedAt       time.Time     `json:"min_updated_at"`
	MaxUpdatedAt       time.Time     `json:"max_updated_at"`
	CanonicalIDsSHA256 string        `json:"canonical_ids_sha256"`
	SourceStoreHead    string        `json:"source_store_head,omitempty"`
}

var computerRE = regexp.MustCompile(`^[a-zA-Z0-9_-][a-zA-Z0-9_.-]*$`)
var packRE = regexp.MustCompile(`^[0-9a-f]{64}$`)

func ValidateScope(computer, kind string) error {
	if !computerRE.MatchString(computer) {
		return errors.New("invalid computer")
	}
	switch kind {
	case "choir.source_ref", "choir.source_entity", "choir.wm_backing", "choir.wm_citation", "choir.web_capture":
		return nil
	}
	return errors.New("kind ineligible for guest packs")
}

func digest(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }

type provenance struct {
	Schema string `json:"schema_version"`
	Head   string `json:"source_store_head,omitempty"`
}

// Suppress Object.UnmarshalJSON and store the body outside the header.
type fields og.Object
type header struct {
	fields
	Metadata string `json:"metadata"`
	Body     int    `json:"body_bytes"`
}

func frameHeader(o og.Object) ([]byte, error) {
	o.CreatedAt = o.CreatedAt.UTC()
	o.UpdatedAt = o.UpdatedAt.UTC()
	n := len(o.Body)
	meta := string(o.Metadata)
	o.Metadata = nil
	o.Body = nil
	return json.Marshal(header{fields(o), meta, n})
}

func summarize(objects []og.Object, head string) (Manifest, error) {
	if len(objects) == 0 || len(objects) > maxRecords || !utf8.ValidString(head) {
		return Manifest{}, errors.New("invalid pack size or provenance")
	}
	first := objects[0]
	m := Manifest{SchemaVersion: schema, OwnerID: first.OwnerID, ComputerID: first.ComputerID, ObjectKind: first.ObjectKind, ObjectCount: len(objects), MinUpdatedAt: first.UpdatedAt.UTC(), MaxUpdatedAt: first.UpdatedAt.UTC(), SourceStoreHead: head}
	if err := ValidateScope(m.ComputerID, string(m.ObjectKind)); err != nil {
		return Manifest{}, err
	}
	ids := sha256.New()
	prev := ""
	for i, o := range objects {
		k, owner, suffix, err := og.ParseCanonicalID(o.CanonicalID)
		id, buildErr := og.BuildCanonicalID(k, owner, suffix)
		_, metaErr := og.NormalizeMetadata(o.Metadata)
		if err != nil || buildErr != nil || id != o.CanonicalID || id <= prev ||
			owner != o.OwnerID || k != o.ObjectKind || o.OwnerID != m.OwnerID ||
			o.ComputerID != m.ComputerID || o.ObjectKind != m.ObjectKind ||
			!utf8.ValidString(id+owner+o.VersionID+o.SupersededBy) || !utf8.Valid(o.Metadata) || metaErr != nil ||
			!json.Valid(o.Body) || !utf8.Valid(o.Body) || og.ContentHash(k, o.Body, o.Metadata) != o.ContentHash {
			return Manifest{}, fmt.Errorf("guest pack record %d: invalid identity, order, scope or content", i)
		}
		// One JSON string per sorted ID with LF, unambiguous even for embedded LF.
		encoded, _ := json.Marshal(id)
		ids.Write(encoded)
		ids.Write([]byte{'\n'})
		prev = id
		if o.UpdatedAt.Before(m.MinUpdatedAt) {
			m.MinUpdatedAt = o.UpdatedAt.UTC()
		}
		if o.UpdatedAt.After(m.MaxUpdatedAt) {
			m.MaxUpdatedAt = o.UpdatedAt.UTC()
		}
	}
	m.CanonicalIDsSHA256 = hex.EncodeToString(ids.Sum(nil))
	return m, nil
}

// BuildPack requires strictly increasing canonical IDs in a single scope.
func BuildPack(objects []og.Object, head string) ([]byte, Manifest, error) {
	m, err := summarize(objects, head)
	if err != nil {
		return nil, Manifest{}, err
	}
	var raw bytes.Buffer
	if err := json.NewEncoder(&raw).Encode(provenance{schema, head}); err != nil {
		return nil, Manifest{}, err
	}
	for _, o := range objects {
		h, err := frameHeader(o)
		if err != nil {
			return nil, Manifest{}, err
		}
		if raw.Len()+len(h)+len(o.Body)+2 > maxLogical {
			return nil, Manifest{}, errors.New("record exceeds guest pack byte budget")
		}
		raw.Write(h)
		raw.WriteByte('\n')
		raw.Write(o.Body)
		raw.WriteByte('\n')
	}
	m.LogicalBytes = raw.Len()
	m.UncompressedSHA256 = digest(raw.Bytes())
	enc, err := zstd.NewWriter(nil, zstd.WithEncoderConcurrency(1))
	if err != nil {
		return nil, Manifest{}, err
	}
	defer enc.Close()
	p := enc.EncodeAll(raw.Bytes(), nil)
	m.CompressedBytes = len(p)
	m.PackID = digest(p)
	return p, m, nil
}

func VerifyPack(r io.Reader, m Manifest) ([]og.Object, error) {
	if m.SchemaVersion != schema || m.ObjectCount < 1 || m.ObjectCount > maxRecords || m.LogicalBytes < 1 || m.LogicalBytes > maxLogical || m.CompressedBytes < 1 || m.CompressedBytes > maxCompressed {
		return nil, errors.New("invalid guest pack manifest bounds")
	}
	p, err := io.ReadAll(io.LimitReader(r, int64(m.CompressedBytes)+1))
	if err != nil || len(p) != m.CompressedBytes || digest(p) != m.PackID {
		return nil, errors.New("guest pack compressed digest or length mismatch")
	}
	dec, err := zstd.NewReader(nil, zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxMemory(maxLogical), zstd.WithDecodeAllCapLimit(true))
	if err != nil {
		return nil, err
	}
	defer dec.Close()
	raw, err := dec.DecodeAll(p, make([]byte, 0, m.LogicalBytes))
	if err != nil || len(raw) != m.LogicalBytes || digest(raw) != m.UncompressedSHA256 {
		return nil, errors.New("invalid guest pack frame or logical digest")
	}
	pre, rest, ok := bytes.Cut(raw, []byte{'\n'})
	expected, _ := json.Marshal(provenance{schema, m.SourceStoreHead})
	if !ok || !bytes.Equal(pre, expected) {
		return nil, errors.New("guest pack provenance mismatch")
	}
	var objects []og.Object
	for len(rest) > 0 {
		line, tail, ok := bytes.Cut(rest, []byte{'\n'})
		var h header
		if !ok || len(objects) >= m.ObjectCount || json.Unmarshal(line, &h) != nil || h.Body <= 0 || h.Body >= len(tail) || tail[h.Body] != '\n' {
			return nil, errors.New("invalid guest pack record framing")
		}
		o := og.Object(h.fields)
		o.Metadata = []byte(h.Metadata)
		o.Body = tail[:h.Body:h.Body]
		canonical, err := frameHeader(o)
		if err != nil || !bytes.Equal(canonical, line) {
			return nil, errors.New("noncanonical guest pack header")
		}
		objects = append(objects, o)
		rest = tail[h.Body+1:]
	}
	got, err := summarize(objects, m.SourceStoreHead)
	if err != nil {
		return nil, err
	}
	got.LogicalBytes = len(raw)
	got.CompressedBytes = len(p)
	got.PackID = m.PackID
	got.UncompressedSHA256 = m.UncompressedSHA256
	if got != m {
		return nil, errors.New("guest pack manifest mismatch")
	}
	return objects, nil
}
