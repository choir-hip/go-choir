package vmctl

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

// The data image of a computer on one host, as the cold move handles it
// (station M5). The same code serves home's own host (the local endpoint) and a
// site's vmctl, so both sides of a copy behave alike.
//
// Layout, beside the manager's own files: <state>/<vmID>/data.img is the live
// image. An image that arrives is written to data.img.incoming with a sidecar
// data.img.incoming.json that records the epoch, the size and how far the
// copy has got, so a copy that is cut resumes from there. It becomes data.img
// only when its SHA-256 equals the one the sender computed. An image that a
// move has left behind is never deleted: it is marked read-only with a
// data.img.superseded.json (the epoch that superseded it) and, if a newer image
// must take its place, renamed data.img.superseded-<epoch>.
//
// Zero chunks are holes: the image is sparse (a 32 GiB image holds a few GiB),
// so a run of zeros is sent as "hole" and skipped on both sides' disks.

// MoveChunkSize is the unit of a copy. Each chunk costs the target a fixed
// 40 ms or so beyond its bytes (two syncs and a request, measured 2026-12-05:
// a 32 GiB image holding 4 GiB took 345 s at 4 MiB chunks, most of it on
// empty chunks), so the unit is large: at 32 MiB a 128 GiB image is 4,096
// chunks, not 32,768. Both ends hold a chunk in memory, a few copies of it.
const MoveChunkSize = 32 << 20

const (
	imageFile      = "data.img"
	incomingFile   = "data.img.incoming"
	incomingMeta   = "data.img.incoming.json"
	supersededMeta = "data.img.superseded.json"
	verifiedMeta   = "data.img.verified.json"
	installMeta    = "data.img.install.json"
)

// ErrChecksumMismatch: the image that arrived is not the image that was sent.
var ErrChecksumMismatch = errors.New("the data image's checksum on the target does not match the source's")

// ErrImageBusy: a live process may hold the image open.
var ErrImageBusy = errors.New("the computer is running; its image is not at rest")

type incomingState struct {
	Epoch    int64 `json:"epoch"`
	Size     int64 `json:"size"`
	Received int64 `json:"received"`
}

