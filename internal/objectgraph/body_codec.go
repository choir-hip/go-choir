package objectgraph

import (
	"bytes"
	"database/sql"
	"fmt"
	"slices"
	"sync"

	"github.com/klauspost/compress/zstd"
)

const maxDecodedBody = 64 << 20

// IsZstdBody recognizes a standard frame. Its prefix cannot begin JSON.
func IsZstdBody(b []byte) bool {
	return len(b) >= 4 && b[0] == 0x28 && b[1] == 0xb5 && b[2] == 0x2f && b[3] == 0xfd
}

var bodyDecoder = sync.OnceValues(func() (*zstd.Decoder, error) {
	return zstd.NewReader(nil, zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxMemory(maxDecodedBody))
})

// DecodeBody returns the original slice for plain bodies. DecodeAll enforces
// the limit across concatenated frames. Never expose partial output on error.
func DecodeBody(raw []byte) ([]byte, error) {
	if !IsZstdBody(raw) {
		return raw, nil
	}
	dec, err := bodyDecoder()
	if err != nil {
		return nil, fmt.Errorf("initialize zstd body decoder: %w", err)
	}
	out, err := dec.DecodeAll(raw, nil)
	if err != nil {
		return nil, fmt.Errorf("decode og_bodies zstd frame: %w", err)
	}
	return out, nil
}

// ScanBody reads og_bodies.body into dst, retaining no driver-owned memory.
func ScanBody(dst *[]byte) sql.Scanner { return (*bodyScanner)(dst) }

type bodyScanner []byte

func (dst *bodyScanner) Scan(value any) error {
	switch v := value.(type) {
	case nil:
		*dst = nil
	case string:
		*dst = []byte(v) // Legacy SQLite TEXT values.
	case []byte:
		if !IsZstdBody(v) {
			*dst = bytes.Clone(v)
			return nil
		}
		decoded, err := DecodeBody(v)
		if err != nil {
			return err
		}
		*dst = decoded
	default:
		return fmt.Errorf("unexpected og_bodies.body type %T", value)
	}
	return nil
}

var bodyEncoder = sync.OnceValues(func() (*zstd.Encoder, error) {
	return zstd.NewWriter(nil, zstd.WithEncoderConcurrency(1), zstd.WithEncoderLevel(zstd.SpeedFastest))
})

var plainBodyKinds = []ObjectKind{
	commitmentRecordKind, "choir.conversation_head", "choir.event", "choir.run", "choir.run_acceptance",
	"choir.worker_update", "choir.lease", "choir.decision_record",
	"choir.package_install", legacyPackageInstallKind,
}

// EncodeBodyForKind leaves bodies read by SQLite JSON predicates plain.
// See the audit in docs/changes/2026-12-30-k23-z1-body.md.
func EncodeBodyForKind(kind ObjectKind, raw []byte) (stored []byte, compressed bool, err error) {
	if len(raw) < 512 || len(raw) > maxDecodedBody {
		return raw, false, nil
	}
	if slices.Contains(plainBodyKinds, kind) {
		return raw, false, nil
	}
	enc, err := bodyEncoder()
	if err != nil {
		return nil, false, fmt.Errorf("initialize zstd body encoder: %w", err)
	}
	frame := enc.EncodeAll(raw, nil)
	if len(frame) >= len(raw) {
		return raw, false, nil
	}
	return frame, true, nil
}
