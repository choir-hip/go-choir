package sourcegraph

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/outlet"
	"github.com/yusefmosiah/go-choir/internal/sources"
)

// Failure list for the attribution writer, pure and memory-store half (G2a
// commit 2; docs/design/graph-attribution-edges-2026-12-09.md sections 2 to 4
// and 6, section 8 tests 2, 5, 6, 8, 16, 18, 19, 20, 21; and the orchestrator's
// binding rule that the writer can never fail or slow a capture). The
// Postgres half is internal/platform/attribution_writer_test.go. Each clause
// names the change that turns its test red.
//
//  R1 Resolve decides the source side and the publisher side apart: a forged,
//     custom:, read, malformed or 300-byte id makes no registered source but
//     the address still resolves (drop the registry lookup; gate the publisher
//     on source status). TestResolveSourceStatusIsSeparateFromThePublisher.
//  R2 An original row with an address on another host reads host_mismatch; a
//     relay, aggregator or mixed row on its own host reads relay_own_host; a
//     Telegram row with a t.me address reads platform_host (drop a rule;
//     exempt mixed). TestResolvePublisherRules.
//  R3 An address with no key is unknown with its reason and has no publisher
//     key or kind (resolve a key anyway). TestResolveNoKeyIsUnknownWithItsReason.
//  R4 The paper's own key is resolved with own true (drop the own rule).
//     TestResolveOwnPaperKey.
//  R5 The resolution records every input; Resolve fed the stored inputs returns
//     the stored decision, and a changed registry row changes nothing already
//     written (record only the row id). TestResolveIsReproducibleFromItsStoredInputs.
//  R6 Validate refuses resolved without a key or key kind, unknown without a
//     reason, and an empty capture id, address, versions or valid_at (drop a
//     check). TestAttributionValidate.
//  W1 An attribution failure at the resolution insert, a node insert or an edge
//     insert is counted and never returned: the capture is written and the
//     call returns no error (return the error; abort the item). The reader
//     tolerates the gap. TestAttributionFailureNeverFailsTheCapture.
//  W2 A capture the metadata check refuses writes no attribution row and fails
//     exactly as before (the step moved below the resolution insert, or the
//     writer swallows the refusal). TestARefusedCaptureWritesNoAttributionRow.
//  W3 A repeated capture writes nothing (the step moved above the lookup).
//     TestARepeatedCaptureWritesNothingNew.
//  W4 valid_at equals the capture's stored fetched_at string (taken from
//     cfg.Now). TestValidAtIsTheCapturesFetchedAt.
//  X1 ReadAttribution: no resolution is not_attributed, a store error is an
//     error, never not_attributed (map every error to absence); the paper's key
//     reads own after the base URL changes (trust the stored flag only); a
//     source id that differs from the capture's reads disagreement (drop the
//     comparison). TestReadAttribution*.

func regRows() *sources.Registry {
	return &sources.Registry{Sources: []sources.Source{
		{ID: "rss:orig", URL: "https://www.example.com/feed.xml", RelayKind: sources.RelayKindOriginal},
		{ID: "rss:agg", URL: "https://news.agg.org/rss", RelayKind: sources.RelayKindAggregator},
		{ID: "rss:mixed", URL: "https://mixed.org/rss", RelayKind: sources.RelayKindMixed},
		{ID: "rss:relay", URL: "https://relay.net/rss", RelayKind: sources.RelayKindRelay},
		{ID: "tg:chan", URL: "https://t.me/s/chan", RelayKind: sources.RelayKindRelay},
	}}
}

func testInput(sourceID, address string, reg *sources.Registry) ResolveInput {
	in := ResolveInput{CaptureID: "obj:cap", Address: address, SourceID: sourceID, PaperKey: "paper.example",
		RegistryHash: reg.Hash(), KeyFuncVersion: outlet.KeyFuncVersion,
		RecordedAt: "2026-12-09T10:00:00Z", ValidAt: "2026-12-09T09:59:00Z"}
	if row, ok := reg.Lookup(sourceID); ok {
		in.Registered = &RegisteredSource{URL: row.URL, RelayKind: row.RelayKind}
	}
	return in
}

func TestResolveSourceStatusIsSeparateFromThePublisher(t *testing.T) {
	reg := regRows()
	long := strings.Repeat("a", 300)
	for _, c := range []struct {
		id, status string
	}{
		{"rss:orig", "registered"}, {"rss:forged", "unregistered"}, {"custom:mine", "owner_claimed"},
		{"web:read", "read"}, {long, "malformed"}, {"has space", "malformed"}, {"", "malformed"},
	} {
		got := Resolve(testInput(c.id, "https://example.com/a", reg))
		if got.SourceStatus != c.status {
			t.Errorf("id %.20q: source_status = %q, want %q", c.id, got.SourceStatus, c.status)
		}
		if got.Resolution != "resolved" || got.PublisherKey != "example.com" {
			t.Errorf("id %.20q: publisher side = %q %q, want resolved example.com (source status must not gate it)", c.id, got.Resolution, got.PublisherKey)
		}
		if c.status != "registered" && (got.SourceURL != "" || got.RelayKind != "" || got.SourceKey != "") {
			t.Errorf("id %.20q: unregistered source carries registry fields: %+v", c.id, got)
		}
		if len(got.SourceIDClaimed) > 128 {
			t.Errorf("claimed id is %d bytes, want at most 128", len(got.SourceIDClaimed))
		}
		if err := got.Validate(); err != nil {
			t.Errorf("id %.20q: %v", c.id, err)
		}
	}
	got := Resolve(testInput("rss:orig", "https://example.com/a", reg))
	if got.RelayKind != "original" || got.SourceURL != "https://www.example.com/feed.xml" || got.SourceKey != "example.com" {
		t.Errorf("registered row fields = %+v", got)
	}
}

