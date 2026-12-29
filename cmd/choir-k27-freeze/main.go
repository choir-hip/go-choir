// Command choir-k27-freeze is the offline K27 N0 evidence freeze, edition-cut
// projector, model-driven decision auditor, blind-label isolation packer, and
// full usage accounting CLI. It performs no network or provider calls and makes
// no live writes.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/yusefmosiah/go-choir/internal/newsroomfreeze"
)

// renameFile is a package variable so tests can deterministically exercise
// multi-output partial failure rollback.
var renameFile = os.Rename

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "usage: choir-k27-freeze <freeze|certify-holdout|cut|audit-decisions|blind-pack|seal-labels|audit-labels|account-usage|evaluate-acceptance|gaps> [flags]")
		return 2
	}
	sub := args[0]
	rest := args[1:]
	switch sub {
	case "freeze":
		return runFreeze(rest, stdout, stderr)
	case "certify-holdout":
		return runCertify(rest, stdout, stderr)
	case "cut":
		return runCut(rest, stdout, stderr)
	case "audit-decisions":
		return runAuditDecisions(rest, stdout, stderr)
	case "blind-pack":
		return runBlindPack(rest, stdout, stderr)
	case "seal-labels":
		return runSealLabels(rest, stdout, stderr)
	case "audit-labels":
		return runAuditLabels(rest, stdout, stderr)
	case "account-usage":
		return runAccountUsage(rest, stdout, stderr)
	case "evaluate-acceptance":
		return runEvaluateAcceptance(rest, stdout, stderr)
	case "gaps":
		return writeJSONOutput("", newsroomfreeze.KnownProductionSourceGaps(), 0o644, stdout, stderr)
	default:
		fmt.Fprintf(stderr, "unknown subcommand %q\n", sub)
		return 2
	}
}

// loadCanonicalIntakeForVerification returns exact canonical intake bytes.
// For --intake it reads the exact supplied file bytes without re-normalizing so
// non-canonical or tampered bytes fail VerifyManifest directly. For
// --dev-scenario it converts the development fixture (wiring only).
func loadCanonicalIntakeForVerification(intakePath, devScenarioPath string) ([]byte, error) {
	if (intakePath == "") == (devScenarioPath == "") {
		return nil, fmt.Errorf("supply exactly one of --intake or --dev-scenario")
	}
	if devScenarioPath != "" {
		raw, err := os.ReadFile(devScenarioPath)
		if err != nil {
			return nil, err
		}
		stream, err := newsroomfreeze.LoadIntakeFromNewsroomScenario(raw)
		if err != nil {
			return nil, err
		}
		_, canon, err := newsroomfreeze.FreezeIntake(stream)
		return canon, err
	}
	return os.ReadFile(intakePath)
}

func loadIntakeForFreeze(intakePath, devScenarioPath string) (newsroomfreeze.IntakeStream, error) {
	if (intakePath == "") == (devScenarioPath == "") {
		return newsroomfreeze.IntakeStream{}, fmt.Errorf("supply exactly one of --intake or --dev-scenario")
	}
	if devScenarioPath != "" {
		raw, err := os.ReadFile(devScenarioPath)
		if err != nil {
			return newsroomfreeze.IntakeStream{}, err
		}
		return newsroomfreeze.LoadIntakeFromNewsroomScenario(raw)
	}
	raw, err := os.ReadFile(intakePath)
	if err != nil {
		return newsroomfreeze.IntakeStream{}, err
	}
	return newsroomfreeze.ParseIntakeJSON(raw)
}

func stageAtomicFile(outPath string, raw []byte, mode os.FileMode) (string, error) {
	dir := filepath.Dir(outPath)
	base := filepath.Base(outPath)
	f, err := os.CreateTemp(dir, "."+base+".tmp-*")
	if err != nil {
		return "", err
	}
	tmpPath := f.Name()
	cleanup := func() {
		_ = f.Close()
		_ = os.Remove(tmpPath)
	}
	if err := f.Chmod(mode); err != nil {
		cleanup()
		return "", err
	}
	if _, err := f.Write(raw); err != nil {
		cleanup()
		return "", err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return "", err
	}
	return tmpPath, nil
}

