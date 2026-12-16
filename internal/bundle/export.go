package bundle

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/tapestore"
)

// ExportOptions selects what to export.
type ExportOptions struct {
	ComputerID string
	Out        string
	// FromSeq, when >= 0, starts the range at FromSeq instead of the
	// snapshot's head. It is needed when the computer has no snapshot root
	// (0 exports the whole tape from genesis).
	FromSeq int64
	// Root names a snapshot root; "" takes the newest.
	Root string
	// MaxEvents, when > 0, ends the range at most MaxEvents events after its
	// start instead of at the head, so a follower pulls a long tape in
	// bounded pages. A range that ends before the head carries a head row
	// projected from its last append receipt (the fields the receipt binds,
	// the event's reducer version and the current head's revocation epoch),
	// which is what Verify checks.
	MaxEvents int64
	// ChunksByReference leaves the snapshot's chunks out of Out: the
	// manifest counts them from the host's sealed files, and WriteTar
	// streams them from there (internal/bundle follow.go), so a streamed
	// export needs no temporary copy of the snapshot.
	ChunksByReference bool
	// delta and sinceHead are set by ExportDelta: no snapshot root, and the
	// source's event at FromSeq must be sinceHead.
	delta     bool
	sinceHead string
	OwnerID   string
	Producer  Producer
	Now       func() time.Time
	// Reader, when non-nil, overrides tapestore.NewReader(artifactsRoot) so
	// callers like corpusd or CLI tools with S3 cold-tiering configured can
	// transparently export cold-tiered tape segments.
	Reader *tapestore.Reader
}

const receiptPage = 1024

