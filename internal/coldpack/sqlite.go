package coldpack

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	og "github.com/yusefmosiah/go-choir/internal/objectgraph"
)

type ExportOptions struct {
	Computer, Kind, SourceStoreHead string
	Before                          time.Time
	MaxObjects, MaxPacks            int
	DryRun                          bool
}

func openDB(path string, write bool) (*sql.DB, error) {
	if path == "" {
		return nil, errors.New("missing guest database")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	u := url.URL{Scheme: "file", Path: abs, RawQuery: "mode=ro&_time_format=sqlite"}
	if write {
		u.RawQuery = "mode=rw&_time_format=sqlite&_txlock=immediate&_pragma=foreign_keys(1)"
	}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

// Keep the left join so a missing body is an error, never a silent omission.
const logicalSelect = `SELECT h.canonical_id,h.object_kind,h.owner_id,h.computer_id,
 h.version_id,h.content_hash,b.obj_id,b.body,h.metadata,h.created_at,h.updated_at,
 h.tombstone,h.superseded_by FROM og_objects h LEFT JOIN og_bodies b USING(obj_id) `

func scan(row interface{ Scan(...any) error }) (og.Object, error) {
	var o og.Object
	var raw []byte
	var bodyID int64
	var meta string
	err := row.Scan(&o.CanonicalID, &o.ObjectKind, &o.OwnerID, &o.ComputerID, &o.VersionID, &o.ContentHash, &bodyID, &raw, &meta, &o.CreatedAt, &o.UpdatedAt, &o.Tombstone, &o.SupersededBy)
	if err != nil {
		return o, err
	}
	o.Metadata = []byte(meta)
	o.CreatedAt = o.CreatedAt.UTC()
	o.UpdatedAt = o.UpdatedAt.UTC()
	o.Body, err = og.DecodeBody(raw)
	return o, err
}

// ExportAgedGuestKindPacks holds one read snapshot and buffers one pack plus one label chain.
// A byte boundary can end a pack before the requested object count.
func ExportAgedGuestKindPacks(ctx context.Context, path string, s Store, opt ExportOptions) (Report, error) {
	r := Report{DryRun: opt.DryRun}
	if err := ValidateScope(opt.Computer, opt.Kind); err != nil {
		return r, err
	}
	if opt.MaxObjects < 1 || opt.MaxObjects > maxRecords || opt.MaxPacks < 0 || opt.Before.IsZero() {
		return r, errors.New("invalid pack limits or cutoff")
	}
	db, err := openDB(path, false)
	if err != nil {
		return r, err
	}
	defer db.Close()
	tx, err := db.BeginTx(ctx, nil) // mode=ro, one snapshot for all references and candidates
	if err != nil {
		return r, err
	}
	defer tx.Rollback()
	guard, err := buildGuard(ctx, tx, opt)
	if err != nil {
		return r, err
	}
	query := logicalSelect + `WHERE h.object_kind=? AND h.computer_id=? AND h.updated_at < ?`
	args := []any{opt.Kind, opt.Computer, opt.Before.UTC()}
	labels := opt.Kind == "choir.capture_label"
	if labels {
		// Each retirement batch commits independently. Keep a label pack
		// within one append even when the operator permits larger packs.
		opt.MaxObjects = min(opt.MaxObjects, computerevent.ColdPackRetireMaxItems)
		// Compute eligibility over all versions before joining the bodies.
		// Surface malformed IDs even when recent so we never silently drop
		// a version from the eligibility calculation.
		query = `WITH labels AS (
            SELECT obj_id, json_extract(metadata,'$.capture_id') AS capture,
                   json_type(metadata,'$.capture_id') AS id_type,
                   max(updated_at) OVER (PARTITION BY owner_id,json_extract(metadata,'$.capture_id')) AS newest
            FROM og_objects WHERE object_kind=? AND computer_id=?
        ) ` + logicalSelect + `JOIN labels l ON l.obj_id=h.obj_id
        WHERE l.newest < ? OR l.id_type IS NOT 'text' OR trim(l.capture)=''
        ORDER BY h.owner_id,l.capture,h.canonical_id`
	} else {
		if opt.Kind == "choir.management_task" {
			query += ` AND json_extract(h.metadata,'$.state')='closed'`
		}
		if opt.Kind == "choir.citation_check" {
			query += ` AND EXISTS (SELECT 1 FROM og_objects v
                WHERE v.canonical_id='obj:choir.support_verdict:' || substr(h.canonical_id,length('obj:choir.citation_check:')+1)
                AND v.object_kind='choir.support_verdict' AND v.owner_id=h.owner_id
                AND v.computer_id=h.computer_id AND v.updated_at < ?)`
			args = append(args, opt.Before.UTC())
		}
		query += ` ORDER BY h.owner_id,h.canonical_id`
	}
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return r, err
	}
	defer rows.Close()
	var batch []og.Object
	var size int
	pre, err := json.Marshal(provenance{schema, opt.SourceStoreHead})
	if err != nil {
		return r, err
	}
	budget := maxLogical - len(pre) - 1
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		if labels {
			slices.SortFunc(batch, func(a, b og.Object) int { return strings.Compare(a.CanonicalID, b.CanonicalID) })
		}
		p, m, err := BuildPack(batch, opt.SourceStoreHead)
		if err != nil {
			return err
		}
		if opt.DryRun {
			_, err = VerifyPack(bytes.NewReader(p), m)
		} else {
			var skipped bool
			skipped, err = publish(ctx, s, p, m)
			if skipped {
				r.Skipped++
			}
		}
		if err != nil {
			return err
		}
		r.Add(m)
		batch = nil
		size = 0
		return nil
	}
	full := func() bool { return opt.MaxPacks > 0 && r.Packs >= opt.MaxPacks }
	// Non-label objects form singleton groups. A chain must fit in full
	// before any of its versions can enter a pack.
	var group []og.Object
	var groupSize int
	var capture string
	addGroup := func() error {
		if len(group) == 0 {
			return nil
		}
		if len(batch) > 0 && (batch[0].OwnerID != group[0].OwnerID || len(batch)+len(group) > opt.MaxObjects || size+groupSize > budget) {
			if err := flush(); err != nil || full() {
				return err
			}
		}
		batch = append(batch, group...)
		size += groupSize
		clear(group)
		group = group[:0]
		groupSize = 0
		if len(batch) == opt.MaxObjects {
			return flush()
		}
		return nil
	}
	for rows.Next() {
		o, err := scan(rows)
		if err != nil {
			return r, err
		}
		if labels {
			var meta map[string]json.RawMessage
			var id string
			if json.Unmarshal(o.Metadata, &meta) != nil || json.Unmarshal(meta["capture_id"], &id) != nil || strings.TrimSpace(id) == "" {
				return r, errors.New("capture label missing valid capture_id")
			}
			if len(group) > 0 && (group[0].OwnerID != o.OwnerID || capture != id) {
				if err := addGroup(); err != nil || full() {
					return r, err
				}
			}
			capture = id
		}
		if !o.UpdatedAt.Before(opt.Before) {
			if labels {
				return r, errors.New("capture label chain includes recent version")
			}
			continue
		}
		if guard != nil {
			ok, err := guard(o)
			if err != nil {
				return r, fmt.Errorf("guard %s: %w", o.CanonicalID, err)
			}
			if !ok {
				continue
			}
		}
		h, err := frameHeader(o)
		if err != nil {
			return r, err
		}
		groupSize += len(h) + len(o.Body) + 2
		if len(group) >= opt.MaxObjects || groupSize > budget {
			return r, errors.New("object or capture label chain exceeds pack limits")
		}
		group = append(group, o)
		if !labels {
			if err := addGroup(); err != nil || full() {
				return r, err
			}
		}
	}
	if err := rows.Err(); err != nil {
		return r, err
	}
	if err := addGroup(); err != nil || full() {
		return r, err
	}
	err = flush()
	return r, err
}