type verifiedState struct {
	Epoch  int64  `json:"epoch"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

type supersededState struct {
	Epoch int64 `json:"epoch"`
}

// imageStore is a state directory of VM directories.
type imageStore struct {
	root string
	mu   sync.Mutex
}

func newImageStore(root string) *imageStore { return &imageStore{root: root} }

// vmDir returns the directory of vmID, refusing a name that is not one path
// element.
func (s *imageStore) vmDir(vmID string) (string, error) {
	if strings.ContainsAny(vmID, " \t\r\n") {
		return "", fmt.Errorf("invalid VM id %q", vmID)
	}
	if s.root == "" || vmID == "" || vmID == "." || vmID == ".." || filepath.Base(vmID) != vmID || strings.HasPrefix(vmID, ".") {
		return "", fmt.Errorf("invalid VM id %q", vmID)
	}
	return filepath.Join(s.root, vmID), nil
}

func writeJSONAtomic(path string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	// A name of its own per write: two writers of one path (a live move and a
	// retry, two processes) never share a temp file.
	f, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	fail := func(err error) error {
		f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if _, err := f.Write(raw); err != nil {
		return fail(err)
	}
	if err := f.Sync(); err != nil {
		return fail(err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	// The rename itself is durable only once its directory is.
	return syncDir(filepath.Dir(path))
}

func readJSON(path string, v any) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, v)
}

// Info describes the live image of vmID.
func (s *imageStore) Info(vmID string) (ImageInfo, error) {
	dir, err := s.vmDir(vmID)
	if err != nil {
		return ImageInfo{}, err
	}
	s.mu.Lock()
	rerr := s.recoverInstallLocked(dir)
	s.mu.Unlock()
	if rerr != nil {
		return ImageInfo{}, fmt.Errorf("the image install did not finish: %w", rerr)
	}
	if _, _, _, amb := resolveImageChecked(dir); amb {
		return ImageInfo{}, errAmbiguousAside
	}
	_, moved, live := resolveImage(dir)
	beside := int64(0)
	if live {
		beside = highestAside(dir)
	}
	st, err := os.Stat(filepath.Join(dir, imageFile))
	if !live || errors.Is(err, os.ErrNotExist) || (err == nil && !st.Mode().IsRegular()) {
		// Absent, or the placeholder directory that holds the name while the image
		// is aside: no start finds a disk.
		info := ImageInfo{Moved: moved}
		if moved > 0 {
			if fi, ferr := os.Stat(filepath.Join(dir, movedName(moved))); ferr == nil {
				info.Size = fi.Size() // the size of the image that is aside
			}
		}
		return info, nil
	}
	if err != nil {
		return ImageInfo{}, err
	}
	info := ImageInfo{Present: true, Size: st.Size(), Moved: moved, AsideBeside: beside}
	var v verifiedState
	if readJSON(filepath.Join(dir, verifiedMeta), &v) == nil && v.Size == st.Size() {
		info.Epoch, info.SHA256 = v.Epoch, v.SHA256
	}
	var sup supersededState
	if readJSON(filepath.Join(dir, supersededMeta), &sup) == nil {
		info.Superseded, info.SupersededAtEpoch = true, sup.Epoch
	}
	return info, nil
}

// Checksum is the checksum of the live image's logical content
// (image_checksum.go: SHA-256 over the digests of its pieces).
func (s *imageStore) Checksum(vmID string) (string, error) {
	dir, err := s.vmDir(vmID)
	if err != nil {
		return "", err
	}
	if _, _, _, amb := resolveImageChecked(dir); amb {
		return "", errAmbiguousAside
	}
	return imageChecksum(readPathIn(dir))
}

// ReadChunk reads up to n bytes at off from the live image. A chunk that is
// all zeros is reported as a hole (hole true, data nil, n the length).
func (s *imageStore) ReadChunk(vmID string, off int64, n int) (data []byte, hole bool, length int, err error) {
	dir, err := s.vmDir(vmID)
	if err != nil {
		return nil, false, 0, err
	}
	if _, _, _, amb := resolveImageChecked(dir); amb {
		return nil, false, 0, errAmbiguousAside
	}
	f, err := os.Open(readPathIn(dir))
	if err != nil {
		return nil, false, 0, err
	}
	defer f.Close()
	buf := make([]byte, n)
	got, err := f.ReadAt(buf, off)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, false, 0, err
	}
	buf = buf[:got]
	if got > 0 && allZero(buf) {
		return nil, true, got, nil
	}
	return buf, false, got, nil
}

func allZero(b []byte) bool {
	zero := make([]byte, 4096)
	for len(b) > 0 {
		n := len(b)
		if n > len(zero) {
			n = len(zero)
		}
		if !bytes.Equal(b[:n], zero[:n]) {
			return false
		}
		b = b[n:]
	}
	return true
}

// Received reports how much of the incoming image of the given epoch and size
// has been written; zero if none, or if what is there is for another epoch or
// size (it is then discarded: a copy is for one move).
func (s *imageStore) Received(vmID string, epoch, size int64) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	dir, err := s.vmDir(vmID)
	if err != nil {
		return 0, err
	}
	if err := s.recoverInstallLocked(dir); err != nil {
		return 0, fmt.Errorf("the image install did not finish: %w", err)
	}
	var st incomingState
	if err := readJSON(filepath.Join(dir, incomingMeta), &st); err != nil || st.Epoch != epoch || st.Size != size {
		_ = os.Remove(filepath.Join(dir, incomingFile))
		_ = os.Remove(filepath.Join(dir, incomingMeta))
		return 0, nil
	}
	// What the sidecar says is written must be on disk: a size shorter than
	// Received (a crash between the sidecar and the data) is a shorter copy.
	if fi, err := os.Stat(filepath.Join(dir, incomingFile)); err != nil {
		return 0, nil
	} else if fi.Size() < st.Received {
		st.Received = fi.Size()
		_ = writeJSONAtomic(filepath.Join(dir, incomingMeta), st)
	}
	return st.Received, nil
}

// WriteChunk writes a chunk (or a hole of length n) at off of the incoming
// image. Chunks arrive in order; one that restates what is already written is
// accepted (a retry), one that leaves a gap is refused.
func (s *imageStore) WriteChunk(vmID string, epoch, size, off int64, data []byte, hole bool, n int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	dir, err := s.vmDir(vmID)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	if err := s.recoverInstallLocked(dir); err != nil {
		return fmt.Errorf("the image install did not finish: %w", err)
	}
	if !hole {
		n = int64(len(data))
	}
	var st incomingState
	if err := readJSON(filepath.Join(dir, incomingMeta), &st); err != nil || st.Epoch != epoch || st.Size != size {
		st = incomingState{Epoch: epoch, Size: size}
		_ = os.Remove(filepath.Join(dir, incomingFile))
	}
	if off > st.Received {
		return fmt.Errorf("chunk at %d leaves a gap: %d bytes are written", off, st.Received)
	}
	f, err := os.OpenFile(filepath.Join(dir, incomingFile), os.O_WRONLY|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	if !hole {
		if _, err := f.WriteAt(data, off); err != nil {
			return err
		}
	}
	// The data is durable before the sidecar says it is written: a crash then
	// leaves Received at or below what the file holds, never above.
	if err := f.Sync(); err != nil {
		return err
	}
	if end := off + n; end > st.Received {
		st.Received = end
	}
	return writeJSONAtomic(filepath.Join(dir, incomingMeta), st)
}

// Finish verifies the incoming image against size and sha256 and, if it
// matches, makes it the live image (an older live image is kept, superseded).
// A mismatch discards the incoming image and returns ErrChecksumMismatch.
func (s *imageStore) Finish(vmID string, epoch, size int64, sha string) error {
	if sha == "" {
		return fmt.Errorf("an image is never verified against an empty checksum")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	dir, err := s.vmDir(vmID)
	if err != nil {
		return err
	}
	if err := s.recoverInstallLocked(dir); err != nil {
		return fmt.Errorf("the image install did not finish: %w", err)
	}
	var st incomingState
	if err := readJSON(filepath.Join(dir, incomingMeta), &st); err != nil || st.Epoch != epoch || st.Size != size || st.Received != size {
		// A finish that is repeated after it succeeded is a success.
		var v verifiedState
		if readJSON(filepath.Join(dir, verifiedMeta), &v) == nil && v.Epoch == epoch && v.Size == size {
			if v.SHA256 == sha {
				return nil
			}
			// The record is in the other form of checksum (an install the old
			// version began and this one resumed). The two values cannot be
			// compared, so the live image itself is checked against the
			// caller's checksum; only if it is that image is the record
			// rewritten in the caller's form, which the move then compares.
			if !sameChecksumForm(v.SHA256, sha) {
				if _, _, _, amb := resolveImageChecked(dir); amb {
					return errAmbiguousAside
				}
				same, err := imageMatches(readPathIn(dir), sha)
				if err != nil {
					return err
				}
				if same {
					return writeJSONAtomic(filepath.Join(dir, verifiedMeta), verifiedState{Epoch: epoch, Size: size, SHA256: sha})
				}
			}
		}
		return fmt.Errorf("the incoming image is not complete (epoch %d, size %d)", epoch, size)
	}
	incoming := filepath.Join(dir, incomingFile)
	if err := os.Truncate(incoming, size); err != nil {
		return err
	}
	// Checked in the form the checksum was sent in (imageMatches).
	same, err := imageMatches(incoming, sha)
	if err != nil {
		return err
	}
	if !same {
		_ = os.Remove(incoming)
		_ = os.Remove(filepath.Join(dir, incomingMeta))
		return ErrChecksumMismatch
	}
	f, err := os.OpenFile(incoming, os.O_RDWR, 0)
	if err != nil {
		return fmt.Errorf("open the verified image to sync it: %w", err)
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return fmt.Errorf("sync the verified image: %w", err)
	}
	if err := f.Close(); err != nil {
		return err
	}
	// The install is two renames (the live image aside, the verified one in), so
	// the intent is written first and every step looks at what is on disk before
	// it acts: a crash at any point is finished by recoverInstallLocked without
	// ever renaming the new image over the preserved old one.
	old := ""
	if fi, err := os.Stat(filepath.Join(dir, imageFile)); err == nil && fi.Mode().IsRegular() {
		old = fmt.Sprintf("%s.superseded-%d", imageFile, epoch)
		var sup supersededState
		if readJSON(filepath.Join(dir, supersededMeta), &sup) == nil && sup.Epoch > 0 {
			old = fmt.Sprintf("%s.superseded-%d", imageFile, sup.Epoch)
		}
		if _, err := os.Stat(filepath.Join(dir, old)); err == nil {
			return fmt.Errorf("the name %s for the previous image is taken", old)
		}
	}
	in := installState{Epoch: epoch, Size: size, SHA256: sha, Old: old}
	if err := writeJSONAtomic(filepath.Join(dir, installMeta), in); err != nil {
		return err
	}
	if err := installCrash("intent"); err != nil {
		return err
	}
	return s.installLocked(dir, in)
}

// installState is the intent of an install in progress.
type installState struct {
	Epoch  int64  `json:"epoch"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
	Old    string `json:"old,omitempty"` // where the previous live image goes
}

