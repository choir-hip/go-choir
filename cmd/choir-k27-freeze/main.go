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
	"strconv"

	"github.com/yusefmosiah/go-choir/internal/newsroomfreeze"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "usage: choir-k27-freeze <freeze|certify-holdout|cut|audit-decisions|blind-pack|audit-labels|account-usage|gaps> [flags]")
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
	case "audit-labels":
		return runAuditLabels(rest, stdout, stderr)
	case "account-usage":
		return runAccountUsage(rest, stdout, stderr)
	case "gaps":
		return writeJSONOutput("", newsroomfreeze.KnownProductionSourceGaps(), stdout, stderr)
	default:
		fmt.Fprintf(stderr, "unknown subcommand %q\n", sub)
		return 2
	}
}

func loadIntakeFromFlags(intakePath, devScenarioPath string) (newsroomfreeze.IntakeStream, error) {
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

func writeJSONOutput(outPath string, v any, stdout, stderr io.Writer) int {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		fmt.Fprintf(stderr, "encode json: %v\n", err)
		return 1
	}
	raw = append(raw, '\n')
	if outPath == "" {
		_, _ = stdout.Write(raw)
		return 0
	}
	if err := os.WriteFile(outPath, raw, 0o644); err != nil {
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
	var m newsroomfreeze.Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return newsroomfreeze.Manifest{}, err
	}
	return m, nil
}

func runFreeze(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("freeze", flag.ContinueOnError)
	fs.SetOutput(stderr)
	intakePath := fs.String("intake", "", "canonical K27 N0 intake JSON file")
	devScenario := fs.String("dev-scenario", "", "development fixture scenario JSON (wiring only; never holdout)")
	outPath := fs.String("out", "", "manifest output path (default stdout)")
	canonOut := fs.String("canonical-out", "", "optional normalized canonical intake JSON output path")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	stream, err := loadIntakeFromFlags(*intakePath, *devScenario)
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
		if err := os.WriteFile(*canonOut, append(canon, '\n'), 0o644); err != nil {
			fmt.Fprintf(stderr, "freeze: write canonical intake: %v\n", err)
			return 1
		}
	}
	return writeJSONOutput(*outPath, manifest, stdout, stderr)
}

func runCertify(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("certify-holdout", flag.ContinueOnError)
	fs.SetOutput(stderr)
	manifestPath := fs.String("manifest", "", "manifest JSON path")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *manifestPath == "" {
		fmt.Fprintln(stderr, "certify-holdout: --manifest is required")
		return 2
	}
	m, err := readManifest(*manifestPath)
	if err != nil {
		fmt.Fprintf(stderr, "certify-holdout: %v\n", err)
		return 1
	}
	if err := newsroomfreeze.CertifyHoldoutManifest(m); err != nil {
		fmt.Fprintf(stderr, "certify-holdout: REFUSED: %v\n", err)
		return 1
	}
	return writeJSONOutput("", map[string]any{
		"certified":       true,
		"manifest_sha256": m.ManifestSHA256,
		"window_class":    m.WindowClass,
		"days":            len(m.DayCoverage),
	}, stdout, stderr)
}

func runCut(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("cut", flag.ContinueOnError)
	fs.SetOutput(stderr)
	intakePath := fs.String("intake", "", "canonical intake JSON file")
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
	stream, err := loadIntakeFromFlags(*intakePath, *devScenario)
	if err != nil {
		fmt.Fprintf(stderr, "cut: %v\n", err)
		return 1
	}
	_, canon, err := newsroomfreeze.FreezeIntake(stream)
	if err != nil {
		fmt.Fprintf(stderr, "cut: %v\n", err)
		return 1
	}
	var cut newsroomfreeze.DeskCut
	if idx, err := strconv.Atoi(*editionArg); err == nil {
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
	return writeJSONOutput(*outPath, cut, stdout, stderr)
}

func runAuditDecisions(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("audit-decisions", flag.ContinueOnError)
	fs.SetOutput(stderr)
	intakePath := fs.String("intake", "", "canonical intake JSON file")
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
	stream, err := loadIntakeFromFlags(*intakePath, *devScenario)
	if err != nil {
		fmt.Fprintf(stderr, "audit-decisions: %v\n", err)
		return 1
	}
	_, canon, err := newsroomfreeze.FreezeIntake(stream)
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
		var l newsroomfreeze.UsageLedger
		if err := json.Unmarshal(uRaw, &l); err != nil {
			fmt.Fprintf(stderr, "audit-decisions: decode usage: %v\n", err)
			return 1
		}
		ledger = &l
	}
	audit, err := newsroomfreeze.AuditDecisions(m, canon, rows, ledger)
	if err != nil {
		fmt.Fprintf(stderr, "audit-decisions: REFUSED: %v\n", err)
		return 1
	}
	return writeJSONOutput(*outPath, audit, stdout, stderr)
}