func TestResolvePublisherRules(t *testing.T) {
	reg := regRows()
	for _, c := range []struct {
		name, id, addr, resolution, reason string
	}{
		{"original on another host", "rss:orig", "https://other.org/a", "unknown", "host_mismatch"},
		{"original on its host", "rss:orig", "https://example.com/a", "resolved", ""},
		{"relay own host", "rss:relay", "https://relay.net/a", "unknown", "relay_own_host"},
		{"aggregator own host", "rss:agg", "https://agg.org/a", "unknown", "relay_own_host"},
		{"mixed own host", "rss:mixed", "https://mixed.org/a", "unknown", "relay_own_host"},
		{"aggregator elsewhere", "rss:agg", "https://story.org/a", "resolved", ""},
		{"telegram address", "tg:chan", "https://t.me/chan/1", "unknown", "platform_host"},
	} {
		got := Resolve(testInput(c.id, c.addr, reg))
		if got.Resolution != c.resolution || got.Reason != c.reason {
			t.Errorf("%s: %q %q, want %q %q", c.name, got.Resolution, got.Reason, c.resolution, c.reason)
		}
	}
}

func TestResolveNoKeyIsUnknownWithItsReason(t *testing.T) {
	reg := regRows()
	for addr, reason := range map[string]string{
		"https://bit.ly/x": "shortener", "https://x.com/someone/status/1": "platform_host",
		"https://news.ycombinator.com/item?id=1": "aggregator_host", "https://feedburner.com/x": "feed_proxy",
		"https://127.0.0.1/x": "bad_address", "https://r.jina.ai/not-a-url": "proxy_unresolved",
	} {
		got := Resolve(testInput("rss:forged", addr, reg))
		if got.Resolution != "unknown" || got.Reason != reason || got.PublisherKey != "" || got.KeyKind != "" || got.Own {
			t.Errorf("%s: %+v, want unknown %s with no key", addr, got, reason)
		}
		if err := got.Validate(); err != nil {
			t.Errorf("%s: %v", addr, err)
		}
	}
}

func TestResolveOwnPaperKey(t *testing.T) {
	got := Resolve(testInput("rss:forged", "https://paper.example/story/1", regRows()))
	if got.Resolution != "resolved" || !got.Own || got.PublisherKey != "paper.example" || got.PaperKey != "paper.example" {
		t.Fatalf("own address = %+v", got)
	}
	if other := Resolve(testInput("rss:forged", "https://example.com/a", regRows())); other.Own {
		t.Fatalf("another host is own: %+v", other)
	}
}

func TestResolveIsReproducibleFromItsStoredInputs(t *testing.T) {
	reg := regRows()
	stored := Resolve(testInput("rss:orig", "https://example.com/a", reg))
	// The registry row changes after the write (a test registry): the stored
	// body keeps the row's fields, the hash and the versions, and Resolve fed
	// the stored inputs returns the stored decision.
	reg.Sources[0].URL = "https://changed.example.net/feed"
	reg.Sources[0].RelayKind = sources.RelayKindRelay
	if again := Resolve(stored.Inputs()); again != stored {
		t.Fatalf("stored inputs resolve to %+v, want %+v", again, stored)
	}
	for name, v := range map[string]string{"source_url": stored.SourceURL, "relay_kind": stored.RelayKind,
		"registry_hash": stored.RegistryHash, "key_func_version": stored.KeyFuncVersion, "paper_key": stored.PaperKey} {
		if v == "" {
			t.Errorf("stored body has no %s", name)
		}
	}
	if stored.Basis != AttributionBasis {
		t.Errorf("basis = %q", stored.Basis)
	}
	if stored.RegistryHash == reg.Hash() {
		t.Errorf("registry hash did not change with the registry")
	}
}

func TestAttributionValidate(t *testing.T) {
	good := Resolve(testInput("rss:orig", "https://example.com/a", regRows()))
	if err := good.Validate(); err != nil {
		t.Fatal(err)
	}
	unknown := Resolve(testInput("rss:orig", "https://other.org/a", regRows()))
	if err := unknown.Validate(); err != nil {
		t.Fatal(err)
	}
	for name, mut := range map[string]func(a *Attribution){
		"resolved no key":      func(a *Attribution) { a.PublisherKey = "" },
		"resolved no key kind": func(a *Attribution) { a.KeyKind = "" },
		"no capture id":        func(a *Attribution) { a.CaptureID = "" },
		"no address":           func(a *Attribution) { a.Address = "" },
		"no key func version":  func(a *Attribution) { a.KeyFuncVersion = "" },
		"no registry hash":     func(a *Attribution) { a.RegistryHash = "" },
		"no valid_at":          func(a *Attribution) { a.ValidAt = "" },
		"bad resolution":       func(a *Attribution) { a.Resolution = "maybe" },
	} {
		a := good
		mut(&a)
		if a.Validate() == nil {
			t.Errorf("%s: Validate accepted it", name)
		}
	}
	unknown.Reason = ""
	if unknown.Validate() == nil {
		t.Error("unknown with no reason: Validate accepted it")
	}
}

