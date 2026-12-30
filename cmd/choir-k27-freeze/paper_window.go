package main

import (
	"crypto/sha256"
	"encoding/hex"
	"flag"
	"fmt"
	"io"
	"time"

	"github.com/yusefmosiah/go-choir/internal/newsroomfreeze"
	"github.com/yusefmosiah/go-choir/internal/platform"
)

// Only measured clocks and queue observations cross into the evaluator.
// The digest binds the ordered IDs and source contents through their hashes.
type paperWindow struct {
	Schema        string                         `json:"schema"`
	From          string                         `json:"from"`
	To            string                         `json:"to"`
	RecordsSHA256 string                         `json:"records_sha256"`
	Editions      []newsroomfreeze.EditionCutoff `json:"editions"`
	Samples       []newsroomfreeze.BacklogSample `json:"backlog_samples"`
}

func runPaperWindow(args []string, stderr io.Writer) int {
	flags := flag.NewFlagSet("paper-window", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	// Repeating an evidence selector must never silently replace it.
	var root, from, computer, owners, out string
	for name, dst := range map[string]*string{"root": &root, "from": &from, "computer": &computer, "owners-sha256": &owners, "out": &out} {
		flags.Func(name, "", func(value string) error {
			if *dst != "" || value == "" {
				return fmt.Errorf("empty or repeated flag")
			}
			*dst = value
			return nil
		})
	}
	if err := flags.Parse(args); err != nil || flags.NArg() != 0 {
		fmt.Fprintln(stderr, "invalid paper-window flags")
		return 2
	}
	start, err := time.Parse(time.RFC3339Nano, from)
	if err != nil || owners == "" || computer == "" || root == "" || out == "" {
		fmt.Fprintln(stderr, "paper-window requires --root --from --computer --owners-sha256 --out")
		return 2
	}
	rows, err := platform.ReadOfflinePaperWindow(root, start, platform.PaperObservationScope{ComputerID: computer, OwnerSetSHA256: owners})
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	window := paperWindow{Schema: "choir.paper-window.v1", From: start.UTC().Format(time.RFC3339Nano), To: start.UTC().AddDate(0, 0, 7).Format(time.RFC3339Nano)}
	h := sha256.New()
	for _, r := range rows {
		fmt.Fprintln(h, r.ContentSHA256)
		if r.Kind == platform.PaperObservationKindEditionCutoff {
			window.Editions = append(window.Editions, newsroomfreeze.EditionCutoff{EditionID: r.EditionID, Clock: r.SampleClock})
		} else {
			b := r.Backlog
			window.Samples = append(window.Samples, newsroomfreeze.BacklogSample{At: r.SampleClock, QueueDepth: *b.QueueDepth, QueueWaitMS: *b.QueueWaitMS})
		}
	}
	window.RecordsSHA256 = hex.EncodeToString(h.Sum(nil))
	data, err := marshalIndentedJSON(window)
	if err != nil || publishBlindFiles([]blindOutput{{path: out, raw: data, mode: 0600}}) != nil {
		fmt.Fprintln(stderr, "paper-window: cannot publish private output")
		return 1
	}
	return 0
}
