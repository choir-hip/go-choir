// Command choir-store-measure runs the offline read-only diagnostic of
// internal/storeoffline against either:
//   - an isolated sealed SQLite copy (--db), or
//   - an isolated, pinned read-only directory of sealed v2 snapshot chunks
//     (--sealed-dir, with bounded LRU plaintext cache and zero plaintext
//     database assembly on disk),
//
// or verifies an existing report (--verify) and emits either claim attribution
// or a shrink/reclaimability diagnostic (--shrink-summary).
// It refuses sidecars, incomplete readings, mismatched heads and changed input;
// it writes nothing on failure.
package main

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/storeoffline"
)

const defaultTimeout = 8 * time.Hour

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("choir-store-measure", flag.ContinueOnError)
	fs.SetOutput(stderr)
	db := fs.String("db", "", "path to an isolated sealed SQLite copy (mutually exclusive with --sealed-dir and --verify)")
	sealedDir := fs.String("sealed-dir", "", "path to an isolated read-only directory of sealed v2 snapshot chunks + record (no plaintext DB assembly)")
	verify := fs.String("verify", "", "verify an existing offline measurement JSON report and print claim attribution (or --shrink-summary)")
	shrinkSummary := fs.Bool("shrink-summary", false, "with --verify, print physical vs reusable-page vs logical shrink diagnostic JSON")
	snapshotID := fs.String("snapshot-id", "", "identity/root of the sealed snapshot (required for --db; optional expectation for --verify)")
	computer := fs.String("computer", "", "computer id for --sealed-dir")
	recordEventID := fs.String("record-event-id", "", "snapshot_recorded event id for --sealed-dir")
	recordSHA := fs.String("record-sha256", "", "expected lowercase SHA-256 of the sealed record file for --sealed-dir")
	keyFile := fs.String("key-file", "", "path to an owner-only (0400/0600) 32-byte raw or 64-hex key file for --sealed-dir")
	cacheChunks := fs.Int("cache-chunks", storeoffline.DefaultSealedCacheChunks, "bounded LRU plaintext chunk cache size for --sealed-dir")
	sqliteCacheKiB := fs.Int("sqlite-cache-kib", storeoffline.DefaultSealedSQLiteCacheKiB, "bounded SQLite page cache in KiB for --sealed-dir")
	ioStatsOut := fs.String("io-stats-out", "", "optional atomic JSON output path for sealed-chunk I/O stats")
	expectedHeadSeq := fs.Uint64("expected-head-sequence", 0, "expected projection head sequence (0 skips the check)")
	expectedHead := fs.String("expected-head", "", "expected canonical event head (empty skips the check)")
	expectedComputer := fs.String("expected-computer", "", "expected computer id (empty skips the check)")
	expectedSHA := fs.String("expected-sha256", "", "expected SHA-256 of the sealed input file (empty skips the check)")
	timeout := fs.Duration("timeout", defaultTimeout, "maximum wall time for the complete reading")
	out := fs.String("out", "", "write the JSON report atomically to this file (default stdout)")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() != 0 {
		fmt.Fprintln(stderr, "choir-store-measure: unexpected arguments")
		return 2
	}

	modes := 0
	if strings.TrimSpace(*db) != "" {
		modes++
	}
	if strings.TrimSpace(*sealedDir) != "" {
		modes++
	}
	if strings.TrimSpace(*verify) != "" {
		modes++
	}
	if modes != 1 {
		fmt.Fprintln(stderr, "choir-store-measure: specify exactly one of --db, --sealed-dir, or --verify")
		return 2
	}
	if *shrinkSummary && strings.TrimSpace(*verify) == "" {
		fmt.Fprintln(stderr, "choir-store-measure: --shrink-summary requires --verify")
		return 2
	}
	if strings.TrimSpace(*verify) != "" {
		return runVerify(*verify, *shrinkSummary, storeoffline.Options{
			SnapshotID:            *snapshotID,
			ExpectedHeadSequence:  *expectedHeadSeq,
			ExpectedHead:          *expectedHead,
			ExpectedComputerID:    *expectedComputer,
			ExpectedContentSHA256: *expectedSHA,
		}, *out, stdout, stderr)
	}
	if *timeout <= 0 {
		fmt.Fprintln(stderr, "choir-store-measure: --timeout must be positive")
		return 2
	}
	if strings.TrimSpace(*sealedDir) != "" {
		return runSealedDir(sealedDirArgs{
			dir:             *sealedDir,
			computer:        *computer,
			recordEventID:   *recordEventID,
			recordSHA:       *recordSHA,
			keyFile:         *keyFile,
			cacheChunks:     *cacheChunks,
			sqliteCacheKiB:  *sqliteCacheKiB,
			expectedHeadSeq: *expectedHeadSeq,
			expectedHead:    *expectedHead,
			timeout:         *timeout,
			out:             *out,
			ioStatsOut:      *ioStatsOut,
		}, stdout, stderr)
	}
	if strings.TrimSpace(*snapshotID) == "" {
		fmt.Fprintln(stderr, "choir-store-measure: --db and --snapshot-id are required")
		return 2
	}
	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()
	rep, err := storeoffline.Run(ctx, storeoffline.Options{
		Path:                  *db,
		SnapshotID:            *snapshotID,
		ExpectedHeadSequence:  *expectedHeadSeq,
		ExpectedHead:          *expectedHead,
		ExpectedComputerID:    *expectedComputer,
		ExpectedContentSHA256: *expectedSHA,
	})
	if err != nil {
		fmt.Fprintf(stderr, "choir-store-measure: %v\n", err)
		return 1
	}
	data, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		fmt.Fprintf(stderr, "choir-store-measure: encode report: %v\n", err)
		return 1
	}
	data = append(data, '\n')
	// Refuse to emit a report that cannot be validated by a reader.
	decoded, err := storeoffline.DecodeAndValidateReport(data)
	if err != nil {
		fmt.Fprintf(stderr, "choir-store-measure: encoded report failed validation: %v\n", err)
		return 1
	}
	if decoded.ReportSHA256 != rep.ReportSHA256 {
		fmt.Fprintln(stderr, "choir-store-measure: encoded report digest changed")
		return 1
	}
	return writeOutput(*out, data, stdout, stderr, "report")
}

