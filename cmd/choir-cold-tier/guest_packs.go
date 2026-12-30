package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/yusefmosiah/go-choir/internal/coldpack"
	"github.com/yusefmosiah/go-choir/internal/s3cold"
)

func runGuestPacksPlan(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("guest-packs-plan", flag.ContinueOnError)
	fs.SetOutput(stderr)
	computer := fs.String("computer", "", "one computer ID")
	kind := fs.String("kind", "", "one cold-eligible guest object kind")
	pack := fs.String("pack", "", "pack SHA-256")
	prefix := fs.String("prefix", s3cold.DefaultColdPrefix, "disjoint S3 prefix")
	secrets := fs.String("secrets-dir", "", "override S3 secrets directory")
	out := fs.String("out", "", "atomically replace this file instead of writing stdout")
	if fs.Parse(args) != nil {
		return 2
	}
	if fs.NArg() != 0 || coldpack.ValidateScope(*computer, *kind) != nil || *pack == "" || s3cold.ValidateDisjointPrefix(*prefix, "") != nil {
		fmt.Fprintln(stderr, "guest-packs-plan requires --computer, eligible --kind, --pack and a valid prefix")
		return 2
	}
	ctx, cancel := context.WithTimeout(context.Background(), 55*time.Minute)
	defer cancel()
	client, err := openCaptureColdStore(*secrets, *prefix, false)
	if err == nil {
		var plan coldpack.RetirePlan
		plan, err = coldpack.BuildRetirePlan(ctx, client, *computer, *kind, *pack)
		if err == nil {
			err = writeGuestPlan(stdout, *out, plan)
		}
	}
	if err != nil {
		fmt.Fprintf(stderr, "choir-cold-tier guest-packs-plan: %v\n", err)
		return 1
	}
	return 0
}

func writeGuestPlan(stdout io.Writer, path string, plan coldpack.RetirePlan) error {
	if path == "" {
		return json.NewEncoder(stdout).Encode(plan)
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".guest-packs-plan-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(plan)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), path)
}