// installCrashHook is a crash point for tests, called after each step of the
// install with its name: intent, aside, installed, verified.
var installCrashHook func(point string) error

func installCrash(point string) error {
	if installCrashHook != nil {
		return installCrashHook(point)
	}
	return nil
}

func exists(path string) bool { ok, _ := existsChecked(path); return ok }

// existsChecked separates "absent" (ENOENT: false, nil) from "cannot tell"
// (EACCES, EIO, ENOTDIR: an error), so a caller that is about to rename never
// reads an unreadable name as a free one.
func existsChecked(path string) (bool, error) {
	_, err := os.Stat(path)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return false, err
}

// installLocked runs the steps of an install that has its intent on disk, each
// only if what it does is not already done.
func (s *imageStore) installLocked(dir string, in installState) error {
	live, incoming := filepath.Join(dir, imageFile), filepath.Join(dir, incomingFile)
	if ok, err := existsChecked(incoming); err != nil {
		return err
	} else if ok {
		if fi, err := os.Lstat(live); err == nil && fi.IsDir() {
			if err := os.Remove(live); err != nil { // the placeholder of an image that moved away
				return err
			}
		}
		// An image still aside (a supersede that failed) is left behind by this
		// install: kept as superseded, so no reader can ever take it for the image.
		if err := supersedeLeftovers(dir); err != nil {
			return err
		}
		liveThere, err := existsChecked(live)
		if err != nil {
			return err
		}
		if err := installCrash("before_aside"); err != nil {
			return err
		}
		if in.Old != "" && liveThere {
			if err := os.Rename(live, filepath.Join(dir, in.Old)); err != nil {
				return err
			}
			if err := syncDir(dir); err != nil {
				return err
			}
		}
		// The old image's superseded marker goes AFTER the image is renamed aside
		// and before the new one takes the name: a crash earlier leaves the old
		// image with its marker (never startable as unmarked), a crash here leaves
		// no image under the name.
		if err := os.Remove(filepath.Join(dir, supersededMeta)); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("clear the superseded marker: %w", err)
		}
		if err := installCrash("aside"); err != nil {
			return err
		}
		if err := os.Rename(incoming, live); err != nil {
			return err
		}
		if err := syncDir(dir); err != nil {
			return err
		}
	} else {
		// Resumed after the rename: the live image must be the verified one.
		if !exists(live) {
			return fmt.Errorf("the install of epoch %d has neither an incoming nor a live image", in.Epoch)
		}
		// In the form the intent recorded: an install interrupted before the
		// checksum changed form still resumes.
		same, err := imageMatches(live, in.SHA256)
		if err != nil {
			return err
		}
		if !same {
			return fmt.Errorf("the live image is not the verified image of epoch %d", in.Epoch)
		}
	}
	if err := installCrash("installed"); err != nil {
		return err
	}
	if err := os.Remove(filepath.Join(dir, incomingMeta)); err != nil && !os.IsNotExist(err) {
		return err
	}
	if err := writeJSONAtomic(filepath.Join(dir, verifiedMeta), verifiedState{Epoch: in.Epoch, Size: in.Size, SHA256: in.SHA256}); err != nil {
		return err
	}
	if err := installCrash("verified"); err != nil {
		return err
	}
	if err := os.Remove(filepath.Join(dir, installMeta)); err != nil && !os.IsNotExist(err) {
		return err
	}
	return syncDir(dir)
}

