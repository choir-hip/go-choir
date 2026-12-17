package platform

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/s3cold"
	"github.com/yusefmosiah/go-choir/internal/sourcegraph"
	"github.com/yusefmosiah/go-choir/internal/sources"
	"github.com/yusefmosiah/go-choir/internal/vmctl"
)

// K11 D3b: aged capture bodies move to S3 and read back through a bounded
// cache. Failure list, written before the code; each is a way this goes wrong:
//
//  1. an object S3 does not have is not os.ErrNotExist (HTTP 404 is lost), or a
//     genuine 404 is counted as a fetch error;
//  2. a transient S3 failure is swallowed as 404 (a live body "disappears");
//  3. bytes that fail their SHA-256 (a bad S3 object, a bad cache file) are
//     served, or are cached;
//  4. the cache grows past its bound, or evicts the most recently used entry;
//  5. a burst of readers of one cold body downloads it more than once;
//  6. the capture routes and /health do not see the read-through;
//  7. tiering uploads or removes a corrupt body, a symlink, a stray name, a
//     young body; it uploads an object that is already on S3;
//  8. a dry run uploads or removes anything;
//  9. tiering removes a body a writer reused (mtime refreshed) or replaced
//     after the upload and before the unlink;
// 10. the local file is removed when the S3 copy cannot be verified;
// 11. the collector (artifact_gc) mishandles a body that is only on S3;
// 12. rehydration does not restore bytes, mode and name exactly, deletes the S3
//     object, or treats a never-tiered live hash as an error.

type captureMockS3 struct {
	mu      sync.Mutex
	bucket  string
	objects map[string][]byte
	// serve overrides the bytes a GET returns for a key (a corrupt object).
	serve map[string][]byte

	gets, puts, heads int
	getDelay          time.Duration
	// failGets, while positive, answers a GET with 500 and decrements.
	failGets int
}

func (m *captureMockS3) object(key string) ([]byte, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	raw, ok := m.objects[key]
	return raw, ok
}

func (m *captureMockS3) objectCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.objects)
}

func (m *captureMockS3) keys() map[string][]byte {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[string][]byte{}
	for k, v := range m.objects {
		out[k] = v
	}
	return out
}

func (m *captureMockS3) counts() (gets, puts, heads int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.gets, m.puts, m.heads
}

