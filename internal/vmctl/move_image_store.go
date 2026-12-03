package vmctl

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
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

// MoveChunkSize is the unit of a copy.
const MoveChunkSize = 4 << 20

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
	vmID = strings.TrimSpace(vmID)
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
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(raw); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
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
	s.recoverInstallLocked(dir)
	s.mu.Unlock()
	st, err := os.Stat(filepath.Join(dir, imageFile))
	if errors.Is(err, os.ErrNotExist) {
		return ImageInfo{}, nil
	}
	if err != nil {
		return ImageInfo{}, err
	}
	info := ImageInfo{Present: true, Size: st.Size()}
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

// Checksum is the SHA-256 of the live image's logical content.
func (s *imageStore) Checksum(vmID string) (string, error) {
	dir, err := s.vmDir(vmID)
	if err != nil {
		return "", err
	}
	return fileSHA256(filepath.Join(dir, imageFile))
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.CopyBuffer(h, f, make([]byte, MoveChunkSize)); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// ReadChunk reads up to n bytes at off from the live image. A chunk that is
// all zeros is reported as a hole (hole true, data nil, n the length).
func (s *imageStore) ReadChunk(vmID string, off int64, n int) (data []byte, hole bool, length int, err error) {
	dir, err := s.vmDir(vmID)
	if err != nil {
		return nil, false, 0, err
	}
	f, err := os.Open(filepath.Join(dir, imageFile))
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
	s.mu.Lock()
	defer s.mu.Unlock()
	dir, err := s.vmDir(vmID)
	if err != nil {
		return err
	}
	s.recoverInstallLocked(dir)
	var st incomingState
	if err := readJSON(filepath.Join(dir, incomingMeta), &st); err != nil || st.Epoch != epoch || st.Size != size || st.Received != size {
		// A finish that is repeated after it succeeded is a success.
		var v verifiedState
		if readJSON(filepath.Join(dir, verifiedMeta), &v) == nil && v.Epoch == epoch && v.Size == size && v.SHA256 == sha {
			return nil
		}
		return fmt.Errorf("the incoming image is not complete (epoch %d, size %d)", epoch, size)
	}
	incoming := filepath.Join(dir, incomingFile)
	if err := os.Truncate(incoming, size); err != nil {
		return err
	}
	got, err := fileSHA256(incoming)
	if err != nil {
		return err
	}
	if got != sha {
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
	// The install is two renames (the live image aside, the verified one in),
	// so the intent is written first with the verified marker's content: a
	// crash between them is finished by recoverInstallLocked, never left as a
	// directory with no live image.
	old := ""
	if _, err := os.Stat(filepath.Join(dir, imageFile)); err == nil {
		old = fmt.Sprintf("%s.superseded-%d", imageFile, epoch)
		var sup supersededState
		if readJSON(filepath.Join(dir, supersededMeta), &sup) == nil && sup.Epoch > 0 {
			old = fmt.Sprintf("%s.superseded-%d", imageFile, sup.Epoch)
		}
	}
	in := installState{Epoch: epoch, Size: size, SHA256: sha, Old: old}
	if err := writeJSONAtomic(filepath.Join(dir, installMeta), in); err != nil {
		return err
	}
	return s.completeInstallLocked(dir, in)
}

// installState is the intent of an install in progress.
type installState struct {
	Epoch  int64  `json:"epoch"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
	Old    string `json:"old,omitempty"` // where the previous live image goes
}

// installCrashHook is a crash point for tests (named "aside": after the live
// image was moved away, before the verified one is moved in).
var installCrashHook func(point string) error

func (s *imageStore) completeInstallLocked(dir string, in installState) error {
	live, incoming := filepath.Join(dir, imageFile), filepath.Join(dir, incomingFile)
	if in.Old != "" {
		if _, err := os.Stat(live); err == nil {
			if err := os.Rename(live, filepath.Join(dir, in.Old)); err != nil {
				return err
			}
			_ = os.Remove(filepath.Join(dir, supersededMeta))
		}
	}
	if installCrashHook != nil {
		if err := installCrashHook("aside"); err != nil {
			return err
		}
	}
	if _, err := os.Stat(incoming); err == nil {
		if err := os.Rename(incoming, live); err != nil {
			return err
		}
	}
	_ = os.Remove(filepath.Join(dir, incomingMeta))
	if err := writeJSONAtomic(filepath.Join(dir, verifiedMeta), verifiedState{Epoch: in.Epoch, Size: in.Size, SHA256: in.SHA256}); err != nil {
		return err
	}
	_ = os.Remove(filepath.Join(dir, installMeta))
	syncDir(dir)
	return nil
}

// recoverInstallLocked finishes an install a crash cut short. With the intent
// on disk and the verified image either still incoming or already live, the
// install is completed; with the intent but nothing renamed yet, it is
// dropped (Finish runs again from the incoming image).
func (s *imageStore) recoverInstallLocked(dir string) {
	var in installState
	if readJSON(filepath.Join(dir, installMeta), &in) != nil {
		return
	}
	_, liveErr := os.Stat(filepath.Join(dir, imageFile))
	_, incErr := os.Stat(filepath.Join(dir, incomingFile))
	switch {
	case incErr == nil && liveErr != nil: // the live image was moved aside, the new one not yet in
		_ = s.completeInstallLocked(dir, in)
	case incErr != nil && liveErr == nil: // both renames done, the marker not written
		_ = s.completeInstallLocked(dir, in)
	default: // intent only: nothing moved yet
		_ = os.Remove(filepath.Join(dir, installMeta))
	}
}

func syncDir(dir string) {
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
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
	if _, err := os.Stat(live); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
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
