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
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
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
	exitSplit       = 16 // both root copies whole and two or more writes apart: the owner's repair
	exitOwnerRepair = 17 // one root copy lost in moving, unmoving, relaid or pending: the owner's repair
	exitGateFalse   = 20 // gate: the roots do not say the subvolume layout is authoritative and settled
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
	handoff.ReasonStaleRead:    53,
	handoff.ReasonNoCopy:       54,
	handoff.ReasonEdge:         55,
	handoff.ReasonNotAccepted:  60,
	handoff.ReasonLayout:       56,
	handoff.ReasonBadValue:     57,
	handoff.ReasonIncomplete:   58,
	handoff.ReasonLockFD:       59,
	handoff.ReasonUnreadable:   61,
	handoff.ReasonNoStateDir:   62,
	handoff.ReasonPending:      63,
	handoff.ReasonOwnerRepair:  64,
}

type deps struct {
	fs    handoff.FS
	facts func(wPath, statePlace, roleDir string, roots handoff.Roots) handoff.Facts
}

func defaultDeps() deps {
	return deps{
		fs: handoff.OSFS{},
		facts: func(wPath, statePlace, roleDir string, roots handoff.Roots) handoff.Facts {
			if statePlace != "" {
				roots.StatePlace = statePlace
			}
			f := handoff.NewSystemFacts(roots)
			f.WPath, f.RoleDir = wPath, roleDir
			return f
		},
	}
}

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr, defaultDeps())) }

type common struct {
	lockHeld int // --lock-held FD: the descriptor of the lock the caller holds; -1 when not given
	host     string
	roleDir  string
	stateDir string
	lockFile string
	lockWait time.Duration
	// the places the system facts read (empty: the production default)
	goChoir, pgData, mountInfo, statePlace, wPath string
}

func (c *common) roots() handoff.Roots {
	return handoff.Roots{GoChoir: c.goChoir, PGData: c.pgData, StatePlace: c.statePlace, MountInfo: c.mountInfo}
}

func envOr(name, def string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return def
}

// newCommon is the defaults: what the host module bakes into the wrapper that runs this command, as environment
// (the program that calls it passes no --host), then the flags before the verb, then the verb's own flags.
func newCommon() common {
	return common{lockHeld: -1, host: os.Getenv("CHOIR_HANDOFF_HOST"), roleDir: envOr("CHOIR_HANDOFF_ROLE_DIR", handoff.DefaultRoleDir),
		stateDir: os.Getenv("CHOIR_HANDOFF_STATE_DIR"), lockFile: envOr("CHOIR_HANDOFF_LOCK_FILE", handoff.DefaultLockPath), lockWait: 30 * time.Second,
		goChoir: os.Getenv("CHOIR_HANDOFF_GO_CHOIR"), pgData: os.Getenv("CHOIR_HANDOFF_PGDATA"), mountInfo: os.Getenv("CHOIR_HANDOFF_MOUNTINFO"),
		statePlace: envOr("CHOIR_HANDOFF_STATE_PLACE", handoff.DefaultStatePlace), wPath: os.Getenv("CHOIR_HANDOFF_W_PATH")}
}

func (c *common) register(fs *flag.FlagSet, withStateDir bool) {
	fs.StringVar(&c.host, "host", c.host, "this host's name (the value the host module bakes into the command; or CHOIR_HANDOFF_HOST); required")
	fs.StringVar(&c.roleDir, "role-dir", c.roleDir, "the role directory holding the two root copies (CHOIR_HANDOFF_ROLE_DIR)")
	if withStateDir {
		fs.StringVar(&c.stateDir, "state-dir", c.stateDir, "the directory where W is mounted: the copy inside the state there is reported (status) or rewritten by every write (it must then be W itself) (CHOIR_HANDOFF_STATE_DIR)")
	}
	fs.StringVar(&c.lockFile, "lock-file", c.lockFile, "the host's change lock (the deploy wrapper's gate-floor lock) (CHOIR_HANDOFF_LOCK_FILE)")
	fs.StringVar(&c.goChoir, "go-choir", c.goChoir, "the go-choir state root the trees and records live under (CHOIR_HANDOFF_GO_CHOIR; default "+handoff.DefaultGoChoir+")")
	fs.StringVar(&c.pgData, "pgdata", c.pgData, "the PostgreSQL data directory, a tree (CHOIR_HANDOFF_PGDATA; default "+handoff.DefaultPGData+")")
	fs.StringVar(&c.mountInfo, "mountinfo", c.mountInfo, "the mount table (CHOIR_HANDOFF_MOUNTINFO; default "+handoff.DefaultMountInfo+")")
	fs.DurationVar(&c.lockWait, "lock-wait", c.lockWait, "how long init-home and restore-handoff wait for the host lock when --lock-held is not given")
}

