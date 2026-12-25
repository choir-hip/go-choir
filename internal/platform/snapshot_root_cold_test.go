package platform

// The numbered cases are the failure list of snapshot_root_cold.go.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/persistentdisk"
	"github.com/yusefmosiah/go-choir/internal/s3cold"
)

// rootColdStore is fakeColdStore with the S3 client's types and a delete.
type rootColdStore struct {
	*fakeColdStore
	gets, deletes int
	getErr        error
	deleteErr     map[string]error
	damage        bool
}

func newRootColdStore() *rootColdStore { return &rootColdStore{fakeColdStore: newFakeColdStore()} }

func (r *rootColdStore) HeadObject(ctx context.Context, key string) (s3cold.ObjectMeta, error) {
	m, err := r.fakeColdStore.HeadObject(ctx, key)
	return s3cold.ObjectMeta{Exists: m.Exists, Size: m.Size, SHA256: m.SHA256}, err
}

func (r *rootColdStore) GetToFile(_ context.Context, key, dst, want string) (int64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.gets++
	if r.getErr != nil {
		return 0, r.getErr
	}
	raw, ok := r.objects[key]
	if !ok {
		return 0, s3cold.ErrNotFound
	}
	if r.damage {
		raw = bytes.Replace(raw, []byte("body of"), []byte("BODY OF"), 1)
	} else if gcDigest(string(raw)) != want {
		return 0, s3cold.ErrDigestMismatch
	}
	return int64(len(raw)), os.WriteFile(dst, raw, 0o640)
}

func (r *rootColdStore) DeleteObject(_ context.Context, key string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.deletes++
	if err := r.deleteErr[key]; err != nil {
		return err
	}
	delete(r.objects, key)
	return nil
}

func (r *rootColdStore) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.objects)
}

const coldComputer = "computer-cold"