// failStore wraps the memory store: it records the edges (the memory store has
// no insert-only edge) and fails a write on demand.
type failStore struct {
	*objectgraph.MemoryStore
	mu          sync.Mutex
	failKind    objectgraph.ObjectKind // InsertObjectIfAbsent of this kind fails
	failEdges   bool
	panicKind   objectgraph.ObjectKind // InsertObjectIfAbsent of this kind panics
	blockKind   objectgraph.ObjectKind // InsertObjectIfAbsent of this kind blocks until its context ends
	failNth     int                    // the Nth InsertObjectIfAbsent of a resolution fails (1-based; 0: none)
	resolutions int                    // attempts to insert a resolution
	delay       time.Duration          // each attribution insert takes this long (or until its context ends)
	failGetKind objectgraph.ObjectKind // GetObject of this kind fails (not ErrNotFound)
	edges       []objectgraph.Edge
	inserts     map[objectgraph.ObjectKind]int
	edgeInserts int
}

var errInjected = errors.New("injected store failure")

func newFailStore() *failStore {
	return &failStore{MemoryStore: objectgraph.NewMemoryStore(), inserts: map[objectgraph.ObjectKind]int{}}
}

func (f *failStore) InsertObjectIfAbsent(ctx context.Context, obj objectgraph.Object) (bool, error) {
	f.mu.Lock()
	f.inserts[obj.ObjectKind]++
	fail := f.failKind != "" && obj.ObjectKind == f.failKind
	if obj.ObjectKind == AttributionObjectKind {
		f.resolutions++
	}
	nth := f.failNth != 0 && obj.ObjectKind == AttributionObjectKind && f.resolutions == f.failNth
	doPanic := f.panicKind != "" && obj.ObjectKind == f.panicKind
	block := f.blockKind != "" && obj.ObjectKind == f.blockKind
	f.mu.Unlock()
	if f.delay > 0 && (obj.ObjectKind == AttributionObjectKind || obj.ObjectKind == AttributionNodeObjectKind) {
		select {
		case <-time.After(f.delay):
		case <-ctx.Done():
			return false, ctx.Err()
		}
	}
	if nth {
		return false, errInjected
	}
	if doPanic {
		panic("injected panic in the store")
	}
	if block {
		<-ctx.Done()
		return false, ctx.Err()
	}
	if fail {
		return false, errInjected
	}
	return f.MemoryStore.InsertObjectIfAbsent(ctx, obj)
}

func (f *failStore) InsertEdgeIfAbsent(_ context.Context, e objectgraph.Edge) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.edgeInserts++
	if f.failEdges {
		return errInjected
	}
	for _, have := range f.edges {
		if have.EdgeID == e.EdgeID {
			return nil
		}
	}
	f.edges = append(f.edges, e)
	return nil
}

func (f *failStore) GetObject(ctx context.Context, id string) (objectgraph.Object, error) {
	if f.failGetKind != "" && strings.HasPrefix(id, "obj:"+string(f.failGetKind)+":") {
		return objectgraph.Object{}, errInjected
	}
	return f.MemoryStore.GetObject(ctx, id)
}

func (f *failStore) count(kind objectgraph.ObjectKind) int {
	objs, _ := f.MemoryStore.ListObjects(context.Background(), objectgraph.ListFilter{Kind: kind, Limit: 1000})
	return len(objs)
}

func (f *failStore) totalInserts() (n int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, v := range f.inserts {
		n += v
	}
	return n
}

func attrCfg(now time.Time) CaptureWriteConfig {
	return CaptureWriteConfig{OwnerID: "owner-1", ComputerID: "computer-1", Now: now, PaperKey: "paper.example", Registry: regRows()}
}

func oneItem(url, source string, fetched time.Time) []CaptureItem {
	return feedItems(sources.Item{ID: "item:" + url, SourceID: source, SourceType: sources.SourceTypeRSS, Title: "T", Body: "Body " + url, URL: url, FetchedAt: fetched})
}

func TestAttributionFailureNeverFailsTheCapture(t *testing.T) {
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		name     string
		set      func(f *failStore)
		reason   string
		wantRead string // what the reader says afterwards
	}{
		{"resolution insert", func(f *failStore) { f.failKind = AttributionObjectKind }, "resolution_insert", "not_attributed"},
		{"node insert", func(f *failStore) { f.failKind = AttributionNodeObjectKind }, "node_insert", "resolved"},
		{"edge insert", func(f *failStore) { f.failEdges = true }, "edge_insert", "resolved"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFailStore()
			c.set(f)
			graph := objectgraph.NewService(objectgraph.Config{Memory: f.MemoryStore, Durable: f})
			before := AttributionFailureCounts()[c.reason]
			res, err := WriteCaptures(context.Background(), graph, memoryBodies{}, oneItem("https://example.com/1", "rss:orig", now), attrCfg(now))
			if err != nil {
				t.Fatalf("an attribution failure reached the capture path: %v", err)
			}
			if res.New != 1 || f.count(objectgraph.WebCaptureObjectKind) != 1 {
				t.Fatalf("capture not written: %+v, %d captures", res, f.count(objectgraph.WebCaptureObjectKind))
			}
			if got := AttributionFailureCounts()[c.reason]; got != before+1 {
				t.Fatalf("failure counter %q = %d, want %d", c.reason, got, before+1)
			}
			read, err := ReadAttribution(context.Background(), graph, res.CaptureIDs[0], "paper.example")
			if err != nil || read.Status != c.wantRead {
				t.Fatalf("reader after the failure = %+v %v, want %s (the gap is tolerated; a repeat writes nothing to complete it)", read, err, c.wantRead)
			}
			again, err := WriteCaptures(context.Background(), graph, memoryBodies{}, oneItem("https://example.com/1", "rss:orig", now), attrCfg(now))
			if err != nil || again.Repeated != 1 || again.New != 0 {
				t.Fatalf("repeat = %+v %v", again, err)
			}
		})
	}
	t.Run("resolution unreadable", func(t *testing.T) {
		// The resolution already exists (an earlier writer) and cannot be read
		// back: counted, and the capture is still written.
		f := newFailStore()
		graph := objectgraph.NewService(objectgraph.Config{Memory: f.MemoryStore, Durable: f})
		cfg := attrCfg(now)
		item := oneItem("https://example.com/1", "rss:orig", now)
		first, err := WriteCaptures(context.Background(), graph, memoryBodies{}, item, cfg)
		if err != nil {
			t.Fatal(err)
		}
		// Remove the capture only: the resolution stays, as after a crash
		// before the capture write.
		if err := f.MemoryStore.DeleteObject(context.Background(), first.CaptureIDs[0]); err != nil {
			t.Fatal(err)
		}
		f.failGetKind = AttributionObjectKind
		before := AttributionFailureCounts()["resolution_insert"]
		res, err := WriteCaptures(context.Background(), graph, memoryBodies{}, item, cfg)
		if err != nil || res.New != 1 {
			t.Fatalf("capture after an unreadable resolution = %+v %v", res, err)
		}
		if got := AttributionFailureCounts()["resolution_insert"]; got != before+1 {
			t.Fatalf("resolution_insert counter = %d, want %d", got, before+1)
		}
	})
}