func (m *captureMockS3) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	prefix := "/" + m.bucket + "/"
	if !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 ") || !strings.HasPrefix(r.URL.Path, prefix) {
		http.Error(w, "bad request", http.StatusForbidden)
		return
	}
	key := strings.TrimPrefix(r.URL.Path, prefix)
	switch r.Method {
	case http.MethodPut:
		raw, _ := io.ReadAll(r.Body)
		sum := sha256.Sum256(raw)
		sumHex := hex.EncodeToString(sum[:])
		if r.Header.Get("X-Amz-Meta-Sha256") != sumHex || r.Header.Get("X-Amz-Checksum-Sha256") != base64.StdEncoding.EncodeToString(sum[:]) {
			http.Error(w, "checksum mismatch", http.StatusBadRequest)
			return
		}
		m.mu.Lock()
		m.puts++
		m.objects[key] = raw
		m.mu.Unlock()
		w.WriteHeader(http.StatusOK)
	case http.MethodHead:
		m.mu.Lock()
		m.heads++
		raw, ok := m.objects[key]
		m.mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		sum := sha256.Sum256(raw)
		w.Header().Set("Content-Length", strconv.Itoa(len(raw)))
		w.Header().Set("X-Amz-Checksum-Sha256", base64.StdEncoding.EncodeToString(sum[:]))
		w.Header().Set("X-Amz-Meta-Sha256", hex.EncodeToString(sum[:]))
		w.WriteHeader(http.StatusOK)
	case http.MethodGet:
		m.mu.Lock()
		m.gets++
		delay := m.getDelay
		fail := m.failGets > 0
		if fail {
			m.failGets--
		}
		raw, ok := m.objects[key]
		if alt, bad := m.serve[key]; bad {
			raw, ok = alt, true
		}
		m.mu.Unlock()
		if delay > 0 {
			time.Sleep(delay)
		}
		if fail {
			http.Error(w, "boom", http.StatusInternalServerError)
			return
		}
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(raw)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(raw)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func newCaptureS3(t *testing.T) (*captureMockS3, *s3cold.Client) {
	t.Helper()
	const bucket = "capture-cold-bucket"
	mock := &captureMockS3{bucket: bucket, objects: map[string][]byte{}, serve: map[string][]byte{}}
	srv := httptest.NewServer(mock)
	t.Cleanup(srv.Close)
	dir := t.TempDir()
	endpoint := strings.TrimPrefix(srv.URL, "http://")
	if err := os.WriteFile(filepath.Join(dir, "repository"), []byte("RESTIC_REPOSITORY=s3:http://"+endpoint+"/"+bucket+"/restic\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "s3-credentials"), []byte("AWS_ACCESS_KEY_ID=AKIACAPTURE\nAWS_SECRET_ACCESS_KEY=SecretCapture1\nAWS_REGION=us-east-1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := s3cold.LoadConfig(dir)
	if err != nil {
		t.Fatal(err)
	}
	client, err := s3cold.NewClient(cfg, s3cold.WithRetry(2, time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	return mock, client
}

// coldBodyAt writes a capture body under root with the given age, through the
// writer, and returns its hash and path.
func coldBodyAt(t *testing.T, root, content string, age time.Duration) (string, string) {
	t.Helper()
	store := newCaptureBodyStore(CaptureBodiesRoot(root), nil)
	ref, err := store.PutBody([]byte(content))
	if err != nil {
		t.Fatal(err)
	}
	hash := strings.TrimPrefix(ref, "sha256:")
	p := store.path(hash)
	mt := time.Now().Add(-age)
	if err := os.Chtimes(p, mt, mt); err != nil {
		t.Fatal(err)
	}
	return hash, p
}

const thirtyOneDays = 31 * 24 * time.Hour

func tierAll(t *testing.T, root string, client CaptureColdStore) CaptureTierReport {
	t.Helper()
	rep, err := TierCaptureBodies(context.Background(), root, client, CaptureTierOptions{CollectResults: true})
	if err != nil {
		t.Fatalf("TierCaptureBodies: %v (%+v)", err, rep)
	}
	return rep
}

func newColdReadStore(t *testing.T, root string, client CaptureColdClient, maxCache int64) *CaptureBodyStore {
	t.Helper()
	s := newCaptureBodyStore(CaptureBodiesRoot(root), nil)
	s.SetColdStore(client, "", maxCache)
	return s
}

func TestCaptureColdReadThroughDownloadsOnceThenServesFromVerifiedCache(t *testing.T) {
	root := t.TempDir()
	mock, client := newCaptureS3(t)
	hash, p := coldBodyAt(t, root, "an aged capture body", thirtyOneDays)
	if rep := tierAll(t, root, client); rep.Tiered != 1 {
		t.Fatalf("tier report: %+v", rep)
	}
	if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("local body not evicted: %v", err)
	}
	key := "choir-cold/capture-bodies/" + hash[:2] + "/" + hash
	if _, ok := mock.object(key); !ok {
		t.Fatalf("object not at the deterministic key %s: %v", key, mock.keys())
	}
	if entries, _ := os.ReadDir(filepath.Dir(p)); len(entries) != 0 {
		t.Fatalf("tiering left sidecars or files behind: %v", entries)
	}

	store := newColdReadStore(t, root, client, 0)
	for i := 0; i < 3; i++ {
		got, err := store.Body(hash)
		if err != nil || string(got) != "an aged capture body" {
			t.Fatalf("Body #%d = %q, %v", i, got, err)
		}
	}
	if gets, _, _ := mock.counts(); gets != 1 {
		t.Fatalf("S3 GETs = %d, want 1", gets)
	}
	st := store.ColdStats()
	if st.ColdHits != 1 || st.ColdCacheHits != 2 || st.ColdFetchErrors != 0 {
		t.Fatalf("stats = %+v", st)
	}
	cached := filepath.Join(root, "cold-cache", "capture-bodies", hash[:2], hash)
	if info, err := os.Stat(cached); err != nil || info.Mode().Perm() != 0o640 {
		t.Fatalf("cache file: %v %v", info, err)
	}
	// The full-text index reads ranges; a cold body serves them too.
	if got, err := store.Prefix(hash, 8); err != nil || string(got) != "an aged " {
		t.Fatalf("Prefix = %q, %v", got, err)
	}
	if got, err := store.Range(hash, 3, 7); err != nil || string(got) != "aged" {
		t.Fatalf("Range = %q, %v", got, err)
	}
}

func TestCaptureColdS3NotFoundIsErrNotExistAndNotAFetchError(t *testing.T) {
	root := t.TempDir()
	_, client := newCaptureS3(t)
	store := newColdReadStore(t, root, client, 0)
	missing := captureBodyHash("never stored anywhere")
	_, err := store.Body(missing)
	if !errors.Is(err, os.ErrNotExist) || !os.IsNotExist(err) {
		t.Fatalf("Body = %v, want os.ErrNotExist", err)
	}
	if _, err := store.Prefix(missing, 4); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Prefix = %v, want os.ErrNotExist", err)
	}
	if st := store.ColdStats(); st.ColdFetchErrors != 0 || st.ColdHits != 0 {
		t.Fatalf("a genuine 404 counted: %+v", st)
	}
	// With no cold store a missing body is the same os.ErrNotExist.
	bare := newCaptureBodyStore(CaptureBodiesRoot(root), nil)
	if _, err := bare.Body(missing); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("no cold store: %v", err)
	}
}

func TestCaptureColdTransientS3ErrorIsNeverA404(t *testing.T) {
	root := t.TempDir()
	mock, client := newCaptureS3(t)
	hash, _ := coldBodyAt(t, root, "flaky", thirtyOneDays)
	tierAll(t, root, client)
	store := newColdReadStore(t, root, client, 0)

	mock.mu.Lock()
	mock.failGets = 1000
	mock.mu.Unlock()
	_, err := store.Body(hash)
	if err == nil || errors.Is(err, os.ErrNotExist) {
		t.Fatalf("transient failure = %v, want a non-404 error", err)
	}
	if st := store.ColdStats(); st.ColdFetchErrors != 1 || st.ColdHits != 0 {
		t.Fatalf("stats = %+v", st)
	}
	mock.mu.Lock()
	mock.failGets = 0
	mock.mu.Unlock()
	if got, err := store.Body(hash); err != nil || string(got) != "flaky" {
		t.Fatalf("after recovery: %q, %v", got, err)
	}
}

func TestCaptureColdSHA256MismatchFailsClosed(t *testing.T) {
	root := t.TempDir()
	mock, client := newCaptureS3(t)
	hash, _ := coldBodyAt(t, root, "genuine bytes", thirtyOneDays)
	tierAll(t, root, client)
	key := "choir-cold/capture-bodies/" + hash[:2] + "/" + hash
	store := newColdReadStore(t, root, client, 0)
	cached := filepath.Join(root, "cold-cache", "capture-bodies", hash[:2], hash)

	// A bad object on S3 is an error, not a 404, and is never cached.
	mock.mu.Lock()
	mock.serve[key] = []byte("tampered bytes")
	mock.mu.Unlock()
	_, err := store.Body(hash)
	if err == nil || errors.Is(err, os.ErrNotExist) || !errors.Is(err, s3cold.ErrDigestMismatch) {
		t.Fatalf("tampered S3 object: %v", err)
	}
	if _, serr := os.Stat(cached); !errors.Is(serr, os.ErrNotExist) {
		t.Fatalf("tampered bytes were cached: %v", serr)
	}
	if st := store.ColdStats(); st.ColdFetchErrors != 1 {
		t.Fatalf("stats = %+v", st)
	}

	// A bad cache file is dropped and fetched again, never served.
	mock.mu.Lock()
	delete(mock.serve, key)
	mock.mu.Unlock()
	if err := os.MkdirAll(filepath.Dir(cached), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cached, []byte("poisoned cache"), 0o640); err != nil {
		t.Fatal(err)
	}
	got, err := store.Body(hash)
	if err != nil || string(got) != "genuine bytes" {
		t.Fatalf("after poisoned cache: %q, %v", got, err)
	}
	if st := store.ColdStats(); st.ColdHits != 1 || st.ColdCacheHits != 0 {
		t.Fatalf("poisoned cache counted as a hit: %+v", st)
	}

	// A corrupt local body stays an error even with a cold store (unchanged).
	hash2, p2 := coldBodyAt(t, root, "local one", 0)
	if err := os.WriteFile(p2, []byte("local corrupt"), 0o640); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Body(hash2); err == nil || errors.Is(err, os.ErrNotExist) {
		t.Fatalf("corrupt local body: %v", err)
	}
}

func TestCaptureColdCacheEvictsLeastRecentlyUsedPastTheBound(t *testing.T) {
	root := t.TempDir()
	_, client := newCaptureS3(t)
	body := func(c byte) string { return strings.Repeat(string(c), 100) }
	var hashes [3]string
	for i, c := range []byte("ABC") {
		hashes[i], _ = coldBodyAt(t, root, body(c), thirtyOneDays)
	}
	tierAll(t, root, client)
	store := newColdReadStore(t, root, client, 250)
	cacheFile := func(h string) string { return filepath.Join(root, "cold-cache", "capture-bodies", h[:2], h) }
	read := func(h string) {
		t.Helper()
		if _, err := store.Body(h); err != nil {
			t.Fatal(err)
		}
		time.Sleep(15 * time.Millisecond) // distinct mtimes
	}
	read(hashes[0])
	read(hashes[1])
	read(hashes[0]) // A is now the most recently used
	read(hashes[2]) // 300 > 250: the least recently used, B, goes
	if _, err := os.Stat(cacheFile(hashes[1])); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("least recently used entry kept: %v", err)
	}
	for _, i := range []int{0, 2} {
		if _, err := os.Stat(cacheFile(hashes[i])); err != nil {
			t.Fatalf("recent entry %d evicted: %v", i, err)
		}
	}
	var total int64
	_ = filepath.WalkDir(filepath.Join(root, "cold-cache", "capture-bodies"), func(_ string, d os.DirEntry, _ error) error {
		if d != nil && !d.IsDir() {
			if info, err := d.Info(); err == nil {
				total += info.Size()
			}
		}
		return nil
	})
	if total > 250 {
		t.Fatalf("cache is %d bytes, bound 250", total)
	}
	// B reads back through S3 again.
	before := store.ColdStats().ColdHits
	read(hashes[1])
	if store.ColdStats().ColdHits != before+1 {
		t.Fatalf("evicted body not re-fetched: %+v", store.ColdStats())
	}
	// One body larger than the whole bound is still served.
	tiny := newColdReadStore(t, root, client, 10)
	if got, err := tiny.Body(hashes[0]); err != nil || len(got) != 100 {
		t.Fatalf("body over the bound: %d, %v", len(got), err)
	}
}

func TestCaptureColdSingleflightFetchesAColdBodyOnce(t *testing.T) {
	root := t.TempDir()
	mock, client := newCaptureS3(t)
	hash, _ := coldBodyAt(t, root, "popular cold body", thirtyOneDays)
	tierAll(t, root, client)
	mock.mu.Lock()
	mock.getDelay = 150 * time.Millisecond
	mock.mu.Unlock()
	store := newColdReadStore(t, root, client, 0)

	var wg sync.WaitGroup
	errs := make(chan error, 24)
	for i := 0; i < 24; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got, err := store.Body(hash)
			if err != nil || string(got) != "popular cold body" {
				errs <- fmt.Errorf("Body = %q, %v", got, err)
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	if gets, _, _ := mock.counts(); gets != 1 {
		t.Fatalf("S3 GETs = %d for 24 concurrent readers, want 1", gets)
	}
	if st := store.ColdStats(); st.ColdHits != 1 || st.ColdFetchErrors != 0 {
		t.Fatalf("stats = %+v", st)
	}
}

// directColdClient is a CaptureColdClient over an in-memory object map whose
// GetToFile installs the file the way s3cold does (temp file, then rename), so
// a test can interleave work after the rename and before the caller's read.
type directColdClient struct {
	objects map[string][]byte
}

func (d *directColdClient) Prefix() string { return "choir-cold" }

func (d *directColdClient) GetToFile(_ context.Context, key, dstPath, _ string) (int64, error) {
	raw, ok := d.objects[key]
	if !ok {
		return 0, s3cold.ErrNotFound
	}
	if err := os.MkdirAll(filepath.Dir(dstPath), 0o750); err != nil {
		return 0, err
	}
	tmp, err := os.CreateTemp(filepath.Dir(dstPath), ".s3cold-get-*")
	if err != nil {
		return 0, err
	}
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		return 0, err
	}
	if err := tmp.Chmod(0o640); err != nil {
		_ = tmp.Close()
		return 0, err
	}
	if err := tmp.Close(); err != nil {
		return 0, err
	}
	return int64(len(raw)), os.Rename(tmp.Name(), dstPath)
}

// B1: GetToFile renames a body into the cache outside cacheMu. Two fetches of
// different hashes under a bound smaller than both bodies must not evict one
// another's file between its rename and its verified read. The hook holds both
// fetches until both downloads are in place, so without the in-flight guard the
// first to take cacheMu evicts the other's file every time.
func TestCaptureColdConcurrentFetchesDoNotEvictEachOthersInFlightBody(t *testing.T) {
	const rounds = 20
	for round := 0; round < rounds; round++ {
		root := t.TempDir()
		bodyA := strings.Repeat("A", 100)
		bodyB := strings.Repeat("B", 100)
		hashA, hashB := captureBodyHash(bodyA), captureBodyHash(bodyB)
		client := &directColdClient{objects: map[string][]byte{
			captureColdKey("choir-cold", hashA): []byte(bodyA),
			captureColdKey("choir-cold", hashB): []byte(bodyB),
		}}
		store := newColdReadStore(t, root, client, 150) // < 200, the sum of the two
		var downloaded sync.WaitGroup
		downloaded.Add(2)
		store.coldStore().afterGet = func(string) {
			downloaded.Done()
			downloaded.Wait()
		}

		var wg sync.WaitGroup
		errs := make(chan error, 2)
		for hash, want := range map[string]string{hashA: bodyA, hashB: bodyB} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				got, err := store.Body(hash)
				if err != nil || string(got) != want {
					errs <- fmt.Errorf("Body(%s) = %d bytes, %v", hash[:8], len(got), err)
				}
			}()
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			t.Fatalf("round %d: %v", round, err)
		}
		st := store.ColdStats()
		if st.ColdFetchErrors != 0 || st.ColdHits != 2 {
			t.Fatalf("round %d: stats = %+v, want 2 hits and 0 fetch errors", round, st)
		}
		c := store.coldStore()
		c.cacheMu.Lock()
		leaked := len(c.inFlight)
		c.cacheMu.Unlock()
		if leaked != 0 {
			t.Fatalf("round %d: %d in-flight entries left behind", round, leaked)
		}
		var total int64
		_ = filepath.WalkDir(c.cacheDir, func(_ string, d os.DirEntry, _ error) error {
			if d != nil && !d.IsDir() {
				if info, err := d.Info(); err == nil {
					total += info.Size()
				}
			}
			return nil
		})
		if total > 150 {
			t.Fatalf("round %d: cache is %d bytes after both fetches finished, bound 150", round, total)
		}
	}
}