// coldFixture registers named roots at heads 10, 20, ... for each chunk list,
// oldest first, two days old.
func coldFixture(t *testing.T, roots ...[]string) (*gcFixture, *rootColdStore, []string) {
	t.Helper()
	f := newGCFixture(t)
	var ids []string
	for i, names := range roots {
		id := gcDigest("cold-root/" + names[0])
		var chunks []string
		for _, n := range names {
			body := "body of " + n
			f.writeAged("sha256/file-cas-chunks/"+coldComputer+"/"+gcDigest(body), []byte(body), 48*time.Hour)
			chunks = append(chunks, gcDigest(body))
		}
		head := int64(10 * (i + 1))
		f.nameRoot(coldComputer, id, head)
		if _, err := f.service.RecordVerifiedSnapshotRoot(f.ctx, coldComputer, id, head, chunks); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	if _, err := f.store.db.Exec(`UPDATE computer_snapshot_roots SET created_at=?`, time.Now().UTC().Add(-48*time.Hour)); err != nil {
		t.Fatal(err)
	}
	return f, newRootColdStore(), ids
}

func (f *gcFixture) archive(store *rootColdStore, opts SnapshotRootArchiveOptions) (SnapshotRootArchiveReport, error) {
	f.t.Helper()
	if opts.packBytes == 0 {
		opts.packBytes = 1 // one chunk a pack
	}
	return ArchiveSnapshotRoots(f.ctx, f.store.db, f.root, store, opts)
}

func (f *gcFixture) archivedRoots() []string {
	f.t.Helper()
	keys, err := querySnapshotRootKeys(f.ctx, f.store.db, `SELECT computer_id, root FROM computer_snapshot_root_archives WHERE archived_at IS NOT NULL ORDER BY root`)
	if err != nil {
		f.t.Fatal(err)
	}
	var out []string
	for _, k := range keys {
		out = append(out, k.root)
	}
	return out
}

func (f *gcFixture) removeChunk(name string) string {
	f.t.Helper()
	d := gcDigest("body of " + name)
	if err := os.Remove(filepath.Join(f.root, "sha256/file-cas-chunks", coldComputer, d)); err != nil {
		f.t.Fatal(err)
	}
	return d
}

func TestOnlyRestorePointsPastTheNewestTwoAreArchivedAndNoLocalFileGoes(t *testing.T) {
	f, s3, ids := coldFixture(t, []string{"a1", "a2", "shared"}, []string{"b1", "shared"}, []string{"c1", "shared"})
	rep, err := f.archive(s3, SnapshotRootArchiveOptions{})
	if err != nil || rep.Archived != 1 || rep.Packs != 3 || s3.count() != 3 {
		t.Fatalf("report %+v, %d objects, %v", rep, s3.count(), err)
	}
	if got := f.archivedRoots(); len(got) != 1 || got[0] != ids[0] {
		t.Fatalf("archived %v, want the oldest root only", got)
	}
	for _, n := range []string{"a1", "a2", "shared", "b1", "c1"} {
		if !exists(filepath.Join(f.root, "sha256/file-cas-chunks", coldComputer, gcDigest("body of "+n))) {
			t.Fatalf("the archive removed local chunk %s", n)
		}
	}
	// A second pass has nothing to do.
	if rep, err := f.archive(s3, SnapshotRootArchiveOptions{}); err != nil || rep.Eligible != 0 || s3.puts != 3 {
		t.Fatalf("second pass %+v, puts %d, %v", rep, s3.puts, err)
	}
}

func TestAYoungRestorePointIsNotArchived(t *testing.T) {
	f, s3, _ := coldFixture(t, []string{"a"}, []string{"b"}, []string{"c"})
	if _, err := f.store.db.Exec(`UPDATE computer_snapshot_roots SET created_at=?`, time.Now().UTC().Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if rep, err := f.archive(s3, SnapshotRootArchiveOptions{}); err != nil || rep.Eligible != 0 {
		t.Fatalf("%+v %v", rep, err)
	}
	if rep, err := f.archive(s3, SnapshotRootArchiveOptions{AllowZeroAge: true}); err != nil || rep.Archived != 1 {
		t.Fatalf("%+v %v", rep, err)
	}
}

// Case 1.
func TestAnUploadS3DoesNotConfirmIsNotAnArchive(t *testing.T) {
	for name, breakIt := range map[string]func(*rootColdStore){
		"put fails":  func(s *rootColdStore) { s.putErr = errors.New("boom") },
		"head fails": func(s *rootColdStore) { s.headErr = errors.New("boom") },
		"size":       func(s *rootColdStore) { s.headSize = 7 },
		"digest":     func(s *rootColdStore) { s.headSHA = strings.Repeat("0", 64) },
	} {
		t.Run(name, func(t *testing.T) {
			f, s3, _ := coldFixture(t, []string{"a"}, []string{"b"}, []string{"c"})
			breakIt(s3)
			if rep, err := f.archive(s3, SnapshotRootArchiveOptions{}); err == nil || rep.Archived != 0 {
				t.Fatalf("%+v %v", rep, err)
			}
			if got := f.archivedRoots(); len(got) != 0 {
				t.Fatalf("archived %v", got)
			}
		})
	}
}

// Case 1: a damaged local chunk is never archived.
func TestALocalChunkThatFailsItsHashStopsTheArchive(t *testing.T) {
	f, s3, _ := coldFixture(t, []string{"a"}, []string{"b"}, []string{"c"})
	f.writeAged("sha256/file-cas-chunks/"+coldComputer+"/"+gcDigest("body of a"), []byte("torn"), time.Hour)
	if rep, err := f.archive(s3, SnapshotRootArchiveOptions{}); err == nil || rep.Archived != 0 || s3.puts != 0 {
		t.Fatalf("%+v puts=%d %v", rep, s3.puts, err)
	}
}

// Case 2.
func TestAnInterruptedArchiveIsContinuedNotRepeated(t *testing.T) {
	f, s3, _ := coldFixture(t, []string{"a1", "a2", "a3"}, []string{"b"}, []string{"c"})
	s3.afterPut = func(string) {
		if s3.puts == 2 { // runs under the store's lock
			s3.putErr = errors.New("the network went")
		}
	}
	if _, err := f.archive(s3, SnapshotRootArchiveOptions{}); err == nil || len(f.archivedRoots()) != 0 {
		t.Fatalf("half an archive counts: %v", err)
	}
	s3.afterPut, s3.putErr = nil, nil
	if rep, err := f.archive(s3, SnapshotRootArchiveOptions{}); err != nil || rep.Packs != 1 || len(f.archivedRoots()) != 1 {
		t.Fatalf("%+v %v", rep, err)
	}
}

// Cases 2 and 3: the root goes in the middle of its archive.
func TestARootPrunedDuringItsArchiveLeavesNothingAfterTheNextPass(t *testing.T) {
	f, s3, ids := coldFixture(t, []string{"a1", "a2"}, []string{"b"}, []string{"c"})
	s3.afterPut = func(string) {
		if s3.puts != 1 {
			return
		}
		if _, err := f.store.db.Exec(`DELETE FROM computer_snapshot_roots WHERE root=?`, ids[0]); err != nil {
			t.Error(err)
		}
		f.removeChunk("a2")
	}
	if rep, err := f.archive(s3, SnapshotRootArchiveOptions{}); err != nil || rep.Gone != 1 || rep.Archived != 0 {
		t.Fatalf("%+v %v", rep, err)
	}
	// An object whose row was never written is removed too.
	s3.objects[snapshotRootPackKey("choir-cold", snapshotRootKey{coldComputer, ids[0]}, 1)] = []byte("orphan")
	if rep, err := f.archive(s3, SnapshotRootArchiveOptions{}); err != nil || rep.Expired != 1 || s3.count() != 0 {
		t.Fatalf("%+v, %d objects left, %v", rep, s3.count(), err)
	}
	for _, table := range []string{"computer_snapshot_root_packs", "computer_snapshot_root_archives"} {
		var n int
		if err := f.store.db.QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&n); err != nil || n != 0 {
			t.Fatalf("%s keeps %d rows, %v", table, n, err)
		}
	}
}

func heldAnswer(t *testing.T, h *Handler, query string, digests ...string) (int, map[string][]string) {
	t.Helper()
	body, _ := json.Marshal(heldChunksRequest{ComputerID: coldComputer, Digests: digests})
	req := httptest.NewRequest(http.MethodPost, "/internal/computers/files/held-chunks"+query, bytes.NewReader(body))
	req.Header.Set("X-Internal-Caller", "true")
	rec := httptest.NewRecorder()
	h.HandleFileCASHeldChunks(rec, req)
	out := map[string][]string{}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

// Case 4.
func TestAChunkOnlyOnS3IsNeverHeldForAnUpload(t *testing.T) {
	f, s3, _ := coldFixture(t, []string{"a"}, []string{"b"}, []string{"c"})
	f.service.SetSnapshotRootColdStore(s3)
	if _, err := f.archive(s3, SnapshotRootArchiveOptions{}); err != nil {
		t.Fatal(err)
	}
	d := f.removeChunk("a")
	h, other, never := NewHandler(f.service), gcDigest("body of b"), gcDigest("never stored")
	if code, got := heldAnswer(t, h, "", d, other, never); code != 200 || len(got["held"]) != 1 || got["held"][0] != other || got["cold"] != nil {
		t.Fatalf("upload's question: %d %v", code, got)
	}
	if code, got := heldAnswer(t, h, "?cold=1", d, other, never); code != 200 || len(got["held"]) != 1 || len(got["cold"]) != 1 || got["cold"][0] != d {
		t.Fatalf("restore's question: %d %v", code, got)
	}
	if missing, err := f.service.RecordVerifiedSnapshotRoot(f.ctx, coldComputer, gcDigest("new root"), 99, []string{d}); !errors.Is(err, ErrSnapshotChunkMissing) || missing != d {
		t.Fatalf("a root resting on a chunk only S3 holds was accepted: %q %v", missing, err)
	}
	if s3.gets != 0 {
		t.Fatal("asking downloaded a pack")
	}
}

func TestAReadBringsBackTheWholePackOnce(t *testing.T) { // case 7
	f, s3, _ := coldFixture(t, []string{"a1", "a2"}, []string{"b"}, []string{"c"})
	f.service.SetSnapshotRootColdStore(s3)
	if _, err := f.archive(s3, SnapshotRootArchiveOptions{packBytes: 1 << 20}); err != nil {
		t.Fatal(err)
	}
	d1, d2 := f.removeChunk("a1"), f.removeChunk("a2")
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if data, err := f.service.GetFileChunk(f.ctx, coldComputer, d1); err != nil || string(data) != "body of a1" {
				t.Errorf("%q %v", data, err)
			}
		}()
	}
	wg.Wait()
	if data, err := f.service.GetFileChunk(f.ctx, coldComputer, d2); err != nil || string(data) != "body of a2" {
		t.Fatalf("%q %v", data, err)
	}
	if s3.gets < 1 || s3.gets > 8 {
		t.Fatalf("%d downloads", s3.gets)
	}
	gets := s3.gets
	if _, err := f.service.GetFileChunk(f.ctx, coldComputer, d1); err != nil || s3.gets != gets {
		t.Fatalf("a chunk that came back was downloaded again: %v", err)
	}
	if _, err := f.service.GetFileChunk(f.ctx, coldComputer, gcDigest("never stored")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("a chunk nobody holds: %v", err)
	}
	if _, err := f.service.GetFileChunk(f.ctx, "computer-other", d1); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("another computer's chunk: %v", err)
	}
	if left, _ := os.ReadDir(snapshotRootColdTempDir(f.root)); len(left) != 0 {
		t.Fatalf("temp files left: %v", left)
	}
}