// recoverInstallLocked finishes an install a crash cut short, and returns what
// stopped it. With the intent on disk and both the live and the incoming image
// present, nothing was moved: the intent is dropped and Finish runs again.
// Otherwise the install continues from what is there.
func (s *imageStore) recoverInstallLocked(dir string) error {
	var in installState
	if readJSON(filepath.Join(dir, installMeta), &in) != nil {
		return nil
	}
	liveThere, err1 := existsChecked(filepath.Join(dir, imageFile))
	incThere, err2 := existsChecked(filepath.Join(dir, incomingFile))
	if err1 != nil || err2 != nil {
		return fmt.Errorf("the image names cannot be read: %v %v", err1, err2)
	}
	if liveThere && incThere {
		return os.Remove(filepath.Join(dir, installMeta))
	}
	return s.installLocked(dir, in)
}

func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	if err := d.Sync(); err != nil {
		d.Close()
		return err
	}
	return d.Close()
}

// Supersede marks the live image as left behind by the move of the given
// epoch: read-only, with a marker. It is never deleted here. Idempotent.
func (s *imageStore) Supersede(vmID string, epoch int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	dir, err := s.vmDir(vmID)
	if err != nil {
		return err
	}
	live := filepath.Join(dir, imageFile)
	if fi, err := os.Stat(live); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	} else if !fi.Mode().IsRegular() {
		return fmt.Errorf("there is no image under the name to supersede (an image that is aside is superseded by SupersedeMoved)")
	}
	if err := writeJSONAtomic(filepath.Join(dir, supersededMeta), supersededState{Epoch: epoch}); err != nil {
		return err
	}
	if err := os.Chmod(live, 0o400); err != nil {
		return err
	}
	return nil
}