// A mixed-case hash reads the same S3 key and cache file as its lower-case form.
func TestCaptureColdNormalizesHashCase(t *testing.T) {
	root := t.TempDir()
	body := "case body"
	hash := captureBodyHash(body)
	client := &directColdClient{objects: map[string][]byte{captureColdKey("choir-cold", hash): []byte(body)}}
	store := newColdReadStore(t, root, client, 0)
	got, err := store.coldBody(strings.ToUpper(hash))
	if err != nil || string(got) != body {
		t.Fatalf("coldBody(upper) = %q, %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(root, "cold-cache", "capture-bodies", hash[:2], hash)); err != nil {
		t.Fatalf("cache file not at the lower-case name: %v", err)
	}
}

func TestTierCaptureBodiesIsFailClosedAboutWhatItTouches(t *testing.T) {
	root := t.TempDir()
	mock, client := newCaptureS3(t)
	goodHash, goodPath := coldBodyAt(t, root, "good old body", thirtyOneDays)
	_, youngPath := coldBodyAt(t, root, "young body", 24*time.Hour)

	// Corrupt: the right name, other bytes.
	corruptHash := captureBodyHash("what the name says")
	corruptPath := filepath.Join(CaptureBodiesRoot(root), corruptHash[:2], corruptHash)
	if err := os.MkdirAll(filepath.Dir(corruptPath), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(corruptPath, []byte("what the file holds"), 0o640); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-thirtyOneDays)
	_ = os.Chtimes(corruptPath, old, old)

	// A symlink under a valid body name, to a real old body elsewhere.
	targetHash := captureBodyHash("symlink target")
	target := filepath.Join(t.TempDir(), "target")
	if err := os.WriteFile(target, []byte("symlink target"), 0o640); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(target, old, old)
	linkPath := filepath.Join(CaptureBodiesRoot(root), targetHash[:2], targetHash)
	_ = os.MkdirAll(filepath.Dir(linkPath), 0o750)
	if err := os.Symlink(target, linkPath); err != nil {
		t.Fatal(err)
	}

	// Stray names: a temp file, upper case, wrong shard, a directory with a
	// body's name, a short name.
	stray := []string{}
	shard := filepath.Join(CaptureBodiesRoot(root), goodHash[:2])
	otherShard := "00"
	if goodHash[:2] == "00" {
		otherShard = "11"
	}
	// (Upper case is refused by validCaptureBodyName, checked below; it cannot be
	// a file here because the filesystem under test may be case-insensitive.)
	if validCaptureBodyName(goodHash[:2], strings.ToUpper(goodHash)) || validCaptureBodyName(goodHash[:2], goodHash[:63]) {
		t.Fatal("validCaptureBodyName accepted a bad name")
	}
	// Valid hex of the right length, but not under its own shard.
	for _, name := range []string{".body-123", otherShard + goodHash[2:], "notahash", goodHash + ".tmp"} {
		p := filepath.Join(shard, name)
		if err := os.WriteFile(p, []byte("x"), 0o640); err != nil {
			t.Fatal(err)
		}
		_ = os.Chtimes(p, old, old)
		stray = append(stray, p)
	}
	wrongShard := filepath.Join(CaptureBodiesRoot(root), "zz", captureBodyHash("zz"))
	_ = os.MkdirAll(filepath.Dir(wrongShard), 0o750)
	_ = os.WriteFile(wrongShard, []byte("zz"), 0o640)
	_ = os.Chtimes(wrongShard, old, old)
	stray = append(stray, wrongShard)
	dirAsBody := filepath.Join(CaptureBodiesRoot(root), captureBodyHash("dir")[:2], captureBodyHash("dir"))
	_ = os.MkdirAll(dirAsBody, 0o750)

	rep, err := TierCaptureBodies(context.Background(), root, client, CaptureTierOptions{CollectResults: true})
	if err == nil {
		t.Fatalf("a corrupt body must fail the run: %+v", rep)
	}
	if rep.Tiered != 1 || rep.Errors != 1 || rep.SkippedYoung != 1 {
		t.Fatalf("report: %+v", rep)
	}
	if rep.SkippedInvalid < 6 {
		t.Fatalf("stray names not skipped: %+v", rep)
	}
	for name, p := range map[string]string{"corrupt": corruptPath, "young": youngPath, "dir": dirAsBody} {
		if _, err := os.Lstat(p); err != nil {
			t.Fatalf("%s was removed: %v", name, err)
		}
	}
	if fi, err := os.Lstat(linkPath); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("symlink touched: %v", err)
	}
	for _, p := range stray {
		if _, err := os.Lstat(p); err != nil {
			t.Fatalf("stray %s removed: %v", p, err)
		}
	}
	if _, err := os.Stat(goodPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("good body not tiered: %v", err)
	}
	if mock.objectCount() != 1 {
		t.Fatalf("S3 holds %d objects, want exactly the good body: %v", mock.objectCount(), mock.keys())
	}
	for k, v := range mock.keys() {
		if !strings.HasSuffix(k, goodHash) || string(v) != "good old body" {
			t.Fatalf("unexpected object %s", k)
		}
	}
}

