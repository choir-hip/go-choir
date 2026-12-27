// Command choir-newsroom-replay runs the offline K27 persistent-newsroom
// replay for a sealed scenario JSON file and writes the deterministic receipt.
// It performs no network or provider calls, no live writes and no deployment.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"github.com/yusefmosiah/go-choir/internal/newsroom"
)

func main() {
	scenarioPath := flag.String("scenario", "internal/newsroom/testdata/sports_geography.json", "sealed sealed scenario JSON file")
	outPath := flag.String("out", "", "optional receipt JSON output path (default stdout)")
	flag.Parse()

	sc, err := newsroom.LoadScenarioFile(*scenarioPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "newsroom replay: load scenario:", err)
		os.Exit(1)
	}
	receipt, err := newsroom.RunOffline(context.Background(), sc, newsroom.RunOptions{})
	if err != nil {
		fmt.Fprintln(os.Stderr, "newsroom replay:", err)
		os.Exit(1)
	}
	raw, err := json.MarshalIndent(receipt, "", "  ")
	if err != nil {
		fmt.Fprintln(os.Stderr, "newsroom replay: encode receipt:", err)
		os.Exit(1)
	}
	raw = append(raw, '\n')
	if *outPath == "" {
		_, _ = os.Stdout.Write(raw)
		return
	}
	if err := os.WriteFile(*outPath, raw, 0o644); err != nil {
		fmt.Fprintln(os.Stderr, "newsroom replay: write receipt:", err)
		os.Exit(1)
	}
	fmt.Fprintf(os.Stderr, "receipt %s digest %s\n", *outPath, receipt.Digest)
}