// Export writes the bundle of opts.ComputerID to opts.Out from the platform's
// control database and artifacts root. It reads only; files already present
// under opts.Out are not rewritten (an event file is read back and checked,
// so a torn one is replaced). manifest.json is written last.
func Export(ctx context.Context, db *sql.DB, artifactsRoot string, opts ExportOptions) (Manifest, error) {
	id := opts.ComputerID
	if !safeComputerID(id) {
		return Manifest{}, fmt.Errorf("bundle: invalid computer id")
	}
	if opts.Out == "" || artifactsRoot == "" {
		return Manifest{}, fmt.Errorf("bundle: output directory and artifacts root are required")
	}
	now := time.Now
	if opts.Now != nil {
		now = opts.Now
	}
	if dead, err := tombstoned(ctx, db, id); err != nil {
		return Manifest{}, err
	} else if dead {
		return Manifest{}, fmt.Errorf("bundle: computer %s tape is tombstoned", id)
	}
	var snap *SnapshotRoot
	if !opts.delta {
		var err error
		if snap, err = readNamedSnapshotRoot(ctx, db, id, opts.Root); err != nil {
			return Manifest{}, err
		}
		if snap == nil && opts.Root != "" {
			if unnamed, err := readSnapshotRoot(ctx, db, id, opts.Root); err != nil {
				return Manifest{}, err
			} else if unnamed != nil {
				return Manifest{}, fmt.Errorf("bundle: snapshot root %s is not named by a snapshot_recorded event of the tape; a verifier could not authenticate it", opts.Root)
			}
		}
	}
	if snap == nil && !opts.delta && (opts.Root != "" || opts.FromSeq < 0) {
		return Manifest{}, fmt.Errorf("bundle: computer %s has no snapshot root (pass --from-seq 0 for the whole tape)", id)
	}
	// The head is read before the receipts: every receipt up to it is
	// committed with it, and appends after it are outside this bundle.
	head, err := readHead(ctx, db, id, false)
	if err != nil {
		return Manifest{}, err
	}
	if head == nil {
		return Manifest{}, fmt.Errorf("bundle: computer %s has no tape head", id)
	}
	start := opts.FromSeq
	if start < 0 {
		start = snap.HeadSequence
	}
	headSeq := int64(head.Sequence)
	if start > headSeq {
		return Manifest{}, fmt.Errorf("bundle: range start %d is past the head %d", start, headSeq)
	}
	if snap == nil && !opts.delta && start > 0 {
		return Manifest{}, fmt.Errorf("bundle: a bundle without a snapshot root must start at genesis or be a delta (range start %d); verify would refuse it", start)
	}
	if snap != nil && start > snap.HeadSequence {
		return Manifest{}, fmt.Errorf("bundle: range start %d is after the snapshot at %d: the events between would be missing; verify would refuse it", start, snap.HeadSequence)
	}
	if opts.MaxEvents > 0 && headSeq-start > opts.MaxEvents {
		headSeq = start + opts.MaxEvents
		// A bootstrap page reaches at least the snapshot_recorded event
		// that names its root: without it the root does not verify.
		if snap != nil {
			named, err := snapshotNamedSeq(ctx, db, id, snap)
			if err != nil {
				return Manifest{}, err
			}
			if named > headSeq {
				headSeq = named
			}
		}
	}
	m := Manifest{
		FormatVersion: FormatVersion, ComputerID: id, OwnerID: opts.OwnerID, SnapshotRoot: snap, Delta: opts.delta,
		Tape:     Tape{StartSeq: start, HeadSeq: headSeq, HeadDigest: head.CanonicalEventHead, Head: *head},
		Producer: opts.Producer,
	}
	if m.Genesis, err = receiptDigestAt(ctx, db, id, 1); err != nil {
		return Manifest{}, err
	}
	switch {
	case start == 0:
		m.Tape.StartHead = computerevent.ZeroHead
	default:
		// A store that was itself imported holds no receipt at its range
		// start; the first event's previous head then stands for it.
		if m.Tape.StartHead, err = receiptDigestAt(ctx, db, id, start); err != nil {
			return Manifest{}, err
		}
	}
	if opts.delta && m.Tape.StartHead != opts.sinceHead {
		return Manifest{}, fmt.Errorf("%w: the source's event at %d is %q, the previous bundle's head is %s (a fork or another history)", ErrHistoryMismatch, start, m.Tape.StartHead, opts.sinceHead)
	}
	if err := os.MkdirAll(opts.Out, 0o750); err != nil {
		return Manifest{}, err
	}
	objs, err := openObjects(opts.Out, FormatVersion, true)
	if err != nil {
		return Manifest{}, fmt.Errorf("bundle: open tape objects: %w", err)
	}
	defer func() {
		if objs != nil {
			_ = objs.close()
		}
	}()
	reader := opts.Reader
	if reader == nil {
		reader = tapestore.NewReader(artifactsRoot)
	}
	x := exporter{reader: reader, objs: objs, id: id, out: opts.Out, seenPayload: map[string]bool{}, seenPin: map[string]bool{}}
	prev := m.Tape.StartHead
	var lastRow ReceiptRow
	var lastEvent computerevent.Event
	err = writeAtomicFrom(filepath.Join(opts.Out, ReceiptsName), 0o640, func(w io.Writer) error {
		bw := bufio.NewWriter(w)
		enc := json.NewEncoder(bw)
		after := start
		for after < headSeq {
			if err := ctx.Err(); err != nil {
				return err
			}
			rows, err := readReceipts(ctx, db, id, after, headSeq, receiptPage)
			if err != nil {
				return err
			}
			if len(rows) == 0 {
				return fmt.Errorf("bundle: receipts end at %d before the head %d", after, headSeq)
			}
			for _, row := range rows {
				if row.Sequence != after+1 {
					return fmt.Errorf("bundle: receipt sequence gap after %d (next %d)", after, row.Sequence)
				}
				event, err := x.event(row)
				if err != nil {
					return err
				}
				if prev == "" {
					prev = event.PreviousHead
					m.Tape.StartHead = prev
				}
				if event.PreviousHead != prev {
					return fmt.Errorf("bundle: event %d does not chain to %s", row.Sequence, prev)
				}
				if err := x.artifacts(row, event); err != nil {
					return err
				}
				if err := enc.Encode(row); err != nil {
					return err
				}
				m.Counts.Receipts++
				prev = row.EventDigest
				after = row.Sequence
				lastRow, lastEvent = row, event
			}
		}
		return bw.Flush()
	})
	if err != nil {
		return Manifest{}, err
	}
	if m.Tape.StartHead == "" { // empty range from an imported start
		m.Tape.StartHead = head.CanonicalEventHead
	}
	if headSeq < int64(head.Sequence) {
		projected, err := projectHead(*head, lastRow, lastEvent)
		if err != nil {
			return Manifest{}, err
		}
		m.Tape.HeadSeq, m.Tape.HeadDigest, m.Tape.Head = headSeq, projected.CanonicalEventHead, projected
	}
	if prev != "" && prev != m.Tape.HeadDigest {
		return Manifest{}, fmt.Errorf("bundle: the range ends at %s, not the head %s", prev, m.Tape.HeadDigest)
	}
	m.Counts.Events, m.Bytes.Events = x.counts.Events, x.bytes.Events
	m.Counts.Payloads, m.Bytes.Payloads = x.counts.Payloads, x.bytes.Payloads
	m.Counts.PinReceipts, m.Bytes.PinReceipts = x.counts.PinReceipts, x.bytes.PinReceipts
	if snap != nil {
		seen := map[string]bool{}
		for _, digest := range snap.Chunks {
			if seen[digest] {
				continue
			}
			seen[digest] = true
			if !validDigest(digest) {
				return Manifest{}, fmt.Errorf("bundle: snapshot root names an invalid chunk digest")
			}
			var n int64
			var err error
			if opts.ChunksByReference {
				n, err = hostChunkSize(artifactsRoot, id, digest)
			} else {
				n, err = exportChunk(artifactsRoot, id, opts.Out, digest)
			}
			if err != nil {
				return Manifest{}, err
			}
			m.Counts.Chunks++
			m.Bytes.Chunks += n
		}
	}
	// The objects are durable before the manifest names them.
	cerr := objs.close()
	objs = nil
	if cerr != nil {
		return Manifest{}, fmt.Errorf("bundle: close tape objects: %w", cerr)
	}
	m.CreatedAt = now().UTC()
	raw, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return Manifest{}, err
	}
	if err := writeAtomic(filepath.Join(opts.Out, ManifestName), append(raw, '\n'), 0o640); err != nil {
		return Manifest{}, err
	}
	return m, nil
}