func TestARefusedCaptureWritesNoAttributionRow(t *testing.T) {
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	f := newFailStore()
	graph := objectgraph.NewService(objectgraph.Config{Memory: f.MemoryStore, Durable: f})
	// A body store that returns no ref makes BuildWebCaptureMetadata refuse
	// (content_blob_id is required): today that fails the call.
	_, err := WriteCaptures(context.Background(), graph, emptyRefBodies{}, oneItem("https://example.com/1", "rss:orig", now), attrCfg(now))
	if err == nil {
		t.Fatal("the refusal that exists without the writer was swallowed")
	}
	for _, kind := range []objectgraph.ObjectKind{AttributionObjectKind, AttributionNodeObjectKind} {
		if n := f.count(kind); n != 0 {
			t.Errorf("%d %s rows written for a refused capture", n, kind)
		}
	}
	if f.edgeInserts != 0 {
		t.Errorf("%d edges written for a refused capture", f.edgeInserts)
	}
}

type emptyRefBodies struct{}

func (emptyRefBodies) PutBody([]byte) (string, error) { return "", nil }

func TestARepeatedCaptureWritesNothingNew(t *testing.T) {
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	f := newFailStore()
	graph := objectgraph.NewService(objectgraph.Config{Memory: f.MemoryStore, Durable: f})
	items := oneItem("https://example.com/1", "rss:orig", now)
	if _, err := WriteCaptures(context.Background(), graph, memoryBodies{}, items, attrCfg(now)); err != nil {
		t.Fatal(err)
	}
	insertsBefore, edgesBefore := f.totalInserts(), f.edgeInserts
	res, err := WriteCaptures(context.Background(), graph, memoryBodies{}, items, attrCfg(now))
	if err != nil || res.Repeated != 1 {
		t.Fatalf("repeat = %+v %v", res, err)
	}
	if f.totalInserts() != insertsBefore || f.edgeInserts != edgesBefore {
		t.Fatalf("a repeat wrote: inserts %d -> %d, edges %d -> %d", insertsBefore, f.totalInserts(), edgesBefore, f.edgeInserts)
	}
	if f.count(AttributionObjectKind) != 1 || f.count(AttributionNodeObjectKind) != 2 || len(f.edges) != 2 {
		t.Fatalf("rows: %d resolutions, %d nodes, %d edges, want 1, 2, 2",
			f.count(AttributionObjectKind), f.count(AttributionNodeObjectKind), len(f.edges))
	}
}

func TestValidAtIsTheCapturesFetchedAt(t *testing.T) {
	// Now (the poll's clock) differs from the item's fetched_at.
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	fetched := time.Date(2026, 12, 8, 7, 6, 5, 123456789, time.UTC)
	f := newFailStore()
	graph := objectgraph.NewService(objectgraph.Config{Memory: f.MemoryStore, Durable: f})
	res, err := WriteCaptures(context.Background(), graph, memoryBodies{}, oneItem("https://example.com/1", "rss:orig", fetched), attrCfg(now))
	if err != nil {
		t.Fatal(err)
	}
	capObj, err := graph.GetObject(context.Background(), res.CaptureIDs[0])
	if err != nil {
		t.Fatal(err)
	}
	meta, err := objectgraph.WebCaptureMetadataFromObject(capObj)
	if err != nil {
		t.Fatal(err)
	}
	read, err := ReadAttribution(context.Background(), graph, res.CaptureIDs[0], "paper.example")
	if err != nil {
		t.Fatal(err)
	}
	if read.Body.ValidAt != meta.FetchedAt || read.Body.ValidAt == "" {
		t.Fatalf("valid_at = %q, the capture's fetched_at = %q", read.Body.ValidAt, meta.FetchedAt)
	}
	if read.Body.RecordedAt != now.Format(time.RFC3339Nano) {
		t.Fatalf("recorded_at = %q, want the poll's clock %q", read.Body.RecordedAt, now.Format(time.RFC3339Nano))
	}
}