func (c *common) store(d deps) *handoff.Store {
	p := handoff.RolePaths(c.roleDir)
	if c.stateDir != "" {
		p.State = filepath.Join(c.stateDir, handoff.StateCopyName)
	}
	return &handoff.Store{FS: d.fs, P: p, Me: c.host, LockFile: c.lockFile}
}

func usage(w io.Writer) {
	fmt.Fprint(w, `usage:
  choir-handoff status          --host H [--role-dir D] [--state-dir D] [--lock-file F] [--json] [--gate]
  choir-handoff gate            --host H [--role-dir D]      (exit 0 only when the two root copies say the subvolume layout is authoritative and not pending)
  choir-handoff init-home       --host H --epoch N --w-path P [--state-place P] [--role-dir D] [--lock-file F] [--lock-wait T]
  choir-handoff restore-handoff --host H --w-path P [--state-place P] [--role-dir D] [--lock-file F] [--lock-wait T]

  choir-handoff [--lock-held FD] [--host H --role-dir D --lock-file F --state-dir D] VERB ...   (the state-move program's verbs; every write
    names the descriptor of the lock the caller holds, proved here: it is the lock file and is locked by that descriptor)
    move-begin FILE | set FIELD JSON | commit | settle S1 | finish | prune | unmove-begin | unmove-end | claim DIR | third-copy DIR | claim-check DIR
    (FIELD: S0 B keys W extra_snaps pending ack; m1 has no write in the tables and is refused; commit and unmove-begin write the root
    copies only and set c3_pending; settle is m12b's write: the third copy into --state-dir first, then the roots with pending cleared and S1)
  host, role dir, lock file and state dir default from CHOIR_HANDOFF_HOST, _ROLE_DIR, _LOCK_FILE, _STATE_DIR.
  the places the system facts read (all default to the production paths; a test sets every one, so nothing of the host is read):
    --go-choir / CHOIR_HANDOFF_GO_CHOIR (/var/lib/go-choir), --pgdata / CHOIR_HANDOFF_PGDATA (/var/lib/postgresql/17),
    --state-place / CHOIR_HANDOFF_STATE_PLACE (/var/lib/choir-state), --w-path / CHOIR_HANDOFF_W_PATH (no default),
    --mountinfo / CHOIR_HANDOFF_MOUNTINFO (/proc/self/mountinfo); the role dir (--role-dir) is the left marker's place.

exit codes: 0 done (status: the file is readable; --require-healthy: and every copy whole); 2 usage; 3 refused or failed before any write, nothing changed;
  4 failed after the first durable write; 6 the host lock was not taken in time;
  status: 10 readable with a copy torn, absent or stale, 11 absent, 12 torn, 13 conflict, 14 foreign, 15 unsupported,
  16 root copies two writes apart, 17 one root lost in an in-progress or pending state (both: the owner's repair); gate: 20 not authoritative or pending (else as status);
  repairs: 30 a readable copy exists, 31 another host's copy, 32 conflicting copies, 33 another format, 34 old layout not in place,
  35 a subvolume at the state's name, 36 something mounted at the state's place, 37 a fact could not be read, 38 bad epoch,
  40 no whole copy inside the state, 41 that copy is not acceptable, 42 it reads moving or unmoving (the owner's repair),
  43 no mount points, 44 no state subvolume, 45 the claim disagrees, 46 a left marker exists, 47 W is mounted nowhere,
  48 what is mounted is not W, 49 W is read-only or received, 50 the copy records another subvolume, 51 the copy is older than a root copy,
  52 no host lock held, 53 the write was derived from a file that is no longer current, 54 no readable file, 55 no such write in the table,
  56 the layout does not allow it, 57 a value the field does not take, 58 the file does not yet name what the write needs, 59 --lock-held is not the held lock, 60 the operation is not accepted in that state, 61 a torn copy that cannot be read is not replaced, 62 the write must rewrite the copy inside W and no --state-dir was given, 63 c3_pending is set (or must be), 64 no decision reading: the owner's repair.
`)
}

