// Command stateship ships the state subvolume as btrfs snapshots and proves
// the copy. See internal/stateship and docs/reference/STATE-SHIP.md.
//
//	stateship -config <file> send|confirm|manifest|reap   (source)
//	stateship -config <file> pull|rehearse|check          (replica)
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/yusefmosiah/go-choir/internal/stateship"
)

func main() {
	args := os.Args[1:]
	var d *stateship.Deps
	if len(args) >= 3 && args[0] == "-config" {
		cfg, err := stateship.LoadConfig(args[1])
		if err != nil {
			os.Stderr.WriteString("stateship: " + err.Error() + "\n")
			os.Exit(1)
		}
		d = stateship.NewRealDeps(cfg)
	} else {
		d = &stateship.Deps{}
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	code := stateship.Run(ctx, args, os.Getenv, d, os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}