func equal(a, b og.Object) bool {
	return a.CanonicalID == b.CanonicalID && a.ObjectKind == b.ObjectKind &&
		a.OwnerID == b.OwnerID && a.ComputerID == b.ComputerID &&
		a.ContentHash == b.ContentHash && a.VersionID == b.VersionID &&
		a.Tombstone == b.Tombstone && a.SupersededBy == b.SupersededBy &&
		a.CreatedAt.Equal(b.CreatedAt) && a.UpdatedAt.Equal(b.UpdatedAt) &&
		bytes.Equal(a.Metadata, b.Metadata) && bytes.Equal(a.Body, b.Body)
}

// RehydratePack is for initialized offline targets only. Verify before opening
// the writer. Compare every logical witness column inside the same transaction
// as the objectgraph writes, and never replace a different version.
func RehydratePack(ctx context.Context, path string, s Store, computer, kind, id string, dry bool) (Manifest, error) {
	objects, m, err := fetch(ctx, s, computer, kind, id)
	if err != nil {
		return Manifest{}, err
	}
	ro, err := openDB(path, false)
	if err != nil {
		return Manifest{}, err
	}
	defer ro.Close()
	store := og.NewSQLStore(ro)
	// Only EnsureSchema activates DerivedKeys.Maintain. On a mode=ro handle
	// IF NOT EXISTS can only confirm existing schema, never install or migrate it.
	families := og.DerivedKeyFamilies()
	for _, fam := range families {
		if dry || fam.Kind != m.ObjectKind {
			continue
		}
		if err := store.EnsureSchema(ctx); err != nil {
			return Manifest{}, err
		}
		if !store.DerivedKeys().Keyed(m.ObjectKind) {
			return Manifest{}, errors.New("target derived keys unavailable")
		}
		break
	}
	db := ro
	if !dry {
		db, err = openDB(path, true)
		if err != nil {
			return Manifest{}, err
		}
		defer db.Close()
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return Manifest{}, err
	}
	defer tx.Rollback()
	read := func(id string) (og.Object, error) {
		return scan(tx.QueryRowContext(ctx, logicalSelect+"WHERE h.canonical_id=?", id))
	}
	for _, o := range objects {
		old, err := read(o.CanonicalID)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			if dry {
				continue
			}
			if _, err := og.WriteObjectTx(ctx, tx, o); err != nil {
				return Manifest{}, err
			}
		case err != nil:
			return Manifest{}, err
		case !equal(old, o):
			return Manifest{}, fmt.Errorf("guest pack conflicts with target object %s", o.CanonicalID)
		}
		if !dry {
			store.DerivedKeys().Maintain(ctx, tx, o.CanonicalID, o.ObjectKind)
		}
	}
	if dry {
		return m, nil
	}

	for _, o := range objects {
		got, err := read(o.CanonicalID)
		if err != nil {
			return Manifest{}, err
		}
		if !equal(got, o) {
			return Manifest{}, errors.New("guest pack logical witness mismatch")
		}
		for _, fam := range families {
			if fam.Kind != o.ObjectKind {
				continue
			}
			var ok bool
			if err := tx.QueryRowContext(ctx, "SELECT derive_ok FROM og_key_index WHERE canonical_id=? AND key_name=?", o.CanonicalID, fam.Name).Scan(&ok); err != nil || !ok {
				return Manifest{}, fmt.Errorf("derived key %s unavailable", fam.Name)
			}
		}
	}
	return m, tx.Commit()
}