func TestTierCaptureBodiesDryRunTouchesNothingAndMakesNoS3Call(t *testing.T) {
	root := t.TempDir()
	mock, client := newCaptureS3(t)
	_, p1 := coldBodyAt(t, root, "one", thirtyOneDays)
	_, p2 := coldBodyAt(t, root, "two", thirtyOneDays)
	rep, err := TierCaptureBodies(context.Background(), root, client, CaptureTierOptions{DryRun: true})
	if err != nil || rep.WouldTier != 2 || rep.Tiered != 0 || rep.BytesWouldTier != 6 {
		t.Fatalf("dry run: %+v %v", rep, err)
	}
	for _, p := range []string{p1, p2} {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("dry run removed %s", p)
		}
	}
	if g, put, h := mock.counts(); g+put+h != 0 {
		t.Fatalf("dry run called S3: %d %d %d", g, put, h)
	}
	// A dry run needs no store at all.
	if rep, err := TierCaptureBodies(context.Background(), root, nil, CaptureTierOptions{DryRun: true}); err != nil || rep.WouldTier != 2 {
		t.Fatalf("storeless dry run: %+v %v", rep, err)
	}
	if _, err := TierCaptureBodies(context.Background(), root, nil, CaptureTierOptions{}); err == nil {
		t.Fatal("an apply run with no store must refuse")
	}
}