// Case 7 proper: readers that arrive while the download runs share it.
func TestReadersOfOnePackShareOneDownload(t *testing.T) {
	f, s3, _ := coldFixture(t, []string{"a"}, []string{"b"}, []string{"c"})
	if _, err := f.archive(s3, SnapshotRootArchiveOptions{}); err != nil {
		t.Fatal(err)
	}
	d := f.removeChunk("a")
	slow := &gatedStore{rootColdStore: s3, started: make(chan struct{}), open: make(chan struct{})}
	f.service.SetSnapshotRootColdStore(slow)
	// The first reader gives up; the download goes on.
	ctx, cancel := context.WithCancel(f.ctx)
	first := make(chan error, 1)
	go func() { _, err := f.service.GetFileChunk(ctx, coldComputer, d); first <- err }()
	select {
	case <-slow.started:
	case <-time.After(30 * time.Second):
		t.Fatal("the download never started")
	}
	cancel()
	if err := <-first; !errors.Is(err, context.Canceled) {
		t.Fatalf("first reader: %v", err)
	}
	second := make(chan error, 1)
	go func() { _, err := f.service.GetFileChunk(f.ctx, coldComputer, d); second <- err }()
	close(slow.open)
	if err := <-second; err != nil || s3.gets != 1 {
		t.Fatalf("second reader: %v, %d downloads", err, s3.gets)
	}
}