// globals parses the flags that come before the verb (the program calls `choir-handoff --lock-held 9 set W "..."`).
func globals(args []string, c *common, stderr io.Writer) ([]string, bool) {
	for len(args) > 0 && strings.HasPrefix(args[0], "-") && args[0] != "-h" && args[0] != "--help" {
		name, val, hasVal := strings.Cut(strings.TrimLeft(args[0], "-"), "=")
		args = args[1:]
		if !hasVal {
			if len(args) == 0 {
				fmt.Fprintf(stderr, "choir-handoff: --%s needs a value\n", name)
				return nil, false
			}
			val, args = args[0], args[1:]
		}
		switch name {
		case "lock-held":
			n, err := strconv.Atoi(val)
			if err != nil || n < 3 {
				fmt.Fprintf(stderr, "choir-handoff: --lock-held takes the number of the descriptor of the lock you hold, not %q (a bare flag proves nothing)\n", val)
				return nil, false
			}
			c.lockHeld = n
		case "host":
			c.host = val
		case "role-dir":
			c.roleDir = val
		case "state-dir":
			c.stateDir = val
		case "lock-file":
			c.lockFile = val
		case "go-choir":
			c.goChoir = val
		case "pgdata":
			c.pgData = val
		case "mountinfo":
			c.mountInfo = val
		case "state-place":
			c.statePlace = val
		case "w-path":
			c.wPath = val
		case "lock-wait":
			d, err := time.ParseDuration(val)
			if err != nil {
				fmt.Fprintf(stderr, "choir-handoff: --lock-wait: %v\n", err)
				return nil, false
			}
			c.lockWait = d
		default:
			fmt.Fprintf(stderr, "choir-handoff: no flag --%s before the verb\n", name)
			return nil, false
		}
	}
	return args, true
}

func run(args []string, stdout, stderr io.Writer, d deps) int {
	c := newCommon()
	args, ok := globals(args, &c, stderr)
	if !ok {
		return exitUsage
	}
	if len(args) == 0 {
		usage(stderr)
		return exitUsage
	}
	cmd, rest := args[0], args[1:]
	switch cmd {
	case "status":
		return runStatus(rest, c, stdout, stderr, d)
	case "gate":
		for _, a := range rest { // gate is one question with one answer: no flag turns it into another
			if n := strings.TrimLeft(a, "-"); strings.HasPrefix(a, "-") && (strings.HasPrefix(n, "gate") || strings.HasPrefix(n, "json") || strings.HasPrefix(n, "require-healthy")) {
				fmt.Fprintf(stderr, "choir-handoff gate: %s is not a flag of gate\n", a)
				return exitUsage
			}
		}
		return runStatus(append([]string{"--gate"}, rest...), c, stdout, stderr, d)
	case "init-home":
		return runInit(rest, c, stdout, stderr, d)
	case "restore-handoff":
		return runRestore(rest, c, stdout, stderr, d)
	case "move-begin", "set", "commit", "settle", "finish", "prune", "unmove-begin", "unmove-end", "claim", "third-copy", "claim-check":
		return runVerb(cmd, rest, c, stdout, stderr, d)
	case "-h", "--help", "help":
		usage(stdout)
		return exitOK
	}
	fmt.Fprintf(stderr, "choir-handoff: unknown command %q\n", cmd)
	usage(stderr)
	return exitUsage
}