func runBlindPack(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("blind-pack", flag.ContinueOnError)
	fs.SetOutput(stderr)
	manifestPath := fs.String("manifest", "", "frozen manifest JSON file")
	armsPath := fs.String("arms", "", "arm edition outputs JSON array")
	saltHex := fs.String("salt", "", "hex blinding salt (>=32 hex chars)")
	packetOut := fs.String("packet-out", "", "blind packet output path")
	keyOut := fs.String("key-out", "", "sealed unblind key output path")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *manifestPath == "" || *armsPath == "" || *saltHex == "" || *packetOut == "" || *keyOut == "" {
		fmt.Fprintln(stderr, "blind-pack: --manifest, --arms, --salt, --packet-out, and --key-out are required")
		return 2
	}
	m, err := readManifest(*manifestPath)
	if err != nil {
		fmt.Fprintf(stderr, "blind-pack: %v\n", err)
		return 1
	}
	rawArms, err := os.ReadFile(*armsPath)
	if err != nil {
		fmt.Fprintf(stderr, "blind-pack: %v\n", err)
		return 1
	}
	var arms []newsroomfreeze.ArmEditionOutput
	if err := json.Unmarshal(rawArms, &arms); err != nil {
		fmt.Fprintf(stderr, "blind-pack: decode arms: %v\n", err)
		return 1
	}
	packet, key, err := newsroomfreeze.BuildBlindPacket(m, arms, *saltHex)
	if err != nil {
		fmt.Fprintf(stderr, "blind-pack: REFUSED: %v\n", err)
		return 1
	}
	if code := writeJSONOutput(*packetOut, packet, stdout, stderr); code != 0 {
		return code
	}
	if code := writeJSONOutput(*keyOut, key, stdout, stderr); code != 0 {
		return code
	}
	return writeJSONOutput("", map[string]any{
		"packet_sha256": packet.PacketSHA256,
		"key_sha256":    key.KeySHA256,
		"items":         len(packet.Items),
	}, stdout, stderr)
}

func runAuditLabels(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("audit-labels", flag.ContinueOnError)
	fs.SetOutput(stderr)
	packetPath := fs.String("packet", "", "blind packet JSON file")
	keyPath := fs.String("key", "", "sealed unblind key JSON file")
	labelsPath := fs.String("labels", "", "blind label submission JSON file")
	outPath := fs.String("out", "", "audit report output path (default stdout)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *packetPath == "" || *keyPath == "" || *labelsPath == "" {
		fmt.Fprintln(stderr, "audit-labels: --packet, --key, and --labels are required")
		return 2
	}
	pRaw, err := os.ReadFile(*packetPath)
	if err != nil {
		fmt.Fprintf(stderr, "audit-labels: %v\n", err)
		return 1
	}
	var packet newsroomfreeze.BlindPacket
	if err := json.Unmarshal(pRaw, &packet); err != nil {
		fmt.Fprintf(stderr, "audit-labels: decode packet: %v\n", err)
		return 1
	}
	kRaw, err := os.ReadFile(*keyPath)
	if err != nil {
		fmt.Fprintf(stderr, "audit-labels: %v\n", err)
		return 1
	}
	var key newsroomfreeze.UnblindKey
	if err := json.Unmarshal(kRaw, &key); err != nil {
		fmt.Fprintf(stderr, "audit-labels: decode key: %v\n", err)
		return 1
	}
	lRaw, err := os.ReadFile(*labelsPath)
	if err != nil {
		fmt.Fprintf(stderr, "audit-labels: %v\n", err)
		return 1
	}
	sub, err := newsroomfreeze.ParseBlindLabelsJSON(lRaw)
	if err != nil {
		fmt.Fprintf(stderr, "audit-labels: REFUSED: %v\n", err)
		return 1
	}
	report, err := newsroomfreeze.AuditBlindLabels(packet, key, sub)
	if err != nil {
		fmt.Fprintf(stderr, "audit-labels: REFUSED: %v\n", err)
		return 1
	}
	return writeJSONOutput(*outPath, report, stdout, stderr)
}

func runAccountUsage(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("account-usage", flag.ContinueOnError)
	fs.SetOutput(stderr)
	manifestPath := fs.String("manifest", "", "frozen manifest JSON file")
	usagePath := fs.String("usage", "", "usage ledger JSON file")
	labelsAuditPath := fs.String("labels-audit", "", "optional blind label audit JSON file")
	outPath := fs.String("out", "", "usage report output path (default stdout)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *manifestPath == "" || *usagePath == "" {
		fmt.Fprintln(stderr, "account-usage: --manifest and --usage are required")
		return 2
	}
	m, err := readManifest(*manifestPath)
	if err != nil {
		fmt.Fprintf(stderr, "account-usage: %v\n", err)
		return 1
	}
	uRaw, err := os.ReadFile(*usagePath)
	if err != nil {
		fmt.Fprintf(stderr, "account-usage: %v\n", err)
		return 1
	}
	var ledger newsroomfreeze.UsageLedger
	if err := json.Unmarshal(uRaw, &ledger); err != nil {
		fmt.Fprintf(stderr, "account-usage: decode usage: %v\n", err)
		return 1
	}
	var labelsAudit *newsroomfreeze.LabelAuditReport
	if *labelsAuditPath != "" {
		laRaw, err := os.ReadFile(*labelsAuditPath)
		if err != nil {
			fmt.Fprintf(stderr, "account-usage: %v\n", err)
			return 1
		}
		var la newsroomfreeze.LabelAuditReport
		if err := json.Unmarshal(laRaw, &la); err != nil {
			fmt.Fprintf(stderr, "account-usage: decode labels audit: %v\n", err)
			return 1
		}
		labelsAudit = &la
	}
	report, err := newsroomfreeze.AccountUsage(m, ledger, labelsAudit)
	if err != nil {
		fmt.Fprintf(stderr, "account-usage: REFUSED: %v\n", err)
		return 1
	}
	return writeJSONOutput(*outPath, report, stdout, stderr)
}
