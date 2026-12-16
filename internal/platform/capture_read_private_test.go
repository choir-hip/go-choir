package platform

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/guestident"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/sourcegraph"
	"github.com/yusefmosiah/go-choir/internal/sources"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// The by-id capture read serves public captures to any bound guest, as
// before. A capture whose labels are owner-private is served only to a
// host-internal caller or to a guest of the capture's own owner; to anyone
// else the answer is the one for an id that does not exist, so the route does
// not confirm that a private capture exists.
func TestCaptureReadRefusesAnOwnerPrivateCaptureToOtherOwners(t *testing.T) {
	mem := objectgraph.NewMemoryStore()
	svc := objectgraph.NewService(objectgraph.Config{Memory: mem, Durable: mem})
	defer svc.Close()
	h := NewObjectGraphHandler(svc, mem)
	if err := h.ConfigureGuestBinding(fakeGuestLookup{
		"10.200.1.2": {Found: true, UserID: "paper-owner", ComputerID: "computer-paper"},
		"10.200.1.3": {Found: true, UserID: "paper-owner", ComputerID: "computer-paper-2"},
		"10.200.9.9": {Found: true, UserID: "reader-owner", ComputerID: "computer-reader"},
	}); err != nil {
		t.Fatal(err)
	}
	h.ConfigureCaptureBodies(t.TempDir())
	write := func(url string) string {
		items := []sourcegraph.CaptureItem{{Item: sources.Item{ID: url, SourceID: "rss:example", SourceType: sources.SourceTypeRSS,
			Title: "T", Body: "Body text", URL: url, FetchedAt: time.Date(2026, 12, 9, 9, 0, 0, 0, time.UTC)}}}
		raw, _ := json.Marshal(CaptureWriteRequest{OwnerID: "paper-owner", ComputerID: "computer-paper", Items: items})
		req := httptest.NewRequest(http.MethodPost, "/internal/platform/captures", bytes.NewReader(raw))
		req.RemoteAddr = "10.200.1.2:40000"
		rec := httptest.NewRecorder()
		h.HandleCaptures(rec, req)
		var wrote CaptureWriteResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &wrote); rec.Code != http.StatusOK || err != nil || wrote.New != 1 {
			t.Fatalf("write = %d %s", rec.Code, rec.Body)
		}
		return wrote.Captured[0].CaptureID
	}
	publicID := write("https://example.com/public")
	privateID := write("https://example.com/private")
	obj, err := svc.GetObject(t.Context(), privateID)
	if err != nil {
		t.Fatal(err)
	}
	obj.Metadata = types.StampMetadataLabels(obj.Metadata, types.NewLabelSet(types.OwnerPrivateLabel("capture")))
	if err := mem.PutObject(t.Context(), obj); err != nil {
		t.Fatal(err)
	}
	missingID := privateID[:len(privateID)-1] + "0"
	if missingID == privateID {
		missingID = privateID[:len(privateID)-1] + "1"
	}

	read := func(id, from string, mutate func(*http.Request)) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/internal/platform/captures/"+id, nil)
		req.RemoteAddr = from + ":40000"
		if mutate != nil {
			mutate(req)
		}
		rec := httptest.NewRecorder()
		h.HandleCaptureRead(rec, req)
		return rec
	}
	missing := read(missingID, "10.200.9.9", nil)
	if missing.Code != http.StatusNotFound {
		t.Fatalf("setup: a missing id = %d %s, want 404", missing.Code, missing.Body)
	}
	internal := func(r *http.Request) { r.RemoteAddr = "127.0.0.1:40000"; r.Header.Set("X-Internal-Caller", "true") }
	viaProxy := func(owner string) func(*http.Request) {
		return func(r *http.Request) { internal(r); r.Header.Set(guestident.HeaderBoundOwner, owner) }
	}

	// (a) another owner's guest: the answer of a missing id, body for body.
	other := read(privateID, "10.200.9.9", nil)
	if other.Code != http.StatusNotFound || other.Body.String() != missing.Body.String() {
		t.Fatalf("(a) other owner's guest read a private capture: %d %s (missing id answers %d %s)", other.Code, other.Body, missing.Code, missing.Body)
	}
	// (a') the same through the proxy, which relays a guest as host-internal and names the guest's owner.
	if rec := read(privateID, "", viaProxy("reader-owner")); rec.Code != http.StatusNotFound || rec.Body.String() != missing.Body.String() {
		t.Fatalf("(a') other owner's guest through the proxy read a private capture: %d %s", rec.Code, rec.Body)
	}
	// (b) its own owner's guests, either computer, direct or through the proxy.
	for name, rec := range map[string]*httptest.ResponseRecorder{
		"own computer":      read(privateID, "10.200.1.2", nil),
		"owner's other one": read(privateID, "10.200.1.3", nil),
		"through the proxy": read(privateID, "", viaProxy("paper-owner")),
	} {
		if rec.Code != http.StatusOK {
			t.Fatalf("(b) %s: %d %s, want 200", name, rec.Code, rec.Body)
		}
	}
	// (c) a host-internal caller.
	if rec := read(privateID, "", internal); rec.Code != http.StatusOK {
		t.Fatalf("(c) host-internal read = %d %s, want 200", rec.Code, rec.Body)
	}
	// (d) a public capture stays readable by another owner's guest.
	for name, rec := range map[string]*httptest.ResponseRecorder{
		"direct":            read(publicID, "10.200.9.9", nil),
		"through the proxy": read(publicID, "", viaProxy("reader-owner")),
	} {
		if rec.Code != http.StatusOK {
			t.Fatalf("(d) public capture, other owner's guest, %s: %d %s, want 200", name, rec.Code, rec.Body)
		}
	}
	// An unbound caller still gets 403, not a capture.
	if rec := read(privateID, "10.200.5.5", nil); rec.Code != http.StatusForbidden {
		t.Fatalf("unbound caller = %d, want 403", rec.Code)
	}
}

