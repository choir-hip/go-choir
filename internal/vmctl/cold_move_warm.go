package vmctl

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/yusefmosiah/go-choir/internal/placement"
)

// The warm copy (docs/reference/COLD-MOVE.md, "The warm copy"). The image is
// copied to the target while the computer still runs on the source; after the
// hold only the 64 KiB blocks that differ are sent. It can only save time:
//
//   - what it writes is a head start. The bytes read from a running computer may
//     be torn, and nothing about them is believed;
//   - the move accepts the target's image only through FinishImage, which hashes
//     the whole incoming file against the checksum the source gave after the
//     hold, exactly as for a cold copy;
//   - any failure in it ends it, and the move goes on as a cold move would.

// warmEndpoint is what an endpoint offers for the warm copy. It is a separate
// interface so that an endpoint without it (an older fake, a site on an older
// version) takes the cold move unchanged.
type warmEndpoint interface {
	// ReadChunkLive is ReadChunk without the proof that the computer is down.
	ReadChunkLive(ctx context.Context, c MoveComputer, placementEpoch, off int64, n int) (data []byte, hole bool, length int, err error)
	// BlockDigests is the digest of each 64 KiB block of a range (32 bytes each).
	// incoming asks about the incoming file of imageEpoch and size; live allows the
	// image of a computer that runs.
	BlockDigests(ctx context.Context, c MoveComputer, placementEpoch int64, incoming bool, imageEpoch, size, off, length int64, live bool) ([]byte, error)
	// WriteBlocks rewrites blocks of the complete incoming image.
	WriteBlocks(ctx context.Context, c MoveComputer, placementEpoch, size int64, blocks []BlockWrite) error
}

const (
	// warmPasses is the most delta passes made while the computer runs.
	warmPasses = 3
	// warmWindow is how much of the image one pair of digest calls covers.
	warmWindow = 256 << 20
	// warmBatch is the most one write-blocks body holds, headers included: one chunk.
	warmBatch = MoveChunkSize
	// warmMaxRun is the most data one record carries: with its header the body of a
	// write-blocks call, even one record, stays within MoveChunkSize.
	warmMaxRun = MoveChunkSize - warmBlockSize
	// warmEnough: a pass that rewrote less than this share of the image, or less
	// than warmEnoughBytes, ends the passes: the hold will find little left.
	warmEnoughBytes = 256 << 20
)

// warmPair says whether both endpoints can do the warm copy.
func (r *moveRun) warmPair() (src, dst warmEndpoint, ok bool) {
	src, ok1 := r.src.(warmEndpoint)
	dst, ok2 := r.dst.(warmEndpoint)
	// Never for a target that is the source's own host: nothing is copied there.
	return src, dst, ok1 && ok2 && r.rc.Source != r.rc.Target
}

// warmPhase is the step that runs before the hold, while the computer runs. It
// never fails the move: a reason it stopped is the step's detail, and the move
// goes on cold. Only a lost lock or a test's crash ends the act (the step's own
// checks).
func (r *moveRun) warmPhase(ctx context.Context, p placement.Placement) error {
	src, dst, ok := r.warmPair()
	if !ok || r.resuming {
		return nil
	}
	return r.step(StepWarm, func() (string, error) {
		return r.warm(ctx, p, src, dst), nil
	})
}

