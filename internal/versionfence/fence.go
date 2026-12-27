// Package versionfence is the explicit version fence for storage readers and
// restores. A reader declares each kind/schema marker it understands and its
// own store epoch; an unknown kind, unknown schema or marker newer than the
// reader, a store floor above the binary, or a restore that does not name the
// exact snapshot identity/head is refused before any read or replay. Nothing
// here treats an unknown marker as empty.
package versionfence

import (
	"errors"
	"fmt"
	"sort"
	"strings"
)

const SchemaName = "choir.version-fence.v1"

var (
	ErrUnknownKind     = errors.New("version fence: unknown kind marker")
	ErrUnknownSchema   = errors.New("version fence: unknown kind schema")
	ErrFutureSchema    = errors.New("version fence: marker newer than reader")
	ErrStoreEpoch      = errors.New("version fence: store floor above reader epoch")
	ErrRestoreIdentity = errors.New("version fence: restore snapshot identity mismatch or missing")
	ErrRestoreHead     = errors.New("version fence: restore head mismatch or missing")
	ErrMalformed       = errors.New("version fence: malformed marker or manifest")
)

// KindSpec is what a reader understands for one kind: its schema tag (which
// carries the revision) and the minimum reader epoch needed to interpret it.
type KindSpec struct {
	Kind           string `json:"kind"`
	Schema         string `json:"schema"`
	MinReaderEpoch uint64 `json:"min_reader_epoch"`
}

// KindMarker is a kind/schema/version marker written with data or a snapshot.
type KindMarker struct {
	Kind    string `json:"kind"`
	Schema  string `json:"schema"`
	Version uint64 `json:"version"`
}

func (m KindMarker) Validate() error {
	if strings.TrimSpace(m.Kind) == "" || strings.TrimSpace(m.Schema) == "" || m.Version == 0 {
		return fmt.Errorf("%w: kind, schema and positive version are required", ErrMalformed)
	}
	return nil
}

// Registry is the reader's declared knowledge. It refuses an unknown kind or
// schema instead of reading it as empty.
type Registry struct {
	Epoch uint64
	// kinds maps a kind to every schema this reader knows for it, so a
	// legacy migratable schema (for example guest-store v1) and the current
	// schema (v2) can both be declared without accepting an unknown v3.
	kinds map[string][]KindSpec
}

func NewRegistry(epoch uint64, specs []KindSpec) (*Registry, error) {
	if epoch == 0 {
		return nil, fmt.Errorf("%w: reader epoch must be positive", ErrMalformed)
	}
	r := &Registry{Epoch: epoch, kinds: map[string][]KindSpec{}}
	for _, s := range specs {
		if strings.TrimSpace(s.Kind) == "" || strings.TrimSpace(s.Schema) == "" || s.MinReaderEpoch == 0 {
			return nil, fmt.Errorf("%w: incomplete kind spec %+v", ErrMalformed, s)
		}
		for _, existing := range r.kinds[s.Kind] {
			if existing.Schema == s.Schema {
				return nil, fmt.Errorf("%w: duplicate kind/schema %q/%q", ErrMalformed, s.Kind, s.Schema)
			}
		}
		r.kinds[s.Kind] = append(r.kinds[s.Kind], s)
	}
	return r, nil
}

// CheckMarker refuses a missing marker, an unknown kind, an unknown schema,
// or a marker whose declared version or minimum reader epoch is above this
// reader. A marker version of 1 with matching schema is the base version; a
// kind spec's schema names the versioned schema contract.
func (r *Registry) CheckMarker(m KindMarker) error {
	if r == nil {
		return fmt.Errorf("%w: nil registry", ErrMalformed)
	}
	if err := m.Validate(); err != nil {
		return err
	}
	specs, ok := r.kinds[m.Kind]
	if !ok {
		return fmt.Errorf("%w: %s", ErrUnknownKind, m.Kind)
	}
	var spec *KindSpec
	known := make([]string, 0, len(specs))
	for i := range specs {
		known = append(known, specs[i].Schema)
		if specs[i].Schema == m.Schema {
			spec = &specs[i]
			break
		}
	}
	if spec == nil {
		return fmt.Errorf("%w: %s unknown marker schema %q (newer than this build or unsupported); reader knows %s", ErrUnknownSchema, m.Kind, m.Schema, strings.Join(known, ", "))
	}
	if spec.MinReaderEpoch > r.Epoch {
		return fmt.Errorf("%w: %s requires reader epoch %d, this is %d", ErrFutureSchema, m.Kind, spec.MinReaderEpoch, r.Epoch)
	}
	// The marker version is the schema revision carried by the marker, not
	// the reader's store epoch (the guest store marker is v2 while the
	// current reader epoch is 7). It must not be a future reader epoch.
	if m.Version > r.Epoch {
		return fmt.Errorf("%w: %s marker version %d is above reader epoch %d", ErrFutureSchema, m.Kind, m.Version, r.Epoch)
	}
	return nil
}

// CheckMarkers checks every marker and refuses duplicate kinds or a marker
// set missing a kind the read claims to cover (when required is non-empty).
func (r *Registry) CheckMarkers(markers []KindMarker, required []string) error {
	seen := map[string]bool{}
	for _, m := range markers {
		if err := r.CheckMarker(m); err != nil {
			return err
		}
		if seen[m.Kind] {
			return fmt.Errorf("%w: duplicate marker for %s", ErrMalformed, m.Kind)
		}
		seen[m.Kind] = true
	}
	for _, kind := range required {
		if !seen[kind] {
			return fmt.Errorf("%w: required marker %s is missing", ErrUnknownKind, kind)
		}
	}
	return nil
}

