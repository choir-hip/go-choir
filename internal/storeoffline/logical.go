package storeoffline

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/bits"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/contentmanifest"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/storecomposition"
)

const (
	maxKinds        = 256
	otherKind       = "other"
	digestNote      = "logical payload only: stored column bytes of headers and joined bodies; shared content-manifest references are reconstructed and verified so their kind counts canonical logical body bytes, verified against its digest and content hash; not physical size"
	DenominatorName = "non_shadow_table_stored_column_bytes"
)

const denominatorDefinition = "sum of stored-column payload bytes of every non-shadow table in the sealed copy; shadow tables (for example FTS5 shadow tables) are listed separately and excluded so indexed content is not counted twice; this is not physical page or index size"

var kindOK = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)

func quoteIdent(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }

func valBytes(col string) string {
	return "CASE typeof(" + col + ") WHEN 'null' THEN 0 WHEN 'integer' THEN 8 WHEN 'real' THEN 8 ELSE octet_length(" + col + ") END"
}

func sumExpr(cols []string, alias string) string {
	parts := make([]string, 0, len(cols))
	for _, c := range cols {
		q := quoteIdent(c)
		if alias != "" {
			q = alias + "." + q
		}
		parts = append(parts, valBytes(q))
	}
	return strings.Join(parts, "+")
}

func storedColumns(ctx context.Context, tx *sql.Tx, table string) ([]string, error) {
	rs, err := tx.QueryContext(ctx, `SELECT name, hidden FROM pragma_table_xinfo(?)`, table)
	if err != nil {
		return nil, err
	}
	defer rs.Close()
	var cols []string
	for rs.Next() {
		var name string
		var hidden int
		if err := rs.Scan(&name, &hidden); err != nil {
			return nil, err
		}
		if hidden != 0 && hidden != 3 {
			continue
		}
		cols = append(cols, name)
	}
	return cols, rs.Err()
}

type tableClass struct {
	name   string
	shadow bool
}