type exporter struct {
	reader      *tapestore.Reader
	objs        objects
	id, out     string
	seenPayload map[string]bool
	seenPin     map[string]bool
	counts      Totals
	bytes       Totals
}

// event returns the event the row names, from the out dir when a verified
// copy is there, otherwise from the host tape, and writes it.
func (x *exporter) event(row ReceiptRow) (computerevent.Event, error) {
	if !validDigest(row.EventDigest) {
		return computerevent.Event{}, fmt.Errorf("bundle: receipt %d has an invalid event digest", row.Sequence)
	}
	raw, err := x.objs.get(EventsDir, row.EventDigest)
	fresh := err != nil
	if fresh {
		raw, _, err = x.reader.Read(x.id, tapestore.NSEvent, row.EventDigest)
		if err != nil {
			return computerevent.Event{}, fmt.Errorf("bundle: read event %d: %w", row.Sequence, err)
		}
	}
	event, err := decodeEvent(raw, row.EventDigest)
	if err != nil {
		return computerevent.Event{}, err
	}
	if event.ComputerID != x.id || int64(event.Sequence) != row.Sequence || string(event.EventKind) != row.EventKind || event.IdempotencyKey != row.IdempotencyKey || event.RequestCommitment != row.RequestCommitment {
		return computerevent.Event{}, fmt.Errorf("bundle: event %d does not match its append receipt", row.Sequence)
	}
	if fresh {
		if err := x.objs.put(EventsDir, row.EventDigest, raw); err != nil {
			return computerevent.Event{}, err
		}
	}
	x.counts.Events++
	x.bytes.Events += int64(len(raw))
	return event, nil
}

