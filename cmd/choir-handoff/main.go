//go:build unix

// Command choir-handoff reads and repairs the handoff file of the home switch
// program (station H1; docs/reference/HANDOFF-FILE.md).
//
//	choir-handoff status          [--json] [common flags]
//	choir-handoff init-home       --epoch N --w-path P [--state-place P] [common flags]
//	choir-handoff restore-handoff --w-path P [--state-place P] [common flags]
//
// Common flags: --host (this host's name), --role-dir, --state-dir, --lock-file,
// --lock-wait. It moves no state: no snapshot, mount, unit or file of the host's
// trees is touched. Nothing calls it yet.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/yusefmosiah/go-choir/internal/handoff"
)

// Exit codes. 0 and the 10s are for status; the 30s are the refusals of the
// two repairs (each a refusal of A.8, "exit 3, nothing changed", given its own
// number so that a caller can tell them apart); 3 is any other refusal or
// failure before a durable write; 4 is a failure after the first durable
// write; 6 is the host lock not taken in time.
const (
	exitOK          = 0
	exitUsage       = 2
	exitRefused     = 3
	exitAfterWrite  = 4
	exitLockBusy    = 6
	exitStatusWarn  = 10 // readable; a copy is torn, absent, stale or behind the other
	exitAbsent      = 11 // no copy on the root file system
	exitTorn        = 12 // copies present, none whole
	exitConflict    = 13
	exitForeign     = 14
	exitUnsupported = 15
)

var refusalCodes = map[string]int{
	handoff.ReasonCopyExists:   30,
	handoff.ReasonForeign:      31,
	handoff.ReasonConflict:     32,
	handoff.ReasonUnsupported:  33,
	handoff.ReasonNotInplace:   34,
	handoff.ReasonStateExists:  35,
	handoff.ReasonMountedState: 36,
	handoff.ReasonFactUnknown:  37,
	handoff.ReasonToken:        38,
	handoff.ReasonNoStateCopy:  40,
	handoff.ReasonStateCopy:    41,
	handoff.ReasonInProgress:   42,
	handoff.ReasonPoints:       43,
	handoff.ReasonNoSubvolume:  44,
	handoff.ReasonClaim:        45,
	handoff.ReasonLeftMarker:   46,
	handoff.ReasonNotMounted:   47,
	handoff.ReasonNotW:         48,
	handoff.ReasonStateRO:      49,
	handoff.ReasonIdentity:     50,
	handoff.ReasonStaleSeq:     51,
	handoff.ReasonNoLock:       52,
}

type deps struct {
	fs    handoff.FS
	facts func(wPath, statePlace, roleDir string) handoff.Facts
}

func defaultDeps() deps {
	return deps{
		fs: handoff.OSFS{},
		facts: func(wPath, statePlace, roleDir string) handoff.Facts {
			f := handoff.DefaultSystemFacts()
			f.WPath, f.StatePlace, f.RoleDir = wPath, statePlace, roleDir
			return f
		},
	}
}

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr, defaultDeps())) }

type common struct {
	host     string
	roleDir  string
	stateDir string
	lockFile string
	lockWait time.Duration
}

func (c *common) register(fs *flag.FlagSet, withStateDir bool) {
	fs.StringVar(&c.host, "host", "", "this host's name (the value the host module bakes into the command); required")
	fs.StringVar(&c.roleDir, "role-dir", handoff.DefaultRoleDir, "the role directory holding the two root copies")
	if withStateDir {
		fs.StringVar(&c.stateDir, "state-dir", "", "status only: the directory to read the copy inside the state from (it is reported, never taken)")
	}
	fs.StringVar(&c.lockFile, "lock-file", handoff.DefaultLockPath, "the host's change lock (the deploy wrapper's gate-floor lock)")
	fs.DurationVar(&c.lockWait, "lock-wait", 30*time.Second, "how long an operation waits for the host lock")
}

func (c *common) store(d deps) *handoff.Store {
	p := handoff.RolePaths(c.roleDir)
	if c.stateDir != "" {
		p.State = filepath.Join(c.stateDir, handoff.StateCopyName)
	}
	return &handoff.Store{FS: d.fs, P: p, Me: c.host}
}