type gatedStore struct {
	*rootColdStore
	started, open chan struct{}
	once          sync.Once
}

func (g *gatedStore) GetToFile(ctx context.Context, key, dst, want string) (int64, error) {
	g.once.Do(func() { close(g.started) })
	<-g.open
	return g.rootColdStore.GetToFile(ctx, key, dst, want)
}

// Cases 5 and 6.
func TestAFailedReadBackIsAnErrorNotAPrunedChunk(t *testing.T) {
	for name, set := range map[string]func(*Service, *rootColdStore){
		"no S3 store":   func(s *Service, _ *rootColdStore) { s.SetSnapshotRootColdStore(nil) },
		"network":       func(_ *Service, c *rootColdStore) { c.getErr = errors.New("boom") },
		"object lost":   func(_ *Service, c *rootColdStore) { c.objects = map[string][]byte{} },
		"object damage": func(_ *Service, c *rootColdStore) { c.damage = true },
	} {
		t.Run(name, func(t *testing.T) {
			f, s3, _ := coldFixture(t, []string{"a"}, []string{"b"}, []string{"c"})
			f.service.SetSnapshotRootColdStore(s3)
			if _, err := f.archive(s3, SnapshotRootArchiveOptions{}); err != nil {
				t.Fatal(err)
			}
			d := f.removeChunk("a")
			set(f.service, s3)
			if data, err := f.service.GetFileChunk(f.ctx, coldComputer, d); err == nil || errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("got %q, %v", data, err)
			}
			if exists(filepath.Join(f.root, "sha256/file-cas-chunks", coldComputer, d)) {
				t.Fatal("a chunk was installed")
			}
		})
	}
}