func TestTierCaptureBodiesSkipsAnUploadForAnObjectAlreadyOnS3(t *testing.T) {
	root := t.TempDir()
	mock, client := newCaptureS3(t)
	hash, p := coldBodyAt(t, root, "already uploaded", thirtyOneDays)
	if err := client.PutFile(context.Background(), "choir-cold/capture-bodies/"+hash[:2]+"/"+hash, p, hash, int64(len("already uploaded"))); err != nil {
		t.Fatal(err)
	}
	_, putsBefore, _ := mock.counts()
	rep := tierAll(t, root, client)
	if _, puts, _ := mock.counts(); puts != putsBefore {
		t.Fatalf("redundant PUT: %d -> %d", putsBefore, puts)
	}
	if rep.Tiered != 1 || rep.AlreadyOnS3 != 1 {
		t.Fatalf("report: %+v", rep)
	}
	if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("local body kept: %v", err)
	}
}

func TestTierCaptureBodiesRespectsMaxFilesAndTimeBudget(t *testing.T) {
	root := t.TempDir()
	_, client := newCaptureS3(t)
	for _, c := range []string{"a1", "a2", "a3"} {
		coldBodyAt(t, root, c, thirtyOneDays)
	}
	rep, err := TierCaptureBodies(context.Background(), root, client, CaptureTierOptions{MaxFiles: 2})
	if err != nil || rep.Tiered != 2 {
		t.Fatalf("MaxFiles: %+v %v", rep, err)
	}
	rep, err = TierCaptureBodies(context.Background(), root, client, CaptureTierOptions{TimeBudget: time.Nanosecond})
	if err != nil || !rep.StoppedByBudget || rep.Tiered != 0 {
		t.Fatalf("TimeBudget: %+v %v", rep, err)
	}
	rep, err = TierCaptureBodies(context.Background(), root, client, CaptureTierOptions{})
	if err != nil || rep.Tiered != 1 || rep.StoppedByBudget {
		t.Fatalf("rest: %+v %v", rep, err)
	}
}

func TestTierCaptureBodiesKeepsABodyAWriterReusedDuringTheTier(t *testing.T) {
	root := t.TempDir()
	mock, client := newCaptureS3(t)
	hash, p := coldBodyAt(t, root, "reused while tiering", thirtyOneDays)
	writer := newCaptureBodyStore(CaptureBodiesRoot(root), nil)
	rep, err := TierCaptureBodies(context.Background(), root, client, CaptureTierOptions{
		CollectResults: true,
		// The writer reuses the body after the upload, before the unlink:
		// PutBody finds it, refreshes its mtime and returns.
		beforeEvict: func(path string) {
			if _, err := writer.PutBody([]byte("reused while tiering")); err != nil {
				t.Error(err)
			}
		},
	})
	if err != nil {
		t.Fatalf("tier: %v", err)
	}
	if rep.Tiered != 0 || rep.SkippedYoung != 1 {
		t.Fatalf("a reused body was tiered: %+v", rep)
	}
	if _, err := os.Stat(p); err != nil {
		t.Fatalf("a reused body was removed: %v", err)
	}
	if _, ok := mock.object("choir-cold/capture-bodies/" + hash[:2] + "/" + hash); !ok {
		t.Fatal("the upload before the refresh should stand")
	}
}

func TestTierCaptureBodiesKeepsABodyReplacedDuringTheTier(t *testing.T) {
	root := t.TempDir()
	_, client := newCaptureS3(t)
	_, p := coldBodyAt(t, root, "replaced while tiering", thirtyOneDays)
	rep, err := TierCaptureBodies(context.Background(), root, client, CaptureTierOptions{
		beforeEvict: func(path string) {
			// Same name and bytes, a different file: not the one verified.
			tmp := path + ".swap"
			_ = os.WriteFile(tmp, []byte("replaced while tiering"), 0o640)
			old := time.Now().Add(-thirtyOneDays)
			_ = os.Chtimes(tmp, old, old)
			if err := os.Rename(tmp, path); err != nil {
				t.Error(err)
			}
		},
	})
	if err != nil || rep.Tiered != 0 || rep.SkippedReplaced != 1 {
		t.Fatalf("replaced body: %+v %v", rep, err)
	}
	if _, err := os.Stat(p); err != nil {
		t.Fatalf("replaced body removed: %v", err)
	}
}

type faultyCaptureStore struct {
	*s3cold.Client
	failPut  bool
	headWrap func(s3cold.ObjectMeta) s3cold.ObjectMeta
	headCall int
}

func (f *faultyCaptureStore) PutFile(ctx context.Context, key, localPath, sha string, size int64) error {
	if f.failPut {
		return errors.New("put refused")
	}
	return f.Client.PutFile(ctx, key, localPath, sha, size)
}

func (f *faultyCaptureStore) HeadObject(ctx context.Context, key string) (s3cold.ObjectMeta, error) {
	m, err := f.Client.HeadObject(ctx, key)
	f.headCall++
	if err == nil && f.headWrap != nil {
		m = f.headWrap(m)
	}
	return m, err
}

func TestTierCaptureBodiesKeepsTheLocalBodyWhenS3CannotBeVerified(t *testing.T) {
	for name, fault := range map[string]*faultyCaptureStore{
		"upload fails":     {failPut: true},
		"head wrong sha":   {headWrap: func(m s3cold.ObjectMeta) s3cold.ObjectMeta { m.SHA256 = strings.Repeat("0", 64); return m }},
		"head wrong size":  {headWrap: func(m s3cold.ObjectMeta) s3cold.ObjectMeta { m.Size++; return m }},
		"head says absent": {headWrap: func(m s3cold.ObjectMeta) s3cold.ObjectMeta { m.Exists = false; return m }},
		"head has no sha":  {headWrap: func(m s3cold.ObjectMeta) s3cold.ObjectMeta { m.SHA256 = ""; return m }},
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			_, client := newCaptureS3(t)
			fault.Client = client
			_, p := coldBodyAt(t, root, "must not be lost", thirtyOneDays)
			rep, err := TierCaptureBodies(context.Background(), root, fault, CaptureTierOptions{})
			if err == nil || rep.Errors != 1 || rep.Tiered != 0 {
				t.Fatalf("unverifiable upload: %+v %v", rep, err)
			}
			if _, err := os.Stat(p); err != nil {
				t.Fatalf("local body removed without a verified S3 copy: %v", err)
			}
		})
	}
}