func TestReadAttributionNotAttributedIsNotUnknownAndAnErrorIsNotAbsence(t *testing.T) {
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	f := newFailStore()
	graph := objectgraph.NewService(objectgraph.Config{Memory: f.MemoryStore, Durable: f})
	ctx := context.Background()
	id, _ := objectgraph.BuildCanonicalID(objectgraph.WebCaptureObjectKind, "owner-1", objectgraph.StableSuffixFromKey("nothing"))
	read, err := ReadAttribution(ctx, graph, id, "paper.example")
	if err != nil || read.Status != "not_attributed" {
		t.Fatalf("no resolution = %+v %v, want not_attributed and no error", read, err)
	}
	// An address with no key is unknown, a different answer from not attributed.
	res, err := WriteCaptures(ctx, graph, memoryBodies{}, oneItem("https://bit.ly/abc", "rss:forged", now), attrCfg(now))
	if err != nil {
		t.Fatal(err)
	}
	read, err = ReadAttribution(ctx, graph, res.CaptureIDs[0], "paper.example")
	if err != nil || read.Status != "unknown" || read.Reason != "shortener" {
		t.Fatalf("shortener = %+v %v", read, err)
	}
	if f.count(AttributionNodeObjectKind) != 0 || len(f.edges) != 0 {
		t.Fatalf("an unknown wrote %d nodes and %d edges, want none (the unknown is the resolution alone)", f.count(AttributionNodeObjectKind), len(f.edges))
	}
	f.failGetKind = AttributionObjectKind
	if read, err = ReadAttribution(ctx, graph, res.CaptureIDs[0], "paper.example"); err == nil {
		t.Fatalf("a failing store read as %+v with no error", read)
	}
}

func TestReadAttributionOwnFollowsTodaysPaperKeyAndDisagreementIsCounted(t *testing.T) {
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	f := newFailStore()
	graph := objectgraph.NewService(objectgraph.Config{Memory: f.MemoryStore, Durable: f})
	ctx := context.Background()
	res, err := WriteCaptures(ctx, graph, memoryBodies{}, oneItem("https://example.com/1", "rss:orig", now), attrCfg(now))
	if err != nil {
		t.Fatal(err)
	}
	id := res.CaptureIDs[0]
	read, err := ReadAttribution(ctx, graph, id, "paper.example")
	if err != nil || read.Status != "resolved" || read.PublisherKey != "example.com" || read.SourceDisagrees {
		t.Fatalf("read = %+v %v", read, err)
	}
	// The paper's base URL changed to this publisher after the write: the stored
	// flag says not own, today's key says own.
	if read, err = ReadAttribution(ctx, graph, id, "example.com"); err != nil || read.Status != "own" {
		t.Fatalf("after the base URL changed = %+v %v, want own", read, err)
	}
	// An orphan resolution from source A reused by a retry from source B (the
	// capture id ignores the source): the capture says B, the body says A.
	capObj, _ := graph.GetObject(ctx, id)
	meta, _ := objectgraph.WebCaptureMetadataFromObject(capObj)
	meta.SourceID = "rss:mixed"
	raw, err := json.Marshal(meta)
	if err != nil {
		t.Fatal(err)
	}
	capObj.Metadata = raw
	if err := f.MemoryStore.PutObject(ctx, capObj); err != nil {
		t.Fatal(err)
	}
	if read, err = ReadAttribution(ctx, graph, id, "paper.example"); err != nil || !read.SourceDisagrees {
		t.Fatalf("read = %+v %v, want the source disagreement flagged", read, err)
	}
}

// B1 (review r1): a panic inside the writer is recovered, counted as `panic`,
// and the capture is written with no error. Red when the deferred recover in
// writeAttribution is removed (the panic unwinds WriteCaptures).
func TestAPanicInTheWriterNeverFailsTheCapture(t *testing.T) {
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	f := newFailStore()
	f.panicKind = AttributionNodeObjectKind
	graph := objectgraph.NewService(objectgraph.Config{Memory: f.MemoryStore, Durable: f})
	before := AttributionFailureCounts()["panic"]
	res, err := WriteCaptures(context.Background(), graph, memoryBodies{}, oneItem("https://example.com/1", "rss:orig", now), attrCfg(now))
	if err != nil || res.New != 1 || f.count(objectgraph.WebCaptureObjectKind) != 1 {
		t.Fatalf("a panic reached the capture path: %+v %v", res, err)
	}
	if got := AttributionFailureCounts()["panic"]; got != before+1 {
		t.Fatalf("panic counter = %d, want %d", got, before+1)
	}
}

// B2 (review r1): the writer runs under its own deadline; when a store blocks
// the capture is still written, on the parent context, soon after the
// deadline, and the failure is counted as `deadline`. Red when the writer runs
// on the parent context (the call hangs to the test's own bound) or the
// deadline is not counted under its own reason.
func TestABlockedStoreCostsTheCaptureOnlyTheDeadline(t *testing.T) {
	old := attributionDeadline
	attributionDeadline = 80 * time.Millisecond
	defer func() { attributionDeadline = old }()
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	f := newFailStore()
	f.blockKind = AttributionObjectKind
	graph := objectgraph.NewService(objectgraph.Config{Memory: f.MemoryStore, Durable: f})
	parent, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	before := AttributionFailureCounts()["deadline"]
	start := time.Now()
	res, err := WriteCaptures(parent, graph, memoryBodies{}, oneItem("https://example.com/1", "rss:orig", now), attrCfg(now))
	if err != nil || res.New != 1 {
		t.Fatalf("a blocked store failed the capture: %+v %v", res, err)
	}
	if took := time.Since(start); took > 3*time.Second {
		t.Fatalf("the capture waited %v for attribution", took)
	}
	if got := AttributionFailureCounts()["deadline"]; got != before+1 {
		t.Fatalf("deadline counter = %d, want %d", got, before+1)
	}
}