// freeBytes is the free space of the filesystem holding path.
func freeBytes(path string) (uint64, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, err
	}
	return uint64(st.Bavail) * uint64(st.Bsize), nil
}

// ---- the image absent while it moves (rule 3) --------------------------------
//
// vmmanager opens <vm>/data.img and, if it is not there, CREATES a fresh one
// (internal/vmmanager/manager.go, around line 1100), so "absent" alone would let
// a late start boot an empty disk. While a move holds the image it is therefore
// renamed to data.img.moved-<move epoch> and the name data.img is held by an
// empty directory: every open of it fails, nothing creates a file over it.

// errNoMovedImage: there is no image aside for the epoch (and none superseded).
var errNoMovedImage = errors.New("there is no moved image to supersede")

func movedName(epoch int64) string { return fmt.Sprintf("%s.moved-%d", imageFile, epoch) }

// movedCrashHook is a crash point for tests: aside_before, aside_after,
// restore_before, restore_after, supersede_before, supersede_after.
var movedCrashHook func(point string) error

func movedCrash(point string) error {
	if movedCrashHook != nil {
		return movedCrashHook(point)
	}
	return nil
}

// resolveImage is THE function that decides which file is the computer's image
// (rule 6): a live regular file always wins; only when there is none is the
// highest data.img.moved-<epoch> the image, and it is then the image that is
// aside. A leftover aside beside a live image (a supersede that failed) is never
// read as the image. Info, Checksum, ReadChunk and the start guard all ask it.
func resolveImage(dir string) (path string, aside int64, live bool) {
	p, a, l, _ := resolveImageChecked(dir)
	return p, a, l
}

// resolveImageChecked is resolveImage that also says when it cannot decide: with
// no live image and more than one image aside, nothing guesses between them.
func resolveImageChecked(dir string) (path string, aside int64, live bool, ambiguous bool) {
	livePath := filepath.Join(dir, imageFile)
	if fi, err := os.Stat(livePath); err == nil && fi.Mode().IsRegular() {
		return livePath, 0, true, false
	}
	matches, _ := filepath.Glob(filepath.Join(dir, imageFile+".moved-*"))
	if len(matches) > 1 {
		return livePath, 0, false, true
	}
	var best int64
	for _, m := range matches {
		var n int64
		if _, err := fmt.Sscanf(filepath.Base(m), imageFile+".moved-%d", &n); err == nil && n > best {
			best = n
		}
	}
	if best > 0 {
		return filepath.Join(dir, movedName(best)), best, false, false
	}
	return livePath, 0, false, false
}