// runVerb is the thin command over the library for the state-move program's verbs.
func runVerb(verb string, args []string, c common, stdout, stderr io.Writer, d deps) int {
	fs := flag.NewFlagSet(verb, flag.ContinueOnError)
	fs.SetOutput(stderr)
	c.register(fs, true)
	if err := fs.Parse(args); err != nil {
		return exitUsage
	}
	pos := fs.Args()
	want := map[string]int{"move-begin": 1, "set": 2, "commit": 0, "settle": 1, "finish": 0, "prune": 0, "unmove-begin": 0, "unmove-end": 0, "claim": 1, "third-copy": 1, "claim-check": 1}[verb]
	if c.host == "" || len(pos) != want {
		fmt.Fprintf(stderr, "choir-handoff %s: --host (or CHOIR_HANDOFF_HOST) is required and the verb takes %d argument(s)\n", verb, want)
		return exitUsage
	}
	// the input is read before anything else is asked of the host
	var in handoff.MoveBeginInput
	if verb == "move-begin" {
		b, err := os.ReadFile(pos[0])
		if err != nil {
			fmt.Fprintf(stderr, "choir-handoff move-begin: %v\n", err)
			return exitRefused
		}
		dec := json.NewDecoder(bytes.NewReader(b))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&in); err != nil {
			fmt.Fprintf(stderr, "choir-handoff move-begin: %s: %v\n", pos[0], err)
			return exitRefused
		}
		if _, err := dec.Token(); err != io.EOF {
			fmt.Fprintf(stderr, "choir-handoff move-begin: %s: trailing data after the JSON value\n", pos[0])
			return exitRefused
		}
	}
	st := c.store(d)
	facts := d.facts("", "", c.roleDir, c.roots())
	if verb == "claim-check" { // a read: no lock
		err := handoff.ClaimCheck(st, facts, pos[0])
		return finish(err, stdout, stderr, verb, nil)
	}
	if c.lockHeld < 0 {
		fmt.Fprintf(stderr, "choir-handoff %s: refused (no-lock): a write names the descriptor of the host lock the caller holds: --lock-held FD\n", verb)
		return refusalCodes[handoff.ReasonNoLock]
	}
	announceRoots(stderr, c, c.wPath)
	lock, err := handoff.LockFromDescriptor(c.lockHeld, c.lockFile)
	if err != nil {
		return finish(err, stdout, stderr, verb, nil)
	}
	st.LockFile = c.lockFile
	var r *handoff.Reading
	switch verb {
	case "move-begin":
		r, err = handoff.MoveBegin(st, lock, facts, in)
	case "set":
		r, err = handoff.SetField(st, lock, facts, pos[0], json.RawMessage(pos[1]))
	case "commit":
		r, err = handoff.Commit(st, lock, facts)
	case "settle":
		r, err = handoff.Settle(st, lock, facts, pos[0])
	case "finish":
		r, err = handoff.Finish(st, lock, facts)
	case "prune":
		r, err = handoff.Prune(st, lock, facts)
	case "unmove-begin":
		r, err = handoff.UnmoveBegin(st, lock, facts)
	case "unmove-end":
		r, err = handoff.UnmoveEnd(st, lock, facts)
	case "claim":
		err = handoff.WriteClaim(st, lock, facts, pos[0])
	case "third-copy":
		err = handoff.WriteThirdCopy(st, lock, facts, pos[0])
	}
	return finish(err, stdout, stderr, verb, r)
}

type statusJSON struct {
	Readable  bool              `json:"readable"`
	Host      string            `json:"host"`
	Condition string            `json:"condition"`
	State     string            `json:"state,omitempty"`
	Token     *int64            `json:"token,omitempty"`
	Epoch     *int64            `json:"epoch,omitempty"` // the token, under the name the move program reads
	Layout    string            `json:"layout,omitempty"`
	Sequence  uint64            `json:"sequence,omitempty"`
	Healthy   bool              `json:"healthy"`
	Copies    map[string]string `json:"copies"`
	Lock      string            `json:"lock"`
	// the fields of the state-move program (scripts/home-state-move, hload)
	AsideID   string            `json:"aside_id,omitempty"`
	Names     []string          `json:"names,omitempty"`
	S0ID      string            `json:"s0_id,omitempty"`
	S1ID      string            `json:"s1_id,omitempty"`
	S2ID      string            `json:"s2_id,omitempty"`
	ExtraSnap []string          `json:"extra_snaps,omitempty"`
	WPath     string            `json:"w_path,omitempty"`
	PGRun     string            `json:"pg_run,omitempty"`
	S0        string            `json:"S0,omitempty"`
	S1        string            `json:"S1,omitempty"`
	W         string            `json:"W,omitempty"`
	S         string            `json:"S,omitempty"`
	Keys      map[string]string `json:"keys,omitempty"`
	Ack       string            `json:"ack,omitempty"`
	Pending   string            `json:"pending,omitempty"`
	// amendment +w1h
	B          string `json:"B,omitempty"`
	WbPath     string `json:"wb_path,omitempty"`
	WtID       string `json:"wt_id,omitempty"`
	C3Pending  bool   `json:"c3_pending"`
	BothRoots  bool   `json:"both_roots"`
	Gate       bool   `json:"gate"`
	GateReason string `json:"gate_reason"`
	// the places the system facts read, so a caller can assert tool and program are on one tree
	Roots rootsJSON `json:"roots"`
}