// D3: a looked-up row with no relay_kind (an owner-added feed) is unknown, never resolved.
// Red when the empty relay kind falls through to the resolved case.
func TestARowWithNoRelayKindIsUnknown(t *testing.T) {
	in := testInput("rss:orig", "https://example.com/a", regRows())
	in.Registered = &RegisteredSource{URL: "https://example.com/feed", RelayKind: ""}
	got := Resolve(in)
	if got.Resolution != "unknown" || got.Reason != "relay_kind_missing" || got.PublisherKey != "" {
		t.Fatalf("empty relay_kind = %+v", got)
	}
	if err := got.Validate(); err != nil {
		t.Fatal(err)
	}
}

// D4: Resolve(stored.Inputs()) is an identity for every case, including a
// malformed id longer than 128 bytes. Red when Inputs drops the stored source
// status (the truncated id re-resolves as unregistered).
func TestResolveStoredInputsAreAnIdentityForEveryCase(t *testing.T) {
	reg := regRows()
	long := strings.Repeat("a", 300)
	for _, c := range []struct{ id, addr string }{
		{"rss:orig", "https://example.com/a"}, {"rss:orig", "https://other.org/a"}, {"rss:agg", "https://agg.org/a"},
		{"rss:forged", "https://example.com/a"}, {"custom:mine", "https://example.com/a"}, {"web:read", "https://example.com/a"},
		{long, "https://example.com/a"}, {"has space", "https://example.com/a"}, {"", "https://example.com/a"},
		{"rss:orig", "https://bit.ly/x"}, {"rss:forged", "https://paper.example/p"}, {"tg:chan", "https://t.me/chan/1"},
	} {
		stored := Resolve(testInput(c.id, c.addr, reg))
		if again := Resolve(stored.Inputs()); again != stored {
			t.Errorf("id %.20q addr %s: stored inputs resolve to %+v, want %+v", c.id, c.addr, again, stored)
		}
	}
}

// D5: valid_at is the guest's fetched_at and the row says so. Red when the
// marker is dropped.
func TestValidAtIsMarkedGuestSet(t *testing.T) {
	got := Resolve(testInput("rss:orig", "https://example.com/a", regRows()))
	if got.ValidAtBasis != ValidAtGuestFetchedAt {
		t.Fatalf("valid_at_basis = %q", got.ValidAtBasis)
	}
}

// T1 (review r1): nodes and edges come from the STORED body, not the fresh
// one. The first run writes everything and then loses its capture write; the
// nodes and edges are removed; the retry runs with a registry that no longer
// holds the source, so its fresh body would name no source node. Red when the
// targets are built from the fresh body (one node and one edge are missing).
func TestTargetsComeFromTheStoredBodyNotTheFreshOne(t *testing.T) {
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	f := newFailStore()
	graph := objectgraph.NewService(objectgraph.Config{Memory: f.MemoryStore, Durable: f})
	ctx := context.Background()
	f.failKind = objectgraph.WebCaptureObjectKind
	if _, err := WriteCaptures(ctx, graph, memoryBodies{}, oneItem("https://example.com/1", "rss:orig", now), attrCfg(now)); err == nil {
		t.Fatal("expected the capture write to fail")
	}
	f.failKind = ""
	nodes, _ := f.MemoryStore.ListObjects(ctx, objectgraph.ListFilter{Kind: AttributionNodeObjectKind, Limit: 100})
	if len(nodes) != 2 || len(f.edges) != 2 {
		t.Fatalf("the first run wrote %d nodes and %d edges", len(nodes), len(f.edges))
	}
	for _, n := range nodes {
		_ = f.MemoryStore.DeleteObject(ctx, n.CanonicalID)
	}
	f.edges = nil
	cfg := attrCfg(now)
	cfg.Registry = &sources.Registry{} // the retry's fresh body would say unregistered
	cfg.KeyFuncVersion = "publisher-key-v999"
	if res, err := WriteCaptures(ctx, graph, memoryBodies{}, oneItem("https://example.com/1", "rss:orig", now), cfg); err != nil || res.New != 1 {
		t.Fatalf("retry = %+v %v", res, err)
	}
	if n := f.count(AttributionNodeObjectKind); n != 2 || len(f.edges) != 2 {
		t.Fatalf("the retry wrote %d nodes and %d edges, want the stored body's 2 and 2", n, len(f.edges))
	}
}

