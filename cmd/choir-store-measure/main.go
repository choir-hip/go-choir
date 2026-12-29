// Command choir-store-measure runs the offline read-only diagnostic of
// internal/storeoffline against an isolated sealed SQLite copy and writes one
// JSON report. It refuses sidecars, incomplete readings, mismatched heads and
// changed input; it writes nothing on failure.
package main

import (
	"context"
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
	db := fs.String("db", "", "path to an isolated sealed SQLite copy (required unless --verify is set)")
	verify := fs.String("verify", "", "verify an existing offline measurement JSON report and print claim attribution")
	snapshotID := fs.String("snapshot-id", "", "identity/root of the sealed snapshot (required for --db; optional expectation for --verify)")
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
	if strings.TrimSpace(*verify) != "" {
		if strings.TrimSpace(*db) != "" {
			fmt.Fprintln(stderr, "choir-store-measure: --db and --verify are mutually exclusive")
			return 2
		}
		return runVerify(*verify, storeoffline.Options{
			SnapshotID:            *snapshotID,
			ExpectedHeadSequence:  *expectedHeadSeq,
			ExpectedHead:          *expectedHead,
			ExpectedComputerID:    *expectedComputer,
			ExpectedContentSHA256: *expectedSHA,
		}, *out, stdout, stderr)
	}
	if strings.TrimSpace(*db) == "" || strings.TrimSpace(*snapshotID) == "" {
		fmt.Fprintln(stderr, "choir-store-measure: --db and --snapshot-id are required")
		return 2
	}
	if *timeout <= 0 {
		fmt.Fprintln(stderr, "choir-store-measure: --timeout must be positive")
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
	if strings.TrimSpace(*out) == "" {
		if _, err := stdout.Write(data); err != nil {
			fmt.Fprintf(stderr, "choir-store-measure: write stdout: %v\n", err)
			return 1
		}
		return 0
	}
	if err := writeAtomic(*out, data); err != nil {
		fmt.Fprintf(stderr, "choir-store-measure: write report: %v\n", err)
		return 1
	}
	return 0
}

func runVerify(reportPath string, opts storeoffline.Options, out string, stdout, stderr io.Writer) int {
	raw, err := os.ReadFile(strings.TrimSpace(reportPath))
	if err != nil {
		fmt.Fprintf(stderr, "choir-store-measure: read report: %v\n", err)
		return 1
	}
	rep, err := storeoffline.DecodeAndValidateReport(raw)
	if err != nil {
		fmt.Fprintf(stderr, "choir-store-measure: verify report: %v\n", err)
		return 1
	}
	if err := storeoffline.CheckExpectedReport(rep, opts); err != nil {
		fmt.Fprintf(stderr, "choir-store-measure: verify expectations: %v\n", err)
		return 1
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
	if strings.TrimSpace(out) == "" {
		if _, err := stdout.Write(data); err != nil {
			fmt.Fprintf(stderr, "choir-store-measure: write stdout: %v\n", err)
			return 1
		}
		return 0
	}
	if err := writeAtomic(out, data); err != nil {
		fmt.Fprintf(stderr, "choir-store-measure: write attribution: %v\n", err)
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
