package store

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/texturedoc"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// Failure list (written before the fix, from the Paper on 2026-12-24, where the
// drain logged "0 ops in 1 passes in 7.55s" and stopped for a day):
//  1. A pass whose revisions are all spared ends the drain, although later
//     documents qualify.
//  2. A store whose revisions are all spared is scanned to the end every wake.
//  3. The console says that nothing was retired and not why, or it prints an
//     id, stored text or a stored key.
//  4. One pass verifies more revisions than its ops hold, and the scan has
//     moved past the rest.
//  5. One ref without a document key makes every pass repeat the same refusal.
//  6. The stop word lies: a shutdown reads as an error, a missing key as the end.
//  7. A row a writer could have written, whose id moved with its metadata, is
//     only "ref_identity", or a time difference is not named.

func captureRetireLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	return &buf
}

func setRetirePassSize(t *testing.T, perOp, maxOps, docs int) {
	t.Helper()
	a, b, c, d := textureSourceSetRetireRevisionsPerOp, textureSourceSetRetireMaxOps, textureSourceSetRetireDocumentsPerOp, textureSourceSetRetireDocumentsPerPass
	textureSourceSetRetireRevisionsPerOp, textureSourceSetRetireMaxOps, textureSourceSetRetireDocumentsPerOp, textureSourceSetRetireDocumentsPerPass = perOp, maxOps, docs, docs*maxOps
	t.Cleanup(func() {
		textureSourceSetRetireRevisionsPerOp, textureSourceSetRetireMaxOps, textureSourceSetRetireDocumentsPerOp, textureSourceSetRetireDocumentsPerPass = a, b, c, d
	})
}

func setRetireBarrenPasses(t *testing.T, n int) {
	t.Helper()
	old := textureSourceSetRetireBarrenPasses
	textureSourceSetRetireBarrenPasses = n
	t.Cleanup(func() { textureSourceSetRetireBarrenPasses = old })
}

// seedDrainDocs seeds spared documents that sort first, then good ones.
func seedDrainDocs(t *testing.T, spared, good int) (*Store, string, string) {
	t.Helper()
	h, start, caller := newTextureRetireHarness(t)
	s := h.live
	a := projectedEntity("src-a", "https://example.com/a")
	for i := 0; i < spared+good; i++ {
		doc := fmt.Sprintf("doc-b-good-%02d", i)
		if i < spared {
			doc = fmt.Sprintf("doc-a-spared-%02d", i)
		}
		textureRetireSeedRevisionScoped(t, s, start.OwnerID, start.ComputerID, doc, "rev-"+doc, caller.RunID, "Text.",
			[]texturedoc.SourceEntity{a}, []string{"src-a"})
	}
	if _, err := s.db.ExecContext(context.Background(), `UPDATE og_bodies SET body = CAST(json_set(CAST(body AS TEXT), '$.metadata.private_stored_key', 'private stored text') AS BLOB)
		WHERE obj_id IN (SELECT obj_id FROM og_objects WHERE object_kind = 'choir.source_ref' AND json_extract(metadata, '$.doc_id') LIKE 'doc-a-spared-%')`); err != nil {
		t.Fatal(err)
	}
	validateTextureRetireDerivedKeys(t, s)
	return s, start.OwnerID, start.ComputerID
}

func TestTextureSourceSetDrainContinuesPastSparedPasses(t *testing.T) {
	withRetireKnobs(t)
	setRetirePassSize(t, 1, 1, 1)
	s, owner, computer := seedDrainDocs(t, 3, 2)
	out := captureRetireLog(t)
	ops, _, err := s.RetireTextureSourceSetsBacklog(context.Background(), time.Now().UTC(), time.Millisecond, nil)
	if err != nil || ops != 2 {
		t.Fatalf("drain = %d ops, %v; want the 2 documents after the 3 spared ones", ops, err)
	}
	if refs, _ := sourceRowCount(t, s, owner, computer); refs != 3 {
		t.Fatalf("%d refs left, want the 3 spared", refs)
	}
	line := out.String()
	if !strings.Contains(line, "drain stopped=end") || !strings.Contains(line, "scanned=5 retired=2 spared=ref_field_metadata:3\n") {
		t.Fatalf("the drain line does not say what happened:\n%s", line)
	}
	if strings.Contains(line, "private") || strings.Contains(line, "doc-a-spared") || strings.Contains(line, owner) {
		t.Fatalf("the drain line carries stored content:\n%s", line)
	}
}