func collectLogical(ctx context.Context, tx *sql.Tx, started time.Time, batch int) (Logical, error) {
	var out Logical
	rows, err := tx.QueryContext(ctx, `SELECT name, type FROM pragma_table_list WHERE schema = 'main' AND type IN ('table','shadow','virtual') AND name NOT LIKE 'sqlite\_%' ESCAPE '\' ORDER BY name`)
	if err != nil {
		return out, fmt.Errorf("storeoffline: list tables: %w", err)
	}
	have := map[string]bool{}
	classes := map[string]bool{}
	var names []string
	for rows.Next() {
		var name, typ string
		if err := rows.Scan(&name, &typ); err != nil {
			_ = rows.Close()
			return out, fmt.Errorf("storeoffline: scan table name: %w", err)
		}
		have[name] = true
		classes[name] = typ != "table"
		names = append(names, name)
	}
	if err := rows.Close(); err != nil {
		return out, fmt.Errorf("storeoffline: close table list: %w", err)
	}
	if err := rows.Err(); err != nil {
		return out, fmt.Errorf("storeoffline: list tables: %w", err)
	}
	// A store carrying the explicit content-sharing marker must also carry
	// the shared content tables; otherwise its shared revision bodies cannot
	// be reconstructed and the logical coverage is refused, not silently
	// counted as reference JSON.
	contentSharingMarker := ""
	if have["store_meta"] {
		err := tx.QueryRowContext(ctx, `SELECT value FROM store_meta WHERE key = 'content_sharing'`).Scan(&contentSharingMarker)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return out, fmt.Errorf("storeoffline: read content sharing marker: %w", err)
		}
		if contentSharingMarker != "" {
			if contentSharingMarker != "texture_revision_manifests_v1" {
				return out, fmt.Errorf("storeoffline: unknown content sharing marker %q", contentSharingMarker)
			}
			for _, table := range []string{"content_blocks", "content_manifests"} {
				if !have[table] {
					return out, fmt.Errorf("storeoffline: content sharing marker present but table %q is missing", table)
				}
			}
		}
	}
	// Refuse partial logical coverage: a sealed current store missing a
	// required table, one half of a header/body pair, or a required column
	// must not produce a "complete" report that silently omits a kind.
	for _, required := range RequiredLogicalTables {
		if !have[required] {
			return out, fmt.Errorf("storeoffline: logical coverage refused: required table %q is missing", required)
		}
	}
	out.Coverage = LogicalCoverage{
		Complete:             true,
		RequiredTables:       append([]string(nil), RequiredLogicalTables...),
		PresentTables:        append([]string(nil), names...),
		ObjectsPaired:        have["og_objects"] && have["og_bodies"],
		EventsPaired:         have["choir_events"] && have["choir_event_bodies"],
		RunMemoryTable:       have["run_memory_entries"],
		ContentSharingMarker: contentSharingMarker,
		RefusalPolicy:        "refuse a missing required table, unpaired header/body table, missing required column, incomplete table or unresolved tree; never return a partial complete report",
		SourceTableList:      "pragma_table_list(schema='main', type in table,shadow,virtual)",
	}
	for _, name := range names {
		if classes[name] {
			out.Coverage.ShadowTables = append(out.Coverage.ShadowTables, name)
		}
	}
	requiredCols := map[string][]string{
		"og_objects":         {"obj_id", "object_kind", "tombstone", "superseded_by"},
		"og_bodies":          {"obj_id", "body"},
		"choir_events":       {"ev_id", "object_kind", "tombstone", "superseded_by", "event_kind"},
		"choir_event_bodies": {"ev_id", "body"},
		"run_memory_entries": {"kind", "created_at"},
	}
	for table, want := range requiredCols {
		cols, err := storedColumns(ctx, tx, table)
		if err != nil {
			return out, fmt.Errorf("storeoffline: columns of %s: %w", table, err)
		}
		seen := map[string]bool{}
		for _, c := range cols {
			seen[c] = true
		}
		for _, c := range want {
			if !seen[c] {
				return out, fmt.Errorf("storeoffline: logical coverage refused: table %q is missing required column %q", table, c)
			}
		}
	}
	var nonShadowNames, shadowNames []string
	var nonShadowBytes, shadowBytes int64
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		cols, err := storedColumns(ctx, tx, name)
		if err != nil {
			return out, fmt.Errorf("storeoffline: columns of %s: %w", name, err)
		}
		expr := "0"
		if len(cols) > 0 {
			expr = sumExpr(cols, "")
		}
		var n, b int64
		q := `SELECT COUNT(*), COALESCE(SUM(` + expr + `),0) FROM ` + quoteIdent(name)
		if err := tx.QueryRowContext(ctx, q).Scan(&n, &b); err != nil {
			return out, fmt.Errorf("storeoffline: logical table %s: %w", name, err)
		}
		out.Tables = append(out.Tables, storecomposition.TableStat{Table: name, Rows: n, PayloadBytes: b, Complete: true})
		if classes[name] {
			shadowNames = append(shadowNames, name)
			shadowBytes += b
		} else {
			nonShadowNames = append(nonShadowNames, name)
			nonShadowBytes += b
		}
	}
	if len(out.Coverage.ShadowTables) == 0 {
		out.Coverage.ShadowTables = []string{}
	}
	out.Coverage.Unclassified = []string{}
	out.Denominator = Denominator{
		Name:                  DenominatorName,
		Definition:            denominatorDefinition,
		IncludesShadowTables:  false,
		NonShadowTables:       nonShadowNames,
		ShadowTables:          shadowNames,
		NonShadowPayloadBytes: nonShadowBytes,
		ShadowPayloadBytes:    shadowBytes,
		AllTablesPayloadBytes: nonShadowBytes + shadowBytes,
	}
	o, err := walkPair(ctx, tx, "og_objects", "og_bodies", "obj_id", false, batch)
	if err != nil {
		return out, err
	}
	out.Objects = o
	e, err := walkPair(ctx, tx, "choir_events", "choir_event_bodies", "ev_id", true, batch)
	if err != nil {
		return out, err
	}
	out.Events = e
	rm, err := walkRunMemory(ctx, tx, started, batch)
	if err != nil {
		return out, err
	}
	out.RunMemory = rm
	return out, nil
}