type sealedDirArgs struct {
	dir             string
	computer        string
	recordEventID   string
	recordSHA       string
	keyFile         string
	cacheChunks     int
	sqliteCacheKiB  int
	expectedHeadSeq uint64
	expectedHead    string
	timeout         time.Duration
	out             string
	ioStatsOut      string
}

func runSealedDir(a sealedDirArgs, stdout, stderr io.Writer) int {
	if strings.TrimSpace(a.computer) == "" || strings.TrimSpace(a.recordEventID) == "" || strings.TrimSpace(a.recordSHA) == "" || strings.TrimSpace(a.keyFile) == "" {
		fmt.Fprintln(stderr, "choir-store-measure: --sealed-dir requires --computer, --record-event-id, --record-sha256, and --key-file")
		return 2
	}
	key, err := readOwnerOnlyKeyFile(a.keyFile)
	if err != nil {
		fmt.Fprintf(stderr, "choir-store-measure: read key file: %v\n", err)
		return 1
	}
	defer clear(key)

	ctx, cancel := context.WithTimeout(context.Background(), a.timeout)
	defer cancel()
	res, err := storeoffline.RunSealedChunks(ctx, storeoffline.SealedChunkOptions{
		SealedDir:            a.dir,
		ComputerID:           a.computer,
		RecordEventID:        a.recordEventID,
		ExpectedRecordSHA256: a.recordSHA,
		Key:                  key,
		ExpectedHeadSequence: a.expectedHeadSeq,
		ExpectedHead:         a.expectedHead,
		CacheChunks:          a.cacheChunks,
		SQLiteCacheKiB:       a.sqliteCacheKiB,
	})
	if err != nil {
		fmt.Fprintf(stderr, "choir-store-measure: %v\n", err)
		return 1
	}
	data, err := json.MarshalIndent(res.Report, "", "  ")
	if err != nil {
		fmt.Fprintf(stderr, "choir-store-measure: encode sealed report: %v\n", err)
		return 1
	}
	data = append(data, '\n')
	decoded, err := storeoffline.DecodeAndValidateSealedChunkReport(data)
	if err != nil {
		fmt.Fprintf(stderr, "choir-store-measure: encoded sealed report failed validation: %v\n", err)
		return 1
	}
	if decoded.ReportSHA256 != res.Report.ReportSHA256 {
		fmt.Fprintln(stderr, "choir-store-measure: encoded sealed report digest changed")
		return 1
	}
	if strings.TrimSpace(a.ioStatsOut) != "" {
		ioData, err := json.MarshalIndent(res.IO, "", "  ")
		if err != nil {
			fmt.Fprintf(stderr, "choir-store-measure: encode io stats: %v\n", err)
			return 1
		}
		ioData = append(ioData, '\n')
		if err := writeAtomic(a.ioStatsOut, ioData); err != nil {
			fmt.Fprintf(stderr, "choir-store-measure: write io stats: %v\n", err)
			return 1
		}
	}
	return writeOutput(a.out, data, stdout, stderr, "report")
}

