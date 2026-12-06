package vmctl

// The warm copy: the image is copied to the target while the computer still
// runs on the source, and after the hold only the blocks that differ are sent.
// It may only save time. The failure list, written first; each line is a test
// below (or a case of one):
//
//  1. BlockDigests differs from a plain SHA-256 of each 64 KiB block (data,
//     holes, a short last block), or accepts a misaligned range, a range past
//     the end, a range over 1 GiB, an incoming file of another epoch or size,
//     or an incoming file that is not complete;
//  2. WriteBlocks writes a block that was not named, changes Received, accepts
//     an incomplete incoming file, another epoch, a block past the size, or an
//     install in progress;
//  3. the binary body of write-blocks does not round-trip, or a truncated, an
//     empty-record or an oversized body is accepted by the site;
//  4. the live read is refused while the VM runs (and the ordinary read is
//     NOT, still); the digests of an incoming file are given while the VM runs;
//  5. an old site (a route it does not know) is not told apart from a refusal;
//  6. a warm move whose image changes between the warm phase and the hold ends
//     with a target that is not the source's final bytes, or rewrites after the
//     hold as much as the image, or skips FinishImage's check;
//  7. a failure inside the warm phase fails the move instead of going cold;
//  8. a delta pass that leaves one wrong block is accepted, or is not repaired
//     by one cold copy, or a fault that persists is not the mismatch error;
//  9. an endpoint without the warm interface, or one that answers
//     ErrWarmUnsupported, changes the move at all (no warm call, no warm step
//     without the interface);
// 10. a resumed move (past the hold, or one that never wrote its row) runs the
//     warm step;
// 11. the warm phase keeps going after the act lost its lock or the context
//     ended, or runs on a source that is already down.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/placement"
)

// ---- the store ----------------------------------------------------------------------

// warmTestImage is five whole blocks and a short last one: data, a hole, data, a
// hole, data, then 1000 bytes of data.
func warmTestImage() []byte {
	img := make([]byte, 5*warmBlockSize+1000)
	for _, b := range []int{0, 2, 4} {
		for i := 0; i < warmBlockSize; i++ {
			img[b*warmBlockSize+i] = byte(i*3 + b + 1)
		}
	}
	for i := 5 * warmBlockSize; i < len(img); i++ {
		img[i] = byte(i + 9)
	}
	return img
}

func plainBlockDigests(img []byte, off, length int) []byte {
	var out []byte
	for p := off; p < off+length; p += warmBlockSize {
		e := p + warmBlockSize
		if e > off+length {
			e = off + length
		}
		d := sha256.Sum256(img[p:e])
		out = append(out, d[:]...)
	}
	return out
}

func warmStoreWithLive(t *testing.T, img []byte) *imageStore {
	t.Helper()
	s := newImageStore(t.TempDir())
	if err := os.MkdirAll(filepath.Join(s.root, "v"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.root, "v", imageFile), img, 0o600); err != nil {
		t.Fatal(err)
	}
	return s
}

func warmStoreWithIncoming(t *testing.T, img []byte, epoch int64) *imageStore {
	t.Helper()
	s := newImageStore(t.TempDir())
	if err := s.WriteChunk("v", epoch, int64(len(img)), 0, img, false, 0); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestBlockDigestsEqualsAPlainSHA256OfEachBlock(t *testing.T) {
	img := warmTestImage()
	size := int64(len(img))
	live := warmStoreWithLive(t, img)
	inc := warmStoreWithIncoming(t, img, 3)
	for _, c := range []struct {
		name     string
		off, len int64
	}{
		{"the whole image, short last block", 0, size},
		{"one block", warmBlockSize, warmBlockSize},
		{"a hole", 3 * warmBlockSize, warmBlockSize},
		{"from a boundary to the end", 4 * warmBlockSize, size - 4*warmBlockSize},
		{"only the short block", 5 * warmBlockSize, 1000},
	} {
		want := plainBlockDigests(img, int(c.off), int(c.len))
		got, err := live.BlockDigests("v", false, 0, size, c.off, c.len)
		if err != nil || !bytes.Equal(got, want) {
			t.Errorf("live, %s: err %v, equal %v", c.name, err, bytes.Equal(got, want))
		}
		got, err = inc.BlockDigests("v", true, 3, size, c.off, c.len)
		if err != nil || !bytes.Equal(got, want) {
			t.Errorf("incoming, %s: err %v, equal %v", c.name, err, bytes.Equal(got, want))
		}
	}
}

// An incoming file whose last piece was a hole is shorter than the image; what is
// missing is zeros, and the digests say so.
func TestBlockDigestsOfAnIncomingFileWithASparseTail(t *testing.T) {
	img := warmTestImage()
	for i := 4 * warmBlockSize; i < len(img); i++ {
		img[i] = 0
	}
	size := int64(len(img))
	s := newImageStore(t.TempDir())
	if err := s.WriteChunk("v", 3, size, 0, img[:4*warmBlockSize], false, 0); err != nil {
		t.Fatal(err)
	}
	if err := s.WriteChunk("v", 3, size, 4*warmBlockSize, nil, true, size-4*warmBlockSize); err != nil {
		t.Fatal(err)
	}
	got, err := s.BlockDigests("v", true, 3, size, 0, size)
	if err != nil || !bytes.Equal(got, plainBlockDigests(img, 0, int(size))) {
		t.Fatalf("err %v, digests of a sparse tail differ from the zeros", err)
	}
}

func TestBlockDigestsRefusesWhatItCannotAnswer(t *testing.T) {
	img := warmTestImage()
	size := int64(len(img))
	live := warmStoreWithLive(t, img)
	inc := warmStoreWithIncoming(t, img, 3)
	for name, call := range map[string]func() error{
		"a misaligned offset":               func() error { _, err := live.BlockDigests("v", false, 0, size, 100, warmBlockSize); return err },
		"a length that is not whole blocks": func() error { _, err := live.BlockDigests("v", false, 0, size, 0, 100); return err },
		"a range past the end": func() error {
			_, err := live.BlockDigests("v", false, 0, size, 4*warmBlockSize, 2*warmBlockSize)
			return err
		},
		"a range over 1 GiB":                func() error { _, err := live.BlockDigests("v", false, 0, 4<<30, 0, 1<<30+warmBlockSize); return err },
		"no length":                         func() error { _, err := live.BlockDigests("v", false, 0, size, 0, 0); return err },
		"a live image of another size":      func() error { _, err := live.BlockDigests("v", false, 0, size+5, 0, warmBlockSize); return err },
		"an incoming file of another epoch": func() error { _, err := inc.BlockDigests("v", true, 4, size, 0, warmBlockSize); return err },
		"an incoming file of another size":  func() error { _, err := inc.BlockDigests("v", true, 3, size+1, 0, warmBlockSize); return err },
		"no incoming file":                  func() error { _, err := live.BlockDigests("v", true, 3, size, 0, warmBlockSize); return err },
		"a vm id that is not one path name": func() error { _, err := live.BlockDigests("../v", false, 0, size, 0, warmBlockSize); return err },
	} {
		if err := call(); err == nil {
			t.Errorf("%s was answered", name)
		}
	}
	part := newImageStore(t.TempDir())
	if err := part.WriteChunk("v", 3, size, 0, img[:warmBlockSize], false, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := part.BlockDigests("v", true, 3, size, 0, warmBlockSize); err == nil {
		t.Error("the digests of an incomplete incoming file were answered")
	}
	// A live image that ends early is an error, never a shorter answer.
	if err := os.Truncate(filepath.Join(live.root, "v", imageFile), size-10); err != nil {
		t.Fatal(err)
	}
	if _, err := live.BlockDigests("v", false, 0, size, 0, size); err == nil {
		t.Error("a live image shorter than asked about was answered")
	}
	// A reader that comes up short is an error too.
	if _, err := blockDigestsOf(bytes.NewReader(img[:3*warmBlockSize]), size, 0, size, 2); err == nil {
		t.Error("a short read gave an answer")
	}
}

func TestWriteBlocksRewritesExactlyTheNamedBlocksAndLeavesReceivedAlone(t *testing.T) {
	img := warmTestImage()
	size := int64(len(img))
	s := warmStoreWithIncoming(t, img, 3)
	patch1 := bytes.Repeat([]byte{0xEE}, warmBlockSize)
	patch2 := bytes.Repeat([]byte{0x77}, 1000) // the short last block
	want := append([]byte(nil), img...)
	copy(want[warmBlockSize:], patch1)
	copy(want[5*warmBlockSize:], patch2)
	if err := s.WriteBlocks("v", 3, size, []BlockWrite{{Off: warmBlockSize, Data: patch1}, {Off: 5 * warmBlockSize, Data: patch2}}); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(s.root, "v", incomingFile))
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("the file is not the image with exactly those blocks changed (err %v)", err)
	}
	if n, err := s.Received("v", 3, size); err != nil || n != size {
		t.Fatalf("Received = %d, %v; want %d unchanged", n, err, size)
	}
}

