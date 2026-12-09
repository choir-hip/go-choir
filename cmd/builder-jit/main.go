// Command builder-jit mints the builder VM's single-use GitHub Actions JIT runner config on the host
// (docs/design/builder-jit-runner-2026-12-09.md). It runs as root, reads the App key only from --key-file
// and writes the encoded config to --out (0400, atomic). It prints nothing on success and one line
// without any secret on failure; the exit status is the answer.
package main

import (
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/yusefmosiah/go-choir/internal/builderjit"
)

func main() {
	fs := flag.NewFlagSet("builder-jit", flag.ExitOnError)
	cfg := builderjit.Config{}
	fs.StringVar(&cfg.APIBase, "api", "https://api.github.com", "the GitHub API")
	fs.StringVar(&cfg.Org, "org", "", "the organization")
	fs.Int64Var(&cfg.AppID, "app-id", 0, "the GitHub App's id")
	fs.Int64Var(&cfg.RunnerGroupID, "runner-group-id", 0, "the org runner group's id")
	labels := fs.String("labels", "", "comma-separated runner labels")
	fs.StringVar(&cfg.WorkFolder, "work-folder", "_work", "the runner's work folder")
	fs.StringVar(&cfg.KeyFile, "key-file", "", "the App's private key (host only, owner-only)")
	fs.StringVar(&cfg.OutFile, "out", "", "where the encoded config is written")
	fs.BoolVar(&cfg.IfAbsent, "if-absent", false, "do nothing when --out exists")
	fs.Parse(os.Args[1:])
	for _, l := range strings.Split(*labels, ",") {
		if l = strings.TrimSpace(l); l != "" {
			cfg.Labels = append(cfg.Labels, l)
		}
	}
	if err := builderjit.Mint(cfg); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
