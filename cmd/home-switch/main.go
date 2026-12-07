// Command home-switch is the program of window 2, the planned switch of home
// from node B to node A (docs/design/planned-home-switch-2026-12-06.md, station
// B6b). The logic is internal/homeswitch/switchprog; this file reads flags,
// opens the durable journal and the lock, and joins the host interfaces.
//
//	home-switch freeze    --owner-present --sa TOPLEVEL --sb TOPLEVEL --scommit SHA
//	home-switch preflight
//	home-switch warmup    --owner-present
//	home-switch run       --owner-present [--dry-run] [--confirm-point-of-no-return] [--confirm ACT] [--switch-commit SHA]
//	home-switch resume    (the same as run: the next action is computed from the hosts' facts)
//	home-switch abort
//	home-switch rebased   --sa TOPLEVEL --sb TOPLEVEL --switch-commit SHA   (after a refused push)
//
// Exit status: 0 finished, 1 error, 2 usage, 3 refused (facts printed), 4 waiting
// for node A or for the owner.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/yusefmosiah/go-choir/internal/homeswitch/switchprog"
)

// ErrNotJoined is what the command says until the stations that provide the
// host interfaces have landed and been joined here: B1b (shipping), B3 (the
// host module's facts), B5 (the controller), B2b (the fence).
var ErrNotJoined = errors.New("the host interfaces are not joined yet: shipping's seed commands (B1b), the host module's home fact (B3), the controller's switch calls (B5) and the fence (B2b) have no real implementation here; see the table in docs/changes/2026-12-07-the-switch-program.md")

// join builds the dependencies. The journal, the lock and the clock are real;
// everything that touches a host is the join's work.
var join = func(cfg switchprog.Config, j switchprog.Journal, l switchprog.Locker) (switchprog.Deps, error) {
	return switchprog.Deps{}, ErrNotJoined
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "usage: home-switch freeze|preflight|warmup|run|resume|abort [flags]")
		return 2
	}
	cmd := args[0]
	fs := flag.NewFlagSet("home-switch "+cmd, flag.ContinueOnError)
	fs.SetOutput(stderr)
	var o switchprog.Options
	state := fs.String("state-dir", defaultStateDir(), "where the journal and the lock live (not on a state subvolume)")
	fs.BoolVar(&o.DryRun, "dry-run", false, "read everything, check everything, act on nothing")
	fs.BoolVar(&o.OwnerPresent, "owner-present", false, "the owner is present (every forward act requires it)")
	fs.BoolVar(&o.ConfirmPONR, "confirm-point-of-no-return", false, "the owner says go past the point of no return")
	fs.StringVar(&o.Confirm, "confirm", "", "an owner act is done: dns, mail, pushed, push-refused, unfrozen")
	fs.StringVar(&o.SwitchCommit, "switch-commit", "", "with --confirm=pushed: the commit pushed (S, or S' after a refused push)")
	fs.StringVar(&o.SA, "sa", "", "freeze: the toplevel of S_A")
	fs.StringVar(&o.SB, "sb", "", "freeze: the toplevel of S_B")
	fs.StringVar(&o.SCommit, "scommit", "", "freeze: the commit S")
	if err := fs.Parse(args[1:]); err != nil {
		return 2
	}
	switch cmd {
	case "freeze", "preflight", "warmup", "run", "resume", "abort", "rebased":
	default:
		fmt.Fprintf(stderr, "home-switch: unknown command %q\n", cmd)
		return 2
	}
	if o.DryRun && cmd != "run" && cmd != "resume" {
		fmt.Fprintln(stderr, "home-switch: --dry-run applies to run")
		return 2
	}
	if err := os.MkdirAll(*state, 0o700); err != nil {
		fmt.Fprintf(stderr, "home-switch: %v\n", err)
		return 1
	}
	if fi, err := os.Stat(*state); err != nil || !fi.IsDir() || fi.Mode().Perm()&0o077 != 0 {
		fmt.Fprintf(stderr, "home-switch: %s must be a directory only its owner can read and write\n", *state)
		return 1
	}
	// The lock comes before the journal is opened or touched: a second process
	// changes nothing, not even by sealing a tail the first is still writing.
	release, err := (switchprog.FlockLocker{Dir: *state}).Acquire(context.Background(), "home-switch")
	if err != nil {
		fmt.Fprintf(stderr, "home-switch: %v\n", err)
		return 1
	}
	defer release()
	j, err := switchprog.OpenFileJournal(filepath.Join(*state, "journal.jsonl"))
	if err != nil {
		fmt.Fprintf(stderr, "home-switch: journal: %v\n", err)
		return 1
	}
	cfg := switchprog.DefaultConfig()
	d, err := join(cfg, j, heldLocker{})
	if err != nil {
		fmt.Fprintf(stderr, "home-switch: %v\n", err)
		return 1
	}
	p := switchprog.New(cfg, d, stdout)
	ctx := context.Background()
	var res switchprog.Result
	switch cmd {
	case "freeze":
		res, err = p.Freeze(ctx, o)
	case "preflight":
		res, err = p.Preflight(ctx, o)
	case "warmup":
		res, err = p.WarmUp(ctx, o)
	case "abort":
		res, err = p.Abort(ctx, o)
	case "rebased":
		res, err = p.Rebased(ctx, o)
	default:
		res, err = p.Run(ctx, o)
	}
	if err != nil {
		fmt.Fprintf(stderr, "home-switch: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "outcome: %s\n", res.Outcome)
	return res.Outcome.ExitCode()
}

func defaultStateDir() string {
	if d, err := os.UserCacheDir(); err == nil {
		return filepath.Join(d, "home-switch")
	}
	return filepath.Join(os.TempDir(), "home-switch")
}

// heldLocker is the program's locker once the command has taken the real lock
// itself, before the journal: the program's own Acquire is then a no-op, since
// a second flock on the same file from this process would refuse.
type heldLocker struct{}

func (heldLocker) Acquire(context.Context, string) (func() error, error) {
	return func() error { return nil }, nil
}