// The edges of the owner predicate: what a trusted caller's header may hold,
// an empty owner on either side, and whitespace.
func TestCaptureReadPrivateOwnerPredicateEdges(t *testing.T) {
	mem := objectgraph.NewMemoryStore()
	svc := objectgraph.NewService(objectgraph.Config{Memory: mem, Durable: mem})
	defer svc.Close()
	h := NewObjectGraphHandler(svc, mem)
	if err := h.ConfigureGuestBinding(fakeGuestLookup{
		"10.200.1.2": {Found: true, UserID: "paper-owner", ComputerID: "computer-paper"},
		"10.200.7.7": {Found: true, UserID: "", ComputerID: "computer-nameless"},
		"10.200.8.8": {Found: true, UserID: " paper-owner ", ComputerID: "computer-spaced"},
	}); err != nil {
		t.Fatal(err)
	}
	h.ConfigureCaptureBodies(t.TempDir())
	items := []sourcegraph.CaptureItem{{Item: sources.Item{ID: "i", SourceID: "rss:example", SourceType: sources.SourceTypeRSS,
		Title: "T", Body: "Body text", URL: "https://example.com/p", FetchedAt: time.Date(2026, 12, 9, 9, 0, 0, 0, time.UTC)}}}
	raw, _ := json.Marshal(CaptureWriteRequest{OwnerID: "paper-owner", ComputerID: "computer-paper", Items: items})
	req := httptest.NewRequest(http.MethodPost, "/internal/platform/captures", bytes.NewReader(raw))
	req.RemoteAddr = "10.200.1.2:40000"
	rec := httptest.NewRecorder()
	h.HandleCaptures(rec, req)
	var wrote CaptureWriteResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &wrote); rec.Code != http.StatusOK || err != nil || wrote.New != 1 {
		t.Fatalf("write = %d %s", rec.Code, rec.Body)
	}
	id := wrote.Captured[0].CaptureID
	obj, err := svc.GetObject(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	obj.Metadata = types.StampMetadataLabels(obj.Metadata, types.NewLabelSet(types.OwnerPrivateLabel("capture")))
	if err := mem.PutObject(t.Context(), obj); err != nil {
		t.Fatal(err)
	}
	read := func(from string, headers ...string) int {
		req := httptest.NewRequest(http.MethodGet, "/internal/platform/captures/"+id, nil)
		req.RemoteAddr = from + ":40000"
		if len(headers) > 0 || from == "" {
			req.RemoteAddr = "127.0.0.1:40000"
			req.Header.Set("X-Internal-Caller", "true")
		}
		for _, v := range headers {
			req.Header.Add(guestident.HeaderBoundOwner, v)
		}
		rec := httptest.NewRecorder()
		h.HandleCaptureRead(rec, req)
		return rec.Code
	}
	// (a) two header values, even when both are the owner's, are refused.
	if code := read("", "paper-owner", "paper-owner"); code != http.StatusNotFound {
		t.Fatalf("(a) two header values = %d, want 404", code)
	}
	if code := read("", ""); code != http.StatusNotFound {
		t.Fatalf("an empty header value = %d, want 404", code)
	}
	// (c) whitespace around the header value and around the bound owner.
	if code := read("", "  paper-owner \t"); code != http.StatusOK {
		t.Fatalf("(c) a padded header value = %d, want 200", code)
	}
	if code := read("10.200.8.8"); code != http.StatusOK {
		t.Fatalf("(c) a guest bound to a padded owner id = %d, want 200", code)
	}

	obj.OwnerID = " paper-owner "
	if err := mem.PutObject(t.Context(), obj); err != nil {
		t.Fatal(err)
	}
	if code := read("", "paper-owner"); code != http.StatusOK {
		t.Fatalf("(c) a capture whose stored owner id is padded = %d, want 200", code)
	}

	// (b) a capture with an empty owner id is read by no guest and no header.
	obj.OwnerID = " "
	if err := mem.PutObject(t.Context(), obj); err != nil {
		t.Fatal(err)
	}
	if code := read("", ""); code != http.StatusNotFound {
		t.Fatalf("(b) empty owner, empty header = %d, want 404", code)
	}
	if code := read("", " "); code != http.StatusNotFound {
		t.Fatalf("(b) empty owner, blank header = %d, want 404", code)
	}
	if code := read("10.200.7.7"); code != http.StatusNotFound {
		t.Fatalf("(b) empty owner, a guest with an empty owner id = %d, want 404", code)
	}
	if code := read("10.200.1.2"); code != http.StatusNotFound {
		t.Fatalf("(b) empty owner, another owner's guest = %d, want 404", code)
	}
}

