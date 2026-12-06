package stateship

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
)

// Run is the whole of the command line: `stateship -config <file> <subcommand>`.
// ctx ends on SIGTERM/SIGINT (cmd/stateship), which a running rehearsal
// answers by cleaning up before it exits. A subcommand takes no further word; the one argument a source command
// takes comes from SSH_ORIGINAL_COMMAND, never from the command line.
// Exit codes: 0 done, 1 failed or refused.
func Run(ctx context.Context, args []string, getenv func(string) string, d *Deps, stdout, stderr io.Writer) int {
	log.SetOutput(stderr)
	log.SetFlags(0)
	fail := func(format string, a ...any) int {
		fmt.Fprintf(stderr, "stateship: "+format+"\n", a...)
		return 1
	}
	if len(args) != 3 || args[0] != "-config" {
		return fail("usage: stateship -config <file> send|confirm|manifest|reap|pull|rehearse|check")
	}
	cfg, err := LoadConfig(args[1])
	if err != nil {
		return fail("%v", err)
	}
	sshArg := getenv("SSH_ORIGINAL_COMMAND")
	switch cmd := args[2]; cmd {
	case "send":
		err = Send(ctx, cfg, d, sshArg, stdout)
		if err != nil && sshArg != "" {
			log.Printf("stateship: send refused or failed for argument %s", safeQuote(sshArg))
		}
	case "confirm":
		err = Confirm(ctx, cfg, d, sshArg)
		if err != nil {
			log.Printf("stateship: confirm refused or failed for argument %s", safeQuote(sshArg))
		}
	case "manifest":
		if err = ParseNoArg(sshArg); err != nil {
			err = fmt.Errorf("refused: %w (argument %s)", err, safeQuote(sshArg))
		} else {
			err = WriteManifest(cfg, stdout)
		}
	case "reap":
		err = Reap(ctx, cfg, d)
	case "pull":
		d = withRemote(cfg, d)
		err = Pull(ctx, cfg, d)
		if errors.Is(err, ErrBusy) {
			log.Printf("stateship: another pass is running; nothing to do")
			return 0
		}
	case "rehearse":
		err = Rehearse(ctx, cfg, d)
		if errors.Is(err, ErrBusy) {
			log.Printf("stateship: another rehearsal is running; nothing to do")
			return 0
		}
	case "check":
		err = Check(cfg, d)
	default:
		return fail("unknown subcommand %s", safeQuote(cmd))
	}
	if err != nil {
		return fail("%v", err)
	}
	return 0
}

// withRemote gives the replica its ssh remote when none was injected.
func withRemote(cfg *Config, d *Deps) *Deps {
	if d.Remote != nil {
		return d
	}
	c := *d
	c.Remote = NewSSHRemote(cfg)
	return &c
}
