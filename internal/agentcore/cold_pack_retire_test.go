package agentcore

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/coldpack"
	ce "github.com/yusefmosiah/go-choir/internal/computerevent"
	og "github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/server"
	"github.com/yusefmosiah/go-choir/internal/store"
)

// Failures: forged host, partial application of malformed input, stale
// comparison deleting a newer version, orphan bodies/keys or warm relations.
func TestInternalStorageRetireColdPack(t *testing.T) {
	t.Setenv(server.EnvGuestTrustLoopback, "")
	rt := telemetryRuntime(t, "pc")
	h := &APIHandler{rt: rt}
	ctx := t.Context()
	call := func(method, peer, body string, want int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, "/internal/runtime/storage/retire-cold-pack", strings.NewReader(body))
		r.RemoteAddr = peer
		r.Header.Set("X-Internal-Caller", "true")
		w := httptest.NewRecorder()
		h.HandleInternalStorageRetireColdPack(w, r)
		if w.Code != want {
			t.Fatalf("got %d want %d: %s", w.Code, want, w.Body.String())
		}
		return w
	}
	const host = "192.0.2.1:8080"
	call("POST", "127.0.0.1:1234", "{}", 403)
	call("GET", host, "{}", 405)
	h = nil
	call("POST", host, "{}", 503)
	h = &APIHandler{rt: rt}
	put := func(o og.Object) {
		t.Helper()
		raw, err := json.Marshal(o)
		if err != nil {
			t.Fatal(err)
		}
		if err := rt.store.AppendProjectionOps(ctx, []ce.ProjectionOp{{Kind: ce.ProjectionOpObject, CanonicalID: o.CanonicalID, Body: raw}}); err != nil {
			t.Fatal(err)
		}
	}

	var batches []ce.ColdPackRetireProjection
	for _, kind := range []string{"choir.source_ref", "choir.wm_backing"} {
		var objects []og.Object
		for _, id := range []string{"a", "b"} {
			at := time.Unix(123, 0).UTC()
			o := og.Object{ObjectKind: og.ObjectKind(kind), OwnerID: "o", ComputerID: "pc", VersionID: "v", Metadata: []byte(`{"doc_id":"doc"}`), Body: []byte(`{"source_id":"s","event_id":"e"}`), CreatedAt: at, UpdatedAt: at}
			o.CanonicalID, _ = og.BuildCanonicalID(o.ObjectKind, "o", id)
			o.ContentHash = og.ContentHash(o.ObjectKind, o.Body, o.Metadata)
			put(o)
			objects = append(objects, o)
			if kind == "choir.wm_backing" {
				break
			}
			if id == "b" {
				o.VersionID = "new"
				put(o)
			}
		}
		pack, m, err := coldpack.BuildPack(objects, "head")
		if err != nil {
			t.Fatal(err)
		}
		verified, err := coldpack.VerifyPack(bytes.NewReader(pack), m)
		if err != nil {
			t.Fatal(err)
		}
		manifest, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		b := ce.ColdPackRetireProjection{
			ComputerID: m.ComputerID, OwnerID: m.OwnerID, ObjectKind: kind, PackID: m.PackID,
			ManifestSHA256: fmt.Sprintf("%x", sha256.Sum256(manifest)), UncompressedSHA256: m.UncompressedSHA256,
			CanonicalIDsSHA256: m.CanonicalIDsSHA256, ProofVersion: ce.ColdPackRetireProofVersion,
		}
		for _, o := range verified {
			b.Items = append(b.Items, ce.ColdPackRetireItem{CanonicalID: o.CanonicalID, VersionID: o.VersionID, ContentHash: o.ContentHash})
		}
		batches = append(batches, b)
	}
	encode := func(id string, bs []ce.ColdPackRetireProjection) string {
		raw, err := json.Marshal(retireColdPackRequest{ComputerID: id, Batches: bs})
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	body := encode("pc", batches)
	many := make([]ce.ColdPackRetireProjection, 65)
	for i := range many {
		many[i] = batches[0]
	}
	for _, bad := range []string{body + "{}", body + "!", body[:len(body)-1] + ",\"unknown\":1}", body + strings.Repeat(" ", 4<<20), encode("pc", many), encode("pc", batches[:0]), encode("", batches), encode("other", batches)} {
		call("POST", host, bad, 400)
	}
	for _, field := range []*string{&batches[1].ComputerID, &batches[1].ObjectKind, &batches[1].ManifestSHA256} {
		old := *field
		*field = "other"
		call("POST", host, encode("pc", batches), 400)
		*field = old
	}
	other := batches[0]
	other.ComputerID = "other"
	call("POST", host, encode("other", []ce.ColdPackRetireProjection{other}), 400)
	// Even without runtime configuration the tape owns its own scope.
	h = &APIHandler{rt: &Runtime{store: rt.store}}
	call("POST", host, encode("other", []ce.ColdPackRetireProjection{other}), 400)
	h = &APIHandler{rt: rt}
	// Keep physical IDs to detect orphan bodies after the header disappears.
	bodyIDs := map[string]int64{}
	for _, b := range batches {
		for _, item := range b.Items {
			var id int64
			if err := rt.store.ReadDB().QueryRow("SELECT obj_id FROM og_objects WHERE canonical_id=?", item.CanonicalID).Scan(&id); err != nil {
				t.Fatal(err)
			}
			bodyIDs[item.CanonicalID] = id
		}
	}
	rows := func(table, id string) int {
		t.Helper()
		var n int
		q := "SELECT count(*) FROM " + table + " WHERE canonical_id=?"
		var key any = id
		if table == "og_bodies" {
			q = "SELECT count(*) FROM og_bodies WHERE obj_id=?"
			key = bodyIDs[id]
		}
		if err := rt.store.ReadDB().QueryRow(q, key).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	snapshot := func(want int) {
		t.Helper()
		s, err := rt.store.WorldMachine("o", "pc").Snapshot(ctx)
		if err != nil || len(s.Backings) != want {
			t.Fatalf("want %d backings, got %+v, %v", want, s, err)
		}
	}
	snapshot(1)
	tables := []string{"og_objects", "og_bodies", "og_key_index"}
	for _, table := range tables {
		if rows(table, batches[0].Items[0].CanonicalID) == 0 {
			t.Fatal("missing before apply", table)
		}
	}
	w := call("POST", host, body, 200)
	var report store.RetireColdPackReport
	if err := json.Unmarshal(w.Body.Bytes(), &report); err != nil || report.Batches != 2 || report.CandidateItems != 3 || report.ReclaimedPages < 0 {
		t.Fatal(report, err)
	}
	snapshot(0)
	for _, table := range tables {
		for _, b := range batches {
			if rows(table, b.Items[0].CanonicalID) != 0 {
				t.Fatal("retained", table, b.ObjectKind)
			}
		}
		if rows(table, batches[0].Items[1].CanonicalID) == 0 {
			t.Fatal("lost changed version", table)
		}
	}
}