// K9 Station WM8: cross-owner private capture body isolation.
// GET /internal/platform/captures/bodies/<sha> MUST refuse (404, indistinguishable
// from missing) any bound guest of another owner for ALL blob hashes belonging
// exclusively to an owner-private capture (raw content, extracted text, blocks),
// both direct tap-bound and relayed through the proxy via X-Choir-Bound-Owner,
// as well as any orphan hash on disk not referenced by a live capture.
func TestCaptureBodyRefusesOwnerPrivateBlobsCrossOwner(t *testing.T) {
	mem := objectgraph.NewMemoryStore()
	svc := objectgraph.NewService(objectgraph.Config{Memory: mem, Durable: mem})
	defer svc.Close()
	h := NewObjectGraphHandler(svc, mem)
	if err := h.ConfigureGuestBinding(fakeGuestLookup{
		"10.200.1.2": {Found: true, UserID: "owner-alice", ComputerID: "computer-alice-1"},
		"10.200.1.3": {Found: true, UserID: "owner-alice", ComputerID: "computer-alice-2"},
		"10.200.9.9": {Found: true, UserID: "owner-bob", ComputerID: "computer-bob-1"},
	}); err != nil {
		t.Fatal(err)
	}
	h.ConfigureCaptureBodies(t.TempDir())

	write := func(url, bodyText string) (string, objectgraph.WebCaptureMetadata) {
		t.Helper()
		items := []sourcegraph.CaptureItem{{Item: sources.Item{
			ID: url, SourceID: "rss:example", SourceType: sources.SourceTypeRSS,
			Title: "Title " + url, Body: bodyText, URL: url,
			FetchedAt: time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC),
		}}}
		raw, _ := json.Marshal(CaptureWriteRequest{OwnerID: "owner-alice", ComputerID: "computer-alice-1", Items: items})
		req := httptest.NewRequest(http.MethodPost, "/internal/platform/captures", bytes.NewReader(raw))
		req.RemoteAddr = "10.200.1.2:40000"
		rec := httptest.NewRecorder()
		h.HandleCaptures(rec, req)
		var wrote CaptureWriteResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &wrote); rec.Code != http.StatusOK || err != nil || wrote.New != 1 {
			t.Fatalf("write = %d %s", rec.Code, rec.Body)
		}
		obj, err := svc.GetObject(t.Context(), wrote.Captured[0].CaptureID)
		if err != nil {
			t.Fatal(err)
		}
		meta, err := objectgraph.WebCaptureMetadataFromObject(obj)
		if err != nil {
			t.Fatal(err)
		}
		return obj.CanonicalID, meta
	}

	_, publicMeta := write("https://example.com/public-world", "Public world news body text.")
	privateID, privateMeta := write("https://example.com/private-diary", "TOP-SECRET-ALICE-DIARY-CANARY-99421")
	privObj, err := svc.GetObject(t.Context(), privateID)
	if err != nil {
		t.Fatal(err)
	}
	privObj.Metadata = types.StampMetadataLabels(privObj.Metadata, types.NewLabelSet(types.OwnerPrivateLabel("capture")))
	if err := mem.PutObject(t.Context(), privObj); err != nil {
		t.Fatal(err)
	}
	// Orphan blob written directly on disk with no referencing capture object.
	orphanRef, err := h.captureBodies.PutBody([]byte("ORPHAN-UNREFERENCED-BODY"))
	if err != nil {
		t.Fatal(err)
	}

	readBody := func(blobRef, from string, mutate func(*http.Request)) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/internal/platform/captures/bodies/"+blobRef, nil)
		req.RemoteAddr = from + ":40000"
		if mutate != nil {
			mutate(req)
		}
		rec := httptest.NewRecorder()
		h.HandleCaptureBody(rec, req)
		return rec
	}
	internal := func(r *http.Request) {
		r.RemoteAddr = "127.0.0.1:40000"
		r.Header.Set("X-Internal-Caller", "true")
	}
	viaProxy := func(owner string) func(*http.Request) {
		return func(r *http.Request) {
			internal(r)
			r.Header.Set(guestident.HeaderBoundOwner, owner)
		}
	}

	privateRefs := []string{privateMeta.ContentBlobID, privateMeta.ExtractedTextBlobID, privateMeta.BlocksBlobID}
	for _, ref := range privateRefs {
		if ref == "" {
			continue
		}
		// Cross-owner direct guest MUST get 404.
		if rec := readBody(ref, "10.200.9.9", nil); rec.Code != http.StatusNotFound {
			t.Fatalf("cross-owner direct guest read private body %s: status=%d body=%q", ref, rec.Code, rec.Body)
		}
		// Cross-owner proxy-relayed guest MUST get 404.
		if rec := readBody(ref, "", viaProxy("owner-bob")); rec.Code != http.StatusNotFound {
			t.Fatalf("cross-owner proxy guest read private body %s: status=%d body=%q", ref, rec.Code, rec.Body)
		}
		// Empty bound owner via proxy MUST fail closed (404).
		if rec := readBody(ref, "", viaProxy("")); rec.Code != http.StatusNotFound {
			t.Fatalf("empty bound owner read private body %s: status=%d", ref, rec.Code)
		}
		// Owner's own computers (same + second computer) and via proxy MUST succeed (200).
		for name, rec := range map[string]*httptest.ResponseRecorder{
			"own computer":   readBody(ref, "10.200.1.2", nil),
			"second machine": readBody(ref, "10.200.1.3", nil),
			"via proxy":      readBody(ref, "", viaProxy("owner-alice")),
			"host internal":  readBody(ref, "", internal),
		} {
			if rec.Code != http.StatusOK {
				t.Fatalf("authorized %s read private body %s: status=%d body=%q", name, ref, rec.Code, rec.Body)
			}
		}
	}

	// Orphan body on disk is refused (404) to guests, readable only to host-internal.
	if rec := readBody(orphanRef, "10.200.9.9", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("guest read orphan body: status=%d", rec.Code)
	}
	if rec := readBody(orphanRef, "", internal); rec.Code != http.StatusOK {
		t.Fatalf("host-internal read orphan body: status=%d", rec.Code)
	}

	// Public world capture body remains readable cross-owner (200).
	if rec := readBody(publicMeta.ContentBlobID, "10.200.9.9", nil); rec.Code != http.StatusOK {
		t.Fatalf("cross-owner read public body: status=%d body=%q", rec.Code, rec.Body)
	}
	if rec := readBody(publicMeta.ContentBlobID, "", viaProxy("owner-bob")); rec.Code != http.StatusOK {
		t.Fatalf("cross-owner proxy read public body: status=%d body=%q", rec.Code, rec.Body)
	}
}

