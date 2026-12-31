package platform

// Failure list:
//   - Production og_objects.canonical_id is COLLATE "C" while og_edges.from_id
//     uses a non-C database collation; joining og_edges.from_id = p.canonical_id
//     or v.canonical_id promotes the comparison to COLLATE "C", disqualifying
//     idx_og_edges_from and forcing three 4.65M-row Seq Scans per edition entry
//     (P0 front page timeout on 2026-12-30).
//   - publicEventStories joining og_edges.from_id = o.canonical_id suffers the
//     same Seq Scan on og_edges under non-C collation.

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
)

func TestFrontPinAndPublicEventStoriesAvoidEdgeSeqScanUnderProductionCollation(t *testing.T) {
	t.Parallel()
	f, a := editionFixture(t)
	db := f.store.corpus()
	nonCCollation(t, db)
	ctx := context.Background()
	base := time.Now().UTC().Truncate(time.Second)

	// nonCCollation alters og_edges.from_id to an explicit non-C collation:
	// cross-collation column-to-column joins against COLLATE "C" canonical_id
	// fail outright (SQLSTATE 42P22), and jsonb_object_keys Hash Semi Joins
	// fall back to Seq Scan on og_edges once noise rows are analyzed.
	if _, err := db.ExecContext(ctx, `
		INSERT INTO og_edges (edge_id, from_id, to_id, kind, metadata, created_at, tombstone)
		SELECT 'edge-noise-' || g,
		       'obj:choir.web_capture:o:noise-' || lpad(g::text, 6, '0'),
		       'obj:choir.entity:o:noise-' || lpad((g % 500)::text, 4, '0'),
		       CASE WHEN g % 3 = 0 THEN 'has_version' WHEN g % 3 = 1 THEN 'has_manifest' ELSE 'has_policy' END,
		       '{}',
		       ?::timestamptz - (g || ' seconds')::interval,
		       FALSE
		FROM generate_series(1, 20000) g`, base); err != nil {
		t.Fatalf("seed noise edges: %v", err)
	}
	if _, err := db.ExecContext(ctx, `ANALYZE og_objects; ANALYZE og_edges`); err != nil {
		t.Fatalf("analyze: %v", err)
	}

	entry := a.Entries[0]
	pubID, err := publicationCanonicalFor("paper-owner", entry.PublicationID)
	if err != nil {
		t.Fatal(err)
	}
	versionID, err := publicationVersionCanonicalID("paper-owner", publicationVersionID(entry.PublicationID, entry.VersionNumber))
	if err != nil {
		t.Fatal(err)
	}
	routeID, err := objectgraph.BuildCanonicalID("choir.public_route", "paper-owner", objectgraph.StableSuffixFromKey(entry.RoutePath))
	if err != nil {
		t.Fatal(err)
	}

	q, args := frontPinSQL(false, pubID, versionID, routeID, entry.RoutePath, entry.VersionNumber)
	plan := te1Plan(t, db, q, args...)
	if strings.Contains(plan, "Seq Scan on og_edges") {
		t.Fatalf("frontPin read query sequentially scans og_edges under non-C collation:\n%s", plan)
	}

	qLock, argsLock := frontPinSQL(true, pubID, versionID, routeID, entry.RoutePath, entry.VersionNumber)
	planLock := te1Plan(t, db, qLock, argsLock...)
	if strings.Contains(planLock, "Seq Scan on og_edges") {
		t.Fatalf("frontPin admission query sequentially scans og_edges under non-C collation:\n%s", planLock)
	}

	edgeQ := publicEventStoryEdgesSQL(false, 1)
	edgePlan := te1Plan(t, db, edgeQ, versionID)
	if strings.Contains(edgePlan, "Seq Scan on og_edges") {
		t.Fatalf("publicEventStories edge query sequentially scans og_edges under non-C collation:\n%s", edgePlan)
	}
	capEdgeQ := publicEventCaptureEdgesSQL(false, 1)
	capEdgePlan := te1Plan(t, db, capEdgeQ, versionID)
	if strings.Contains(capEdgePlan, "Seq Scan on og_edges") {
		t.Fatalf("publicEventCaptures edge query sequentially scans og_edges under non-C collation:\n%s", capEdgePlan)
	}

	// Verify end-to-end functional correctness under non-C collation as well.
	if _, err := f.svc.PutFrontEdition(ctx, a); err != nil {
		t.Fatalf("PutFrontEdition under non-C collation: %v", err)
	}
	page, err := f.svc.ListFrontStories(ctx, 10, "")
	if err != nil {
		t.Fatalf("ListFrontStories under non-C collation: %v", err)
	}
	if page.EditionID != a.EditionID || len(page.Stories) != 3 || page.Stories[0].Rank != 1 || page.Stories[1].Rank != 2 || page.Stories[2].Rank != 0 {
		t.Fatalf("unexpected edition page under non-C collation: edition=%q stories=%d", page.EditionID, len(page.Stories))
	}
}