// readOwnerOnlyKeyFile loads one 32-byte raw or 64-hex key from a regular,
// non-symlink file whose permissions grant no group or world access.
func readOwnerOnlyKeyFile(path string) ([]byte, error) {
	p := strings.TrimSpace(path)
	if p == "" {
		return nil, errors.New("key file path is empty")
	}
	fi, err := os.Lstat(p)
	if err != nil {
		return nil, err
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
		return nil, errors.New("key file must be a regular file, not a symlink")
	}
	if fi.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("key file permissions %04o must not grant group or world access", fi.Mode().Perm())
	}
	if fi.Size() <= 0 || fi.Size() > 128 {
		return nil, fmt.Errorf("key file size %d is invalid", fi.Size())
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return nil, err
	}
	defer clear(raw)
	if len(raw) == 32 {
		return append([]byte(nil), raw...), nil
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 64 {
		decoded, err := hex.DecodeString(string(trimmed))
		if err == nil && len(decoded) == 32 {
			return decoded, nil
		}
	}
	return nil, errors.New("key file must contain 32 raw bytes or 64 hex characters")
}

func runVerify(reportPath string, shrink bool, opts storeoffline.Options, out string, stdout, stderr io.Writer) int {
	raw, err := os.ReadFile(strings.TrimSpace(reportPath))
	if err != nil {
		fmt.Fprintf(stderr, "choir-store-measure: read report: %v\n", err)
		return 1
	}
	rep, err := storeoffline.DecodeAndValidateAnyReport(raw)
	if err != nil {
		fmt.Fprintf(stderr, "choir-store-measure: verify report: %v\n", err)
		return 1
	}
	if err := storeoffline.CheckExpectedReport(rep, opts); err != nil {
		fmt.Fprintf(stderr, "choir-store-measure: verify expectations: %v\n", err)
		return 1
	}
	if shrink {
		summary, err := storeoffline.SummarizeShrink(rep)
		if err != nil {
			fmt.Fprintf(stderr, "choir-store-measure: summarize shrink: %v\n", err)
			return 1
		}
		data, err := json.MarshalIndent(summary, "", "  ")
		if err != nil {
			fmt.Fprintf(stderr, "choir-store-measure: encode shrink summary: %v\n", err)
			return 1
		}
		data = append(data, '\n')
		return writeOutput(out, data, stdout, stderr, "shrink summary")
	}
	attr, err := storeoffline.EvaluateClaimAttribution(rep)
	if err != nil {
		fmt.Fprintf(stderr, "choir-store-measure: evaluate attribution: %v\n", err)
		return 1
	}
	data, err := json.MarshalIndent(attr, "", "  ")
	if err != nil {
		fmt.Fprintf(stderr, "choir-store-measure: encode attribution: %v\n", err)
		return 1
	}
	data = append(data, '\n')
	return writeOutput(out, data, stdout, stderr, "attribution")
}

func writeOutput(out string, data []byte, stdout, stderr io.Writer, label string) int {
	if strings.TrimSpace(out) == "" {
		if _, err := stdout.Write(data); err != nil {
			fmt.Fprintf(stderr, "choir-store-measure: write stdout: %v\n", err)
			return 1
		}
		return 0
	}
	if err := writeAtomic(out, data); err != nil {
		fmt.Fprintf(stderr, "choir-store-measure: write %s: %v\n", label, err)
		return 1
	}
	return 0
}

func writeAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".choir-store-measure-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	if werr != nil || cerr != nil || os.Chmod(name, 0o640) != nil || os.Rename(name, path) != nil {
		_ = os.Remove(name)
		if werr != nil {
			return werr
		}
		if cerr != nil {
			return cerr
		}
		return errors.New("atomic replace failed")
	}
	return nil
}