// K9 Station WM8 rev2: Real PostgreSQL (dbxtest) test exercising
// ObjectGraphStore.captureBodyReadableBy, including malformed/empty metadata
// rows in og_objects (proving zero PostgreSQL 22P02 / HTTP 500 errors),
// verifying the 3 partial expression indexes exist in pg_indexes, and proving
// strict cross-owner 404 isolation on owner-private capture bodies.
func TestCaptureBodyPostgresGuardedIndexedIsolation(t *testing.T) {
	store, _ := openTestPlatformStore(t)
	ogStore := NewObjectGraphStore(store)
	svc := objectgraph.NewService(objectgraph.Config{Durable: ogStore})
	defer svc.Close()
	h := NewObjectGraphHandler(svc, ogStore)
	if err := h.ConfigureGuestBinding(fakeGuestLookup{
		"10.200.1.2": {Found: true, UserID: "owner-alice", ComputerID: "computer-alice-1"},
		"10.200.9.9": {Found: true, UserID: "owner-bob", ComputerID: "computer-bob-1"},
	}); err != nil {
		t.Fatal(err)
	}
	h.ConfigureCaptureBodies(t.TempDir())

	// Verify the 3 partial expression indexes on og_objects exist in Postgres.
	for _, idxName := range []string{
		"idx_og_objects_capture_content_blob",
		"idx_og_objects_capture_extracted_text_blob",
		"idx_og_objects_capture_blocks_blob",
	} {
		var count int
		if err := store.corpus().QueryRowContext(t.Context(),
			`SELECT COUNT(*) FROM pg_indexes WHERE tablename = 'og_objects' AND indexname = ?`,
			idxName).Scan(&count); err != nil {
			t.Fatalf("query pg_indexes for %s: %v", idxName, err)
		}
		if count != 1 {
			t.Fatalf("expected partial expression index %s in pg_indexes, got count=%d", idxName, count)
		}
	}

	write := func(url, bodyText string) (string, objectgraph.WebCaptureMetadata) {
		t.Helper()
		items := []sourcegraph.CaptureItem{{Item: sources.Item{
			ID: url, SourceID: "rss:example", SourceType: sources.SourceTypeRSS,
			Title: "Title " + url, Body: bodyText, URL: url,
			FetchedAt: time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC),
		}}}
		raw, _ := json.Marshal(CaptureWriteRequest{OwnerID: "owner-alice", ComputerID: "computer-alice-1", Items: items})
		req := httptest.NewRequest(http.MethodPost, "/internal/platform/captures", bytes.NewReader(raw))
		req.RemoteAddr = "10.200.1.2:40000"
		rec := httptest.NewRecorder()
		h.HandleCaptures(rec, req)
		var wrote CaptureWriteResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &wrote); rec.Code != http.StatusOK || err != nil || wrote.New != 1 {
			t.Fatalf("write = %d %s", rec.Code, rec.Body)
		}
		obj, err := svc.GetObject(t.Context(), wrote.Captured[0].CaptureID)
		if err != nil {
			t.Fatal(err)
		}
		meta, err := objectgraph.WebCaptureMetadataFromObject(obj)
		if err != nil {
			t.Fatal(err)
		}
		return obj.CanonicalID, meta
	}

	_, publicMeta := write("https://example.com/pg-public", "PG public world capture body")
	privateID, privateMeta := write("https://example.com/pg-private", "PG-PRIVATE-ALICE-CANARY-7731")
	privObj, err := svc.GetObject(t.Context(), privateID)
	if err != nil {
		t.Fatal(err)
	}
	privObj.Metadata = types.StampMetadataLabels(privObj.Metadata, types.NewLabelSet(types.OwnerPrivateLabel("capture")))
	if err := ogStore.PutObject(t.Context(), privObj); err != nil {
		t.Fatal(err)
	}

	// Insert malformed-JSON and empty-metadata choir.web_capture rows directly
	// into og_objects (including one containing the target blobRef substring in
	// broken JSON) to prove pg_input_is_valid prevents PostgreSQL 22P02 / HTTP 500!
	now := time.Now().UTC()
	for i, badMeta := range []string{
		"{broken-json",
		"",
		`{"content_blob_id":"` + privateMeta.ContentBlobID + `", broken`,
	} {
		cid := "obj:choir.web_capture:owner-alice:malformed-" + string(rune('a'+i))
		if _, err := store.corpus().ExecContext(t.Context(),
			`INSERT INTO og_objects (canonical_id, object_kind, owner_id, computer_id, version_id, content_hash, body, body_ref, body_size, metadata, created_at, updated_at, tombstone, superseded_by)
			 VALUES (?, 'choir.web_capture', 'owner-alice', 'computer-alice-1', '', 'sha256:0', NULL, '', 0, ?, ?, ?, FALSE, '')`,
			cid, badMeta, now, now); err != nil {
			t.Fatalf("insert malformed row %d: %v", i, err)
		}
	}

	readBody := func(blobRef, from string, mutate func(*http.Request)) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/internal/platform/captures/bodies/"+blobRef, nil)
		req.RemoteAddr = from + ":40000"
		if mutate != nil {
			mutate(req)
		}
		rec := httptest.NewRecorder()
		h.HandleCaptureBody(rec, req)
		return rec
	}
	internal := func(r *http.Request) {
		r.RemoteAddr = "127.0.0.1:40000"
		r.Header.Set("X-Internal-Caller", "true")
	}
	viaProxy := func(owner string) func(*http.Request) {
		return func(r *http.Request) {
			internal(r)
			r.Header.Set(guestident.HeaderBoundOwner, owner)
		}
	}

	for _, ref := range []string{privateMeta.ContentBlobID, privateMeta.ExtractedTextBlobID, privateMeta.BlocksBlobID} {
		if ref == "" {
			continue
		}
		// Cross-owner direct & proxy MUST return 404 (NEVER 500 and NEVER 200!).
		if rec := readBody(ref, "10.200.9.9", nil); rec.Code != http.StatusNotFound {
			t.Fatalf("pg cross-owner direct guest private body %s: status=%d body=%q, want 404", ref, rec.Code, rec.Body)
		}
		if rec := readBody(ref, "", viaProxy("owner-bob")); rec.Code != http.StatusNotFound {
			t.Fatalf("pg cross-owner proxy guest private body %s: status=%d body=%q, want 404", ref, rec.Code, rec.Body)
		}
		// Owner's own guest, proxy, and host-internal MUST return 200.
		if rec := readBody(ref, "10.200.1.2", nil); rec.Code != http.StatusOK {
			t.Fatalf("pg own guest private body %s: status=%d body=%q, want 200", ref, rec.Code, rec.Body)
		}
		if rec := readBody(ref, "", viaProxy("owner-alice")); rec.Code != http.StatusOK {
			t.Fatalf("pg own proxy private body %s: status=%d body=%q, want 200", ref, rec.Code, rec.Body)
		}
		if rec := readBody(ref, "", internal); rec.Code != http.StatusOK {
			t.Fatalf("pg host-internal private body %s: status=%d body=%q, want 200", ref, rec.Code, rec.Body)
		}
	}

	// Public capture body stays readable cross-owner (200) without 500 despite malformed rows.
	if rec := readBody(publicMeta.ContentBlobID, "10.200.9.9", nil); rec.Code != http.StatusOK {
		t.Fatalf("pg cross-owner public body: status=%d body=%q, want 200", rec.Code, rec.Body)
	}
}