// Case 8.
func TestAReadBackKeepsTheHostsFreeSpaceFloor(t *testing.T) {
	f, s3, _ := coldFixture(t, []string{"a"}, []string{"b"}, []string{"c"})
	f.service.SetSnapshotRootColdStore(s3)
	if _, err := f.archive(s3, SnapshotRootArchiveOptions{}); err != nil {
		t.Fatal(err)
	}
	d := f.removeChunk("a")
	saved := fileCASVolumeUsage
	t.Cleanup(func() { fileCASVolumeUsage = saved })
	fileCASVolumeUsage = func(string) (persistentdisk.Usage, error) {
		return persistentdisk.Usage{TotalBytes: 100 << 30, UsedBytes: 100 << 30}, nil
	}
	if _, err := f.service.GetFileChunk(f.ctx, coldComputer, d); err == nil || s3.gets != 0 {
		t.Fatalf("%v, %d downloads", err, s3.gets)
	}
}

// Case 3: a removal that stops half way must not hide a chunk an intact
// archive also holds.
func TestAHalfRemovedArchiveDoesNotHideAnIntactOne(t *testing.T) {
	f, s3, ids := coldFixture(t, []string{"a", "shared"}, []string{"b", "shared"}, []string{"c"}, []string{"d"})
	f.service.SetSnapshotRootColdStore(s3)
	if rep, err := f.archive(s3, SnapshotRootArchiveOptions{}); err != nil || rep.Archived != 2 {
		t.Fatalf("%+v %v", rep, err)
	}
	// The archive that goes is the newer one, which a reader would prefer.
	if _, err := f.store.db.Exec(`UPDATE computer_snapshot_root_archives SET archived_at=? WHERE root=?`, time.Now().UTC().Add(time.Hour), ids[0]); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.db.Exec(`DELETE FROM computer_snapshot_roots WHERE root=?`, ids[0]); err != nil {
		t.Fatal(err)
	}
	d := f.removeChunk("shared")
	// Before the next pass, too, the gone root's archive is not used.
	if cold, err := f.service.coldSnapshotChunks(f.ctx, coldComputer, []string{gcDigest("body of a"), d}); err != nil || len(cold) != 1 || !cold[d] {
		t.Fatalf("cold %v %v", cold, err)
	}
	last := snapshotRootPackKey("choir-cold", snapshotRootKey{coldComputer, ids[0]}, 2)
	s3.deleteErr = map[string]error{last: errors.New("boom")}
	if rep, err := f.archive(s3, SnapshotRootArchiveOptions{}); err == nil || rep.Expired != 0 {
		t.Fatalf("%+v %v", rep, err)
	}
	if data, err := f.service.GetFileChunk(f.ctx, coldComputer, d); err != nil || string(data) != "body of shared" {
		t.Fatalf("%q %v", data, err)
	}
	s3.deleteErr = nil
	if rep, err := f.archive(s3, SnapshotRootArchiveOptions{}); err != nil || rep.Expired != 1 {
		t.Fatalf("%+v %v", rep, err)
	}
}