func usage(w io.Writer) {
	fmt.Fprint(w, `usage:
  choir-handoff status          --host H [--role-dir D] [--state-dir D] [--lock-file F] [--json]
  choir-handoff init-home       --host H --epoch N --w-path P [--state-place P] [--role-dir D] [--lock-file F] [--lock-wait T]
  choir-handoff restore-handoff --host H --w-path P [--state-place P] [--role-dir D] [--lock-file F] [--lock-wait T]

exit codes: 0 done (status: healthy); 2 usage; 3 refused or failed before any write, nothing changed;
  4 failed after the first durable write; 6 the host lock was not taken in time;
  status: 10 readable with a copy torn, absent or stale, 11 absent, 12 torn, 13 conflict, 14 foreign, 15 unsupported;
  repairs: 30 a readable copy exists, 31 another host's copy, 32 conflicting copies, 33 another format, 34 old layout not in place,
  35 a subvolume at the state's name, 36 something mounted at the state's place, 37 a fact could not be read, 38 bad epoch,
  40 no whole copy inside the state, 41 that copy is not acceptable, 42 it reads moving or unmoving (the owner's repair),
  43 no mount points, 44 no state subvolume, 45 the claim disagrees, 46 a left marker exists, 47 W is mounted nowhere,
  48 what is mounted is not W, 49 W is read-only or received, 50 the copy records another subvolume, 51 the copy is older than a root copy,
  52 no host lock held.
`)
}

func run(args []string, stdout, stderr io.Writer, d deps) int {
	if len(args) == 0 {
		usage(stderr)
		return exitUsage
	}
	cmd, rest := args[0], args[1:]
	switch cmd {
	case "status":
		return runStatus(rest, stdout, stderr, d)
	case "init-home":
		return runInit(rest, stdout, stderr, d)
	case "restore-handoff":
		return runRestore(rest, stdout, stderr, d)
	case "-h", "--help", "help":
		usage(stdout)
		return exitOK
	}
	fmt.Fprintf(stderr, "choir-handoff: unknown command %q\n", cmd)
	usage(stderr)
	return exitUsage
}

type statusJSON struct {
	Host      string            `json:"host"`
	Condition string            `json:"condition"`
	State     string            `json:"state,omitempty"`
	Token     *int64            `json:"token,omitempty"`
	Layout    string            `json:"layout,omitempty"`
	Sequence  uint64            `json:"sequence,omitempty"`
	Healthy   bool              `json:"healthy"`
	Copies    map[string]string `json:"copies"`
	Lock      string            `json:"lock"`
}

func runStatus(args []string, stdout, stderr io.Writer, d deps) int {
	var c common
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	fs.SetOutput(stderr)
	c.register(fs, true)
	asJSON := fs.Bool("json", false, "print one JSON object")
	if err := fs.Parse(args); err != nil {
		return exitUsage
	}
	if c.host == "" || fs.NArg() != 0 {
		fmt.Fprintln(stderr, "choir-handoff status: --host is required and no arguments are taken")
		return exitUsage
	}
	// status takes no lock and never waits for one: it reads the copies and asks, without blocking, whether the lock is held
	r := c.store(d).Read()
	lock := "free"
	if held, err := handoff.LockHeld(c.lockFile); err != nil {
		lock = "unknown"
	} else if held {
		lock = "held"
	}
	copies := map[string]string{}
	for i, ci := range r.Copies {
		name := ci.Name
		if i == 2 && ci.Path == "" {
			copies[name] = "not-in-play"
			continue
		}
		v := string(ci.State)
		if ci.State == handoff.CopyWhole {
			v += fmt.Sprintf(" sequence=%d", ci.Seq)
			if ci.Stale {
				v += " stale"
			}
		} else if ci.Detail != "" {
			v += " (" + ci.Detail + ")"
		}
		copies[name] = v
	}
	if *asJSON {
		out := statusJSON{Host: c.host, Condition: string(r.Condition), Healthy: r.Healthy(), Copies: copies, Lock: lock}
		if r.H != nil {
			tok := r.H.Token
			out.State, out.Token, out.Layout, out.Sequence = string(r.H.State), &tok, r.H.Layout.String(), r.Seq
		}
		b, _ := json.Marshal(out)
		fmt.Fprintln(stdout, string(b))
	} else {
		fmt.Fprintf(stdout, "host=%s\ncondition=%s\n", c.host, r.Condition)
		if r.H != nil {
			fmt.Fprintf(stdout, "state=%s\ntoken=%d\nlayout=%s\nsequence=%d\n", r.H.State, r.H.Token, r.H.Layout, r.Seq)
		}
		for _, k := range []string{"root-1", "root-2", "state"} {
			fmt.Fprintf(stdout, "copy.%s=%s\n", k, copies[k])
		}
		fmt.Fprintf(stdout, "healthy=%v\nlock=%s\n", r.Healthy(), lock)
	}
	switch r.Condition {
	case handoff.Readable:
		if r.Healthy() {
			return exitOK
		}
		return exitStatusWarn
	case handoff.Absent:
		return exitAbsent
	case handoff.Torn:
		return exitTorn
	case handoff.Conflict:
		return exitConflict
	case handoff.Foreign:
		return exitForeign
	case handoff.Unsupported:
		return exitUnsupported
	}
	return exitRefused
}