// StoreFence is the fence checked before opening an existing store or
// restoring one. Epoch is the persisted schema receipt's writer epoch (0 when
// no receipt exists — a legacy workspace before the receipt contract); it
// describes the prior writer, not the current reader. A prior writer receipt
// at or below the reader is a safe legacy upgrade; a future receipt or a
// floor above the reader refuses. Markers must all check.
type StoreFence struct {
	Epoch   uint64
	Floor   uint64
	Markers []KindMarker
	// Genesis marks a non-empty seed file that predates store_meta (for
	// example a SQLite auto_vacuum seed table): Open's bootstrap creates the
	// schema. It has no kind markers yet and only the workspace bounds apply.
	Genesis bool
}

func (r *Registry) CheckStore(f StoreFence) error {
	if r == nil {
		return fmt.Errorf("%w: nil registry", ErrMalformed)
	}
	if f.Epoch > r.Epoch {
		return fmt.Errorf("%w: store writer receipt epoch %d is above reader epoch %d", ErrStoreEpoch, f.Epoch, r.Epoch)
	}
	if f.Floor > r.Epoch {
		return fmt.Errorf("%w: store floor %d is above reader epoch %d", ErrStoreEpoch, f.Floor, r.Epoch)
	}
	if f.Genesis && len(f.Markers) == 0 {
		return nil
	}
	// A store opened by this reader must carry at least one kind marker; an
	// empty marker set cannot prove compatibility and is refused rather than
	// treated as an old empty store.
	if len(f.Markers) == 0 {
		return fmt.Errorf("%w: store has no kind markers", ErrMalformed)
	}
	return r.CheckMarkers(f.Markers, nil)
}

// SnapshotRef names the exact snapshot a restore may use. Identity, computer,
// canonical head and sequence are all required; a partial reference is
// malformed and refused.
type SnapshotRef struct {
	SnapshotID    string `json:"snapshot_id"`
	ComputerID    string `json:"computer_id"`
	CanonicalHead string `json:"canonical_head"`
	Sequence      uint64 `json:"sequence"`
}

func (s SnapshotRef) Validate() error {
	if strings.TrimSpace(s.SnapshotID) == "" || strings.TrimSpace(s.ComputerID) == "" ||
		strings.TrimSpace(s.CanonicalHead) == "" || s.Sequence == 0 {
		return fmt.Errorf("%w: snapshot id, computer, head and sequence are required", ErrMalformed)
	}
	return nil
}

// RestoreManifest carries the snapshot reference, store epoch/floor and kind
// markers verified before replay. The reader verifies all of it; a restore
// that names an older/newer snapshot, another head or a kind marker this
// reader does not know refuses before replay.
type RestoreManifest struct {
	Snapshot SnapshotRef  `json:"snapshot"`
	Epoch    uint64       `json:"epoch"`
	Floor    uint64       `json:"floor"`
	Markers  []KindMarker `json:"markers"`
}

func (r *Registry) CheckRestore(manifest RestoreManifest, expected SnapshotRef) error {
	if r == nil {
		return fmt.Errorf("%w: nil registry", ErrMalformed)
	}
	if err := expected.Validate(); err != nil {
		return fmt.Errorf("%w: expected restore reference: %v", ErrRestoreIdentity, err)
	}
	if err := manifest.Snapshot.Validate(); err != nil {
		return fmt.Errorf("%w: restore manifest snapshot: %v", ErrRestoreIdentity, err)
	}
	if manifest.Snapshot.SnapshotID != expected.SnapshotID || manifest.Snapshot.ComputerID != expected.ComputerID {
		return fmt.Errorf("%w: manifest %s/%s is not expected %s/%s", ErrRestoreIdentity,
			manifest.Snapshot.SnapshotID, manifest.Snapshot.ComputerID, expected.SnapshotID, expected.ComputerID)
	}
	if manifest.Snapshot.CanonicalHead != expected.CanonicalHead || manifest.Snapshot.Sequence != expected.Sequence {
		return fmt.Errorf("%w: manifest head %s/%d is not expected %s/%d", ErrRestoreHead,
			manifest.Snapshot.CanonicalHead, manifest.Snapshot.Sequence, expected.CanonicalHead, expected.Sequence)
	}
	if manifest.Epoch > r.Epoch {
		return fmt.Errorf("%w: restore writer receipt epoch %d is above reader epoch %d", ErrStoreEpoch, manifest.Epoch, r.Epoch)
	}
	if manifest.Floor > r.Epoch {
		return fmt.Errorf("%w: restore floor %d is above reader epoch %d", ErrStoreEpoch, manifest.Floor, r.Epoch)
	}
	if len(manifest.Markers) == 0 {
		return fmt.Errorf("%w: restore manifest has no kind markers", ErrMalformed)
	}
	return r.CheckMarkers(manifest.Markers, nil)
}

// KnownKinds returns the sorted kinds this reader understands.
func (r *Registry) KnownKinds() []string {
	if r == nil {
		return nil
	}
	out := make([]string, 0, len(r.kinds))
	for k := range r.kinds {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