func TestOnlyOneArchivePassRunsAtATime(t *testing.T) {
	f, s3, _ := coldFixture(t, []string{"a"}, []string{"b"}, []string{"c"})
	conn, err := f.store.db.Conn(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(f.ctx, `SELECT pg_advisory_lock(hashtext('snapshot-root-archive'))`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.archive(s3, SnapshotRootArchiveOptions{}); err == nil || s3.puts != 0 {
		t.Fatalf("a second pass ran: %v", err)
	}
	if _, err := conn.ExecContext(f.ctx, `SELECT pg_advisory_unlock(hashtext('snapshot-root-archive'))`); err != nil {
		t.Fatal(err)
	}
	for range 2 { // and a pass gives the lock back
		if _, err := f.archive(s3, SnapshotRootArchiveOptions{}); err != nil {
			t.Fatal(err)
		}
	}
}

// Case 5: a local failure is no missing chunk either.
func TestATempDirectoryThatCannotBeMadeIsNotAMissingChunk(t *testing.T) {
	f, s3, _ := coldFixture(t, []string{"a"}, []string{"b"}, []string{"c"})
	f.service.SetSnapshotRootColdStore(s3)
	if _, err := f.archive(s3, SnapshotRootArchiveOptions{}); err != nil {
		t.Fatal(err)
	}
	d := f.removeChunk("a")
	dir := snapshotRootColdTempDir(f.root)
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(f.root, "nowhere", "at-all"), dir); err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.GetFileChunk(f.ctx, coldComputer, d); err == nil || errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("%v", err)
	}
}