// withLock takes the host's change lock for the whole run of an operation.
func withLock(c *common, stderr io.Writer, f func(*handoff.Lock) int) int {
	l, err := handoff.AcquireLock(c.lockFile, c.lockWait)
	if err != nil {
		fmt.Fprintf(stderr, "choir-handoff: %v\n", err)
		if errors.Is(err, handoff.ErrLockBusy) {
			return exitLockBusy
		}
		return exitRefused
	}
	defer l.Close()
	return f(l)
}

func finish(err error, stdout, stderr io.Writer, what string, r *handoff.Reading) int {
	if err == nil {
		fmt.Fprintf(stdout, "%s: done: %s\n", what, r.Describe())
		return exitOK
	}
	var we *handoff.WriteError
	if errors.As(err, &we) {
		fmt.Fprintf(stderr, "%s: %v\n", what, err)
		if we.Durable {
			return exitAfterWrite
		}
		return exitRefused
	}
	if reason := handoff.RefusalReason(err); reason != "" {
		fmt.Fprintf(stderr, "%s: %v\n", what, err)
		if code, ok := refusalCodes[reason]; ok {
			return code
		}
		return exitRefused
	}
	fmt.Fprintf(stderr, "%s: %v\n", what, err)
	return exitRefused
}

func runInit(args []string, stdout, stderr io.Writer, d deps) int {
	var c common
	fs := flag.NewFlagSet("init-home", flag.ContinueOnError)
	fs.SetOutput(stderr)
	c.register(fs, false)
	epoch := fs.Int64("epoch", 0, "e: the epoch of home(e), at least 1; required")
	wPath := fs.String("w-path", "", "the state subvolume's fixed name under the file system's top level; required")
	place := fs.String("state-place", "/var/lib/choir-state", "the state's place: nothing may be mounted there")
	if err := fs.Parse(args); err != nil {
		return exitUsage
	}
	if c.host == "" || *wPath == "" || fs.NArg() != 0 {
		fmt.Fprintln(stderr, "choir-handoff init-home: --host and --w-path are required")
		return exitUsage
	}
	return withLock(&c, stderr, func(l *handoff.Lock) int {
		r, err := handoff.InitHome(c.store(d), l, d.facts(*wPath, *place, c.roleDir), *epoch)
		return finish(err, stdout, stderr, "init-home", r)
	})
}

func runRestore(args []string, stdout, stderr io.Writer, d deps) int {
	var c common
	fs := flag.NewFlagSet("restore-handoff", flag.ContinueOnError)
	fs.SetOutput(stderr)
	c.register(fs, false)
	wPath := fs.String("w-path", "", "the state subvolume's fixed name under the file system's top level; required")
	place := fs.String("state-place", "/var/lib/choir-state", "the state's place: where W is mounted by the gate; the repair refuses unless the mount table and the subvolume's identity say that mount is the subvolume at --w-path")
	if err := fs.Parse(args); err != nil {
		return exitUsage
	}
	if c.host == "" || *wPath == "" || fs.NArg() != 0 {
		fmt.Fprintln(stderr, "choir-handoff restore-handoff: --host and --w-path are required")
		return exitUsage
	}
	c.stateDir = *place
	return withLock(&c, stderr, func(l *handoff.Lock) int {
		r, err := handoff.RestoreHandoff(c.store(d), l, d.facts(*wPath, *place, c.roleDir))
		return finish(err, stdout, stderr, "restore-handoff", r)
	})
}