var errAmbiguousAside = errors.New("more than one image is aside and none is live: the host does not guess which is the computer's")

// movedEpochIn is the epoch of the move whose image is aside in dir (and is the
// image), or 0.
func movedEpochIn(dir string) int64 { _, aside, _ := resolveImage(dir); return aside }

// readPathIn is where the bytes of the image are.
func readPathIn(dir string) string { p, _, _ := resolveImage(dir); return p }

// MoveAside takes the live image out of the name every start opens. The caller
// has proven the VM down. Idempotent.
func (s *imageStore) MoveAside(vmID string, epoch int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	dir, err := s.vmDir(vmID)
	if err != nil {
		return err
	}
	if err := s.recoverInstallLocked(dir); err != nil {
		return err
	}
	live, aside := filepath.Join(dir, imageFile), filepath.Join(dir, movedName(epoch))
	if exists(aside) {
		if fi, err := os.Lstat(live); err == nil && fi.Mode().IsRegular() {
			return fmt.Errorf("the image is aside for epoch %d and a file holds its name again", epoch)
		}
		return holdName(dir, live)
	}
	if fi, err := os.Stat(live); err != nil || !fi.Mode().IsRegular() {
		return fmt.Errorf("there is no image to move aside")
	}
	if err := movedCrash("aside_before"); err != nil {
		return err
	}
	if err := os.Rename(live, aside); err != nil {
		return err
	}
	if err := syncDir(dir); err != nil {
		return err
	}
	if err := movedCrash("aside_after"); err != nil {
		return err
	}
	return holdName(dir, live)
}

// holdName makes the name an empty directory, if nothing holds it.
func holdName(dir, live string) error {
	fi, err := os.Lstat(live)
	switch {
	case err == nil:
		// Only the empty placeholder directory is a hold: anything else under the
		// name (a file a start made, a directory with content) is not.
		if !fi.IsDir() {
			return fmt.Errorf("%s holds a file where the placeholder belongs", imageFile)
		}
		entries, rerr := os.ReadDir(live)
		if rerr != nil {
			return rerr
		}
		if len(entries) > 0 {
			return fmt.Errorf("%s is a directory with content: not the placeholder", imageFile)
		}
		return nil
	case !errors.Is(err, os.ErrNotExist):
		return err
	}
	if err := os.Mkdir(live, 0o500); err != nil && !os.IsExist(err) {
		return err
	}
	return syncDir(dir)
}

// Restore puts the moved image back under the live name. Idempotent. A file that
// took the name meanwhile (a fresh image a stray start made) is kept aside, not
// overwritten.
func (s *imageStore) Restore(vmID string, epoch int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	dir, err := s.vmDir(vmID)
	if err != nil {
		return err
	}
	live, aside := filepath.Join(dir, imageFile), filepath.Join(dir, movedName(epoch))
	if !exists(aside) {
		if fi, err := os.Stat(live); err == nil && fi.Mode().IsRegular() {
			return nil // already back
		}
		return fmt.Errorf("there is no image aside for epoch %d", epoch)
	}
	if err := movedCrash("restore_before"); err != nil {
		return err
	}
	if fi, err := os.Lstat(live); err == nil {
		if fi.IsDir() {
			if err := os.Remove(live); err != nil {
				return err
			}
		} else if err := os.Rename(live, filepath.Join(dir, fmt.Sprintf("%s.stray-%d", imageFile, epoch))); err != nil {
			return err
		}
	}
	if err := os.Rename(aside, live); err != nil {
		return err
	}
	if err := syncDir(dir); err != nil {
		return err
	}
	return movedCrash("restore_after")
}