func TestRehydrateCaptureBodiesRestoresExactBytesAndLeavesS3Intact(t *testing.T) {
	root := t.TempDir()
	mock, client := newCaptureS3(t)
	hashA, pA := coldBodyAt(t, root, "tiered body A", thirtyOneDays)
	hashB, pB := coldBodyAt(t, root, "tiered body B", thirtyOneDays)
	tierAll(t, root, client)
	objects := mock.objectCount()

	dry, err := RehydrateCaptureBodies(context.Background(), root, nil, client, CaptureRehydrateOptions{Hashes: []string{hashA, "sha256:" + hashB}, DryRun: true})
	if err != nil || dry.WouldRehydrate != 2 || dry.Rehydrated != 0 {
		t.Fatalf("dry run: %+v %v", dry, err)
	}
	if _, err := os.Stat(pA); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("dry run restored a body")
	}

	rep, err := RehydrateCaptureBodies(context.Background(), root, nil, client, CaptureRehydrateOptions{Hashes: []string{hashA, hashB, captureBodyHash("never tiered")}, CollectResults: true})
	if err != nil || rep.Rehydrated != 2 || rep.NotInCold != 1 || rep.Errors != 0 {
		t.Fatalf("rehydrate: %+v %v", rep, err)
	}
	for p, want := range map[string]string{pA: "tiered body A", pB: "tiered body B"} {
		got, err := os.ReadFile(p)
		info, serr := os.Stat(p)
		if err != nil || string(got) != want || serr != nil || info.Mode().Perm() != 0o640 {
			t.Fatalf("restored %s: %q %v mode=%v", p, got, err, info)
		}
	}
	if mock.objectCount() != objects {
		t.Fatalf("rehydration changed S3: %d -> %d objects", objects, mock.objectCount())
	}
	// Idempotent: a second pass finds both local.
	again, err := RehydrateCaptureBodies(context.Background(), root, nil, client, CaptureRehydrateOptions{Hashes: []string{hashA, hashB}})
	if err != nil || again.AlreadyLocal != 2 || again.Rehydrated != 0 {
		t.Fatalf("second pass: %+v %v", again, err)
	}
	// Bad input refuses; with neither hashes nor a database there is no set.
	if _, err := RehydrateCaptureBodies(context.Background(), root, nil, client, CaptureRehydrateOptions{Hashes: []string{"not-a-hash"}}); err == nil {
		t.Fatal("an invalid hash must refuse")
	}
	if _, err := RehydrateCaptureBodies(context.Background(), root, nil, client, CaptureRehydrateOptions{}); err == nil {
		t.Fatal("no hashes and no database must refuse")
	}
	// A corrupt object is an error and leaves nothing local.
	hashC, pC := coldBodyAt(t, root, "tiered body C", thirtyOneDays)
	tierAll(t, root, client)
	mock.mu.Lock()
	mock.serve["choir-cold/capture-bodies/"+hashC[:2]+"/"+hashC] = []byte("corrupt")
	mock.mu.Unlock()
	bad, err := RehydrateCaptureBodies(context.Background(), root, nil, client, CaptureRehydrateOptions{Hashes: []string{hashC}})
	if err == nil || bad.Errors != 1 {
		t.Fatalf("corrupt object: %+v %v", bad, err)
	}
	if _, err := os.Stat(pC); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a corrupt download was installed")
	}
}

// N3: a local path that exists counts as AlreadyLocal only when it is a regular
// file whose bytes are the hash. A corrupt regular file is replaced by a
// verified download; a symlink or directory fails closed.
func TestRehydrateCaptureBodiesVerifiesWhatIsAlreadyLocal(t *testing.T) {
	root := t.TempDir()
	mock, client := newCaptureS3(t)
	ctx := context.Background()
	hashOK, pOK := coldBodyAt(t, root, "intact local body", thirtyOneDays)
	hashBad, pBad := coldBodyAt(t, root, "body that will be truncated", thirtyOneDays)
	hashLink, pLink := coldBodyAt(t, root, "body that becomes a symlink", thirtyOneDays)
	hashDir, pDir := coldBodyAt(t, root, "body that becomes a directory", thirtyOneDays)
	tierAll(t, root, client)
	objects := mock.objectCount()
	for _, p := range []string{pOK, pBad, pLink, pDir} {
		if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s not tiered: %v", p, err)
		}
	}
	write := func(p, content string, mode os.FileMode) {
		t.Helper()
		if err := os.WriteFile(p, []byte(content), mode); err != nil {
			t.Fatal(err)
		}
	}
	write(pOK, "intact local body", 0o640)
	write(pBad, "body that", 0o600) // truncated
	outside := filepath.Join(t.TempDir(), "elsewhere")
	write(outside, "do not touch", 0o600)
	if err := os.Symlink(outside, pLink); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(pDir, 0o750); err != nil {
		t.Fatal(err)
	}

	// A dry run plans the corrupt file's replacement and changes nothing.
	dry, err := RehydrateCaptureBodies(ctx, root, nil, client, CaptureRehydrateOptions{Hashes: []string{hashOK, hashBad}, DryRun: true})
	if err != nil || dry.AlreadyLocal != 1 || dry.WouldRehydrate != 1 {
		t.Fatalf("dry run: %+v %v", dry, err)
	}
	if got, _ := os.ReadFile(pBad); string(got) != "body that" {
		t.Fatalf("dry run changed the corrupt file: %q", got)
	}

	rep, err := RehydrateCaptureBodies(ctx, root, nil, client, CaptureRehydrateOptions{Hashes: []string{hashOK, hashBad}, CollectResults: true})
	if err != nil || rep.AlreadyLocal != 1 || rep.Rehydrated != 1 || rep.ReplacedCorrupt != 1 || rep.Errors != 0 {
		t.Fatalf("corrupt replacement: %+v %v", rep, err)
	}
	got, err := os.ReadFile(pBad)
	info, serr := os.Lstat(pBad)
	if err != nil || string(got) != "body that will be truncated" || serr != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0o640 {
		t.Fatalf("replaced body: %q %v mode=%v", got, err, info)
	}
	if got, _ := os.ReadFile(pOK); string(got) != "intact local body" {
		t.Fatalf("intact body changed: %q", got)
	}
	// Nothing temporary is left in the shard.
	entries, _ := os.ReadDir(filepath.Dir(pBad))
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".s3cold") {
			t.Fatalf("shard has a leftover temp file: %s", e.Name())
		}
	}

	// A symlink and a directory fail closed, untouched.
	bad, err := RehydrateCaptureBodies(ctx, root, nil, client, CaptureRehydrateOptions{Hashes: []string{hashLink, hashDir}})
	if err == nil || bad.Errors != 2 || bad.AlreadyLocal != 0 || bad.Rehydrated != 0 {
		t.Fatalf("non-regular paths: %+v %v", bad, err)
	}
	if li, err := os.Lstat(pLink); err != nil || li.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("symlink replaced: %v %v", li, err)
	}
	if got, _ := os.ReadFile(outside); string(got) != "do not touch" {
		t.Fatalf("symlink target written through: %q", got)
	}
	if di, err := os.Lstat(pDir); err != nil || !di.IsDir() {
		t.Fatalf("directory replaced: %v %v", di, err)
	}

	// A corrupt local file whose object S3 lacks is an error, not not_in_cold,
	// and the file is left for the operator.
	orphan := captureBodyHash("never tiered orphan")
	pOrphan := filepath.Join(CaptureBodiesRoot(root), orphan[:2], orphan)
	if err := os.MkdirAll(filepath.Dir(pOrphan), 0o750); err != nil {
		t.Fatal(err)
	}
	write(pOrphan, "not the orphan", 0o640)
	orph, err := RehydrateCaptureBodies(ctx, root, nil, client, CaptureRehydrateOptions{Hashes: []string{orphan}})
	if err == nil || orph.Errors != 1 || orph.NotInCold != 0 {
		t.Fatalf("corrupt local with no S3 copy: %+v %v", orph, err)
	}
	if got, _ := os.ReadFile(pOrphan); string(got) != "not the orphan" {
		t.Fatalf("orphan changed: %q", got)
	}
	if mock.objectCount() != objects {
		t.Fatalf("rehydration changed S3: %d -> %d objects", objects, mock.objectCount())
	}
}

