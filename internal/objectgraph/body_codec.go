package objectgraph

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/yusefmosiah/go-choir/internal/contentmanifest"
)

// RevisionContentManifestKey is the owner-scoped manifest identity of one
// choir.texture_revision canonical body: the object canonical id and the
// SHA-256 of its exact canonical body bytes.
func RevisionContentManifestKey(canonicalID, bodySHA256 string) string {
	return canonicalID + "/" + bodySHA256
}

// DecodeContentBodyReference reconstructs the exact canonical body bytes when
// stored is an immutable content-manifest reference; an inline body is
// returned unchanged. The reference must bind the exact object scope
// (owner/computer/canonical id), the manifest must name the reconstructed body
// digest and total length, every named block must verify, and the object's
// ContentHash must match when present. A missing manifest/block or any
// mismatch is an error and is never treated as empty or inline.
func DecodeContentBodyReference(ctx context.Context, q contentmanifest.SQLReader, obj Object, stored []byte) ([]byte, error) {
	ref, found, err := contentmanifest.DecodeReference(stored)
	if err != nil {
		return nil, err
	}
	if !found {
		return stored, nil
	}
	if ref.OwnerID != obj.OwnerID || ref.ComputerID != obj.ComputerID ||
		ref.ManifestKey != RevisionContentManifestKey(obj.CanonicalID, ref.BodySHA256) {
		return nil, fmt.Errorf("%w: reference scope disagrees with object %s", contentmanifest.ErrCorrupt, obj.CanonicalID)
	}
	manifest, body, err := contentmanifest.SQLReconstruct(ctx, q, ref.OwnerID, ref.ComputerID, ref.ManifestKey, ref.ManifestDigest, ref.BodySHA256)
	if err != nil {
		return nil, err
	}
	if int64(len(body)) != ref.TotalBytes || manifest.TotalBytes != ref.TotalBytes {
		return nil, fmt.Errorf("%w: reconstructed length mismatch for %s", contentmanifest.ErrCorrupt, obj.CanonicalID)
	}
	if obj.ContentHash != "" {
		if got := ContentHash(obj.ObjectKind, body, obj.Metadata); got != obj.ContentHash {
			return nil, fmt.Errorf("%w: reconstructed content hash mismatch for %s", contentmanifest.ErrCorrupt, obj.CanonicalID)
		}
	}
	return body, nil
}

// BodyTx is the part of a SQLite transaction a body codec may use to write
// derived body storage atomically with the object row.
type BodyTx interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// BodyQueryer is the read surface a body codec uses to reconstruct a stored
// body from derived storage.
type BodyQueryer interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// BodyCodec is an opt-in derived representation hook. EncodeBody runs inside
// the same transaction as the object write and returns the bytes stored in
// og_bodies; the object header's ContentHash remains the hash of the original
// canonical body. DecodeBody receives the stored bytes and returns the exact
// canonical body bytes (or an error when the derived representation is
// unavailable or corrupt). It never changes canonical event or tape bytes.
type BodyCodec interface {
	EncodeBody(ctx context.Context, tx BodyTx, obj Object) ([]byte, error)
	DecodeBody(ctx context.Context, q BodyQueryer, obj Object, stored []byte) ([]byte, error)
}

type bodyCodecSlot struct {
	codec BodyCodec
}

type bodyCodecContextKey struct{}

// WithBodyCodec attaches a body codec to a projector/replay context.
func WithBodyCodec(ctx context.Context, codec BodyCodec) context.Context {
	if codec == nil {
		return ctx
	}
	return context.WithValue(ctx, bodyCodecContextKey{}, codec)
}

// BodyCodecFromContext returns the codec attached by WithBodyCodec, or nil.
func BodyCodecFromContext(ctx context.Context) BodyCodec {
	if ctx == nil {
		return nil
	}
	codec, _ := ctx.Value(bodyCodecContextKey{}).(BodyCodec)
	return codec
}

// SetBodyCodec installs or clears the derived body codec for direct SQL
// writes and reads through this SQLStore. The projector path uses
// WithBodyCodec because it writes through prepared statements.
func (s *SQLStore) SetBodyCodec(codec BodyCodec) {
	if s == nil {
		return
	}
	if codec == nil {
		s.bodyCodec.Store(nil)
		return
	}
	s.bodyCodec.Store(&bodyCodecSlot{codec: codec})
}

func (s *SQLStore) bodyCodecFor() BodyCodec {
	if s == nil {
		return nil
	}
	if slot := s.bodyCodec.Load(); slot != nil {
		return slot.codec
	}
	return nil
}

func (s *SQLStore) encodeObjectBody(ctx context.Context, tx BodyTx, obj Object) (Object, error) {
	codec := s.bodyCodecFor()
	if codec == nil {
		return obj, nil
	}
	stored, err := codec.EncodeBody(ctx, tx, obj)
	if err != nil {
		return Object{}, err
	}
	if len(stored) == 0 && len(obj.Body) > 0 {
		return Object{}, ErrMissingBody
	}
	encoded := obj
	encoded.Body = stored
	return encoded, nil
}

func (s *SQLStore) decodeObjectBody(ctx context.Context, q BodyQueryer, obj *Object) error {
	if s == nil || obj == nil {
		return nil
	}
	codec := s.bodyCodecFor()
	if codec == nil {
		return nil
	}
	body, err := codec.DecodeBody(ctx, q, *obj, obj.Body)
	if err != nil {
		return err
	}
	obj.Body = body
	return nil
}

func (s *SQLStore) decodeObjectBodies(ctx context.Context, q BodyQueryer, objs []Object) error {
	if s == nil || len(objs) == 0 {
		return nil
	}
	if s.bodyCodecFor() == nil {
		return nil
	}
	for i := range objs {
		if err := s.decodeObjectBody(ctx, q, &objs[i]); err != nil {
			return err
		}
	}
	return nil
}