type kindAcc struct {
	LogicalKind
	hist [65]int64
}

func (k *kindAcc) finish() LogicalKind {
	s := k.LogicalKind
	if s.BodyMin < 0 {
		s.BodyMin = 0
	}
	s.LogicalPayloadBytes = s.HeaderBytes + s.BodyBytes
	if s.BodyCount > 0 {
		var cum int64
		for b, n := range k.hist {
			cum += n
			if cum*2 >= s.BodyCount {
				edge := int64(1)<<uint(b) - 1
				if b >= 63 {
					edge = s.BodyMax
				}
				s.BodyMedianAtMost = min(edge, s.BodyMax)
				break
			}
		}
	}
	return s
}

func kindLabel(kind string) string {
	if kindOK.MatchString(kind) {
		return kind
	}
	return otherKind
}

func walkPair(ctx context.Context, tx *sql.Tx, header, body, id string, eventKind bool, batch int) (*LogicalObjects, error) {
	acc := map[string]*kindAcc{}
	var total kindAcc
	total.Kind = "total"
	total.BodyMin = -1
	var sharedBodies, sharedLogicalBytes int64
	add := func(a *kindAcc, tomb, sup, hasBody bool, hb, bb int64) {
		a.Objects++
		a.HeaderBytes += hb
		bytes := hb + bb
		switch {
		case tomb:
			a.Tombstoned++
			a.TombstonedBytes += bytes
		case sup:
			a.Superseded++
			a.SupersededBytes += bytes
		default:
			a.Current++
			a.CurrentBytes += bytes
		}
		if hasBody {
			a.BodyCount++
			a.BodyBytes += bb
			if a.BodyMin < 0 || bb < a.BodyMin {
				a.BodyMin = bb
			}
			if bb > a.BodyMax {
				a.BodyMax = bb
			}
			a.hist[bits.Len64(uint64(bb))]++
		}
	}
	hcols, err := storedColumns(ctx, tx, header)
	if err != nil {
		return nil, fmt.Errorf("storeoffline: columns of %s: %w", header, err)
	}
	kindExpr := "h.object_kind"
	if eventKind {
		var hasEventKind int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_table_xinfo(?) WHERE name = 'event_kind'`, header).Scan(&hasEventKind); err != nil {
			return nil, fmt.Errorf("storeoffline: event_kind check: %w", err)
		}
		if hasEventKind > 0 {
			kindExpr = "CASE WHEN h.object_kind = 'choir.event' AND COALESCE(h.event_kind, '') <> '' THEN h.object_kind || '.' || h.event_kind ELSE h.object_kind END"
		}
	}
	refExpr := "NULL"
	var selectArgs []any
	if header == "og_objects" {
		prefix := `{"schema":"` + contentmanifest.ReferenceSchema + `"`
		refExpr = `CASE WHEN b.body IS NOT NULL AND CAST(substr(b.body,1,?) AS TEXT) = ? THEN b.body ELSE NULL END`
		selectArgs = append(selectArgs, len(prefix), prefix)
	}
	hasCol := make(map[string]bool, len(hcols))
	for _, c := range hcols {
		hasCol[c] = true
	}
	optCol := func(name, fallback string) string {
		if hasCol[name] {
			return "h." + quoteIdent(name)
		}
		return fallback
	}
	metaExpr := "''"
	if hasCol["metadata"] {
		metaExpr = "CAST(h.metadata AS TEXT)"
	}
	q := `SELECT h.` + id + `, ` + kindExpr + `, h.tombstone, h.superseded_by <> '', ` + sumExpr(hcols, "h") + `, b.` + id + ` IS NOT NULL, ` + valBytes("b.body") + `, ` + refExpr + `, ` + optCol("canonical_id", "''") + `, ` + optCol("owner_id", "''") + `, ` + optCol("computer_id", "''") + `, ` + optCol("content_hash", "''") + `, ` + metaExpr + `
FROM ` + quoteIdent(header) + ` h LEFT JOIN ` + quoteIdent(body) + ` b ON b.` + id + ` = h.` + id + `
WHERE h.` + id + ` >= ? ORDER BY h.` + id + ` LIMIT ?`
	next := int64(math.MinInt64)
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		args := append(append([]any{}, selectArgs...), next, batch)
		rs, err := tx.QueryContext(ctx, q, args...)
		if err != nil {
			return nil, fmt.Errorf("storeoffline: logical %s: %w", header, err)
		}
		n := 0
		after := next
		for rs.Next() {
			var rid, hb, bb int64
			var kind string
			var tomb, sup, hasBody bool
			var refBody []byte
			var canonicalID, ownerID, computerID, contentHash, metadata string
			if err := rs.Scan(&rid, &kind, &tomb, &sup, &hb, &hasBody, &bb, &refBody, &canonicalID, &ownerID, &computerID, &contentHash, &metadata); err != nil {
				_ = rs.Close()
				return nil, fmt.Errorf("storeoffline: scan %s: %w", header, err)
			}
			if len(refBody) > 0 {
				decoded, err := objectgraph.DecodeContentBodyReference(ctx, tx, objectgraph.Object{
					CanonicalID: canonicalID,
					ObjectKind:  objectgraph.ObjectKind(kind),
					OwnerID:     ownerID,
					ComputerID:  computerID,
					ContentHash: contentHash,
					Metadata:    json.RawMessage(metadata),
					Body:        refBody,
				}, refBody)
				if err != nil {
					_ = rs.Close()
					return nil, fmt.Errorf("storeoffline: decode shared body %s: %w", canonicalID, err)
				}
				bb = int64(len(decoded))
				sharedBodies++
				sharedLogicalBytes += bb
			}
			after = rid
			n++
			label := kindLabel(kind)
			a := acc[label]
			if a == nil {
				if len(acc) >= maxKinds && label != otherKind {
					label = otherKind
					a = acc[label]
				}
				if a == nil {
					a = &kindAcc{}
					a.Kind = label
					a.BodyMin = -1
					acc[label] = a
				}
			}
			add(a, tomb, sup, hasBody, hb, bb)
			add(&total, tomb, sup, hasBody, hb, bb)
		}
		if err := rs.Err(); err != nil {
			_ = rs.Close()
			return nil, fmt.Errorf("storeoffline: logical %s: %w", header, err)
		}
		if err := rs.Close(); err != nil {
			return nil, fmt.Errorf("storeoffline: close %s: %w", header, err)
		}
		if n < batch || after == math.MaxInt64 {
			break
		}
		next = after + 1
	}
	obj := &LogicalObjects{HeaderTable: header, BodyTable: body, Complete: true, Note: digestNote,
		SharedBodies: sharedBodies, SharedLogicalBytes: sharedLogicalBytes}
	for _, a := range acc {
		obj.Kinds = append(obj.Kinds, a.finish())
	}
	sort.Slice(obj.Kinds, func(i, j int) bool {
		if obj.Kinds[i].BodyBytes != obj.Kinds[j].BodyBytes {
			return obj.Kinds[i].BodyBytes > obj.Kinds[j].BodyBytes
		}
		return obj.Kinds[i].Kind < obj.Kinds[j].Kind
	})
	obj.Total = total.finish()
	return obj, nil
}

func walkRunMemory(ctx context.Context, tx *sql.Tx, started time.Time, batch int) (*storecomposition.RunMemory, error) {
	dayCut := started.AddDate(0, 0, -1).Format("2006-01-02")
	weekCut := started.AddDate(0, 0, -7).Format("2006-01-02")
	type key struct{ kind, age string }
	cells := map[key]*storecomposition.RMCell{}
	kindsSeen := map[string]bool{}
	cols, err := storedColumns(ctx, tx, "run_memory_entries")
	if err != nil {
		return nil, fmt.Errorf("storeoffline: columns of run_memory_entries: %w", err)
	}
	expr := "0"
	if len(cols) > 0 {
		expr = sumExpr(cols, "")
	}
	q := `SELECT rowid, kind, substr(created_at,1,10), ` + expr + ` FROM run_memory_entries WHERE rowid >= ? ORDER BY rowid LIMIT ?`
	dateRE := regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
	next := int64(math.MinInt64)
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		rs, err := tx.QueryContext(ctx, q, next, batch)
		if err != nil {
			return nil, fmt.Errorf("storeoffline: logical run_memory_entries: %w", err)
		}
		n := 0
		after := next
		for rs.Next() {
			var rid, bytes int64
			var kind, date string
			if err := rs.Scan(&rid, &kind, &date, &bytes); err != nil {
				_ = rs.Close()
				return nil, fmt.Errorf("storeoffline: scan run_memory_entries: %w", err)
			}
			after = rid
			n++
			if !kindOK.MatchString(kind) || (!kindsSeen[kind] && len(kindsSeen) >= maxKinds) {
				kind = otherKind
			}
			kindsSeen[kind] = true
			age := storecomposition.AgeUnknown
			switch {
			case !dateRE.MatchString(date):
			case date >= dayCut:
				age = storecomposition.AgeDay
			case date >= weekCut:
				age = storecomposition.AgeWeek
			default:
				age = storecomposition.AgeOlder
			}
			c := cells[key{kind, age}]
			if c == nil {
				c = &storecomposition.RMCell{}
				cells[key{kind, age}] = c
			}
			c.Rows++
			c.Bytes += bytes
		}
		if err := rs.Err(); err != nil {
			_ = rs.Close()
			return nil, fmt.Errorf("storeoffline: logical run_memory_entries: %w", err)
		}
		if err := rs.Close(); err != nil {
			return nil, fmt.Errorf("storeoffline: close run_memory_entries: %w", err)
		}
		if n < batch || after == math.MaxInt64 {
			break
		}
		next = after + 1
	}
	rm := &storecomposition.RunMemory{Complete: true}
	byKind, byAge := map[string]*storecomposition.RMCell{}, map[string]*storecomposition.RMCell{}
	for k, c := range cells {
		rm.Cells = append(rm.Cells, storecomposition.RMKindAg{Kind: k.kind, Age: k.age, Rows: c.Rows, Bytes: c.Bytes})
		for _, p := range []struct {
			m map[string]*storecomposition.RMCell
			l string
		}{{byKind, k.kind}, {byAge, k.age}} {
			e := p.m[p.l]
			if e == nil {
				e = &storecomposition.RMCell{Label: p.l}
				p.m[p.l] = e
			}
			e.Rows += c.Rows
			e.Bytes += c.Bytes
		}
	}
	for _, e := range byKind {
		rm.ByKind = append(rm.ByKind, *e)
	}
	for _, e := range byAge {
		rm.ByAge = append(rm.ByAge, *e)
	}
	less := func(s []storecomposition.RMCell) {
		sort.Slice(s, func(i, j int) bool {
			if s[i].Bytes != s[j].Bytes {
				return s[i].Bytes > s[j].Bytes
			}
			return s[i].Label < s[j].Label
		})
	}
	less(rm.ByKind)
	less(rm.ByAge)
	sort.Slice(rm.Cells, func(i, j int) bool {
		a, b := rm.Cells[i], rm.Cells[j]
		if a.Bytes != b.Bytes {
			return a.Bytes > b.Bytes
		}
		return a.Kind+a.Age < b.Kind+b.Age
	})
	return rm, nil
}

func sameFile(before, after os.FileInfo) bool {
	if before == nil || after == nil {
		return false
	}
	if before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) || before.Mode() != after.Mode() {
		return false
	}
	bd, bi := sysIdentity(before)
	ad, ai := sysIdentity(after)
	if bd != ad || bi != ai {
		return false
	}
	return os.SameFile(before, after)
}