// A root that comes back must not rest on objects a broken expiry removed, or
// on a mark made for another chunk list.
func TestARootRegisteredAgainIsArchivedForWhatItHoldsNow(t *testing.T) {
	f, s3, ids := coldFixture(t, []string{"a", "b"}, []string{"c"}, []string{"d"})
	if _, err := f.archive(s3, SnapshotRootArchiveOptions{}); err != nil {
		t.Fatal(err)
	}
	again := func(names ...string) {
		t.Helper()
		var chunks []string
		for _, n := range names {
			body := "body of " + n
			f.writeAged("sha256/file-cas-chunks/"+coldComputer+"/"+gcDigest(body), []byte(body), 48*time.Hour)
			chunks = append(chunks, gcDigest(body))
		}
		if _, err := f.service.RecordVerifiedSnapshotRoot(f.ctx, coldComputer, ids[0], 10, chunks); err != nil {
			t.Fatal(err)
		}
		if _, err := f.store.db.Exec(`UPDATE computer_snapshot_roots SET created_at=?`, time.Now().UTC().Add(-48*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	again("a", "b", "extra")
	if got := f.archivedRoots(); len(got) != 0 {
		t.Fatalf("still marked for the old list: %v", got)
	}
	if rep, err := f.archive(s3, SnapshotRootArchiveOptions{}); err != nil || rep.Archived != 1 || s3.count() != 3 {
		t.Fatalf("%+v, %d objects, %v", rep, s3.count(), err)
	}
	again("a", "b", "extra")
	if got := f.archivedRoots(); len(got) != 1 {
		t.Fatal("the same list again lost its mark")
	}

	if _, err := f.store.db.Exec(`DELETE FROM computer_snapshot_roots WHERE root=?`, ids[0]); err != nil {
		t.Fatal(err)
	}
	last := snapshotRootPackKey("choir-cold", snapshotRootKey{coldComputer, ids[0]}, 2)
	s3.deleteErr = map[string]error{last: errors.New("boom")}
	if _, err := f.archive(s3, SnapshotRootArchiveOptions{}); err == nil {
		t.Fatal("the expiry did not fail")
	}
	s3.deleteErr = nil
	again("a", "b", "extra")
	if rep, err := f.archive(s3, SnapshotRootArchiveOptions{}); err != nil || rep.Archived != 1 || s3.count() != 3 {
		t.Fatalf("%+v, %d objects, want 3: %v", rep, s3.count(), err)
	}
}

// A kill between a pack's object and its row must not leave a row that names
// no object: the root may come back and count it.
func TestAnExpiryKilledBetweenAnObjectAndItsRowLeavesNoFalsePack(t *testing.T) {
	f, s3, ids := coldFixture(t, []string{"a", "b"}, []string{"c"}, []string{"d"})
	if _, err := f.archive(s3, SnapshotRootArchiveOptions{}); err != nil {
		t.Fatal(err)
	}
	k := snapshotRootKey{coldComputer, ids[0]}
	ctx, cancel := context.WithCancel(f.ctx)
	killed := &killingStore{rootColdStore: s3, after: 2, kill: cancel}
	if err := expireSnapshotRootArchive(ctx, f.store.db, killed, k); err == nil {
		t.Fatal("the expiry was not interrupted")
	}
	packs, err := snapshotRootPacks(f.ctx, f.store.db, k)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range packs {
		if m, _ := s3.HeadObject(f.ctx, p.key); !m.Exists {
			t.Fatalf("row %d names an object that is gone", p.n)
		}
	}
	if err := expireSnapshotRootArchive(f.ctx, f.store.db, s3, k); err != nil || s3.count() != 0 {
		t.Fatalf("%d objects left, %v", s3.count(), err)
	}
}

// killingStore cancels the pass right after its nth delete.
type killingStore struct {
	*rootColdStore
	after int
	kill  context.CancelFunc
}

func (k *killingStore) DeleteObject(ctx context.Context, key string) error {
	err := k.rootColdStore.DeleteObject(ctx, key)
	if k.after--; k.after == 0 {
		k.kill()
	}
	return err
}

// The mark is decided under the archive row's lock: a root whose chunk list
// changes while an archive ends is not marked for the old list.
func TestARootThatChangesWhileItsArchiveEndsIsNotMarked(t *testing.T) {
	f, s3, ids := coldFixture(t, []string{"a"}, []string{"b"}, []string{"c"})
	if _, err := f.archive(s3, SnapshotRootArchiveOptions{}); err != nil {
		t.Fatal(err)
	}
	k := snapshotRootKey{coldComputer, ids[0]}
	tx, err := f.store.db.BeginTx(f.ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	// What recordSnapshotRoot does, stopped before its commit.
	if _, err := tx.ExecContext(f.ctx, `UPDATE computer_snapshot_root_archives SET archived_at=NULL WHERE computer_id=? AND root=?`, k.computer, k.root); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(f.ctx, `UPDATE computer_snapshot_roots SET chunks=? WHERE computer_id=? AND root=?`, `["`+gcDigest("body of other")+`"]`, k.computer, k.root); err != nil {
		t.Fatal(err)
	}
	ended := make(chan error, 1)
	go func() { ended <- finishSnapshotRootArchive(f.ctx, f.store.db, k) }()
	select {
	case err := <-ended:
		t.Fatalf("the archive ended without waiting for the new list: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := <-ended; err == nil {
		t.Fatal("marked for a list its packs do not hold")
	}
	if got := f.archivedRoots(); len(got) != 0 {
		t.Fatalf("archived %v", got)
	}
}

// A pass needs two connections, its lock's and its work's: the end of an
// archive must not wait for a third while it holds the second.
func TestAnArchivePassNeedsNoThirdConnection(t *testing.T) {
	f, s3, _ := coldFixture(t, []string{"a"}, []string{"b"}, []string{"c"})
	f.store.db.SetMaxOpenConns(2)
	ctx, cancel := context.WithTimeout(f.ctx, 20*time.Second)
	defer cancel()
	rep, err := ArchiveSnapshotRoots(ctx, f.store.db, f.root, s3, SnapshotRootArchiveOptions{packBytes: 1})
	if err != nil || rep.Archived != 1 {
		t.Fatalf("%+v %v", rep, err)
	}
}