// SupersedeMoved marks the moved image as left behind by the move that
// completed: renamed to data.img.superseded-<epoch>, read-only, kept. The name
// data.img stays held. Idempotent.
func (s *imageStore) SupersedeMoved(vmID string, epoch int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	dir, err := s.vmDir(vmID)
	if err != nil {
		return err
	}
	aside, done := filepath.Join(dir, movedName(epoch)), filepath.Join(dir, fmt.Sprintf("%s.superseded-%d", imageFile, epoch))
	if !exists(aside) {
		if exists(done) {
			return nil
		}
		return fmt.Errorf("%w for epoch %d", errNoMovedImage, epoch)
	}
	if err := movedCrash("supersede_before"); err != nil {
		return err
	}
	if exists(done) {
		return fmt.Errorf("the name %s is taken", filepath.Base(done))
	}
	if err := os.Rename(aside, done); err != nil {
		return err
	}
	if err := os.Chmod(done, 0o400); err != nil {
		return err
	}
	if err := syncDir(dir); err != nil {
		return err
	}
	if err := movedCrash("supersede_after"); err != nil {
		return err
	}
	return holdName(dir, filepath.Join(dir, imageFile))
}

// RecoverMoved finishes what a crash left of a move's renames. fate is asked,
// from the placement row, what became of the move whose image is aside: "restore"
// (it never started, or was rolled back), "supersede" (it completed), or "keep"
// (it is in flight). With no image aside it only makes sure the name is held if
// the VM has none.
func (s *imageStore) RecoverMoved(vmID string, fate func(movedEpoch int64) string) error {
	dir, err := s.vmDir(vmID)
	if err != nil {
		return err
	}
	_, n, _, amb := resolveImageChecked(dir)
	if amb {
		return errAmbiguousAside
	}
	if n == 0 {
		return nil
	}
	switch fate(n) {
	case "restore":
		return s.Restore(vmID, n)
	case "supersede":
		return s.SupersedeMoved(vmID, n)
	}
	return nil
}

// HoldAll makes the name data.img an empty directory for every VM whose image is
// aside and whose name is free (a crash between the rename and the placeholder).
func (s *imageStore) HoldAll() error {
	entries, err := os.ReadDir(s.root)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) || s.root == "" {
			return nil
		}
		return err
	}
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		dir := filepath.Join(s.root, e.Name())
		if _, aside, live := resolveImage(dir); aside > 0 && !live {
			if err := holdName(dir, filepath.Join(dir, imageFile)); err != nil {
				return err
			}
		}
	}
	return nil
}

// supersedeLeftovers renames every data.img.moved-<epoch> to
// data.img.superseded-<epoch> (read-only), keeping it.
func supersedeLeftovers(dir string) error {
	matches, _ := filepath.Glob(filepath.Join(dir, imageFile+".moved-*"))
	for _, m := range matches {
		var n int64
		if _, err := fmt.Sscanf(filepath.Base(m), imageFile+".moved-%d", &n); err != nil {
			continue
		}
		to := filepath.Join(dir, fmt.Sprintf("%s.superseded-%d", imageFile, n))
		if exists(to) {
			to = filepath.Join(dir, fmt.Sprintf("%s.superseded-%d.%d", imageFile, n, time.Now().UnixNano()))
		}
		if err := os.Rename(m, to); err != nil {
			return err
		}
		if err := os.Chmod(to, 0o400); err != nil {
			return err
		}
	}
	return syncDir(dir)
}

// highestAside is the highest epoch among the images aside in dir, or 0.
func highestAside(dir string) int64 {
	matches, _ := filepath.Glob(filepath.Join(dir, imageFile+".moved-*"))
	var best int64
	for _, m := range matches {
		var n int64
		if _, err := fmt.Sscanf(filepath.Base(m), imageFile+".moved-%d", &n); err == nil && n > best {
			best = n
		}
	}
	return best
}

// holdEvidence is positive evidence that an image of vmID is held, aside or
// mid-install: an install intent, or any image aside. It reads names only, and
// says "" when it cannot tell (an unreadable directory is not evidence).
func (s *imageStore) holdEvidence(vmID string) string {
	dir, err := s.vmDir(vmID)
	if err != nil {
		return ""
	}
	if _, err := os.Lstat(filepath.Join(dir, installMeta)); err == nil {
		return "an image install is unfinished"
	}
	if matches, _ := filepath.Glob(filepath.Join(dir, imageFile+".moved-*")); len(matches) > 0 {
		return "an image is aside for a move"
	}
	return ""
}