// writeExclusiveFile creates a brand-new file at outPath with strict mode,
// refusing any pre-existing file, symlink (including dangling symlinks), or
// directory via Lstat + O_CREATE|O_EXCL.
func writeExclusiveFile(outPath string, raw []byte, mode os.FileMode) error {
	if _, err := os.Lstat(outPath); err == nil {
		return fmt.Errorf("refusing to overwrite existing output path %q", outPath)
	} else if !os.IsNotExist(err) {
		return err
	}
	f, err := os.OpenFile(outPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return fmt.Errorf("create exclusive %q: %w", outPath, err)
	}
	cleanup := func() {
		_ = f.Close()
		_ = os.Remove(outPath)
	}
	if err := f.Chmod(mode); err != nil {
		cleanup()
		return err
	}
	if _, err := f.Write(raw); err != nil {
		cleanup()
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(outPath)
		return err
	}
	return nil
}

func writeFileAtomic(outPath string, raw []byte, mode os.FileMode) error {
	tmpPath, err := stageAtomicFile(outPath, raw, mode)
	if err != nil {
		return err
	}
	if err := renameFile(tmpPath, outPath); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

func marshalIndentedJSON(v any) ([]byte, error) {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(raw, '\n'), nil
}

func writeJSONOutput(outPath string, v any, mode os.FileMode, stdout, stderr io.Writer) int {
	raw, err := marshalIndentedJSON(v)
	if err != nil {
		fmt.Fprintf(stderr, "encode json: %v\n", err)
		return 1
	}
	if outPath == "" {
		_, _ = stdout.Write(raw)
		return 0
	}
	if err := writeFileAtomic(outPath, raw, mode); err != nil {
		fmt.Fprintf(stderr, "write %s: %v\n", outPath, err)
		return 1
	}
	return 0
}

func readManifest(path string) (newsroomfreeze.Manifest, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return newsroomfreeze.Manifest{}, err
	}
	return newsroomfreeze.ParseManifestJSON(raw)
}