func TestRehydrateCaptureBodiesFromTheCaptureRowsRoundTrip(t *testing.T) {
	f := newCaptureGCFixture(t)
	mock, client := newCaptureS3(t)
	hashT, pT := f.body("tiered and live", thirtyOneDays)
	hashL, pL := f.body("local and live", thirtyOneDays)
	never := captureBodyHash("named by a row, in no store")
	f.row("cap-1", captureMeta(hashT, hashT, ""), false)
	f.row("cap-2", captureMeta(hashL, never, ""), false)
	if rep, err := TierCaptureBodies(context.Background(), f.root, client, CaptureTierOptions{}); err != nil || rep.Tiered != 2 {
		t.Fatalf("tier: %+v %v", rep, err)
	}
	// One body comes back by hand; the other stays tiered.
	if _, err := RehydrateCaptureBodies(context.Background(), f.root, nil, client, CaptureRehydrateOptions{Hashes: []string{hashL}}); err != nil {
		t.Fatal(err)
	}
	if exists(pT) || !exists(pL) {
		t.Fatalf("setup: tiered present=%v local present=%v", exists(pT), exists(pL))
	}
	objects := mock.objectCount()

	dry, err := RehydrateCaptureBodies(context.Background(), f.root, f.store.corpus(), nil, CaptureRehydrateOptions{DryRun: true})
	if err != nil || dry.WouldRehydrate != 2 || dry.AlreadyLocal != 1 || exists(pT) {
		t.Fatalf("dry run (no client): %+v %v", dry, err)
	}
	rep, err := RehydrateCaptureBodies(context.Background(), f.root, f.store.corpus(), client, CaptureRehydrateOptions{})
	if err != nil {
		t.Fatalf("rehydrate from rows: %v (%+v)", err, rep)
	}
	// Three hashes are named: one restored, one already local, one that no
	// store has (not an error).
	if rep.Considered != 3 || rep.Rehydrated != 1 || rep.AlreadyLocal != 1 || rep.NotInCold != 1 || rep.Errors != 0 {
		t.Fatalf("report: %+v", rep)
	}
	if got, err := os.ReadFile(pT); err != nil || string(got) != "tiered and live" {
		t.Fatalf("restored body: %q %v", got, err)
	}
	if mock.objectCount() != objects {
		t.Fatal("S3 changed")
	}
}

// The collector walks the bodies on local disk. A body that is only on S3 is
// not on that walk: it is neither deleted nor made to fail the pass, a row that
// names it is counted as named-but-missing, and the object stays on S3.
func TestArtifactGCIgnoresTieredCaptureBodiesAndKeepsTheirObjects(t *testing.T) {
	f := newCaptureGCFixture(t)
	mock, client := newCaptureS3(t)
	hashT, pT := f.body("tiered and named", thirtyOneDays)
	hashL, pL := f.body("local and named", thirtyOneDays)
	deadHash, deadP := f.body("nobody names me", thirtyOneDays)
	f.row("cap", captureMeta(hashT, hashL, ""), false)
	if rep, err := TierCaptureBodies(context.Background(), f.root, client, CaptureTierOptions{}); err != nil || rep.Tiered != 3 {
		t.Fatalf("tier: %+v %v", rep, err)
	}
	// Two come back, aged as before; the named one stays only on S3.
	if _, err := RehydrateCaptureBodies(context.Background(), f.root, nil, client, CaptureRehydrateOptions{Hashes: []string{hashL, deadHash}}); err != nil {
		t.Fatal(err)
	}
	aged := time.Now().Add(-thirtyOneDays)
	for _, p := range []string{pL, deadP} {
		if err := os.Chtimes(p, aged, aged); err != nil {
			t.Fatal(err)
		}
	}
	objects := mock.objectCount()

	rep := f.run(ArtifactGCConfig{Mode: "active", ActiveNamespaces: ParseArtifactGCNamespaces("capture-bodies")}).Namespaces["capture-bodies"]
	if rep.Mode != ArtifactGCModeActive || rep.Scanned != 2 || rep.Live != 1 || rep.Deleted != 1 {
		t.Fatalf("the walk counted a tiered body or missed a local one: %+v", rep)
	}
	if rep.NamedByRows != 2 || rep.NamedMissingOnDisk != 1 {
		t.Fatalf("named %d missing %d: %+v", rep.NamedByRows, rep.NamedMissingOnDisk, rep)
	}
	if exists(pT) || !exists(pL) || exists(deadP) {
		t.Fatalf("tiered present=%v local present=%v dead present=%v", exists(pT), exists(pL), exists(deadP))
	}
	if mock.objectCount() != objects {
		t.Fatalf("the collector changed S3: %d -> %d", objects, mock.objectCount())
	}
	// The tiered body still reads.
	store := newColdReadStore(t, f.root, client, 0)
	if got, err := store.Body(hashT); err != nil || string(got) != "tiered and named" {
		t.Fatalf("tiered body after the collector: %q %v", got, err)
	}
}