func TestWriteBlocksRefusesWhatIsNotACompleteIncomingFileOfThisMove(t *testing.T) {
	img := warmTestImage()
	size := int64(len(img))
	block := bytes.Repeat([]byte{1}, warmBlockSize)
	s := warmStoreWithIncoming(t, img, 3)
	for name, call := range map[string]func() error{
		"another epoch":          func() error { return s.WriteBlocks("v", 4, size, []BlockWrite{{Off: 0, Data: block}}) },
		"another size":           func() error { return s.WriteBlocks("v", 3, size+1, []BlockWrite{{Off: 0, Data: block}}) },
		"a block past the size":  func() error { return s.WriteBlocks("v", 3, size, []BlockWrite{{Off: 5 * warmBlockSize, Data: block}}) },
		"a negative offset":      func() error { return s.WriteBlocks("v", 3, size, []BlockWrite{{Off: -1, Data: block}}) },
		"a block of no bytes":    func() error { return s.WriteBlocks("v", 3, size, []BlockWrite{{Off: 0}}) },
		"a vm with no directory": func() error { return s.WriteBlocks("nobody", 3, size, []BlockWrite{{Off: 0, Data: block}}) },
	} {
		if err := call(); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	// One bad block among good ones writes none of them.
	before, _ := os.ReadFile(filepath.Join(s.root, "v", incomingFile))
	if err := s.WriteBlocks("v", 3, size, []BlockWrite{{Off: 0, Data: block}, {Off: size, Data: block}}); err == nil {
		t.Error("a batch with a block past the end was accepted")
	}
	after, _ := os.ReadFile(filepath.Join(s.root, "v", incomingFile))
	if !bytes.Equal(before, after) {
		t.Error("a refused batch changed the file")
	}
	// An incomplete incoming file takes no block.
	part := newImageStore(t.TempDir())
	if err := part.WriteChunk("v", 3, size, 0, img[:warmBlockSize], false, 0); err != nil {
		t.Fatal(err)
	}
	if err := part.WriteBlocks("v", 3, size, []BlockWrite{{Off: 0, Data: block}}); err == nil {
		t.Error("blocks were written into an incomplete incoming file")
	}
	// An install in progress is refused as WriteChunk refuses it.
	inst := newImageStore(t.TempDir())
	if err := os.MkdirAll(filepath.Join(inst.root, "v"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := writeJSONAtomic(filepath.Join(inst.root, "v", installMeta), installState{Epoch: 3, Size: size, SHA256: "t1:x"}); err != nil {
		t.Fatal(err)
	}
	if err := inst.WriteBlocks("v", 3, size, []BlockWrite{{Off: 0, Data: block}}); err == nil {
		t.Error("blocks were written while an install was in progress")
	}
}

func TestTheBodyOfWriteBlocksRoundTripsAndAMalformedOneIsRefused(t *testing.T) {
	in := []BlockWrite{{Off: 0, Data: []byte("abc")}, {Off: 1 << 40, Data: bytes.Repeat([]byte{9}, 70000)}}
	out, err := decodeBlockWrites(encodeBlockWrites(in))
	if err != nil || len(out) != 2 || out[0].Off != 0 || out[1].Off != 1<<40 || !bytes.Equal(out[0].Data, in[0].Data) || !bytes.Equal(out[1].Data, in[1].Data) {
		t.Fatalf("round trip: %v %+v", err, out)
	}
	good := encodeBlockWrites(in)
	for name, body := range map[string][]byte{
		"empty":                  nil,
		"a header cut short":     good[:5],
		"data cut short":         good[:len(good)-1],
		"a trailing half header": append(append([]byte(nil), good...), 1, 2, 3),
		"a record of no data":    make([]byte, blockRecordHeader),
		"an offset out of range": append([]byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0, 0, 0, 1}, 7),
	} {
		if _, err := decodeBlockWrites(body); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

// ---- the site's routes ----------------------------------------------------------------

func TestTheSiteRoutesOfTheWarmCopy(t *testing.T) {
	f := newSiteFixture(t)
	img := warmTestImage()
	size := int64(len(img))
	// An incoming image of epoch 2 for vm1, complete.
	if err := f.ctl.images.WriteChunk("vm1", 2, size, 0, img, false, 0); err != nil {
		t.Fatal(err)
	}
	patch := bytes.Repeat([]byte{0xAA}, warmBlockSize)
	path := "/internal/site/image/write-blocks?vm_id=vm1&size=" + itoa(size)
	do := func(body []byte, epoch int64) int {
		status, _ := f.do("image_write_blocks", "PUT", path, string(body), epoch)
		return status
	}
	good := encodeBlockWrites([]BlockWrite{{Off: 2 * warmBlockSize, Data: patch}})
	for name, c := range map[string]struct {
		body   []byte
		epoch  int64
		status int
	}{
		"a truncated body":      {good[:len(good)-1], 2, http.StatusBadRequest},
		"a header cut short":    {good[:7], 2, http.StatusBadRequest},
		"a record of no data":   {make([]byte, blockRecordHeader), 2, http.StatusBadRequest},
		"a body over the limit": {make([]byte, siteBodyLimit+1), 2, http.StatusBadRequest},
		"a block past the end":  {encodeBlockWrites([]BlockWrite{{Off: size, Data: patch}}), 2, http.StatusBadRequest},
	} {
		if got := do(c.body, c.epoch); got != c.status {
			t.Errorf("%s: status %d, want %d", name, got, c.status)
		}
	}
	if got, _ := os.ReadFile(filepath.Join(f.ctl.images.root, "vm1", incomingFile)); !bytes.Equal(got, img) {
		t.Fatal("a refused body changed the incoming file")
	}
	// An instruction for another epoch is refused: a stale one (the mark rose
	// to 3) or one for an incoming file of another epoch.
	if got := do(good, 3); got != http.StatusConflict {
		t.Errorf("another epoch: status %d, want 409", got)
	}
	if got := do(good, 2); got != http.StatusConflict {
		t.Errorf("an instruction behind the host's mark: status %d, want 409", got)
	}
	f2 := newSiteFixture(t)
	if err := f2.ctl.images.WriteChunk("vm1", 2, size, 0, img, false, 0); err != nil {
		t.Fatal(err)
	}
	f = f2
	if status := do(good, 2); status != http.StatusOK {
		t.Fatalf("write-blocks = %d", status)
	}
	want := append([]byte(nil), img...)
	copy(want[2*warmBlockSize:], patch)
	if got, _ := os.ReadFile(filepath.Join(f.ctl.images.root, "vm1", incomingFile)); !bytes.Equal(got, want) {
		t.Fatal("the named block was not written")
	}
	// The digests of the incoming file, over the route.
	status, body := f.do("image_digests", "GET", "/internal/site/image/digests?vm_id=vm1&incoming=1&image_epoch=2&size="+itoa(size)+"&offset=0&length="+itoa(size), "", 2)
	if status != http.StatusOK || body != string(plainBlockDigests(want, 0, len(want))) {
		t.Fatalf("digests = %d, %d bytes", status, len(body))
	}
	// Each route demands the instruction.
	for _, r := range []struct{ method, path, body string }{
		{"GET", "/internal/site/image/read-live?vm_id=vm1&offset=0&length=10", ""},
		{"GET", "/internal/site/image/digests?vm_id=vm1&image_epoch=2&size=10&offset=0&length=10&live=1", ""},
		{"PUT", path, string(good)},
	} {
		if status, _ := f.call(r.method, r.path, r.body, nil); status == http.StatusOK {
			t.Errorf("%s %s answered an unsigned request", r.method, r.path)
		}
	}
}

// The live read and live digests work while the VM runs; the ordinary read does
// not, and neither do the digests of the incoming file or of the live image
// without the live flag.
func TestTheLiveReadWorksWhileTheVMRunsAndTheOrdinaryReadStillRefuses(t *testing.T) {
	f := newSiteFixture(t)
	f.imageFor("vm1", 2)
	f.host.orphans["vm1"] = true // it runs
	if status, _ := f.do("image_read", "GET", "/internal/site/image/read?vm_id=vm1&offset=0&length=4", "", 2); status != http.StatusConflict {
		t.Fatalf("the ordinary read of a running VM = %d, want 409", status)
	}
	status, body := f.do("image_read_live", "GET", "/internal/site/image/read-live?vm_id=vm1&offset=0&length=4", "", 2)
	if status != http.StatusOK || body != "abcd" {
		t.Fatalf("the live read = %d %q", status, body)
	}
	d := sha256.Sum256([]byte("abcd"))
	status, body = f.do("image_digests", "GET", "/internal/site/image/digests?vm_id=vm1&image_epoch=2&size=4&offset=0&length=4&live=1", "", 2)
	if status != http.StatusOK || body != string(d[:]) {
		t.Fatalf("the live digests = %d %q", status, body)
	}
	for name, q := range map[string]string{
		"the live image without the flag": "image_epoch=2&size=4&offset=0&length=4",
		"the incoming file":               "incoming=1&image_epoch=2&size=4&offset=0&length=4&live=1",
	} {
		if status, _ := f.do("image_digests", "GET", "/internal/site/image/digests?vm_id=vm1&"+q, "", 2); status != http.StatusConflict {
			t.Errorf("digests of %s while the VM runs = %d, want 409", name, status)
		}
	}
	if status, _ := f.do("image_write_blocks", "PUT", "/internal/site/image/write-blocks?vm_id=vm1&size=4", string(encodeBlockWrites([]BlockWrite{{Off: 0, Data: []byte("x")}})), 2); status != http.StatusConflict {
		t.Errorf("write-blocks while the VM runs = %d, want 409", status)
	}
}

// A site that does not know the routes answers 404 for them; the client says so
// in a type, and a refusal of a route it knows is not that.
func TestASiteOnAnOlderVersionIsErrWarmUnsupported(t *testing.T) {
	f := newSiteFixture(t)
	old := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(old.Close)
	c := &SiteClient{Site: "node-a", BaseURL: old.URL, Signer: f.signer}
	mc := MoveComputer{ComputerID: "c1", VMID: "vm1"}
	ctx := context.Background()
	if _, _, _, err := c.ReadChunkLive(ctx, mc, 2, 0, 4); !errors.Is(err, ErrWarmUnsupported) {
		t.Errorf("ReadChunkLive = %v", err)
	}
	if _, err := c.BlockDigests(ctx, mc, 2, false, 2, 4, 0, 4, true); !errors.Is(err, ErrWarmUnsupported) {
		t.Errorf("BlockDigests = %v", err)
	}
	if err := c.WriteBlocks(ctx, mc, 2, 4, []BlockWrite{{Off: 0, Data: []byte("x")}}); !errors.Is(err, ErrWarmUnsupported) {
		t.Errorf("WriteBlocks = %v", err)
	}
	// The real site, asked for what it refuses, is not "unsupported".
	real := &SiteClient{Site: "node-a", BaseURL: f.srv.URL, Signer: f.signer}
	if _, err := real.BlockDigests(ctx, mc, 2, true, 2, 4, 0, 4, false); err == nil || errors.Is(err, ErrWarmUnsupported) {
		t.Errorf("a refusal by a site that knows the route = %v", err)
	}
}

// ---- the mover ------------------------------------------------------------------------

// warmHome is home's fake host as a warm source.
type warmHome struct {
	*fakeHomeHost
	liveReads atomic.Int64
	digests   atomic.Int64
	// unsupported makes every warm call answer ErrWarmUnsupported.
	unsupported bool
	// failDigests makes every digest call fail.
	failDigests bool
	// failDigestAt makes the digest call with this number (from 1) fail; the
	// probe before pass 1 is call 1.
	failDigestAt int64
	// failLiveAt makes the live read with this number (from 1) fail.
	failLiveAt int64
	// afterLive runs after each live read, with its number.
	afterLive func(n int64)
}

func (h *warmHome) ReadChunkLive(ctx context.Context, c MoveComputer, e, off int64, n int) ([]byte, bool, int, error) {
	k := h.liveReads.Add(1)
	if h.unsupported {
		return nil, false, 0, ErrWarmUnsupported
	}
	if h.failLiveAt == k {
		return nil, false, 0, errors.New("a live read failed")
	}
	data, hole, length, err := h.images.ReadChunk(h.vmID, off, n)
	if h.afterLive != nil {
		h.afterLive(k)
	}
	return data, hole, length, err
}

func (h *warmHome) BlockDigests(ctx context.Context, c MoveComputer, e int64, incoming bool, imageEpoch, size, off, length int64, live bool) ([]byte, error) {
	n := h.digests.Add(1)
	if h.unsupported {
		return nil, ErrWarmUnsupported
	}
	if h.failDigests || h.failDigestAt == n {
		return nil, errors.New("a digest call failed")
	}
	if !incoming && !live {
		if err := h.atRest(); err != nil {
			return nil, err
		}
	}
	return h.images.BlockDigests(h.vmID, incoming, imageEpoch, size, off, length)
}

func (h *warmHome) WriteBlocks(ctx context.Context, c MoveComputer, e, size int64, blocks []BlockWrite) error {
	return h.images.WriteBlocks(h.vmID, e, size, blocks)
}

// warmTarget is the real site as the target, with faults and counts.
type warmTarget struct {
	*SiteClient
	w *moveWorld
	// blockBytes counts the bytes WriteBlocks carried, before and after the hold.
	before, after atomic.Int64
	finishes      atomic.Int64
	dropBlock     bool // drop the first block of every WriteBlocks after the hold
	dropAlways    bool // drop the first block of every WriteBlocks
	unsupported   bool // every warm call answers ErrWarmUnsupported
	warmCalls     atomic.Int64
	chunksBefore  atomic.Int64 // WriteChunk calls before the hold
	maxBody       atomic.Int64 // the largest encoded WriteBlocks body
	corruptChunk  bool         // flip a byte at the start of the first chunk of every WriteChunk
}

func (t *warmTarget) held() bool {
	t.w.home.mu.Lock()
	defer t.w.home.mu.Unlock()
	return t.w.home.holds > 0
}

func (t *warmTarget) ReadChunkLive(ctx context.Context, c MoveComputer, e, off int64, n int) ([]byte, bool, int, error) {
	t.warmCalls.Add(1)
	return t.SiteClient.ReadChunkLive(ctx, c, e, off, n)
}

func (t *warmTarget) BlockDigests(ctx context.Context, c MoveComputer, e int64, incoming bool, imageEpoch, size, off, length int64, live bool) ([]byte, error) {
	t.warmCalls.Add(1)
	if t.unsupported {
		return nil, ErrWarmUnsupported
	}
	return t.SiteClient.BlockDigests(ctx, c, e, incoming, imageEpoch, size, off, length, live)
}

func (t *warmTarget) WriteBlocks(ctx context.Context, c MoveComputer, e, size int64, blocks []BlockWrite) error {
	t.warmCalls.Add(1)
	if t.unsupported {
		return ErrWarmUnsupported
	}
	if n := int64(len(encodeBlockWrites(blocks))); n > t.maxBody.Load() {
		t.maxBody.Store(n)
	}
	held := t.held()
	if (t.dropAlways || held && t.dropBlock) && len(blocks) > 0 {
		blocks = blocks[1:]
	}
	var n int64
	for _, b := range blocks {
		n += int64(len(b.Data))
	}
	if held {
		t.after.Add(n)
	} else {
		t.before.Add(n)
	}
	if len(blocks) == 0 {
		return nil
	}
	return t.SiteClient.WriteBlocks(ctx, c, e, size, blocks)
}

func (t *warmTarget) WriteChunk(ctx context.Context, c MoveComputer, e, size, off int64, data []byte, hole bool, n int64) error {
	if !t.held() {
		t.chunksBefore.Add(1)
	}
	if t.corruptChunk && off == 0 && !hole && len(data) > 0 {
		data = append([]byte(nil), data...)
		data[0] ^= 0xff
	}
	return t.SiteClient.WriteChunk(ctx, c, e, size, off, data, hole, n)
}

func (t *warmTarget) FinishImage(ctx context.Context, c MoveComputer, e, size int64, sha string) error {
	t.finishes.Add(1)
	return t.SiteClient.FinishImage(ctx, c, e, size, sha)
}

func (w *moveWorld) warmWorld() (*warmHome, *warmTarget) {
	wh := &warmHome{fakeHomeHost: w.home}
	wt := &warmTarget{SiteClient: w.client, w: w}
	w.wrapped[placement.DefaultHomeSiteID] = wh
	w.wrapped["node-a"] = wt
	return wh, wt
}

// mutateSourceImage is the computer writing between the warm phase and the hold:
// a block of data changed, a hole made into data, data made into a hole, the tail.
func (w *moveWorld) mutateSourceImage() {
	w.t.Helper()
	path := filepath.Join(w.dir, "home", testVM, "data.img")
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		w.t.Fatal(err)
	}
	defer f.Close()
	st, _ := f.Stat()
	for _, p := range []struct {
		off  int64
		data []byte
	}{
		{70000, bytes.Repeat([]byte{0xAB}, 200)},
		{MoveChunkSize + 3*warmBlockSize + 10, bytes.Repeat([]byte{0xCD}, 5000)},
		{12345, make([]byte, 64<<10)},
		{st.Size() - 50, bytes.Repeat([]byte{0xEF}, 50)},
	} {
		if _, err := f.WriteAt(p.data, p.off); err != nil {
			w.t.Fatal(err)
		}
	}
}

func (w *moveWorld) sameImageOnBothSides(rc MoveReceipt) {
	w.t.Helper()
	src, err1 := os.ReadFile(filepath.Join(w.dir, "home", testVM, "data.img.superseded-2"))
	dst, err2 := os.ReadFile(filepath.Join(w.dir, "site", testVM, "data.img"))
	if err1 != nil || err2 != nil {
		w.t.Fatalf("read the images: %v %v", err1, err2)
	}
	if !bytes.Equal(src, dst) {
		w.t.Fatal("the target's image is not the source's final bytes")
	}
	if rc.Outcome != "moved" || rc.ImageSHA256Source == "" || rc.ImageSHA256Source != rc.ImageSHA256Target {
		w.t.Fatalf("receipt %+v", rc)
	}
}

func stepDetail(rc MoveReceipt, step string) (string, bool) {
	for _, s := range rc.Steps {
		if s.Step == step {
			return s.Detail, true
		}
	}
	return "", false
}

func stepNames(rc MoveReceipt) []string {
	var out []string
	for _, s := range rc.Steps {
		out = append(out, s.Step)
	}
	return out
}

func TestAWarmMoveOfAnImageThatChangesEndsWithTheSourcesFinalBytes(t *testing.T) {
	w := newMoveWorld(t)
	wh, wt := w.warmWorld()
	mutated := false
	w.mover.hook = func(step string) error {
		if step == StepWarm && !mutated {
			mutated = true
			w.mutateSourceImage() // the computer still runs: it writes after the warm phase
		}
		return nil
	}
	rc, err := w.move()
	if err != nil {
		t.Fatal(err)
	}
	if !mutated {
		t.Fatal("the warm step did not run")
	}
	w.sameImageOnBothSides(rc)
	size := rc.ImageBytes
	// The image does not change while the warm phase runs (it changes after it),
	// so the passes before the hold find nothing to rewrite: no block is sent
	// before the hold. The test below changes it during the passes.
	if wh.liveReads.Load() == 0 || wh.digests.Load() == 0 || wt.before.Load() != 0 {
		t.Fatalf("live reads %d, digest calls %d, blocks written before the hold %d", wh.liveReads.Load(), wh.digests.Load(), wt.before.Load())
	}
	after := wt.after.Load()
	if after <= 0 || after >= size/4 {
		t.Fatalf("%d bytes were rewritten after the hold, for an image of %d", after, size)
	}
	if wt.finishes.Load() != 1 {
		t.Fatalf("FinishImage called %d times", wt.finishes.Load())
	}
	if d, ok := stepDetail(rc, StepWarm); !ok || !strings.Contains(d, "pass 1:") || !strings.Contains(d, "delta 1:") {
		t.Fatalf("warm step detail = %q, %v", d, ok)
	}
	if d, _ := stepDetail(rc, StepCopy); !strings.Contains(d, "delta pass after the hold rewrote "+itoa(after)+" bytes") {
		t.Fatalf("copy step detail = %q, want it to say %d bytes were rewritten", d, after)
	}
	if rc.DownMillis < 0 {
		t.Fatalf("down millis %d", rc.DownMillis)
	}
	if got := stepNames(rc); got[0] != StepPreflight || got[1] != StepWarm || got[2] != StepHold {
		t.Fatalf("steps = %v, want the warm step between preflight and hold", got)
	}
}

func TestAWarmPhaseThatFailsMidwayLeavesTheMoveToGoOnCold(t *testing.T) {
	w := newMoveWorld(t)
	wh, _ := w.warmWorld()
	wh.failDigestAt = 2 // call 1 is the probe
	rc, err := w.move()
	if err != nil {
		t.Fatalf("a failure in the warm phase failed the move: %v", err)
	}
	w.sameImageOnBothSides(rc)
	if d, ok := stepDetail(rc, StepWarm); !ok || !strings.Contains(d, "stopped:") || !strings.Contains(d, "goes on cold") {
		t.Fatalf("warm step detail = %q, %v", d, ok)
	}
}

// The warm phase dies at its first digest call and the image changes after it;
// the pass after the hold fails too. The target's file holds torn blocks, the
// checksum says so, and one cold copy repairs it.
func TestAMismatchAfterAWarmCopyIsRepairedByOneColdCopy(t *testing.T) {
	w := newMoveWorld(t)
	wh, wt := w.warmWorld()
	wh.failDigests = true
	mutated := false
	w.mover.hook = func(step string) error {
		if step == StepWarm && !mutated {
			mutated = true
			w.mutateSourceImage()
		}
		return nil
	}
	rc, err := w.move()
	if err != nil {
		t.Fatal(err)
	}
	w.sameImageOnBothSides(rc)
	if d, _ := stepDetail(rc, StepCopy); !strings.Contains(d, "did not verify") {
		t.Fatalf("copy step detail = %q", d)
	}
	if wt.finishes.Load() != 2 {
		t.Fatalf("FinishImage called %d times, want 2 (one mismatch, one cold copy)", wt.finishes.Load())
	}
}

func TestAWrongBlockLeftByTheDeltaPassIsRepairedByOneColdCopy(t *testing.T) {
	w := newMoveWorld(t)
	_, wt := w.warmWorld()
	wt.dropBlock = true // the target loses one block of the pass after the hold
	mutated := false
	w.mover.hook = func(step string) error {
		if step == StepWarm && !mutated {
			mutated = true
			w.mutateSourceImage()
		}
		return nil
	}
	rc, err := w.move()
	if err != nil {
		t.Fatal(err)
	}
	w.sameImageOnBothSides(rc)
	if wt.finishes.Load() != 2 {
		t.Fatalf("FinishImage called %d times, want 2", wt.finishes.Load())
	}
	if d, _ := stepDetail(rc, StepCopy); !strings.Contains(d, "did not verify") {
		t.Fatalf("copy step detail = %q", d)
	}
}

func TestAFaultThatPersistsIsTheChecksumMismatchAsBefore(t *testing.T) {
	w := newMoveWorld(t)
	_, wt := w.warmWorld()
	wt.dropAlways = true
	wt.corruptChunk = true // the first chunk is wrong every time it is written
	_, err := w.move()
	w.failedAt(StepCopy, err)
	if !errors.Is(err, ErrChecksumMismatch) {
		t.Fatalf("err = %v, want the checksum mismatch", err)
	}
	if wt.finishes.Load() != 2 {
		t.Fatalf("FinishImage called %d times, want 2: one cold copy and no more", wt.finishes.Load())
	}
}

func TestAnEndpointWithoutTheWarmInterfaceMakesTheColdMoveUnchanged(t *testing.T) {
	w := newMoveWorld(t) // home is a plain fake: no warm interface
	rc, err := w.move()
	if err != nil {
		t.Fatal(err)
	}
	if got := stepNames(rc); strings.Join(got, ",") != strings.Join(MoveSteps, ",") {
		t.Fatalf("steps = %v, want exactly %v", got, MoveSteps)
	}
	if d, _ := stepDetail(rc, StepCopy); strings.Contains(d, "delta") {
		t.Fatalf("copy detail = %q", d)
	}
}

func TestAnEndpointThatAnswersUnsupportedMakesTheColdMoveWithASkippedWarmStep(t *testing.T) {
	w := newMoveWorld(t)
	wh, wt := w.warmWorld()
	wh.unsupported = true
	rc, err := w.move()
	if err != nil {
		t.Fatal(err)
	}
	w.sameImageOnBothSides(rc)
	if wt.chunksBefore.Load() != 0 || wt.before.Load() != 0 || wt.after.Load() != 0 {
		t.Fatalf("warm calls were made after the answer: digests %d, blocks %d %d", wh.digests.Load(), wt.before.Load(), wt.after.Load())
	}
	if d, ok := stepDetail(rc, StepWarm); !ok || !strings.Contains(d, "skipped") {
		t.Fatalf("warm step detail = %q, %v", d, ok)
	}
	var names []string
	for _, s := range stepNames(rc) {
		if s != StepWarm {
			names = append(names, s)
		}
	}
	if strings.Join(names, ",") != strings.Join(MoveSteps, ",") {
		t.Fatalf("steps = %v", names)
	}
	if d, _ := stepDetail(rc, StepCopy); strings.Contains(d, "delta") {
		t.Fatalf("copy detail = %q: a delta pass ran", d)
	}
}

func TestAWarmStepIsSkippedWhenTheComputerIsAlreadyDown(t *testing.T) {
	w := newMoveWorld(t)
	wh, _ := w.warmWorld()
	w.home.mu.Lock()
	w.home.running = false
	w.home.mu.Unlock()
	rc, err := w.move()
	if err != nil {
		t.Fatal(err)
	}
	if wh.liveReads.Load() != 0 {
		t.Fatal("a computer that is down was read live")
	}
	if d, _ := stepDetail(rc, StepWarm); !strings.Contains(d, "skipped") {
		t.Fatalf("warm step detail = %q", d)
	}
}

func TestAResumedMoveDoesNotRunTheWarmStep(t *testing.T) {
	// A move that stopped after the hold, resumed from its row.
	t.Run("past the hold", func(t *testing.T) {
		w := newMoveWorld(t)
		wh, _ := w.warmWorld()
		w.siteH.failBoot = errors.New("no kernel")
		_, err := w.move()
		w.failedAt(StepStart, err)
		reads := wh.liveReads.Load()
		w.siteH.failBoot = nil
		rc, err := w.mover.Resume(context.Background(), testComputer, w.row().Epoch, MoveRequest{})
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := stepDetail(rc, StepWarm); ok || wh.liveReads.Load() != reads {
			t.Fatal("a resumed move ran the warm step")
		}
	})
	// A move that crashed after the warm step and before it wrote its row.
	t.Run("before the row was written", func(t *testing.T) {
		w := newMoveWorld(t)
		wh, _ := w.warmWorld()
		w.mover.hook = func(step string) error {
			if step == StepWarm {
				return errCrashed
			}
			return nil
		}
		if _, err := w.move(); err == nil {
			t.Fatal("no crash")
		}
		w.mover.hook = nil
		reads := wh.liveReads.Load()
		if reads == 0 {
			t.Fatal("the warm step did not run before the crash")
		}
		before := w.row()
		rc, err := w.mover.Resume(context.Background(), testComputer, before.Epoch, MoveRequest{ComputerID: testComputer, TargetSite: "node-a"})
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := stepDetail(rc, StepWarm); ok || wh.liveReads.Load() != reads {
			t.Fatal("a resumed move ran the warm step")
		}
		if p := w.row(); p.State != placement.StatePlaced || p.SiteID != "node-a" {
			t.Fatalf("row %+v", p)
		}
	})
}

func TestTheWarmPhaseStopsWhenTheContextEnds(t *testing.T) {
	w := newMoveWorld(t)
	wh, _ := w.warmWorld()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	wh.afterLive = func(int64) { cancel() } // the context ends during the first live read
	_, err := w.mover.Move(ctx, MoveRequest{ComputerID: testComputer, TargetSite: "node-a", ExpectedEpoch: w.row().Epoch})
	if err == nil {
		t.Fatal("a move whose context ended succeeded")
	}
	if n := wh.liveReads.Load(); n != 1 {
		t.Fatalf("%d live reads: the warm phase went on after the context ended", n)
	}
}

// ---- the second round (review) ---------------------------------------------------------

// Round two's failure list, written before its fixes:
//
//  R1  a file left half-written by a warm copy of an EARLIER act is finished by a
//      later act that does not warm (resumed, or an end that cannot): the move
//      fails with a mismatch where a cold move would have succeeded;
//  R2  a refresh in place makes a warm call or raises the target's mark;
//  R3  an old target receives pass 1 before a digest call shows it is old;
//  R4  a write-blocks body is larger than the chunk size;
//  R5  a range near the top of int64 passes a bound check by overflowing;
//  R6  DownMillis is set by a resume of a move already holding;
//  R7  the passes before the hold are never exercised with a source that changes
//      during them; the install-in-progress refusal is not the one tested;
//  R8  (BlockDigests opens the incoming file under the store's lock: no test).

// halfWrittenByAnEarlierAct leaves the target with a torn prefix (two of three
// chunks, from a source that then changes) and the move crashed after the warm
// step, so the row says holding and the operator resumes.
func (w *moveWorld) halfWrittenByAnEarlierAct() (before placement.Placement) {
	w.t.Helper()
	wh, _ := w.warmWorld()
	wh.failLiveAt = 3 // the third chunk cannot be read: 0 < Received < size
	w.mover.hook = func(step string) error {
		if step == StepWarm {
			w.mutateSourceImage() // the computer kept writing after the torn prefix
			return errCrashed
		}
		return nil
	}
	if _, err := w.move(); err == nil {
		w.t.Fatal("no crash")
	}
	w.mover.hook = nil
	n, err := newImageStoreAt(w.dir, "site").Received(testVM, 2, mustSize(w.t, filepath.Join(w.dir, "home", testVM, "data.img")))
	if err != nil || n <= 0 || n >= mustSize(w.t, filepath.Join(w.dir, "home", testVM, "data.img")) {
		w.t.Fatalf("the target holds %d bytes (%v), want a partial file", n, err)
	}
	return w.row()
}

func newImageStoreAt(parts ...string) *imageStore { return newImageStore(filepath.Join(parts...)) }

func mustSize(t *testing.T, path string) int64 {
	t.Helper()
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return fi.Size()
}

func TestAResumeFinishesAPartialWarmFileWithADeltaPass(t *testing.T) {
	w := newMoveWorld(t)
	before := w.halfWrittenByAnEarlierAct()
	wh := w.wrapped[placement.DefaultHomeSiteID].(*warmHome)
	reads := wh.liveReads.Load()
	rc, err := w.mover.Resume(context.Background(), testComputer, before.Epoch, MoveRequest{ComputerID: testComputer, TargetSite: "node-a"})
	if err != nil {
		t.Fatalf("resume: %v", err)
	}
	if wh.liveReads.Load() != reads {
		t.Fatal("the resumed act warmed")
	}
	w.sameImageOnBothSides(rc)
}

func TestAPartialWarmFileIsFinishedColdByAnActWhoseEndsCannotWarm(t *testing.T) {
	w := newMoveWorld(t)
	before := w.halfWrittenByAnEarlierAct()
	w.wrapped = map[string]MoveEndpoint{} // the plain fake as source: no warm interface
	rc, err := w.mover.Resume(context.Background(), testComputer, before.Epoch, MoveRequest{ComputerID: testComputer, TargetSite: "node-a"})
	if err != nil {
		t.Fatalf("resume: %v", err)
	}
	w.sameImageOnBothSides(rc)
	if d, _ := stepDetail(rc, StepCopy); !strings.Contains(d, "did not verify") {
		t.Fatalf("copy detail = %q, want the cold repeat named", d)
	}
}

func TestAPlainColdMoveStillFailsAtOnceOnAMismatch(t *testing.T) {
	w := newMoveWorld(t) // the source is a plain fake: no warm interface
	wt := &warmTarget{SiteClient: w.client, w: w, corruptChunk: true}
	w.wrapped["node-a"] = wt
	_, err := w.move()
	w.failedAt(StepCopy, err)
	if !errors.Is(err, ErrChecksumMismatch) || wt.finishes.Load() != 1 {
		t.Fatalf("err = %v after %d finishes, want the mismatch at the first", err, wt.finishes.Load())
	}
}

func TestARefreshInPlaceMakesNoWarmCallAndDoesNotRaiseTheMark(t *testing.T) {
	w := refreshWorld(t)
	wt := &warmTarget{SiteClient: w.client, w: w}
	w.wrapped["node-a"] = wt
	mark := func() int64 {
		w.site.hc.mu.Lock()
		defer w.site.hc.mu.Unlock()
		return w.site.hc.st.Epochs[testComputer]
	}
	before, markBefore := w.row(), mark()
	rc, err := w.mover.RefreshInPlace(context.Background(), testComputer, before.Epoch, false)
	if err != nil || rc.Outcome != "refreshed" {
		t.Fatalf("refresh = %q, %v", rc.Outcome, err)
	}
	if n := wt.warmCalls.Load() + wt.chunksBefore.Load(); n != 0 {
		t.Fatalf("%d warm or chunk calls in a refresh in place", n)
	}
	if _, ok := stepDetail(rc, StepWarm); ok || mark() != markBefore {
		t.Fatalf("a refresh in place ran the warm step or moved the mark %d -> %d", markBefore, mark())
	}
	// And a move whose target is its source is never warm, whatever the ends are.
	run := &moveRun{src: wt, dst: wt, rc: MoveReceipt{Source: "node-a", Target: "node-a"}}
	if _, _, ok := run.warmPair(); ok {
		t.Fatal("a move to the site it is on is warm")
	}
}

func TestAnOldTargetReceivesNoBytesBeforeTheHold(t *testing.T) {
	w := newMoveWorld(t)
	wh, wt := w.warmWorld()
	wt.unsupported = true
	rc, err := w.move()
	if err != nil {
		t.Fatal(err)
	}
	w.sameImageOnBothSides(rc)
	if wt.chunksBefore.Load() != 0 || wh.liveReads.Load() != 0 {
		t.Fatalf("%d chunks reached an old target and %d live reads were made before the hold", wt.chunksBefore.Load(), wh.liveReads.Load())
	}
	if d, _ := stepDetail(rc, StepWarm); !strings.Contains(d, "skipped") {
		t.Fatalf("warm detail = %q", d)
	}
}

func TestAnOldSourceIsFoundBeforeAnyByteIsCopied(t *testing.T) {
	w := newMoveWorld(t)
	wh, wt := w.warmWorld()
	wh.unsupported = true
	if _, err := w.move(); err != nil {
		t.Fatal(err)
	}
	if wt.chunksBefore.Load() != 0 || wh.liveReads.Load() != 0 {
		t.Fatalf("%d chunks, %d live reads before the hold", wt.chunksBefore.Load(), wh.liveReads.Load())
	}
}

// A source that changes during the passes before the hold: the blocks it
// changed are sent before the hold, with live digests, and the images are equal.
func TestASourceThatChangesDuringTheLivePassesIsStillCopiedExactly(t *testing.T) {
	w := newMoveWorld(t)
	wh, wt := w.warmWorld()
	mutated := false
	wh.afterLive = func(n int64) {
		if n == 3 && !mutated { // the end of pass 1 (three chunks)
			mutated = true
			w.mutateSourceImage()
		}
	}
	rc, err := w.move()
	if err != nil {
		t.Fatal(err)
	}
	if !mutated {
		t.Fatal("pass 1 did not read three chunks")
	}
	w.sameImageOnBothSides(rc)
	if wt.before.Load() <= 0 {
		t.Fatal("the delta passes before the hold sent nothing for a source that changed")
	}
	if d, _ := stepDetail(rc, StepWarm); !strings.Contains(d, "delta 1: "+itoa(wt.before.Load())+" bytes") {
		t.Fatalf("warm detail = %q, want delta 1 to say %d bytes", d, wt.before.Load())
	}
}

// Every write-blocks body is at most one chunk, even when every block differs.
func TestNoWriteBlocksBodyIsLargerThanAChunk(t *testing.T) {
	w := newMoveWorld(t)
	_, wt := w.warmWorld()
	// The source differs from the target in every block: the target's incoming
	// file is the complement of the source's image.
	src, err := os.ReadFile(filepath.Join(w.dir, "home", testVM, "data.img"))
	if err != nil {
		t.Fatal(err)
	}
	inv := make([]byte, len(src))
	for i := range src {
		inv[i] = ^src[i]
	}
	for off := 0; off < len(inv); off += MoveChunkSize {
		end := off + MoveChunkSize
		if end > len(inv) {
			end = len(inv)
		}
		if err := w.client.WriteChunk(context.Background(), w.comp, 2, int64(len(inv)), int64(off), inv[off:end], false, 0); err != nil {
			t.Fatal(err)
		}
	}
	rc, err := w.move()
	if err != nil {
		t.Fatal(err)
	}
	w.sameImageOnBothSides(rc)
	if got := wt.maxBody.Load(); got <= 0 || got > MoveChunkSize {
		t.Fatalf("the largest write-blocks body is %d bytes, the limit %d", got, MoveChunkSize)
	}
	// The largest batch the mover can build goes through the real route.
	f := newSiteFixture(t)
	const imgSize = MoveChunkSize + 3*warmBlockSize
	if err := f.ctl.images.WriteChunk("vm1", 2, imgSize, 0, nil, true, imgSize); err != nil {
		t.Fatal(err)
	}
	big := encodeBlockWrites([]BlockWrite{{Off: 0, Data: make([]byte, warmMaxRun)}})
	if len(big) > MoveChunkSize {
		t.Fatalf("the largest run encodes to %d bytes", len(big))
	}
	if status, body := f.do("image_write_blocks", "PUT", "/internal/site/image/write-blocks?vm_id=vm1&size="+itoa(imgSize), string(big), 2); status != http.StatusOK {
		t.Fatalf("the largest body = %d %s", status, body)
	}
}

func TestRangesNearTheTopOfInt64AreRefusedNotWrapped(t *testing.T) {
	const top = int64(1<<63 - 1)
	img := warmTestImage()
	size := int64(len(img))
	live := warmStoreWithLive(t, img)
	inc := warmStoreWithIncoming(t, img, 3)
	hugeAligned := top - top%warmBlockSize
	for name, call := range map[string]func() error{
		"digests, offset near the top": func() error {
			_, err := live.BlockDigests("v", false, 0, size, hugeAligned, 2*warmBlockSize)
			return err
		},
		"digests, length near the top": func() error { _, err := live.BlockDigests("v", false, 0, size, warmBlockSize, top); return err },
		"digests, size near the top": func() error {
			_, err := live.BlockDigests("v", false, 0, top, hugeAligned-warmBlockSize, 2*warmBlockSize)
			return err
		},
		"incoming, offset near the top": func() error { _, err := inc.BlockDigests("v", true, 3, size, hugeAligned, warmBlockSize); return err },
		"write, offset near the top": func() error {
			return inc.WriteBlocks("v", 3, size, []BlockWrite{{Off: top - 10, Data: make([]byte, 100)}})
		},
		"write, size near the top": func() error {
			return inc.WriteBlocks("v", 3, size, []BlockWrite{{Off: top - 10, Data: make([]byte, 100)}})
		},
	} {
		err := call()
		if err == nil || (!errors.Is(err, errWarmRange) && !strings.Contains(err.Error(), "no incoming") && !strings.Contains(err.Error(), "asked about")) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// The range check itself, which has no other refusal to hide behind.
	for _, c := range [][3]int64{{top, hugeAligned, 2 * warmBlockSize}, {size, hugeAligned, warmBlockSize}, {size, warmBlockSize, top}, {top, hugeAligned - warmBlockSize, 2 * warmBlockSize}} {
		if err := checkWarmRange(c[0], c[1], c[2]); !errors.Is(err, errWarmRange) {
			t.Errorf("checkWarmRange(%v) = %v", c, err)
		}
	}
	// The hasher never reads or wraps for an offset past the file.
	got, err := blockDigestsOf(bytes.NewReader(img), size, hugeAligned, warmBlockSize, 1)
	if err != nil || !bytes.Equal(got, zeroBlockDigest[:]) {
		t.Errorf("blockDigestsOf near the top: %v", err)
	}
}

func TestWriteBlocksRefusalForAnInstallInProgressIsTheInstallsNotAMissingFile(t *testing.T) {
	img := warmTestImage()
	size := int64(len(img))
	inst := newImageStore(t.TempDir())
	if err := os.MkdirAll(filepath.Join(inst.root, "v"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := writeJSONAtomic(filepath.Join(inst.root, "v", installMeta), installState{Epoch: 3, Size: size, SHA256: "t1:x"}); err != nil {
		t.Fatal(err)
	}
	werr := inst.WriteChunk("v", 3, size, 0, []byte("x"), false, 0)
	err := inst.WriteBlocks("v", 3, size, []BlockWrite{{Off: 0, Data: []byte("x")}})
	if err == nil || werr == nil || !strings.Contains(err.Error(), "install did not finish") || !strings.Contains(werr.Error(), "install did not finish") {
		t.Fatalf("WriteBlocks: %v; WriteChunk: %v: both must refuse because the install did not finish", err, werr)
	}
}

func TestDownMillisIsZeroForAResumeOfAMoveAlreadyHolding(t *testing.T) {
	// A move whose own act held the image reports the time it was down.
	w := newMoveWorld(t)
	var tick int64
	w.mover.Now = func() time.Time { tick++; return time.Unix(1000+tick, 0) }
	rc, err := w.move()
	if err != nil || rc.DownMillis <= 0 {
		t.Fatalf("down millis = %d, %v", rc.DownMillis, err)
	}
	// A move that held, crashed, and is resumed: the resumed act did not hold it.
	w = newMoveWorld(t)
	w.mover.hook = func(step string) error {
		if step == StepHold {
			return errCrashed
		}
		return nil
	}
	if _, err := w.move(); err == nil {
		t.Fatal("no crash")
	}
	w.mover.hook = nil
	var tick2 int64
	w.mover.Now = func() time.Time { tick2++; return time.Unix(1000+tick2, 0) }
	before := w.row()
	rc, err = w.mover.Resume(context.Background(), testComputer, before.Epoch, MoveRequest{ComputerID: testComputer, TargetSite: "node-a"})
	if err != nil {
		t.Fatal(err)
	}
	if rc.DownMillis != 0 {
		t.Fatalf("a resume of a move already holding reports %d ms down", rc.DownMillis)
	}
}