// T3 (review r1): write-once. A second write with a DIFFERENT body (another
// version, registry, paper key and clock) leaves the first resolution
// byte-identical. Red when the insert becomes an overwrite.
func TestASecondWriteWithADifferentBodyLeavesTheFirstRowIdentical(t *testing.T) {
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	f := newFailStore()
	graph := objectgraph.NewService(objectgraph.Config{Memory: f.MemoryStore, Durable: f})
	ctx := context.Background()
	f.failKind = objectgraph.WebCaptureObjectKind
	if _, err := WriteCaptures(ctx, graph, memoryBodies{}, oneItem("https://example.com/1", "rss:orig", now), attrCfg(now)); err == nil {
		t.Fatal("expected the capture write to fail")
	}
	f.failKind = ""
	rows, _ := f.MemoryStore.ListObjects(ctx, objectgraph.ListFilter{Kind: AttributionObjectKind, Limit: 10})
	if len(rows) != 1 {
		t.Fatalf("%d resolutions", len(rows))
	}
	first := rows[0]
	cfg := attrCfg(now.Add(time.Hour))
	cfg.KeyFuncVersion, cfg.PaperKey, cfg.Registry = "publisher-key-v999", "example.com", &sources.Registry{}
	if _, err := WriteCaptures(ctx, graph, memoryBodies{}, oneItem("https://example.com/1", "rss:orig", now), cfg); err != nil {
		t.Fatal(err)
	}
	after, err := f.MemoryStore.GetObject(ctx, first.CanonicalID)
	if err != nil || string(after.Metadata) != string(first.Metadata) || !after.CreatedAt.Equal(first.CreatedAt) {
		t.Fatalf("the resolution changed: %s -> %s (%v)", first.Metadata, after.Metadata, err)
	}
}

// T4 (review r1): a repeated capture reaches no attribution store call and no
// failure counter. Every attribution write fails on the repeat, so a writer
// that ran (moved above the dedupe) is counted. Red when it runs.
func TestARepeatedCaptureNeverReachesTheWriter(t *testing.T) {
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	f := newFailStore()
	graph := objectgraph.NewService(objectgraph.Config{Memory: f.MemoryStore, Durable: f})
	items := oneItem("https://example.com/1", "rss:orig", now)
	if _, err := WriteCaptures(context.Background(), graph, memoryBodies{}, items, attrCfg(now)); err != nil {
		t.Fatal(err)
	}
	f.failKind, f.failEdges = AttributionObjectKind, true
	before := AttributionFailureCounts()
	if res, err := WriteCaptures(context.Background(), graph, memoryBodies{}, items, attrCfg(now)); err != nil || res.Repeated != 1 {
		t.Fatalf("repeat = %+v %v", res, err)
	}
	after := AttributionFailureCounts()
	for k, v := range after {
		if v != before[k] {
			t.Errorf("a repeat moved the failure counter %q (%d -> %d): the writer ran", k, before[k], v)
		}
	}
}

func tenItems(now time.Time, mid string) []CaptureItem {
	var items []CaptureItem
	for i := 0; i < 10; i++ {
		url := fmt.Sprintf("https://example.com/story-%d", i)
		if i == 4 && mid != "" {
			url = mid
		}
		items = append(items, oneItem(url, "rss:orig", now)...)
	}
	return items
}

// captureLog collects the process log for the length of a test.
func captureLog(t *testing.T) *bytes.Buffer {
	var buf bytes.Buffer
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	return &buf
}

// Batch bound (a): a store whose attribution statements hang until their
// context ends. A batch of 10 new captures waits for ONE deadline, writes all
// 10 captures, attempts attribution for exactly one, counts 9 skipped and logs
// the batch once. Red when each capture gets its own deadline (ten of them) or
// when the skip is counted or logged per capture.
func TestABatchWaitsForOneDeadlineWhenAttributionHangs(t *testing.T) {
	old := attributionDeadline
	attributionDeadline = 300 * time.Millisecond
	defer func() { attributionDeadline = old }()
	logs := captureLog(t)
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	f := newFailStore()
	f.blockKind = AttributionObjectKind
	graph := objectgraph.NewService(objectgraph.Config{Memory: f.MemoryStore, Durable: f})
	before := AttributionFailureCounts()
	start := time.Now()
	res, err := WriteCaptures(context.Background(), graph, memoryBodies{}, tenItems(now, ""), attrCfg(now))
	took := time.Since(start)
	if err != nil || res.New != 10 || f.count(objectgraph.WebCaptureObjectKind) != 10 {
		t.Fatalf("batch = %+v %v, %d captures", res, err, f.count(objectgraph.WebCaptureObjectKind))
	}
	// The behaviour is asserted by the counters below; the wall clock is only a
	// generous guard against ten deadlines (loaded runners are slow).
	if took > 10*attributionDeadline {
		t.Fatalf("the batch took %v, far over one deadline (%v)", took, attributionDeadline)
	}
	if f.resolutions != 1 {
		t.Fatalf("attribution attempted for %d captures, want exactly 1", f.resolutions)
	}
	after := AttributionFailureCounts()
	if after["batch_skipped"] != before["batch_skipped"]+9 || after["deadline"] != before["deadline"]+1 {
		t.Fatalf("counters: batch_skipped %d -> %d, deadline %d -> %d", before["batch_skipped"], after["batch_skipped"], before["deadline"], after["deadline"])
	}
	if n := strings.Count(logs.String(), "reason=batch_skipped"); n != 1 {
		t.Fatalf("%d batch_skipped log lines, want 1:\n%s", n, logs.String())
	}
}

