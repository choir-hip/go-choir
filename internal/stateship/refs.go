package stateship

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/yusefmosiah/go-choir/internal/tapestore"
)

// RefResult is what the reference check found. The rows live in the two
// databases of the rehearsal's PostgreSQL; the files are under the artifacts
// directory of the writable snapshot.
//
// What the rows name, found by reading the code (internal/platform,
// internal/store, internal/tapestore), and what is checked:
//
//   - Objects: graph.og_objects rows with a body_ref name a file
//     (sha256/og/<digest>.bin under the artifacts root) and its size
//     (body_size). Checked: every named file is present, a regular file, of
//     exactly that size. Counted, not failed: files under sha256/og that no
//     row names (the artifact collector removes unnamed bodies only after a
//     grace period, so a fresh unnamed body can be in a real snapshot).
//   - Capture bodies: the metadata of graph.og_objects rows of kind
//     choir.web_capture holds sha256:<64 hex> strings that name files at
//     capture-bodies/<2 hex>/<digest>. No row records a size for them.
//     Checked: presence as a regular file. Size cannot be checked and the
//     bytes are not hashed here (that would read the whole store).
//   - Tape: control.computer_event_index rows name events by digest and
//     computer; they never name a segment file. Segments live in
//     tape-seg/<computer id>/ and a record is found by digest through the
//     segment indexes, or in the legacy one-file-per-digest layout. Checked:
//     for every computer the rows name, the newest row's event digest reads
//     back through the same tapestore reader the platform uses (which
//     hashes it); every tape-seg/<id> directory is a computer some row
//     names (an unnamed directory fails); and a deterministic sample of
//     TapeSample computers, chosen by the snapshot's identifier, is read in
//     full by Reader.Scan, which verifies every record, every sealed size
//     and every index against its segment. Not checked: that every older
//     event row, payload and receipt digest is present (the rows name
//     thousands per computer and a segment is not named by any); the
//     computers outside the sample are not scanned whole.
type RefResult struct {
	OGNamed            int      `json:"og_named"`
	OGMissing          int      `json:"og_missing"`
	OGSizeMismatch     int      `json:"og_size_mismatch"`
	OGUnnamed          int      `json:"og_unnamed"`
	CaptureNamed       int      `json:"capture_named"`
	CaptureMissing     int      `json:"capture_missing"`
	TapeComputersNamed int      `json:"tape_computers_named"`
	TapeEventMissing   int      `json:"tape_event_missing"`
	TapeUnnamedDirs    int      `json:"tape_unnamed_dirs"`
	TapeScanned        int      `json:"tape_scanned"`
	TapeScanErrors     int      `json:"tape_scan_errors"`
	Samples            []string `json:"samples,omitempty"`
}

// Pass: zero missing is the pass.
func (r *RefResult) Pass() bool {
	return r.OGMissing == 0 && r.OGSizeMismatch == 0 && r.CaptureMissing == 0 &&
		r.TapeEventMissing == 0 && r.TapeUnnamedDirs == 0 && r.TapeScanErrors == 0
}

func (r *RefResult) sample(format string, a ...any) {
	if len(r.Samples) < 20 {
		r.Samples = append(r.Samples, fmt.Sprintf(format, a...))
	}
}

// FieldSep separates the columns of a row Query returns (the ASCII unit
// separator: a name or a path cannot break the parse).
const FieldSep = "\x1f"

const (
	queryOG      = `SELECT body_ref, COALESCE(body_size, 0) FROM og_objects WHERE body_ref <> ''`
	queryCapture = `SELECT DISTINCT m[1] FROM og_objects, regexp_matches(metadata, '"sha256:([0-9a-f]{64})"', 'g') AS m WHERE object_kind = 'choir.web_capture'`
	queryTape    = `SELECT DISTINCT ON (computer_id) computer_id, event_artifact_digest FROM computer_event_index WHERE event_artifact_digest <> '' ORDER BY computer_id, sequence DESC`
)