func runFreeze(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("freeze", flag.ContinueOnError)
	fs.SetOutput(stderr)
	intakePath := fs.String("intake", "", "canonical K27 N0 intake JSON file")
	devScenario := fs.String("dev-scenario", "", "development fixture scenario JSON (wiring only; never holdout)")
	outPath := fs.String("out", "", "manifest output path (default stdout)")
	canonOut := fs.String("canonical-out", "", "optional exact canonical intake JSON output path (sha256 matches input_sha256)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	stream, err := loadIntakeForFreeze(*intakePath, *devScenario)
	if err != nil {
		fmt.Fprintf(stderr, "freeze: %v\n", err)
		return 1
	}
	manifest, canon, err := newsroomfreeze.FreezeIntake(stream)
	if err != nil {
		fmt.Fprintf(stderr, "freeze: %v\n", err)
		return 1
	}
	if *canonOut != "" {
		if err := writeFileAtomic(*canonOut, canon, 0o644); err != nil {
			fmt.Fprintf(stderr, "freeze: write canonical intake: %v\n", err)
			return 1
		}
	}
	return writeJSONOutput(*outPath, manifest, 0o644, stdout, stderr)
}

func runCertify(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("certify-holdout", flag.ContinueOnError)
	fs.SetOutput(stderr)
	manifestPath := fs.String("manifest", "", "manifest JSON path")
	intakePath := fs.String("intake", "", "exact canonical intake JSON path")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *manifestPath == "" || *intakePath == "" {
		fmt.Fprintln(stderr, "certify-holdout: --manifest and --intake are required")
		return 2
	}
	m, err := readManifest(*manifestPath)
	if err != nil {
		fmt.Fprintf(stderr, "certify-holdout: %v\n", err)
		return 1
	}
	canon, err := os.ReadFile(*intakePath)
	if err != nil {
		fmt.Fprintf(stderr, "certify-holdout: %v\n", err)
		return 1
	}
	if err := newsroomfreeze.CertifyHoldoutManifest(m, canon); err != nil {
		fmt.Fprintf(stderr, "certify-holdout: REFUSED: %v\n", err)
		return 1
	}
	return writeJSONOutput("", map[string]any{
		"certified":              true,
		"manifest_sha256":        m.ManifestSHA256,
		"window_class":           m.WindowClass,
		"days":                   len(m.DayCoverage),
		"total_visible_captures": m.TotalVisibleCaptures,
	}, 0o644, stdout, stderr)
}

func runCut(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("cut", flag.ContinueOnError)
	fs.SetOutput(stderr)
	intakePath := fs.String("intake", "", "exact canonical intake JSON file")
	devScenario := fs.String("dev-scenario", "", "development fixture scenario JSON")
	manifestPath := fs.String("manifest", "", "frozen manifest JSON file")
	editionArg := fs.String("edition", "", "zero-based edition index or edition_id")
	outPath := fs.String("out", "", "desk cut output path (default stdout)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *manifestPath == "" || *editionArg == "" {
		fmt.Fprintln(stderr, "cut: --manifest and --edition are required")
		return 2
	}
	m, err := readManifest(*manifestPath)
	if err != nil {
		fmt.Fprintf(stderr, "cut: %v\n", err)
		return 1
	}
	canon, err := loadCanonicalIntakeForVerification(*intakePath, *devScenario)
	if err != nil {
		fmt.Fprintf(stderr, "cut: %v\n", err)
		return 1
	}
	var cut newsroomfreeze.DeskCut
	matchedID := false
	for _, ed := range m.Editions {
		if ed.EditionID == *editionArg {
			matchedID = true
			break
		}
	}
	if matchedID {
		cut, err = newsroomfreeze.ProjectCutByID(m, canon, *editionArg)
		if err != nil {
			fmt.Fprintf(stderr, "cut: %v\n", err)
			return 1
		}
	} else if idx, convErr := strconv.Atoi(*editionArg); convErr == nil {
		cut, err = newsroomfreeze.ProjectCut(m, canon, idx)
		if err != nil {
			fmt.Fprintf(stderr, "cut: %v\n", err)
			return 1
		}
	} else {
		cut, err = newsroomfreeze.ProjectCutByID(m, canon, *editionArg)
		if err != nil {
			fmt.Fprintf(stderr, "cut: %v\n", err)
			return 1
		}
	}
	return writeJSONOutput(*outPath, cut, 0o644, stdout, stderr)
}

func runAuditDecisions(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("audit-decisions", flag.ContinueOnError)
	fs.SetOutput(stderr)
	intakePath := fs.String("intake", "", "exact canonical intake JSON file")
	devScenario := fs.String("dev-scenario", "", "development fixture scenario JSON")
	manifestPath := fs.String("manifest", "", "frozen manifest JSON file")
	decisionsPath := fs.String("decisions", "", "model decisions JSON file")
	usagePath := fs.String("usage", "", "optional usage ledger JSON file")
	outPath := fs.String("out", "", "audit report output path (default stdout)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *manifestPath == "" || *decisionsPath == "" {
		fmt.Fprintln(stderr, "audit-decisions: --manifest and --decisions are required")
		return 2
	}
	m, err := readManifest(*manifestPath)
	if err != nil {
		fmt.Fprintf(stderr, "audit-decisions: %v\n", err)
		return 1
	}
	canon, err := loadCanonicalIntakeForVerification(*intakePath, *devScenario)
	if err != nil {
		fmt.Fprintf(stderr, "audit-decisions: %v\n", err)
		return 1
	}
	decRaw, err := os.ReadFile(*decisionsPath)
	if err != nil {
		fmt.Fprintf(stderr, "audit-decisions: %v\n", err)
		return 1
	}
	rows, err := newsroomfreeze.ParseDecisionsJSON(decRaw)
	if err != nil {
		fmt.Fprintf(stderr, "audit-decisions: %v\n", err)
		return 1
	}
	var ledger *newsroomfreeze.UsageLedger
	if *usagePath != "" {
		uRaw, err := os.ReadFile(*usagePath)
		if err != nil {
			fmt.Fprintf(stderr, "audit-decisions: %v\n", err)
			return 1
		}
		l, err := newsroomfreeze.ParseUsageLedgerJSON(uRaw)
		if err != nil {
			fmt.Fprintf(stderr, "audit-decisions: %v\n", err)
			return 1
		}
		ledger = &l
	}
	audit, err := newsroomfreeze.AuditDecisions(m, canon, rows, ledger)
	if err != nil {
		fmt.Fprintf(stderr, "audit-decisions: REFUSED: %v\n", err)
		return 1
	}
	return writeJSONOutput(*outPath, audit, 0o644, stdout, stderr)
}

func runBlindPack(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("blind-pack", flag.ContinueOnError)
	fs.SetOutput(stderr)
	manifestPath := fs.String("manifest", "", "frozen manifest JSON file")
	intakePath := fs.String("intake", "", "exact canonical intake JSON file")
	devScenario := fs.String("dev-scenario", "", "development fixture scenario JSON")
	armsPath := fs.String("arms", "", "arm edition outputs JSON array")
	saltHex := fs.String("salt", "", "hex blinding salt (>=32 hex chars; prefer --salt-file to avoid argv exposure)")
	saltFile := fs.String("salt-file", "", "file containing hex blinding salt (>=32 hex chars)")
	packetOut := fs.String("packet-out", "", "blind packet output path (must not exist)")
	keyOut := fs.String("key-out", "", "sealed unblind key output path (must not exist; created exclusively mode 0600)")
	commitmentOut := fs.String("commitment-out", "", "external pre-labeling custody commitment output path (must not exist)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if (*saltHex == "") == (*saltFile == "") {
		fmt.Fprintln(stderr, "blind-pack: supply exactly one of --salt or --salt-file")
		return 2
	}
	if *manifestPath == "" || *armsPath == "" || *packetOut == "" || *keyOut == "" || *commitmentOut == "" {
		fmt.Fprintln(stderr, "blind-pack: --manifest, --arms, --packet-out, --key-out, and --commitment-out are required")
		return 2
	}
	// Refuse any pre-existing output (regular file, symlink, or directory) across
	// all three coupled artifacts so existing files are never overwritten or removed.
	for _, out := range []struct {
		label string
		path  string
	}{
		{"key", *keyOut},
		{"commitment", *commitmentOut},
		{"packet", *packetOut},
	} {
		if _, err := os.Lstat(out.path); err == nil {
			fmt.Fprintf(stderr, "blind-pack: REFUSED: %s output %q already exists (never overwrite existing blind-pack outputs)\n", out.label, out.path)
			return 1
		} else if !os.IsNotExist(err) {
			fmt.Fprintf(stderr, "blind-pack: stat %s: %v\n", out.path, err)
			return 1
		}
	}
	salt := *saltHex
	if *saltFile != "" {
		rawSalt, err := os.ReadFile(*saltFile)
		if err != nil {
			fmt.Fprintf(stderr, "blind-pack: read salt-file: %v\n", err)
			return 1
		}
		salt = strings.TrimSpace(string(rawSalt))
	}
	m, err := readManifest(*manifestPath)
	if err != nil {
		fmt.Fprintf(stderr, "blind-pack: %v\n", err)
		return 1
	}
	canon, err := loadCanonicalIntakeForVerification(*intakePath, *devScenario)
	if err != nil {
		fmt.Fprintf(stderr, "blind-pack: %v\n", err)
		return 1
	}
	rawArms, err := os.ReadFile(*armsPath)
	if err != nil {
		fmt.Fprintf(stderr, "blind-pack: %v\n", err)
		return 1
	}
	arms, err := newsroomfreeze.ParseArmsJSON(rawArms)
	if err != nil {
		fmt.Fprintf(stderr, "blind-pack: %v\n", err)
		return 1
	}
	packet, key, commitment, err := newsroomfreeze.BuildBlindPacket(m, canon, arms, salt)
	if err != nil {
		fmt.Fprintf(stderr, "blind-pack: REFUSED: %v\n", err)
		return 1
	}
	packetRaw, err := marshalIndentedJSON(packet)
	if err != nil {
		fmt.Fprintf(stderr, "blind-pack: encode packet: %v\n", err)
		return 1
	}
	keyRaw, err := marshalIndentedJSON(key)
	if err != nil {
		fmt.Fprintf(stderr, "blind-pack: encode key: %v\n", err)
		return 1
	}
	commitmentRaw, err := marshalIndentedJSON(commitment)
	if err != nil {
		fmt.Fprintf(stderr, "blind-pack: encode commitment: %v\n", err)
		return 1
	}
	// Stage packet and commitment temp files first, then atomically create the
	// exclusive 0600 key file (refusing existing paths and symlinks) and commit
	// commitment and packet with full rollback of all newly created outputs on
	// ANY partial failure so zero orphans remain and retry is never blocked.
	packetTmp, err := stageAtomicFile(*packetOut, packetRaw, 0o644)
	if err != nil {
		fmt.Fprintf(stderr, "blind-pack: write %s: %v\n", *packetOut, err)
		return 1
	}
	commitmentTmp, err := stageAtomicFile(*commitmentOut, commitmentRaw, 0o644)
	if err != nil {
		_ = os.Remove(packetTmp)
		fmt.Fprintf(stderr, "blind-pack: write %s: %v\n", *commitmentOut, err)
		return 1
	}
	if err := writeExclusiveFile(*keyOut, keyRaw, 0o600); err != nil {
		_ = os.Remove(packetTmp)
		_ = os.Remove(commitmentTmp)
		fmt.Fprintf(stderr, "blind-pack: REFUSED: %v\n", err)
		return 1
	}
	if err := renameFile(commitmentTmp, *commitmentOut); err != nil {
		_ = os.Remove(packetTmp)
		_ = os.Remove(commitmentTmp)
		_ = os.Remove(*keyOut)
		fmt.Fprintf(stderr, "blind-pack: write %s: %v\n", *commitmentOut, err)
		return 1
	}
	if err := renameFile(packetTmp, *packetOut); err != nil {
		_ = os.Remove(packetTmp)
		_ = os.Remove(*keyOut)
		_ = os.Remove(*commitmentOut)
		fmt.Fprintf(stderr, "blind-pack: write %s: %v\n", *packetOut, err)
		return 1
	}
	return writeJSONOutput("", map[string]any{
		"packet_sha256":     packet.PacketSHA256,
		"key_sha256":        key.KeySHA256,
		"commitment_sha256": commitment.CommitmentSHA256,
		"items":             len(packet.Items),
	}, 0o644, stdout, stderr)
}

func runSealLabels(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("seal-labels", flag.ContinueOnError)
	fs.SetOutput(stderr)
	manifestPath := fs.String("manifest", "", "frozen manifest JSON file")
	intakePath := fs.String("intake", "", "exact canonical intake JSON file")
	devScenario := fs.String("dev-scenario", "", "development fixture scenario JSON")
	packetPath := fs.String("packet", "", "blind packet JSON file")
	commitmentPath := fs.String("commitment", "", "external blind custody commitment JSON file")
	labelsPath := fs.String("labels", "", "blind label submission JSON file")
	sealedAt := fs.String("sealed-at", "", "RFC3339 timestamp when blind labels and dispute resolutions were sealed before unblinding")
	receiptOut := fs.String("receipt-out", "", "external pre-unblinding label custody receipt output path (default stdout)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *manifestPath == "" || *packetPath == "" || *commitmentPath == "" || *labelsPath == "" || *sealedAt == "" {
		fmt.Fprintln(stderr, "seal-labels: --manifest, --packet, --commitment, --labels, and --sealed-at are required")
		return 2
	}
	m, err := readManifest(*manifestPath)
	if err != nil {
		fmt.Fprintf(stderr, "seal-labels: %v\n", err)
		return 1
	}
	canon, err := loadCanonicalIntakeForVerification(*intakePath, *devScenario)
	if err != nil {
		fmt.Fprintf(stderr, "seal-labels: %v\n", err)
		return 1
	}
	pRaw, err := os.ReadFile(*packetPath)
	if err != nil {
		fmt.Fprintf(stderr, "seal-labels: %v\n", err)
		return 1
	}
	packet, err := newsroomfreeze.ParseBlindPacketJSON(pRaw)
	if err != nil {
		fmt.Fprintf(stderr, "seal-labels: REFUSED: %v\n", err)
		return 1
	}
	cRaw, err := os.ReadFile(*commitmentPath)
	if err != nil {
		fmt.Fprintf(stderr, "seal-labels: %v\n", err)
		return 1
	}
	commitment, err := newsroomfreeze.ParseBlindCommitmentJSON(cRaw)
	if err != nil {
		fmt.Fprintf(stderr, "seal-labels: REFUSED: %v\n", err)
		return 1
	}
	lRaw, err := os.ReadFile(*labelsPath)
	if err != nil {
		fmt.Fprintf(stderr, "seal-labels: %v\n", err)
		return 1
	}
	sub, err := newsroomfreeze.ParseBlindLabelsJSON(lRaw)
	if err != nil {
		fmt.Fprintf(stderr, "seal-labels: REFUSED: %v\n", err)
		return 1
	}
	receipt, err := newsroomfreeze.SealBlindLabels(m, canon, packet, commitment, sub, *sealedAt)
	if err != nil {
		fmt.Fprintf(stderr, "seal-labels: REFUSED: %v\n", err)
		return 1
	}
	return writeJSONOutput(*receiptOut, receipt, 0o644, stdout, stderr)
}

func loadBlindInputs(packetPath, keyPath, commitmentPath, receiptPath, labelsPath string) (newsroomfreeze.BlindLabelInputs, error) {
	pRaw, err := os.ReadFile(packetPath)
	if err != nil {
		return newsroomfreeze.BlindLabelInputs{}, err
	}
	packet, err := newsroomfreeze.ParseBlindPacketJSON(pRaw)
	if err != nil {
		return newsroomfreeze.BlindLabelInputs{}, err
	}
	kRaw, err := os.ReadFile(keyPath)
	if err != nil {
		return newsroomfreeze.BlindLabelInputs{}, err
	}
	key, err := newsroomfreeze.ParseUnblindKeyJSON(kRaw)
	if err != nil {
		return newsroomfreeze.BlindLabelInputs{}, err
	}
	cRaw, err := os.ReadFile(commitmentPath)
	if err != nil {
		return newsroomfreeze.BlindLabelInputs{}, err
	}
	commitment, err := newsroomfreeze.ParseBlindCommitmentJSON(cRaw)
	if err != nil {
		return newsroomfreeze.BlindLabelInputs{}, err
	}
	rRaw, err := os.ReadFile(receiptPath)
	if err != nil {
		return newsroomfreeze.BlindLabelInputs{}, err
	}
	receipt, err := newsroomfreeze.ParseLabelCustodyReceiptJSON(rRaw)
	if err != nil {
		return newsroomfreeze.BlindLabelInputs{}, err
	}
	lRaw, err := os.ReadFile(labelsPath)
	if err != nil {
		return newsroomfreeze.BlindLabelInputs{}, err
	}
	sub, err := newsroomfreeze.ParseBlindLabelsJSON(lRaw)
	if err != nil {
		return newsroomfreeze.BlindLabelInputs{}, err
	}
	return newsroomfreeze.BlindLabelInputs{
		Packet:     packet,
		Key:        key,
		Commitment: commitment,
		Receipt:    receipt,
		Submission: sub,
	}, nil
}

func runAuditLabels(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("audit-labels", flag.ContinueOnError)
	fs.SetOutput(stderr)
	manifestPath := fs.String("manifest", "", "frozen manifest JSON file")
	intakePath := fs.String("intake", "", "exact canonical intake JSON file")
	devScenario := fs.String("dev-scenario", "", "development fixture scenario JSON")
	packetPath := fs.String("packet", "", "blind packet JSON file")
	keyPath := fs.String("key", "", "sealed unblind key JSON file")
	commitmentPath := fs.String("commitment", "", "external pre-labeling custody commitment JSON file")
	receiptPath := fs.String("receipt", "", "external pre-unblinding label custody receipt JSON file")
	labelsPath := fs.String("labels", "", "blind label submission JSON file")
	outPath := fs.String("out", "", "audit report output path (default stdout)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *manifestPath == "" || *packetPath == "" || *keyPath == "" || *commitmentPath == "" || *receiptPath == "" || *labelsPath == "" {
		fmt.Fprintln(stderr, "audit-labels: --manifest, --packet, --key, --commitment, --receipt, and --labels are required")
		return 2
	}
	m, err := readManifest(*manifestPath)
	if err != nil {
		fmt.Fprintf(stderr, "audit-labels: %v\n", err)
		return 1
	}
	canon, err := loadCanonicalIntakeForVerification(*intakePath, *devScenario)
	if err != nil {
		fmt.Fprintf(stderr, "audit-labels: %v\n", err)
		return 1
	}
	bi, err := loadBlindInputs(*packetPath, *keyPath, *commitmentPath, *receiptPath, *labelsPath)
	if err != nil {
		fmt.Fprintf(stderr, "audit-labels: REFUSED: %v\n", err)
		return 1
	}
	report, err := newsroomfreeze.AuditBlindLabels(m, canon, bi.Packet, bi.Key, bi.Commitment, bi.Receipt, bi.Submission)
	if err != nil {
		fmt.Fprintf(stderr, "audit-labels: REFUSED: %v\n", err)
		return 1
	}
	return writeJSONOutput(*outPath, report, 0o644, stdout, stderr)
}

func runAccountUsage(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("account-usage", flag.ContinueOnError)
	fs.SetOutput(stderr)
	manifestPath := fs.String("manifest", "", "frozen manifest JSON file")
	intakePath := fs.String("intake", "", "exact canonical intake JSON file")
	devScenario := fs.String("dev-scenario", "", "development fixture scenario JSON")
	usagePath := fs.String("usage", "", "usage ledger JSON file")
	packetPath := fs.String("packet", "", "blind packet JSON file (offline denominator report; never asserts acceptance eligibility)")
	keyPath := fs.String("key", "", "sealed unblind key JSON file (offline denominator report; never asserts acceptance eligibility)")
	commitmentPath := fs.String("commitment", "", "external blind custody commitment JSON file (offline denominator report)")
	receiptPath := fs.String("receipt", "", "external pre-unblinding label custody receipt JSON file (offline denominator report)")
	labelsPath := fs.String("labels", "", "blind label submission JSON file (offline denominator report)")
	diagnosticWithoutLabels := fs.Bool("diagnostic-without-labels", false, "emit explicit denominator-free diagnostic totals (acceptance_eligible=false)")
	outPath := fs.String("out", "", "offline usage report output path (default stdout; use evaluate-acceptance for acceptance)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *manifestPath == "" || *usagePath == "" {
		fmt.Fprintln(stderr, "account-usage: --manifest and --usage are required")
		return 2
	}
	hasAnyBlind := *packetPath != "" || *keyPath != "" || *commitmentPath != "" || *receiptPath != "" || *labelsPath != ""
	hasAllBlind := *packetPath != "" && *keyPath != "" && *commitmentPath != "" && *receiptPath != "" && *labelsPath != ""
	if *diagnosticWithoutLabels {
		if hasAnyBlind {
			fmt.Fprintln(stderr, "account-usage: --diagnostic-without-labels cannot be combined with blind label flags")
			return 2
		}
	} else {
		if !hasAllBlind {
			fmt.Fprintln(stderr, "account-usage: REFUSED: offline denominator usage report requires --packet, --key, --commitment, --receipt, and --labels (or pass --diagnostic-without-labels for denominator-free diagnostic totals; offline account-usage always emits acceptance_eligible=false)")
			return 2
		}
	}
	m, err := readManifest(*manifestPath)
	if err != nil {
		fmt.Fprintf(stderr, "account-usage: %v\n", err)
		return 1
	}
	canon, err := loadCanonicalIntakeForVerification(*intakePath, *devScenario)
	if err != nil {
		fmt.Fprintf(stderr, "account-usage: %v\n", err)
		return 1
	}
	uRaw, err := os.ReadFile(*usagePath)
	if err != nil {
		fmt.Fprintf(stderr, "account-usage: %v\n", err)
		return 1
	}
	ledger, err := newsroomfreeze.ParseUsageLedgerJSON(uRaw)
	if err != nil {
		fmt.Fprintf(stderr, "account-usage: REFUSED: %v\n", err)
		return 1
	}
	if *diagnosticWithoutLabels {
		report, err := newsroomfreeze.AccountUsageDiagnostic(m, canon, ledger)
		if err != nil {
			fmt.Fprintf(stderr, "account-usage: REFUSED: %v\n", err)
			return 1
		}
		return writeJSONOutput(*outPath, report, 0o644, stdout, stderr)
	}
	bi, err := loadBlindInputs(*packetPath, *keyPath, *commitmentPath, *receiptPath, *labelsPath)
	if err != nil {
		fmt.Fprintf(stderr, "account-usage: REFUSED: %v\n", err)
		return 1
	}
	report, err := newsroomfreeze.AccountUsage(m, canon, ledger, &bi)
	if err != nil {
		fmt.Fprintf(stderr, "account-usage: REFUSED: %v\n", err)
		return 1
	}
	return writeJSONOutput(*outPath, report, 0o644, stdout, stderr)
}

func runEvaluateAcceptance(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("evaluate-acceptance", flag.ContinueOnError)
	fs.SetOutput(stderr)
	manifestPath := fs.String("manifest", "", "frozen manifest JSON file")
	intakePath := fs.String("intake", "", "exact canonical intake JSON file")
	devScenario := fs.String("dev-scenario", "", "development fixture scenario JSON (always refused for acceptance)")
	decisionsPath := fs.String("decisions", "", "model decisions JSON file")
	usagePath := fs.String("usage", "", "usage ledger JSON file")
	packetPath := fs.String("packet", "", "blind packet JSON file")
	keyPath := fs.String("key", "", "sealed unblind key JSON file")
	commitmentPath := fs.String("commitment", "", "external blind custody commitment JSON file")
	receiptPath := fs.String("receipt", "", "external pre-unblinding label custody receipt JSON file")
	labelsPath := fs.String("labels", "", "blind label submission JSON file")
	commitmentAnchorPath := fs.String("commitment-anchor", "", "optional external custody anchor JSON for blind commitment")
	receiptAnchorPath := fs.String("receipt-anchor", "", "optional external custody anchor JSON for label receipt")
	outPath := fs.String("out", "", "withheld acceptance report output path (default stdout)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *manifestPath == "" || *decisionsPath == "" || *usagePath == "" || *packetPath == "" || *keyPath == "" || *commitmentPath == "" || *receiptPath == "" || *labelsPath == "" {
		fmt.Fprintln(stderr, "evaluate-acceptance: --manifest, --decisions, --usage, --packet, --key, --commitment, --receipt, and --labels are required")
		return 2
	}
	m, err := readManifest(*manifestPath)
	if err != nil {
		fmt.Fprintf(stderr, "evaluate-acceptance: %v\n", err)
		return 1
	}
	canon, err := loadCanonicalIntakeForVerification(*intakePath, *devScenario)
	if err != nil {
		fmt.Fprintf(stderr, "evaluate-acceptance: %v\n", err)
		return 1
	}
	decRaw, err := os.ReadFile(*decisionsPath)
	if err != nil {
		fmt.Fprintf(stderr, "evaluate-acceptance: %v\n", err)
		return 1
	}
	decisions, err := newsroomfreeze.ParseDecisionsJSON(decRaw)
	if err != nil {
		fmt.Fprintf(stderr, "evaluate-acceptance: REFUSED: %v\n", err)
		return 1
	}
	uRaw, err := os.ReadFile(*usagePath)
	if err != nil {
		fmt.Fprintf(stderr, "evaluate-acceptance: %v\n", err)
		return 1
	}
	ledger, err := newsroomfreeze.ParseUsageLedgerJSON(uRaw)
	if err != nil {
		fmt.Fprintf(stderr, "evaluate-acceptance: REFUSED: %v\n", err)
		return 1
	}
	bi, err := loadBlindInputs(*packetPath, *keyPath, *commitmentPath, *receiptPath, *labelsPath)
	if err != nil {
		fmt.Fprintf(stderr, "evaluate-acceptance: REFUSED: %v\n", err)
		return 1
	}
	var commAnchor, rcptAnchor *newsroomfreeze.ExternalCustodyAnchor
	if *commitmentAnchorPath != "" {
		raw, err := os.ReadFile(*commitmentAnchorPath)
		if err != nil {
			fmt.Fprintf(stderr, "evaluate-acceptance: %v\n", err)
			return 1
		}
		a, err := newsroomfreeze.ParseExternalCustodyAnchorJSON(raw)
		if err != nil {
			fmt.Fprintf(stderr, "evaluate-acceptance: REFUSED: %v\n", err)
			return 1
		}
		commAnchor = &a
	}
	if *receiptAnchorPath != "" {
		raw, err := os.ReadFile(*receiptAnchorPath)
		if err != nil {
			fmt.Fprintf(stderr, "evaluate-acceptance: %v\n", err)
			return 1
		}
		a, err := newsroomfreeze.ParseExternalCustodyAnchorJSON(raw)
		if err != nil {
			fmt.Fprintf(stderr, "evaluate-acceptance: REFUSED: %v\n", err)
			return 1
		}
		rcptAnchor = &a
	}
	// Offline CLI has NO independent external custody anchor authority wired
	// (GAP-N0-9-EXTERNAL-CUSTODY-ANCHOR-AUTHORITY), so it passes nil and NEVER
	// invents local trust: EvaluateAcceptance runs every offline check and
	// withholds acceptance eligibility (acceptance_eligible=false, exit 1).
	report, evalErr := newsroomfreeze.EvaluateAcceptance(newsroomfreeze.AcceptanceInputs{
		Manifest:           m,
		CanonicalIntake:    canon,
		Decisions:          decisions,
		UsageLedger:        ledger,
		BlindInputs:        &bi,
		CommitmentAnchor:   commAnchor,
		LabelReceiptAnchor: rcptAnchor,
	}, nil)
	if report.Schema != "" {
		_ = writeJSONOutput(*outPath, report, 0o644, stdout, stderr)
	}
	if evalErr != nil {
		fmt.Fprintf(stderr, "evaluate-acceptance: WITHHELD/REFUSED: %v\n", evalErr)
		return 1
	}
	return 0
}