type rootsJSON struct {
	GoChoir    string `json:"go_choir"`
	PGData     string `json:"pgdata"`
	StatePlace string `json:"state_place"`
	MountInfo  string `json:"mountinfo"`
	WPath      string `json:"w_path"`
	RoleDir    string `json:"role_dir"`
}

// announceRoots says on stderr, once per run of a mutating verb, which places differ from their defaults (so a run
// on a scratch tree is visible in its log). It refuses nothing.
func announceRoots(stderr io.Writer, c common, wPath string) {
	r := handoff.Roots{GoChoir: c.goChoir, PGData: c.pgData, StatePlace: c.statePlace, MountInfo: c.mountInfo}.Resolved()
	var parts []string
	add := func(name, v, def string) {
		if v != def {
			parts = append(parts, name+"="+v)
		}
	}
	add("go_choir", r.GoChoir, handoff.DefaultGoChoir)
	add("pgdata", r.PGData, handoff.DefaultPGData)
	add("state_place", r.StatePlace, handoff.DefaultStatePlace)
	add("mountinfo", r.MountInfo, handoff.DefaultMountInfo)
	add("role_dir", c.roleDir, handoff.DefaultRoleDir)
	add("w_path", wPath, "")
	if len(parts) > 0 {
		fmt.Fprintf(stderr, "choir-handoff: roots differ from the defaults: %s\n", strings.Join(parts, " "))
	}
}

