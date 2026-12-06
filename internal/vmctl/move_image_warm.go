package vmctl

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
)

// The image store's half of the warm copy (docs/reference/COLD-MOVE.md, "The
// warm copy"): per-block digests of an image, and a rewrite of single blocks
// inside an incoming file that is already complete. Nothing here is trusted
// for the final result: FinishImage checks the whole incoming file against the
// source's checksum, and the digests only say where two files differ.

// warmBlockSize is the unit in which two images are compared. Measured on the
// busiest image: about 6 percent of its non-empty 64 KiB blocks change in ten
// minutes, scattered so that two thirds of its 32 MiB pieces hold a change, so
// a difference must be found and sent at this size.
const warmBlockSize = 64 << 10

// warmMaxRange is the most one digest call covers.
const warmMaxRange = 1 << 30

// warmReadUnit is how much one worker reads at once (a whole number of blocks).
const warmReadUnit = 4 << 20

// errWarmRange: the range asked for is not one the store answers (a caller's
// mistake, answered 400).
var errWarmRange = errors.New("the block range is not valid")

var zeroBlockDigest = sha256.Sum256(make([]byte, warmBlockSize))

// BlockWrite is one run of bytes to put at Off of an incoming image.
type BlockWrite struct {
	Off  int64
	Data []byte
}

// blockCount is how many blocks (the last may be short) cover length bytes.
func blockCount(length int64) int64 { return (length + warmBlockSize - 1) / warmBlockSize }

// checkWarmRange refuses a range that is not whole blocks from a block boundary,
// except that it may end at the image's end with a short last block.
func checkWarmRange(size, off, length int64) error {
	// Every comparison is written so that nothing is added to a number near the
	// top of int64: a sum that wrapped would pass a bound it should fail.
	switch {
	case size <= 0 || off < 0 || length <= 0:
		return fmt.Errorf("%w: size %d, offset %d, length %d", errWarmRange, size, off, length)
	case length > warmMaxRange:
		return fmt.Errorf("%w: %d bytes is over the %d a call covers", errWarmRange, length, int64(warmMaxRange))
	case off%warmBlockSize != 0:
		return fmt.Errorf("%w: offset %d is not a multiple of %d", errWarmRange, off, warmBlockSize)
	case off > size || length > size-off:
		return fmt.Errorf("%w: %d bytes from %d is past the image's end %d", errWarmRange, length, off, size)
	case length < size-off && length%warmBlockSize != 0:
		return fmt.Errorf("%w: length %d is not a multiple of %d and the range does not end at the image's end", errWarmRange, length, warmBlockSize)
	}
	return nil
}

// BlockDigests is the SHA-256 of each 64 KiB block of [off, off+length) of the
// live image (incoming false) or of the incoming file of exactly this epoch and
// size (incoming true, complete), 32 bytes each, one after the other. The last
// block may be short when the range ends at the image's end. A read that comes
// up short is an error, never a shorter answer; the one exception is the end of
// an incoming file that was written with a final hole (the file is then shorter
// than the image and what is missing is zeros, as Finish makes it).
func (s *imageStore) BlockDigests(vmID string, incoming bool, epoch, size, off, length int64) ([]byte, error) {
	if err := checkWarmRange(size, off, length); err != nil {
		return nil, err
	}
	dir, err := s.vmDir(vmID)
	if err != nil {
		return nil, err
	}
	var f *os.File
	var fileSize int64
	if incoming {
		s.mu.Lock()
		if err := s.recoverInstallLocked(dir); err != nil {
			s.mu.Unlock()
			return nil, fmt.Errorf("the image install did not finish: %w", err)
		}
		var st incomingState
		if err := readJSON(filepath.Join(dir, incomingMeta), &st); err != nil || st.Epoch != epoch || st.Size != size {
			s.mu.Unlock()
			return nil, fmt.Errorf("there is no incoming image for epoch %d and size %d", epoch, size)
		}
		if st.Received != size {
			s.mu.Unlock()
			return nil, fmt.Errorf("the incoming image is not complete (%d of %d bytes)", st.Received, size)
		}
		// The file is opened under the lock, so a Finish or a Received that removes
		// or renames it cannot do so between the check and the open; the hash runs
		// after the lock is let go. One VM's calls are serialised by the host
		// controller's gate (HostController.op), not by this lock.
		var err error
		f, err = os.Open(filepath.Join(dir, incomingFile))
		if err != nil {
			s.mu.Unlock()
			return nil, err
		}
		s.mu.Unlock()
		defer f.Close()
		fi, err := f.Stat()
		if err != nil {
			return nil, err
		}
		fileSize = fi.Size()
		if fileSize > size {
			fileSize = size
		}
	} else {
		if _, _, _, amb := resolveImageChecked(dir); amb {
			return nil, errAmbiguousAside
		}
		var err error
		f, err = os.Open(readPathIn(dir))
		if err != nil {
			return nil, err
		}
		defer f.Close()
		fi, err := f.Stat()
		if err != nil {
			return nil, err
		}
		if fi.Size() != size {
			return nil, fmt.Errorf("the image is %d bytes, not the %d asked about", fi.Size(), size)
		}
		fileSize = size
	}
	return blockDigestsOf(f, fileSize, off, length, imageHashWorkers)
}