func TestCaptureBodyHealthReportsColdStatsAlongsideTape(t *testing.T) {
	f := newCaptureGCFixture(t)
	_, client := newCaptureS3(t)
	hash, _ := f.body("health body", thirtyOneDays)
	if rep, err := TierCaptureBodies(context.Background(), f.root, client, CaptureTierOptions{}); err != nil || rep.Tiered != 1 {
		t.Fatalf("tier: %+v %v", rep, err)
	}
	health := func() (out struct {
		Tape          json.RawMessage `json:"tape"`
		CaptureBodies *struct {
			Enabled bool   `json:"cold_enabled"`
			Hits    uint64 `json:"cold_hits"`
			Cache   uint64 `json:"cold_cache_hits"`
			Errors  uint64 `json:"cold_fetch_errors"`
		} `json:"capture_bodies"`
	}) {
		t.Helper()
		rec := httptest.NewRecorder()
		NewHandler(f.svc).HandleHealth(rec, httptest.NewRequest(http.MethodGet, "/health", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("health = %d", rec.Code)
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	if h := health(); h.CaptureBodies == nil || h.CaptureBodies.Enabled || len(h.Tape) == 0 {
		t.Fatalf("before a cold store: %+v", h)
	}
	// The host process attaches one store and shares it with the handler's.
	handlerStore := newCaptureBodyStore(CaptureBodiesRoot(f.root), nil)
	handlerStore.SetColdStore(client, "", 0)
	f.svc.CaptureBodyStore().ShareColdStore(handlerStore)
	for i := 0; i < 3; i++ {
		store := handlerStore
		if i == 1 {
			store = f.svc.CaptureBodyStore()
		}
		if got, err := store.Body(hash); err != nil || string(got) != "health body" {
			t.Fatalf("Body: %q %v", got, err)
		}
	}
	_, _ = f.svc.CaptureBodyStore().Body(captureBodyHash("absent everywhere"))
	h := health()
	if h.CaptureBodies == nil || !h.CaptureBodies.Enabled || h.CaptureBodies.Hits != 1 || h.CaptureBodies.Cache != 2 || h.CaptureBodies.Errors != 0 {
		t.Fatalf("capture_bodies = %+v", h.CaptureBodies)
	}
	if len(h.Tape) == 0 {
		t.Fatal("tape block lost")
	}
}

// The route a guest and the host read bodies through: a live capture whose body
// was tiered answers 200 with the bytes; one S3 does not have answers 404; a
// transient S3 failure answers 500, never 404.
func TestHandleCaptureBodyReadsThroughS3AndKeeps404ForUnknownHashes(t *testing.T) {
	mem := objectgraph.NewMemoryStore()
	svc := objectgraph.NewService(objectgraph.Config{Memory: mem, Durable: mem})
	defer svc.Close()
	h := NewObjectGraphHandler(svc, mem)
	paper := &vmctl.GuestOwnership{Found: true, UserID: "paper-owner", ComputerID: "computer-paper"}
	reader := &vmctl.GuestOwnership{Found: true, UserID: "reader-owner", ComputerID: "computer-reader"}
	if err := h.ConfigureGuestBinding(fakeGuestLookup{"10.200.1.2": paper, "10.200.9.9": reader}); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	h.ConfigureCaptureBodies(CaptureBodiesRoot(root))
	mock, client := newCaptureS3(t)
	h.CaptureBodyStore().SetColdStore(client, "", 0)

	fetched := time.Date(2026, 10, 11, 10, 0, 0, 0, time.UTC)
	items := []sourcegraph.CaptureItem{
		{Item: sources.Item{ID: "item-1", SourceID: "rss:example", SourceType: sources.SourceTypeRSS, Title: "One", Body: "Body one, to be tiered", URL: "https://example.com/1", FetchedAt: fetched}},
		{Item: sources.Item{ID: "item-2", SourceID: "rss:example", SourceType: sources.SourceTypeRSS, Title: "Two", Body: "Body two, lost from both stores", URL: "https://example.com/2", FetchedAt: fetched}},
	}
	raw, _ := json.Marshal(CaptureWriteRequest{OwnerID: "paper-owner", ComputerID: "computer-paper", Items: items})
	post := httptest.NewRequest(http.MethodPost, "/internal/platform/captures", bytes.NewReader(raw))
	post.RemoteAddr = "10.200.1.2:40000"
	rec := httptest.NewRecorder()
	h.HandleCaptures(rec, post)
	if rec.Code != http.StatusOK {
		t.Fatalf("capture write = %d %s", rec.Code, rec.Body)
	}
	var wrote CaptureWriteResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &wrote); err != nil || len(wrote.Captured) != 2 {
		t.Fatalf("write response: %+v %v", wrote, err)
	}
	hashOf := func(i int) string {
		obj, err := svc.GetObject(context.Background(), wrote.Captured[i].CaptureID)
		if err != nil {
			t.Fatal(err)
		}
		meta, err := objectgraph.WebCaptureMetadataFromObject(obj)
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimPrefix(meta.ContentBlobID, "sha256:")
	}
	tieredHash, lostHash := hashOf(0), hashOf(1)
	// Age every body, tier them, then lose the second's object from S3.
	for _, hh := range []string{tieredHash, lostHash} {
		p := filepath.Join(CaptureBodiesRoot(root), hh[:2], hh)
		old := time.Now().Add(-thirtyOneDays)
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}
	if rep, err := TierCaptureBodies(context.Background(), root, client, CaptureTierOptions{}); err != nil || rep.Tiered < 2 {
		t.Fatalf("tier: %+v %v", rep, err)
	}
	mock.mu.Lock()
	delete(mock.objects, "choir-cold/capture-bodies/"+lostHash[:2]+"/"+lostHash)
	mock.mu.Unlock()

	get := func(hash string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/internal/platform/captures/bodies/"+hash, nil)
		req.RemoteAddr = "10.200.9.9:40000" // a bound guest of another owner: a world capture is shared
		out := httptest.NewRecorder()
		h.HandleCaptureBody(out, req)
		return out
	}
	if out := get(tieredHash); out.Code != http.StatusOK || out.Body.String() != "Body one, to be tiered" {
		t.Fatalf("tiered body = %d %q", out.Code, out.Body)
	}
	if out := get(lostHash); out.Code != http.StatusNotFound {
		t.Fatalf("a body S3 lacks must stay 404, got %d %s", out.Code, out.Body)
	}
	if out := get(captureBodyHash("no row names this")); out.Code != http.StatusNotFound {
		t.Fatalf("unnamed hash = %d", out.Code)
	}
	// Transient S3 failure on a cold body that is not cached: 500, not 404.
	freshHash := tieredHash
	if err := os.RemoveAll(filepath.Join(root, "cold-cache")); err != nil {
		t.Fatal(err)
	}
	mock.mu.Lock()
	mock.failGets = 1000
	mock.mu.Unlock()
	if out := get(freshHash); out.Code != http.StatusInternalServerError {
		t.Fatalf("transient S3 failure = %d %s, want 500", out.Code, out.Body)
	}
	if st := h.CaptureBodyStore().ColdStats(); st.ColdFetchErrors != 1 || st.ColdHits != 1 {
		t.Fatalf("stats = %+v", st)
	}
}