func runStatus(args []string, c common, stdout, stderr io.Writer, d deps) int {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	fs.SetOutput(stderr)
	c.register(fs, true)
	asJSON := fs.Bool("json", false, "print one JSON object")
	gateOnly := fs.Bool("gate", false, "print one line, the gate predicate: exit 0 only when the two root copies say the subvolume layout is authoritative and not pending")
	requireHealthy := fs.Bool("require-healthy", false, "exit 10 when the file is readable but a copy is torn, absent or stale (the alert's question); without it a readable file is exit 0")
	if err := fs.Parse(args); err != nil {
		return exitUsage
	}
	if c.host == "" || fs.NArg() != 0 {
		fmt.Fprintln(stderr, "choir-handoff status: --host is required and no arguments are taken")
		return exitUsage
	}
	if *gateOnly && (*asJSON || *requireHealthy) {
		fmt.Fprintln(stderr, "choir-handoff status: --gate prints one line and takes neither --json nor --require-healthy")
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
	gate, gateWhy := r.Gate()
	if *gateOnly {
		if gate {
			fmt.Fprintf(stdout, "gate: true: %s\n", gateWhy)
			return exitOK
		}
		fmt.Fprintf(stdout, "gate: false: %s\n", gateWhy)
		if code := conditionExit(r.Condition); code != exitOK {
			return code
		}
		return exitGateFalse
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
		out := statusJSON{Readable: r.Condition == handoff.Readable, Host: c.host, Condition: string(r.Condition), Healthy: r.Healthy(), Copies: copies, Lock: lock, BothRoots: r.BothRoots(), Gate: gate, GateReason: gateWhy, Roots: statusRoots(c)}
		if r.H != nil {
			tok, ep := r.H.Token, r.H.Token
			h := r.H
			out.State, out.Token, out.Epoch, out.Layout, out.Sequence = string(h.State), &tok, &ep, h.Layout.String(), r.Seq
			out.AsideID, out.Names, out.WPath, out.PGRun = h.AsideID, h.Names, h.WPath, h.PGRun
			if len(h.Snapshots) > 0 {
				out.S0ID = h.Snapshots[0]
			}
			if len(h.Snapshots) > 1 {
				out.S1ID = h.Snapshots[1]
			}
			if len(h.Snapshots) > 2 {
				out.S2ID = h.Snapshots[2]
			}
			out.B, out.WbPath, out.WtID, out.C3Pending = h.B, h.WbPath, h.WtID, h.C3Pending
			out.ExtraSnap, out.S0, out.S1, out.W, out.S, out.Keys, out.Ack, out.Pending = h.ExtraSnaps, h.S0, h.S1, h.W, h.S, h.Keys, h.Ack, h.Pending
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
		if r.H != nil {
			fmt.Fprintf(stdout, "c3_pending=%v\n", r.H.C3Pending)
		}
		fmt.Fprintf(stdout, "both_roots=%v\ngate=%v\ngate_reason=%s\nhealthy=%v\nlock=%s\n", r.BothRoots(), gate, gateWhy, r.Healthy(), lock)
	}
	if r.Condition == handoff.Readable && *requireHealthy && !r.Healthy() {
		return exitStatusWarn
	}
	return conditionExit(r.Condition)
}

func statusRoots(c common) rootsJSON {
	r := handoff.Roots{GoChoir: c.goChoir, PGData: c.pgData, StatePlace: c.statePlace, MountInfo: c.mountInfo}.Resolved()
	return rootsJSON{GoChoir: r.GoChoir, PGData: r.PGData, StatePlace: r.StatePlace, MountInfo: r.MountInfo, WPath: c.wPath, RoleDir: c.roleDir}
}

// conditionExit is status's exit code for the reader's condition.
func conditionExit(c handoff.Condition) int {
	switch c {
	case handoff.Readable:
		return exitOK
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
	case handoff.Split:
		return exitSplit
	case handoff.OwnerRepair:
		return exitOwnerRepair
	}
	return exitRefused
}

// withLock takes the host's change lock for the whole run of an operation.
func withLock(c *common, stderr io.Writer, f func(*handoff.Lock) int) int {
	if c.lockHeld >= 0 { // the caller holds it: prove it, do not take it again
		l, err := handoff.LockFromDescriptor(c.lockHeld, c.lockFile)
		if err != nil {
			fmt.Fprintf(stderr, "choir-handoff: %v\n", err)
			return refusalCodes[handoff.RefusalReason(err)]
		}
		return f(l)
	}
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
		if r == nil {
			fmt.Fprintf(stdout, "%s: done\n", what)
		} else {
			fmt.Fprintf(stdout, "%s: done: %s\n", what, r.Describe())
		}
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

func runInit(args []string, c common, stdout, stderr io.Writer, d deps) int {
	c.stateDir = "" // init-home reads and writes no copy inside the state
	fs := flag.NewFlagSet("init-home", flag.ContinueOnError)
	fs.SetOutput(stderr)
	c.register(fs, false)
	epoch := fs.Int64("epoch", 0, "e: the epoch of home(e), at least 1; required")
	wPath := fs.String("w-path", c.wPath, "the state subvolume's fixed name under the file system's top level; required (CHOIR_HANDOFF_W_PATH)")
	place := fs.String("state-place", c.statePlace, "the state's place: nothing may be mounted there (CHOIR_HANDOFF_STATE_PLACE)")
	if err := fs.Parse(args); err != nil {
		return exitUsage
	}
	if c.host == "" || *wPath == "" || fs.NArg() != 0 {
		fmt.Fprintln(stderr, "choir-handoff init-home: --host and --w-path are required")
		return exitUsage
	}
	c.statePlace = *place
	announceRoots(stderr, c, *wPath)
	return withLock(&c, stderr, func(l *handoff.Lock) int {
		r, err := handoff.InitHome(c.store(d), l, d.facts(*wPath, *place, c.roleDir, c.roots()), *epoch)
		return finish(err, stdout, stderr, "init-home", r)
	})
}

func runRestore(args []string, c common, stdout, stderr io.Writer, d deps) int {
	fs := flag.NewFlagSet("restore-handoff", flag.ContinueOnError)
	fs.SetOutput(stderr)
	c.register(fs, false)
	wPath := fs.String("w-path", c.wPath, "the state subvolume's fixed name under the file system's top level; required (CHOIR_HANDOFF_W_PATH)")
	place := fs.String("state-place", c.statePlace, "the state's place (CHOIR_HANDOFF_STATE_PLACE): where W is mounted by the gate; the repair refuses unless the mount table and the subvolume's identity say that mount is the subvolume at --w-path")
	if err := fs.Parse(args); err != nil {
		return exitUsage
	}
	if c.host == "" || *wPath == "" || fs.NArg() != 0 {
		fmt.Fprintln(stderr, "choir-handoff restore-handoff: --host and --w-path are required")
		return exitUsage
	}
	c.stateDir = *place
	c.statePlace = *place
	announceRoots(stderr, c, *wPath)
	return withLock(&c, stderr, func(l *handoff.Lock) int {
		r, err := handoff.RestoreHandoff(c.store(d), l, d.facts(*wPath, *place, c.roleDir, c.roots()))
		return finish(err, stdout, stderr, "restore-handoff", r)
	})
}