func (x *exporter) artifacts(row ReceiptRow, event computerevent.Event) error {
	payloads, err := eventPayloadDigests(event)
	if err != nil {
		return err
	}
	for _, digest := range payloads {
		if x.seenPayload[digest] {
			continue
		}
		x.seenPayload[digest] = true
		n, err := x.copyTape(PayloadsDir, digest, tapestore.NSPayload, tapestore.NSEvent)
		if err != nil {
			return fmt.Errorf("bundle: payload %s of event %d: %w", digest, row.Sequence, err)
		}
		x.counts.Payloads++
		x.bytes.Payloads += n
	}
	_, pins, err := headReceipt(row)
	if err != nil {
		return err
	}
	for _, digest := range pins {
		if x.seenPin[digest] {
			continue
		}
		x.seenPin[digest] = true
		n, err := x.copyTape(PinsDir, digest, tapestore.NSReceipt)
		if err != nil {
			return fmt.Errorf("bundle: pin receipt %s of event %d: %w", digest, row.Sequence, err)
		}
		x.counts.PinReceipts++
		x.bytes.PinReceipts += n
	}
	return nil
}

// copyTape writes the tape object (the first namespace that holds it, as
// the platform's FetchPayload probes) unless the out dir already has it.
func (x *exporter) copyTape(dir, digest string, namespaces ...tapestore.NS) (int64, error) {
	if n, ok := x.objs.size(dir, digest); ok {
		return n, nil
	}
	var firstErr error
	for _, ns := range namespaces {
		raw, _, err := x.reader.Read(x.id, ns, digest)
		if err != nil {
			if firstErr == nil || !errors.Is(err, tapestore.ErrNotFound) {
				firstErr = err
			}
			continue
		}
		if computerevent.DigestBytes(raw) != digest {
			return 0, fmt.Errorf("bundle: tape object %s does not hash to its name", digest)
		}
		return int64(len(raw)), x.objs.put(dir, digest, raw)
	}
	return 0, firstErr
}

func exportChunk(root, computerID, out, digest string) (int64, error) {
	dst := filepath.Join(out, ChunksDir, digest)
	if info, err := os.Stat(dst); err == nil && info.Mode().IsRegular() && info.Size() > 0 {
		return info.Size(), nil
	}
	n, err := copyVerified(hostChunkPath(root, computerID, digest), dst, digest, 0o640)
	if err != nil {
		return 0, fmt.Errorf("bundle: snapshot chunk %s: %w", digest, err)
	}
	return n, nil
}

// ExportDelta writes a delta bundle of opts.ComputerID to opts.Out: the
// events after the head of the bundle in sinceDir, with no snapshot root or
// chunks. The source must hold the previous bundle's head at its sequence;
// opts.FromSeq and opts.Root are ignored.
func ExportDelta(ctx context.Context, db *sql.DB, artifactsRoot, sinceDir string, opts ExportOptions) (Manifest, error) {
	prev, err := ReadManifest(sinceDir)
	if err != nil {
		return Manifest{}, fmt.Errorf("bundle: previous bundle: %w", err)
	}
	if prev.ComputerID != opts.ComputerID {
		return Manifest{}, fmt.Errorf("bundle: the previous bundle is of %s, not %s", prev.ComputerID, opts.ComputerID)
	}
	opts.FromSeq, opts.Root = prev.Tape.HeadSeq, ""
	opts.delta, opts.sinceHead = true, prev.Tape.HeadDigest
	return Export(ctx, db, artifactsRoot, opts)
}
