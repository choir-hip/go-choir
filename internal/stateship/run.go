package stateship

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"strings"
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
	const usage = "usage: stateship -config <file> [-override-freeze] [-full] send|confirm|manifest|reap|pull|rehearse|check|pin <id>|unpin <id>"
	if len(args) < 3 || args[0] != "-config" {
		return fail(usage)
	}
	cfgPath := args[1]
	rest := args[2:]
	override, full := false, false
	for len(rest) > 0 && strings.HasPrefix(rest[0], "-") {
		switch rest[0] {
		case "-override-freeze":
			override = true
		case "-full":
			full = true
		default:
			return fail("unknown flag %s", safeQuote(rest[0]))
		}
		rest = rest[1:]
	}
	if len(rest) == 0 {
		return fail(usage)
	}
	cmd, extra := rest[0], rest[1:]
	// pin and unpin take one identifier on the command line (a local command of
	// the switch program); no other subcommand takes a word
	wantExtra := 0
	if cmd == "pin" || cmd == "unpin" {
		wantExtra = 1
	}
	if len(extra) != wantExtra {
		return fail(usage)
	}
	cfg, err := LoadConfig(cfgPath)
	if err != nil {
		return fail("%v", err)
	}
	return runCommand(ctx, cfg, d, cmd, extra, getenv("SSH_ORIGINAL_COMMAND"), override, full, stdout, stderr)
}

// runCommand is one subcommand with its configuration loaded. The source's
// commands (send, confirm, manifest) answer a refusal in-band, on stdout, as a
// typed record (refusal.go), whatever happens to stderr.
func runCommand(ctx context.Context, cfg *Config, d *Deps, cmd string, extra []string, sshArg string, override, full bool, stdout, stderr io.Writer) int {
	log.SetOutput(stderr)
	log.SetFlags(0)
	isSource := cmd == "send" || cmd == "confirm" || cmd == "manifest"
	fail := func(err error) int {
		if isSource {
			emitRefusal(stdout, err)
		}
		fmt.Fprintf(stderr, "stateship: %v\n", err)
		return 1
	}
	failf := func(format string, a ...any) int { return fail(fmt.Errorf(format, a...)) }
	if (cmd == "pin" || cmd == "unpin" || override || full) && sshArg != "" {
		return failf("refused: this is a local command; it is never reachable through an ssh key")
	}
	// the words an ssh caller may put before the argument
	m, bare := splitMods(sshArg, cmd == "send")
	if cmd == "manifest" && sshArg == "final" {
		m.Final, bare = true, ""
	}
	if !isSource && (m.Final || m.Full) {
		return failf("refused: not a source command")
	}
	// every shipping command refuses while the host is frozen, except the final
	// pass of the switch, which names itself; check only reads, and says so
	if cmd != "check" && !(override || m.Final) {
		if isFrozen, why := freezeState(cfg); isFrozen {
			return fail(refuse(CodeFrozen, "the host is frozen (%s); the switch's final pass passes -override-freeze", why))
		}
	}
	dd := *d // the caller's Deps are shared (a source serving several commands); the modes are this command's
	dd.Final, dd.Full = override, full
	d = &dd
	var err error
	switch cmd {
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
		if err = ParseNoArg(bare); err != nil {
			err = refuse(CodeGrammar, "%v (argument %s)", err, safeQuote(sshArg))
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
		var ref *Refusal
		if errors.As(err, &ref) {
			// a distinct status for "the source said no": the operator reads the code
			fmt.Fprintf(stderr, "stateship: the source refused: %s: %s\n", ref.Code, ref.Text)
			return exitRefused
		}
	case "rehearse":
		err = Rehearse(ctx, cfg, d)
		if errors.Is(err, ErrBusy) {
			log.Printf("stateship: another rehearsal is running; nothing to do")
			return 0
		}
	case "check":
		if isFrozen, why := freezeState(cfg); isFrozen {
			if freezeUnreadable(cfg) {
				// not a planned freeze: the readings are not taken and the unit FAILS, so the
				// host's alerting (a failed unit is mailed) says the freeze file cannot be read
				fmt.Fprintf(stderr, "stateship: %s; the readings are not taken\n", why)
				return exitFreezeUnreadable
			}
			log.Printf("stateship: the host is frozen (%s); the readings are not taken", why)
			return 0
		}
		err = Check(cfg, d)
	case "pin", "unpin":
		if cfg.StatePath != "" {
			err = SetPin(ctx, cfg, d, extra[0], cmd == "pin")
		} else {
			err = SetCompletePin(cfg, extra[0], cmd == "pin")
		}
	default:
		return failf("unknown subcommand %s", safeQuote(cmd))
	}
	if err != nil {
		return fail(err)
	}
	return 0
}

// withRemote gives the replica its ssh remote when none was injected.
func withRemote(cfg *Config, d *Deps) *Deps {
	if d.Remote != nil {
		return d
	}
	c := *d
	c.Remote = NewSSHRemote(cfg, d.Final, d.Full)
	return &c
}
