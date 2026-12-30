package objectgraph

import (
	"context"
	"encoding/json"
	"errors"
)

var (
	ErrNotFound = errors.New("objectgraph: not found")
	ErrConflict = errors.New("objectgraph: conditional write conflict")
	// ErrWriteNotStarted marks a conditional write that failed before anything
	// was sent to be written, so the stored scope is as it was.
	ErrWriteNotStarted = errors.New("objectgraph: write not started")
)

type Store interface {
	PutObject(ctx context.Context, obj Object) error
	GetObject(ctx context.Context, id string) (Object, error)
	ListObjects(ctx context.Context, filter ListFilter) ([]Object, error)
	PutEdge(ctx context.Context, edge Edge) error
	ListEdges(ctx context.Context, filter EdgeFilter) ([]Edge, error)
	DeleteObject(ctx context.Context, id string) error
	Close() error
}

// InsertOnlyStore is an optional interface for stores that can create an
// object only when its canonical id is absent, in one atomic step. It
// reports false, and leaves the existing object untouched, when the id is
// already present.
type InsertOnlyStore interface {
	Store
	InsertObjectIfAbsent(ctx context.Context, obj Object) (bool, error)
}

// InsertOnlyEdgeStore is an optional interface for stores that can write an
// edge only when its id is absent: a second call leaves the first row, its
// created_at included, and reports no error. Service.PutEdgeUnchecked
// refuses a store without it rather than fall back to the upsert.
type InsertOnlyEdgeStore interface {
	Store
	InsertEdgeIfAbsent(ctx context.Context, edge Edge) error
}

// Batch is a list of object and edge mutations to apply atomically.
type Batch struct {
	Objects []Object
	Edges   []Edge
}

// ObjectCondition is one compare predicate evaluated in the same transaction
// as a conditional batch. Exists=false requires the object to be absent.
// Exists=true requires it to be present and, when supplied, to match both
// expected immutable identifiers.
type ObjectCondition struct {
	CanonicalID         string
	Exists              bool
	ExpectedVersionID   string
	ExpectedContentHash string
	// AllowTombstone admits a tombstoned row under Exists=true. A tombstone
	// keeps the hash and version, so without this refusal a delete that
	// commits after the caller's read would be silently undone. Set it only
	// when the caller read a tombstone, or is writing one.
	AllowTombstone bool
}

// BatchStore is an optional interface for stores that support atomic
// batch writes of multiple objects and edges in a single transaction.
type BatchStore interface {
	Store
	PutBatch(ctx context.Context, batch Batch) error
}

// ConditionalBatchStore extends BatchStore with compare-and-write semantics.
// Every condition and mutation is evaluated in one database transaction.
type ConditionalBatchStore interface {
	BatchStore
	PutBatchConditional(ctx context.Context, conditions []ObjectCondition, batch Batch) error
}

// SnapshotStore reads all objects in one owner/computer scope from one
// serializable read transaction. Reducers use this for coherent snapshots and
// their event watermarks.
type SnapshotStore interface {
	Store
	ReadObjectSnapshot(ctx context.Context, ownerID, computerID string) ([]Object, error)
}

// FilteredSnapshotStore reads only objects matching the requested kinds (and
// optional metadata predicate) inside one serializable read transaction,
// avoiding full-computer scans when a caller needs only a small kind subset.
type FilteredSnapshotStore interface {
	Store
	ReadObjectSnapshotFiltered(ctx context.Context, ownerID, computerID string, kinds []ObjectKind, keep func(kind ObjectKind, metadata json.RawMessage) bool) ([]Object, error)
}

// ProjectedScopeObject is the narrow live-only projection for typed scope cold
// loads (such as worldmachine.Store.loadSnapshot) that decode Body directly
// into domain maps without retaining unused header columns or duplicating the
// full []Object slice.
type ProjectedScopeObject struct {
	CanonicalID string
	ObjectKind  ObjectKind
	ContentHash string
	Body        []byte
}

// ProjectedSnapshotStore reads only live objects of the requested kinds into
// narrow ProjectedScopeObject records inside one serializable read-only
// transaction, closing the transaction before restoring canonical_id order.
type ProjectedSnapshotStore interface {
	Store
	ReadObjectSnapshotProjected(ctx context.Context, ownerID, computerID string, kinds []ObjectKind) ([]ProjectedScopeObject, error)
}