// ReferenceCheck runs the check above against a started instance.
func ReferenceCheck(ctx context.Context, inst PGInstance, artifacts, seed string, tapeSample int) (*RefResult, error) {
	res := &RefResult{}
	// a check of a copy whose file store is absent is not a check
	if fi, err := os.Stat(artifacts); err != nil || !fi.IsDir() {
		return nil, fmt.Errorf("the artifacts directory %s is absent from the copy", artifacts)
	}
	// objects
	rows, err := inst.Query(ctx, "graph", queryOG)
	if err != nil {
		return nil, fmt.Errorf("query objects: %w", err)
	}
	namedBase := map[string]bool{}
	for _, line := range rows {
		ref, sz, ok := strings.Cut(line, FieldSep)
		if !ok {
			return nil, fmt.Errorf("object row %q has no size", line)
		}
		want, err := strconv.ParseInt(sz, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("object row %q: size: %w", ref, err)
		}
		res.OGNamed++
		namedBase[filepath.Base(ref)] = true
		p, ok := under(artifacts, ref)
		if !ok {
			res.OGMissing++
			res.sample("object %q names a path outside the store", ref)
			continue
		}
		fi, err := os.Lstat(p)
		switch {
		case err != nil || !fi.Mode().IsRegular():
			res.OGMissing++
			res.sample("object missing: %s", ref)
		case fi.Size() != want:
			res.OGSizeMismatch++
			res.sample("object %s is %d bytes, the row says %d", ref, fi.Size(), want)
		}
	}
	ents, err := os.ReadDir(filepath.Join(artifacts, "sha256", "og"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("read sha256/og: %w", err)
	}
	for _, e := range ents {
		if !namedBase[e.Name()] {
			res.OGUnnamed++
		}
	}
	// capture bodies
	rows, err = inst.Query(ctx, "graph", queryCapture)
	if err != nil {
		return nil, fmt.Errorf("query captures: %w", err)
	}
	seen := map[string]bool{}
	for _, d := range rows {
		if !tapestore.ValidDigest(d) || seen[d] {
			continue
		}
		seen[d] = true
		res.CaptureNamed++
		fi, err := os.Lstat(filepath.Join(artifacts, "capture-bodies", d[:2], d))
		if err != nil || !fi.Mode().IsRegular() {
			res.CaptureMissing++
			res.sample("capture body missing: %s", d)
		}
	}
	// tape
	rows, err = inst.Query(ctx, "control", queryTape)
	if err != nil {
		return nil, fmt.Errorf("query tape: %w", err)
	}
	reader := tapestore.NewReader(artifacts)
	named := map[string]bool{}
	for _, line := range rows {
		c, dgs, ok := strings.Cut(line, FieldSep)
		if !ok {
			return nil, fmt.Errorf("tape row %q", line)
		}
		comp, dg := c, strings.TrimPrefix(dgs, "sha256:")
		named[comp] = true
		res.TapeComputersNamed++
		if _, _, err := reader.Read(comp, tapestore.NSEvent, dg); err != nil {
			res.TapeEventMissing++
			res.sample("computer %s: newest event %s unreadable: %v", comp, dg, err)
		}
	}
	var dirs []string
	segs, err := os.ReadDir(filepath.Join(artifacts, tapestore.SegDirName))
	if err != nil && !(errors.Is(err, os.ErrNotExist) && res.TapeComputersNamed == 0) {
		return nil, fmt.Errorf("read %s: %w", tapestore.SegDirName, err)
	}
	for _, e := range segs {
		if !named[e.Name()] {
			res.TapeUnnamedDirs++
			res.sample("tape directory no row names: %s", e.Name())
			continue
		}
		dirs = append(dirs, e.Name())
	}
	for _, comp := range pickSample(dirs, seed, tapeSample) {
		if err := reader.Scan(comp, func(tapestore.Record) error { return nil }); err != nil {
			res.TapeScanErrors++
			res.sample("computer %s: full scan: %v", comp, err)
			continue
		}
		res.TapeScanned++
	}
	// a check that found nothing to check proves nothing
	if res.OGNamed == 0 && res.CaptureNamed == 0 && res.TapeComputersNamed == 0 {
		return nil, errors.New("the reference check found no object, no capture body and no computer named by any row: it checked nothing")
	}
	return res, nil
}

// under joins ref below root, refusing anything that leaves it.
func under(root, ref string) (string, bool) {
	cleaned := filepath.Clean(strings.TrimLeft(ref, string(filepath.Separator)))
	p := filepath.Join(root, cleaned)
	rel, err := filepath.Rel(root, p)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", false
	}
	return p, true
}

// pickSample chooses up to n of names, deterministically from seed: each
// name is ranked by sha256(seed + name).
func pickSample(names []string, seed string, n int) []string {
	type kv struct {
		k uint64
		n string
	}
	var all []kv
	for _, nm := range names {
		h := sha256.Sum256([]byte(seed + "\x00" + nm))
		all = append(all, kv{binary.BigEndian.Uint64(h[:8]), nm})
	}
	sort.Slice(all, func(i, j int) bool { return all[i].k < all[j].k })
	var out []string
	for i := 0; i < len(all) && i < n; i++ {
		out = append(out, all[i].n)
	}
	return out
}