// blockDigestsOf hashes [off, off+length) of r in blocks of warmBlockSize.
// Bytes at or past fileSize are zeros (a sparse incoming tail); every byte below
// fileSize must be read in full.
func blockDigestsOf(r io.ReaderAt, fileSize, off, length int64, workers int) ([]byte, error) {
	if workers < 1 {
		workers = 1
	}
	blocks := blockCount(length)
	out := make([]byte, blocks*sha256.Size)
	units := (length + warmReadUnit - 1) / warmReadUnit
	var next atomic.Int64
	var failed atomic.Bool
	var firstErr error
	var once sync.Once
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			buf := make([]byte, warmReadUnit)
			for !failed.Load() {
				u := next.Add(1) - 1
				if u >= units {
					return
				}
				start := u * warmReadUnit
				n := int64(warmReadUnit)
				if rest := length - start; rest < n {
					n = rest
				}
				at := off + start
				have := n
				if at >= fileSize {
					have = 0
				} else if have > fileSize-at {
					have = fileSize - at
				}
				if have > 0 {
					if _, err := io.ReadFull(io.NewSectionReader(r, at, have), buf[:have]); err != nil {
						once.Do(func() { firstErr = fmt.Errorf("read the image at %d: %w", at, err) })
						failed.Store(true)
						return
					}
				}
				for i := have; i < n; i++ {
					buf[i] = 0
				}
				for b := int64(0); b < n; b += warmBlockSize {
					e := b + warmBlockSize
					if e > n {
						e = n
					}
					var d [sha256.Size]byte
					if e-b == warmBlockSize && bytes.Equal(buf[b:e], zeroPiece[:warmBlockSize]) {
						d = zeroBlockDigest
					} else {
						d = sha256.Sum256(buf[b:e])
					}
					copy(out[((start+b)/warmBlockSize)*sha256.Size:], d[:])
				}
			}
		}()
	}
	wg.Wait()
	if firstErr != nil {
		return nil, firstErr
	}
	return out, nil
}

// WriteBlocks rewrites blocks inside the incoming file of this epoch and size,
// which must already be complete (Received equals size). Received is not
// changed. One sync covers the whole call. It is refused while an install is in
// progress, as WriteChunk is.
func (s *imageStore) WriteBlocks(vmID string, epoch, size int64, blocks []BlockWrite) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	dir, err := s.vmDir(vmID)
	if err != nil {
		return err
	}
	if _, err := os.Stat(dir); err != nil {
		return err
	}
	if err := s.recoverInstallLocked(dir); err != nil {
		return fmt.Errorf("the image install did not finish: %w", err)
	}
	var st incomingState
	if err := readJSON(filepath.Join(dir, incomingMeta), &st); err != nil || st.Epoch != epoch || st.Size != size {
		return fmt.Errorf("there is no incoming image for epoch %d and size %d", epoch, size)
	}
	if st.Received != size {
		return fmt.Errorf("the incoming image is not complete (%d of %d bytes): blocks are rewritten only in a complete one", st.Received, size)
	}
	for _, b := range blocks {
		if b.Off < 0 || len(b.Data) == 0 || b.Off > size || int64(len(b.Data)) > size-b.Off {
			return fmt.Errorf("%w: a block at %d of %d bytes does not lie inside the %d-byte image", errWarmRange, b.Off, len(b.Data), size)
		}
	}
	f, err := os.OpenFile(filepath.Join(dir, incomingFile), os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	for _, b := range blocks {
		if _, err := f.WriteAt(b.Data, b.Off); err != nil {
			return err
		}
	}
	return f.Sync()
}

// ---- the binary body of write-blocks ----------------------------------------------

// A write-blocks body is records one after the other: 8 bytes big-endian
// offset, 4 bytes big-endian length (above zero), the data.
const blockRecordHeader = 12

func encodeBlockWrites(blocks []BlockWrite) []byte {
	n := 0
	for _, b := range blocks {
		n += blockRecordHeader + len(b.Data)
	}
	out := make([]byte, 0, n)
	var h [blockRecordHeader]byte
	for _, b := range blocks {
		binary.BigEndian.PutUint64(h[:8], uint64(b.Off))
		binary.BigEndian.PutUint32(h[8:], uint32(len(b.Data)))
		out = append(out, h[:]...)
		out = append(out, b.Data...)
	}
	return out
}

// decodeBlockWrites reads a body made by encodeBlockWrites. A truncated header,
// a length that runs past the body, a zero length, an offset that is negative
// as a signed number, or a body of no records is refused. The data aliases body.
func decodeBlockWrites(body []byte) ([]BlockWrite, error) {
	if len(body) == 0 {
		return nil, errors.New("the body holds no blocks")
	}
	var out []BlockWrite
	for len(body) > 0 {
		if len(body) < blockRecordHeader {
			return nil, errors.New("the body ends inside a record header")
		}
		off := binary.BigEndian.Uint64(body[:8])
		n := binary.BigEndian.Uint32(body[8:12])
		body = body[blockRecordHeader:]
		if off > 1<<62 {
			return nil, errors.New("a record's offset is out of range")
		}
		if n == 0 {
			return nil, errors.New("a record has no data")
		}
		if uint64(n) > uint64(len(body)) {
			return nil, errors.New("a record's length runs past the end of the body")
		}
		out = append(out, BlockWrite{Off: int64(off), Data: body[:n:n]})
		body = body[n:]
	}
	return out, nil
}
