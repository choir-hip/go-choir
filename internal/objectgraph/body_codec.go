package objectgraph

import (
	"context"
	"database/sql"
)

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