// holdingStill is the check made between the warm phase's passes: the row is the
// one this act was granted the hold on (placed on the source, at its epoch), and
// the act's lock is held.
func (r *moveRun) holdingStill(ctx context.Context, p placement.Placement) error {
	if err := r.alive(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	cur, err := r.m.Store.GetComputer(ctx, r.c.ComputerID)
	if err != nil {
		return err
	}
	if cur.State != placement.StatePlaced || cur.SiteID != p.SiteID || cur.Epoch != p.Epoch {
		return fmt.Errorf("%w (now %s on %s at epoch %d)", ErrRowChanged, cur.State, cur.SiteID, cur.Epoch)
	}
	return nil
}

// warm copies the image while the computer runs and returns what to say of it.
func (r *moveRun) warm(ctx context.Context, p placement.Placement, src, dst warmEndpoint) string {
	var parts []string
	say := func(format string, args ...any) { parts = append(parts, fmt.Sprintf(format, args...)) }
	stopped := func(err error) string {
		if errors.Is(err, ErrWarmUnsupported) {
			say("skipped: an endpoint does not know the warm copy")
		} else {
			say("stopped: %v", err)
		}
		return strings.Join(parts, "; ") + " (the move goes on cold)"
	}

	st, err := r.src.Status(ctx, r.c, p.Epoch)
	if err != nil {
		return stopped(fmt.Errorf("source status: %w", err))
	}
	if st.Unknown || !st.Running {
		say("skipped: the computer is not running on the source")
		return strings.Join(parts, "; ")
	}
	size := st.Image.Size
	if !st.Image.Present || size <= 0 {
		say("skipped: the source holds no image to copy")
		return strings.Join(parts, "; ")
	}
	moveEpoch := p.Epoch + 1
	if ts, terr := r.dst.Status(ctx, r.c, moveEpoch); terr == nil && ts.Image.Present && ts.Image.Epoch == moveEpoch {
		say("skipped: the target already holds an image of epoch %d", moveEpoch)
		return strings.Join(parts, "; ")
	}

	check := func() error { return r.holdingStill(ctx, p) }

	// A call that can have no effect and tells an end that does not know the routes
	// (404: ErrWarmUnsupported) from one that does (any answer, a refusal included),
	// before a single byte is copied. The source is asked for the digest of its first
	// block; the target for the same of an incoming file that may not exist, which it
	// answers with a refusal, not with a 404. Nothing else is learned from the answer.
	probe := int64(warmBlockSize)
	if size < probe {
		probe = size
	}
	if _, err := src.BlockDigests(ctx, r.c, p.Epoch, false, p.Epoch, size, 0, probe, true); errors.Is(err, ErrWarmUnsupported) {
		return stopped(err)
	}
	if _, err := dst.BlockDigests(ctx, r.c, moveEpoch, true, moveEpoch, size, 0, probe, false); errors.Is(err, ErrWarmUnsupported) {
		return stopped(err)
	}

	// Pass 1: from where the target is to the end, in order.
	started := r.m.now()
	have, err := r.dst.ImageReceived(ctx, r.c, moveEpoch, size)
	if err != nil {
		return stopped(fmt.Errorf("target image state: %w", err))
	}
	first := size - have
	for off := have; off < size; {
		if err := check(); err != nil {
			say("pass 1: %d bytes, %.1f s", off-have, r.m.now().Sub(started).Seconds())
			return stopped(err)
		}
		n := MoveChunkSize
		if rest := size - off; rest < int64(n) {
			n = int(rest)
		}
		data, hole, length, err := src.ReadChunkLive(ctx, r.c, p.Epoch, off, n)
		if err == nil && length <= 0 {
			err = fmt.Errorf("the image ends at %d, expected %d bytes", off, size)
		}
		if err == nil {
			r.warmed = true
			err = r.dst.WriteChunk(ctx, r.c, moveEpoch, size, off, data, hole, int64(length))
		}
		if err != nil {
			say("pass 1: %d bytes, %.1f s", off-have, r.m.now().Sub(started).Seconds())
			return stopped(err)
		}
		off += int64(length)
	}
	say("pass 1: %d bytes, %.1f s", first, r.m.now().Sub(started).Seconds())

	// Delta passes while the computer runs.
	for pass := 1; pass <= warmPasses; pass++ {
		started := r.m.now()
		rewrote, err := r.deltaPass(ctx, src, dst, p.Epoch, moveEpoch, size, true, check)
		say("delta %d: %d bytes, %.1f s", pass, rewrote, r.m.now().Sub(started).Seconds())
		if err != nil {
			return stopped(err)
		}
		if rewrote < warmEnoughBytes || rewrote < size/100 {
			break
		}
	}
	return strings.Join(parts, "; ")
}

// deltaPass makes the target's incoming file equal to the source's image, block
// by block, and returns the bytes it rewrote. live says the source runs (its
// digests and reads need no proof of down, and are a head start); otherwise the
// source is at rest and its ordinary read is used. check is called before each
// window.
func (r *moveRun) deltaPass(ctx context.Context, src, dst warmEndpoint, srcEpoch, moveEpoch, size int64, live bool, check func() error) (int64, error) {
	var rewrote int64
	var batch []BlockWrite
	var batchBytes int
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		err := dst.WriteBlocks(ctx, r.c, moveEpoch, size, batch)
		batch, batchBytes = nil, 0
		return err
	}
	read := func(off int64, n int) ([]byte, error) {
		var data []byte
		var hole bool
		var length int
		var err error
		if live {
			data, hole, length, err = src.ReadChunkLive(ctx, r.c, srcEpoch, off, n)
		} else {
			data, hole, length, err = r.src.ReadChunk(ctx, r.c, srcEpoch, off, n)
		}
		if err != nil {
			return nil, fmt.Errorf("read the source at %d: %w", off, err)
		}
		if length != n {
			return nil, fmt.Errorf("the source gave %d bytes at %d, %d were asked for", length, off, n)
		}
		if hole {
			return make([]byte, n), nil
		}
		if len(data) != n {
			return nil, fmt.Errorf("the source gave %d bytes at %d, said %d", len(data), off, n)
		}
		return data, nil
	}
	for wo := int64(0); wo < size; wo += warmWindow {
		if err := check(); err != nil {
			return rewrote, err
		}
		wl := int64(warmWindow)
		if rest := size - wo; rest < wl {
			wl = rest
		}
		var sd, dd []byte
		var serr, derr error
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			sd, serr = src.BlockDigests(ctx, r.c, srcEpoch, false, srcEpoch, size, wo, wl, live)
		}()
		go func() {
			defer wg.Done()
			dd, derr = dst.BlockDigests(ctx, r.c, moveEpoch, true, moveEpoch, size, wo, wl, false)
		}()
		wg.Wait()
		if serr != nil {
			return rewrote, fmt.Errorf("source digests at %d: %w", wo, serr)
		}
		if derr != nil {
			return rewrote, fmt.Errorf("target digests at %d: %w", wo, derr)
		}
		want := int(blockCount(wl)) * 32
		if len(sd) != want || len(dd) != want {
			return rewrote, fmt.Errorf("digests at %d: %d and %d bytes, %d expected", wo, len(sd), len(dd), want)
		}
		blocks := int(blockCount(wl))
		for b := 0; b < blocks; {
			if bytes.Equal(sd[b*32:b*32+32], dd[b*32:b*32+32]) {
				b++
				continue
			}
			// A run of differing blocks, cut at the chunk size.
			start := b
			for b < blocks && b-start < warmMaxRun/warmBlockSize && !bytes.Equal(sd[b*32:b*32+32], dd[b*32:b*32+32]) {
				b++
			}
			off := wo + int64(start)*warmBlockSize
			n := int64(b-start) * warmBlockSize
			if end := wo + wl; off+n > end {
				n = end - off
			}
			data, err := read(off, int(n))
			if err != nil {
				return rewrote, err
			}
			// A batch is counted as it is encoded: a header and the data of each record.
			if cost := blockRecordHeader + len(data); batchBytes+cost > warmBatch {
				if err := flush(); err != nil {
					return rewrote, err
				}
			}
			batch = append(batch, BlockWrite{Off: off, Data: data})
			batchBytes += blockRecordHeader + len(data)
			rewrote += int64(len(data))
			r.warmed = true
		}
		if err := flush(); err != nil {
			return rewrote, err
		}
	}
	return rewrote, nil
}

// deltaAtRest is the pass made after the hold, with the source at rest: the
// target's incoming file, complete, is made equal to the source's held image.
func (r *moveRun) deltaAtRest(ctx context.Context, src, dst warmEndpoint, epoch, size int64) (int64, error) {
	return r.deltaPass(ctx, src, dst, epoch, epoch, size, false, func() error { return r.ours(ctx) })
}