func TestTextureSourceSetDrainStopsAfterBarrenPasses(t *testing.T) {
	withRetireKnobs(t)
	setRetirePassSize(t, 1, 1, 1)
	setRetireBarrenPasses(t, 2)
	s, _, _ := seedDrainDocs(t, 3, 1)
	out := captureRetireLog(t)
	ops, passes, err := s.RetireTextureSourceSetsBacklog(context.Background(), time.Now().UTC(), time.Millisecond, nil)
	if err != nil || ops != 0 || passes != 2 || !strings.Contains(out.String(), "stopped=barren") {
		t.Fatalf("first wake = %d ops in %d passes, %v\n%s", ops, passes, err, out)
	}
	// The next wake goes on from there and reaches the document that qualifies.
	if ops, _, err = s.RetireTextureSourceSetsBacklog(context.Background(), time.Now().UTC(), time.Millisecond, nil); err != nil || ops != 1 {
		t.Fatalf("second wake = %d ops, %v; want 1", ops, err)
	}
}

func TestTextureSourceSetPassAppendsEveryVerifiedRevision(t *testing.T) {
	withRetireKnobs(t)
	setRetirePassSize(t, 3, 2, 2)
	h, start, caller := newTextureRetireHarness(t)
	s := h.live
	a := projectedEntity("src-a", "https://example.com/a")
	// Six revisions fill two ops of three by count, but these documents pack
	// into three: 2+1, 1+1, 1.
	n := 0
	for i, revs := range []int{2, 2, 1, 1} {
		for j := 0; j < revs; j++ {
			n++
			textureRetireSeedRevisionScoped(t, s, start.OwnerID, start.ComputerID, fmt.Sprintf("doc-%d", i), fmt.Sprintf("rev-%d-%d", i, j),
				caller.RunID, "Text.", []texturedoc.SourceEntity{a}, []string{"src-a"})
		}
	}
	validateTextureRetireDerivedKeys(t, s)
	pass, err := s.retireTextureSourceSetsPass(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	total := pass.revisions
	if pass.scanned != pass.revisions || pass.ops <= 2 {
		t.Fatalf("the scan passed %d verified revisions and %d were retired in %d ops (of %d); want all it passed, in more than the 2 full ops", pass.scanned, pass.revisions, pass.ops, n)
	}
	// Two ops of two documents scan at most four documents, so one more pass
	// may be needed for the rest; none may be lost.
	for i := 0; i < 3 && total < n; i++ {
		if pass, err = s.retireTextureSourceSetsPass(context.Background()); err != nil {
			t.Fatal(err)
		}
		total += pass.revisions
	}
	if refs, _ := sourceRowCount(t, s, start.OwnerID, start.ComputerID); total != n || refs != 0 {
		t.Fatalf("%d of %d revisions retired, %d refs left", total, n, refs)
	}
}

func TestTextureSourceSetDrainStopsAtOnceOnANullDocKey(t *testing.T) {
	withRetireKnobs(t)
	setRetirePassSize(t, 1, 1, 1)
	s, _, _ := seedDrainDocs(t, 0, 3)
	if _, err := s.db.ExecContext(context.Background(), `UPDATE og_key_index SET key_value = NULL, derive_ok = 0
		WHERE key_name = 'source_ref.doc_id' AND key_value = 'doc-b-good-02'`); err != nil {
		t.Fatal(err)
	}
	out := captureRetireLog(t)
	ops, passes, err := s.RetireTextureSourceSetsBacklog(context.Background(), time.Now().UTC(), time.Millisecond, nil)
	if err != nil || ops != 0 || passes != 1 || !strings.Contains(out.String(), "stopped=null_doc_key ") || !strings.Contains(out.String(), "spared=null_doc_key:1") {
		t.Fatalf("drain = %d ops in %d passes, %v\n%s", ops, passes, err, out)
	}
}

func TestTextureRetireSpareReasonsNameTheCause(t *testing.T) {
	at := time.Date(2026, 12, 1, 12, 0, 0, 123456789, time.UTC)
	meta := func(kv string) json.RawMessage { return json.RawMessage(`{"schema_version":"v"` + kv + `}`) }
	ref := TextureSourceRefGraphRecord{Metadata: meta(""), CreatedAt: at, ContentHash: "h"}
	ent := TextureSourceEntityGraphRecord{Metadata: meta(""), CreatedAt: at, ContentHash: "h", Body: []byte("b")}
	refWith := func(f func(*TextureSourceRefGraphRecord)) TextureSourceRefGraphRecord { r := ref; f(&r); return r }
	entWith := func(f func(*TextureSourceEntityGraphRecord)) TextureSourceEntityGraphRecord {
		r := ent
		f(&r)
		return r
	}
	rev := types.Revision{OwnerID: "o", ComputerID: "c", DocID: "d", RevisionID: "r", CreatedAt: at,
		BodyDoc: json.RawMessage(`{"a":"plain"}`), SourceEntities: json.RawMessage(`[{"a":"plain"}]`)}
	aliased := json.RawMessage(`["obj:choir.source_entity:o:sha256-` + strings.Repeat("a", 64) + `"]`)
	revWith := func(f func(*types.Revision)) types.Revision { r := rev; f(&r); return r }
	for _, tc := range []struct {
		want, got textureRetireSpareReason
	}{
		{"ref_field_metadata_created_run_id", textureRetireRefFieldReason(refWith(func(r *TextureSourceRefGraphRecord) { r.Metadata = meta(`,"created_run_id":"x"`) }), ref)},
		{"ref_field_metadata_undecodable", textureRetireRefFieldReason(refWith(func(r *TextureSourceRefGraphRecord) { r.Metadata = nil }), ref)},
		{"ref_field_created_at_subsecond", textureRetireRefFieldReason(refWith(func(r *TextureSourceRefGraphRecord) { r.CreatedAt = at.Truncate(time.Second) }), ref)},
		{"ref_field_created_at", textureRetireRefFieldReason(refWith(func(r *TextureSourceRefGraphRecord) { r.CreatedAt = at.Add(time.Hour) }), ref)},
		{"ref_field_content_hash", textureRetireRefFieldReason(refWith(func(r *TextureSourceRefGraphRecord) { r.ContentHash = "x" }), ref)},
		{"ref_field_revision", textureRetireRefFieldReason(refWith(func(r *TextureSourceRefGraphRecord) { r.DocID = "x" }), ref)},
		{"ref_field_identity", textureRetireRefFieldReason(refWith(func(r *TextureSourceRefGraphRecord) { r.CanonicalID = "x" }), ref)},
		{"ref_field_version", textureRetireRefFieldReason(refWith(func(r *TextureSourceRefGraphRecord) { r.VersionID = "x" }), ref)},
		{"entity_field_version", textureRetireEntityFieldReason(entWith(func(r *TextureSourceEntityGraphRecord) { r.VersionID = "x" }), ent)},
		{"entity_field_metadata_evidence", textureRetireEntityFieldReason(entWith(func(r *TextureSourceEntityGraphRecord) { r.Metadata = meta(`,"evidence":{}`) }), ent)},
		{"entity_field_body", textureRetireEntityFieldReason(entWith(func(r *TextureSourceEntityGraphRecord) { r.Body = nil }), ent)},
		{"replay_ids", textureRetireReplayReason(rev, " padded")},
		{"replay_body_doc", textureRetireReplayReason(revWith(func(r *types.Revision) { r.BodyDoc = aliased }), "run")},
		{"replay_source_entities", textureRetireReplayReason(revWith(func(r *types.Revision) { r.SourceEntities = aliased }), "run")},
	} {
		if tc.got != tc.want {
			t.Errorf("reason = %q, want %q", tc.got, tc.want)
		}
	}
	if !textureSourceSetRetireReplaySafe(rev, "run") {
		t.Error("the plain revision is not replay safe, so the replay cases prove nothing")
	}
	if got := formatTextureRetireSpared(map[textureRetireSpareReason]int{"b": 1, "a": 1, "c": 2}); got != "c:2,a:1,b:1" {
		t.Errorf("formatted %q", got)
	}
}

// Rows as the writers wrote them: the object id follows the metadata, and a
// turn's rows carry the caller's time while its revision carries the store's.
func TestTextureRetireNamesTheFieldOfWriterMadeRows(t *testing.T) {
	h, start, caller := newTextureRetireHarness(t)
	at := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	rev, graph := textureRetireSeedRevisionScoped(t, h.live, start.OwnerID, start.ComputerID, "doc-w", "rev-w", caller.RunID, "Text.",
		[]texturedoc.SourceEntity{projectedEntity("src-a", "https://example.com/a")}, []string{"src-a"})
	revObj, err := lifecycleObject(ogKindTexRev, start.OwnerID, start.ComputerID, rev.RevisionID, rev, lifecycleMetadata("revision_id", rev.RevisionID, start.ComputerID, rev.TrajectoryID, 1), at, at)
	if err != nil {
		t.Fatal(err)
	}
	reason := func(earlier bool, change func(*TextureSourceRefGraphRecord)) textureRetireSpareReason {
		rec := graph.SourceRefs[0]
		change(&rec)
		id, err := lifecycleSourceGraphCanonicalID(TextureSourceRefObjectKind, rec.OwnerID, rec.ComputerID, rec.CanonicalID+"\x00"+rec.VersionID)
		if err != nil {
			t.Fatal(err)
		}
		run := caller.RunID
		_, got := textureSourceSetRetirePrepareRecords(revObj, rev, []struct {
			ObjectID string
			Metadata json.RawMessage
			Record   TextureSourceRefGraphRecord
			Err      error
		}{{ObjectID: id, Record: rec, Metadata: revObj.Metadata}}, nil, &run, earlier)
		return got
	}
	for want, change := range map[textureRetireSpareReason]func(*TextureSourceRefGraphRecord){
		"ref_field_created_at_subsecond": func(r *TextureSourceRefGraphRecord) { r.CreatedAt = r.CreatedAt.Add(-40 * time.Millisecond) },
		"ref_field_metadata_evidence": func(r *TextureSourceRefGraphRecord) {
			var m map[string]any
			if json.Unmarshal(r.Metadata, &m) != nil {
				t.Fatal("metadata")
			}
			m["evidence"] = "x"
			raw, _ := json.Marshal(m)
			r.Metadata, r.VersionID = raw, strings.Repeat("0", 64)
		},
		"ref_identity": func(r *TextureSourceRefGraphRecord) { r.CanonicalID += "0" },
	} {
		if got := reason(false, change); got != want {
			t.Errorf("reason = %q, want %q", got, want)
		}
	}
	// A ref that differs in its metadata misses the object id lookup; an excused
	// time must not be named in place of what refused it.
	if got := reason(true, func(r *TextureSourceRefGraphRecord) {
		r.CreatedAt, r.DisplayMode, r.VersionID = r.CreatedAt.Add(-time.Minute), "expanded_ref", strings.Repeat("0", 64)
	}); got != "ref_field_content_hash" && got != "ref_field_display_mode" {
		t.Errorf("an earlier ref that differs elsewhere: reason = %q", got)
	}
	// With the op's flag only an earlier time gets past the time check (and is
	// then refused here for its outer metadata, which this row does not have).
	for want, at := range map[textureRetireSpareReason]time.Time{
		"ref_outer_metadata":             rev.CreatedAt.Add(-time.Minute),
		"ref_field_created_at_subsecond": rev.CreatedAt.Add(time.Millisecond),
		"ref_field_created_at":           {},
	} {
		if got := reason(true, func(r *TextureSourceRefGraphRecord) { r.CreatedAt = at }); got != want {
			t.Errorf("row at %v: reason = %q, want %q", at, got, want)
		}
	}
}

func TestTextureSourceSetDrainSaysCanceledOnShutdown(t *testing.T) {
	withRetireKnobs(t)
	setRetirePassSize(t, 1, 1, 1)
	s, _, _ := seedDrainDocs(t, 2, 0)
	out := captureRetireLog(t)
	ctx, cancel := context.WithCancel(context.Background())
	ready := func() bool { cancel(); return true }
	if _, _, err := s.RetireTextureSourceSetsBacklog(ctx, time.Now().UTC(), time.Millisecond, ready); err == nil || !strings.Contains(out.String(), "stopped=canceled ") {
		t.Fatalf("err = %v\n%s", err, out)
	}
}