// (b) A store error on the third capture's attribution: captures 4 to 10 are
// skipped, 1 and 2 have their rows. Red when the skip starts later or never.
func TestAStoreErrorSkipsTheRestOfTheBatch(t *testing.T) {
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	f := newFailStore()
	f.failNth = 3
	graph := objectgraph.NewService(objectgraph.Config{Memory: f.MemoryStore, Durable: f})
	before := AttributionFailureCounts()["batch_skipped"]
	res, err := WriteCaptures(context.Background(), graph, memoryBodies{}, tenItems(now, ""), attrCfg(now))
	if err != nil || res.New != 10 {
		t.Fatalf("batch = %+v %v", res, err)
	}
	if n := f.count(AttributionObjectKind); n != 2 {
		t.Fatalf("%d resolutions, want captures 1 and 2 only", n)
	}
	if f.resolutions != 3 {
		t.Fatalf("attribution attempted for %d captures, want 3", f.resolutions)
	}
	if got := AttributionFailureCounts()["batch_skipped"]; got != before+7 {
		t.Fatalf("batch_skipped = %d, want %d", got, before+7)
	}
	// (c) The next batch attempts attribution again: the skip is the batch's, not the process's.
	f.failNth = 0
	f.resolutions = 0
	if res, err = WriteCaptures(context.Background(), graph, memoryBodies{}, oneItem("https://example.com/next", "rss:orig", now), attrCfg(now)); err != nil || res.New != 1 {
		t.Fatalf("next batch = %+v %v", res, err)
	}
	if f.resolutions != 1 || f.count(AttributionObjectKind) != 3 {
		t.Fatalf("the next batch attempted %d, resolutions now %d: the skip outlived its batch", f.resolutions, f.count(AttributionObjectKind))
	}
}

// (d) An `unknown` resolution is not a failure: a batch with one in the middle
// skips nothing. Red when unknown stops the batch.
func TestAnUnknownResolutionInTheMiddleSkipsNothing(t *testing.T) {
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	f := newFailStore()
	graph := objectgraph.NewService(objectgraph.Config{Memory: f.MemoryStore, Durable: f})
	before := AttributionFailureCounts()["batch_skipped"]
	if res, err := WriteCaptures(context.Background(), graph, memoryBodies{}, tenItems(now, "https://bit.ly/abc"), attrCfg(now)); err != nil || res.New != 10 {
		t.Fatalf("batch = %+v %v", res, err)
	}
	if f.resolutions != 10 || f.count(AttributionObjectKind) != 10 {
		t.Fatalf("attempted %d, wrote %d resolutions, want 10", f.resolutions, f.count(AttributionObjectKind))
	}
	if AttributionFailureCounts()["batch_skipped"] != before {
		t.Fatal("an unknown resolution skipped captures")
	}
}

func bitlyItems(now time.Time, n int) []CaptureItem {
	var items []CaptureItem
	for i := 0; i < n; i++ {
		items = append(items, oneItem(fmt.Sprintf("https://bit.ly/a%d", i), "rss:forged", now)...)
	}
	return items
}

// Round 3, 2: a slow store that SUCCEEDS cannot add more than the batch's
// budget (one deadline of cumulative attribution time). Each statement takes
// 0.3 of the deadline; a batch of 10 one-statement captures would take 3
// deadlines, so the first captures have rows, the rest are counted skipped with
// reason `budget`, and the call stays under 2 deadlines. Red when only a
// failure stops the batch.
func TestASlowButSuccessfulStoreCannotAddMoreThanTheBudget(t *testing.T) {
	old := attributionDeadline
	attributionDeadline = 400 * time.Millisecond
	defer func() { attributionDeadline = old }()
	logs := captureLog(t)
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	f := newFailStore()
	f.delay = 120 * time.Millisecond
	graph := objectgraph.NewService(objectgraph.Config{Memory: f.MemoryStore, Durable: f})
	before := AttributionFailureCounts()["batch_skipped"]
	start := time.Now()
	res, err := WriteCaptures(context.Background(), graph, memoryBodies{}, bitlyItems(now, 10), attrCfg(now))
	took := time.Since(start)
	if err != nil || res.New != 10 {
		t.Fatalf("batch = %+v %v", res, err)
	}
	if took > 10*attributionDeadline { // a generous guard; the counters carry the assertion
		t.Fatalf("the batch took %v, far over the budget of one deadline (%v)", took, attributionDeadline)
	}
	// Ten statements of 120 ms cannot fit a 400 ms budget, so some capture was
	// skipped whatever the machine's speed; at least the first was attempted.
	rows := f.count(AttributionObjectKind)
	if f.resolutions < 1 || f.resolutions >= 10 || rows > f.resolutions {
		t.Fatalf("attempted %d, %d resolutions: want the first captures attempted and the rest skipped", f.resolutions, rows)
	}
	skipped := AttributionFailureCounts()["batch_skipped"] - before
	if int(skipped) != 10-f.resolutions {
		t.Fatalf("skipped %d, attempted %d of 10", skipped, f.resolutions)
	}
	if n := strings.Count(logs.String(), "reason=batch_skipped"); n != 1 || !strings.Contains(logs.String(), "first_failure=budget") && !strings.Contains(logs.String(), "first_failure=deadline") {
		t.Fatalf("batch log lines = %d:\n%s", n, logs.String())
	}
}

// A fast store with a batch of 10 skips nothing. Red when the budget is spent by anything but time.
func TestAFastStoreSkipsNothing(t *testing.T) {
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	f := newFailStore()
	graph := objectgraph.NewService(objectgraph.Config{Memory: f.MemoryStore, Durable: f})
	before := AttributionFailureCounts()["batch_skipped"]
	if res, err := WriteCaptures(context.Background(), graph, memoryBodies{}, bitlyItems(now, 10), attrCfg(now)); err != nil || res.New != 10 {
		t.Fatalf("batch = %+v %v", res, err)
	}
	if f.count(AttributionObjectKind) != 10 || AttributionFailureCounts()["batch_skipped"] != before {
		t.Fatalf("%d resolutions, skipped moved", f.count(AttributionObjectKind))
	}
}
