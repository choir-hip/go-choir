// Package switchprog is station B6b of the planned home switch
// (docs/design/planned-home-switch-2026-12-06.md): the program the lead runs
// in window 2 with the owner present. It reads the durable facts of both
// hosts, calls homeswitch.Next (it never re-decides), performs the one action
// Next returns through the narrow interfaces of this file, and repeats.
//
// Every host effect is behind an interface so that the real implementation is
// a join (shipping's seeds, the host module's home fact, the controller's
// switch calls, the fence) and the program is tested on fakes that can fail at
// every call. The program writes a durable journal entry before each step's
// first side effect, resumes from facts and never from a step number, aborts
// before the point of no return and proves the starting state, and after the
// point of no return only repeats idempotent fix-forward steps. It never
// changes DNS, never touches mail routing and never deletes anything of the
// owner's: those are the owner's acts, and it stops and says what to do.
package switchprog

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/yusefmosiah/go-choir/internal/homeswitch"
)

// ErrUnreachable is what a host interface returns only when the host could not
// be reached at all (connection refused, timeout). Any other error is a
// failure to read or to act, and is never read as "unreachable" or as absence.
var ErrUnreachable = errors.New("host unreachable")

// Tri is a reading that may be unknown. Its zero value is Unknown, so a
// reading an implementer forgot to fill in cannot pass as "no": the program
// refuses on it (ToFacts). Every boolean of a reading is a Tri.
type Tri uint8

const (
	Unknown Tri = iota
	No
	Yes
)

// T is a known boolean.
func T(b bool) Tri {
	if b {
		return Yes
	}
	return No
}

func (t Tri) get(what string) (bool, error) {
	switch t {
	case Yes:
		return true, nil
	case No:
		return false, nil
	}
	return false, fmt.Errorf("%s is unknown: a reading that could not be made is an error, never a no", what)
}

// Ident names an attempt: the freeze record's id and the epoch of the claim it
// was taken from. The epoch advances on every abort (node B's claim goes to
// e+2), and the record id on every freeze. Every marker the program consumes
// and every journal entry that licenses anything carries it; one of another
// record, attempt or host pair is refused, never reused.
type Ident struct{ RecordID, Epoch int }

func (i Ident) zero() bool { return i == Ident{} }

// EpochReading is a left marker's epoch; Known false is "could not be read",
// and Known true with N 0 is "none".
type EpochReading struct {
	Known bool
	N     int
}

// None is a known absence of a left marker; At a known marker.
func None() EpochReading    { return EpochReading{Known: true} }
func At(n int) EpochReading { return EpochReading{Known: true, N: n} }

// ClaimState is what reading a claim file gave.
type ClaimState uint8

const (
	ClaimUnknown     ClaimState = iota // the read failed or was not made
	ClaimAbsent                        // the file does not exist
	ClaimUnparseable                   // it exists and is not a claim
	ClaimParsed
)

// Config holds the names the program needs; none is a switch.
type Config struct {
	SiteAName, SiteBName string // the site ids written in claims
	DeployUser           string // exists only on a home: must be gone on node B after S_B
	FollowUser           string // exists only on a site: must be gone on node A after S_A
	PublicNames          []string
	PreflightMaxAge      time.Duration // a preflight older than this does not start a run
	WarmupMaxAge         time.Duration
	MaxSkew              time.Duration // the largest difference allowed between this machine's clock and a host's
	MaxSteps             int           // actions per invocation, a bound against a loop without progress
}

// DefaultConfig is the conservative configuration: a preflight must be at most
// two hours old (the design runs it at T-60 min), the warm-up at most fifteen
// minutes (T-5 min), clocks within thirty seconds. PublicNames is empty and
// Validate refuses that: the join must name them.
func DefaultConfig() Config {
	return Config{
		SiteAName: "node-a", SiteBName: "node-b",
		DeployUser: "choir-deploy", FollowUser: "choir-follow",
		PreflightMaxAge: 2 * time.Hour, WarmupMaxAge: 15 * time.Minute, MaxSkew: 30 * time.Second, MaxSteps: 200,
	}
}

// Validate refuses a configuration that would let a check loop over nothing.
func (c Config) Validate() error {
	switch {
	case len(c.PublicNames) == 0:
		return errors.New("config: PublicNames is empty: the edge and DNS checks would pass over nothing")
	case c.SiteAName == "" || c.SiteBName == "" || c.SiteAName == c.SiteBName:
		return errors.New("config: the two site names must be set and differ")
	case c.DeployUser == "" || c.FollowUser == "":
		return errors.New("config: the deploy and follow users must be named")
	case c.PreflightMaxAge <= 0 || c.WarmupMaxAge <= 0 || c.MaxSkew <= 0:
		return errors.New("config: the ages and the skew bound must be positive")
	}
	seen := map[string]bool{}
	for _, n := range c.PublicNames {
		if n == "" || seen[n] {
			return errors.New("config: a public name is empty or repeated")
		}
		seen[n] = true
	}
	return nil
}

// ClaimReading is a claim file as read from a host.
type ClaimReading struct {
	State ClaimState
	Site  string
	Epoch int
	Phase string // home, quiesced, promoting
}

// HostReading is everything the program reads from one host.
//
// Contract for implementers: nothing is defaulted. A value that could not be
// read is returned as an error from Read (or as Unknown / a zero EpochReading
// / an empty string where the field says so), and the program then refuses.
// Fields marked "when a copy is present" may be left zero only when
// CopyPresent is No.
type HostReading struct {
	Identity     string    // a stable id of the host (its machine id); the pair is recorded at the freeze
	Now          time.Time // the host's clock, read in the same call
	CopyPresent  Tri
	Claim        ClaimReading // when a copy is present
	CopyWhole    Tri          // node A, when a copy is present: its parent is the pinned final, its content is whole
	ReadOnly     Tri
	Mounted      Tri
	StateHeld    Tri // some process holds the state open (fuser -m), asked with the state mounted or not
	Left         EpochReading
	BootToplevel string
	CurToplevel  string
	PG, Vmctl    Tri
	Others       Tri    // any other home unit or timer is active (the closure's own list)
	OthersStale  Tri    // node A: another home unit runs a binary from before the pointer sync
	PtrSynced    Tri    // node A: the service pointers resolve into the new system
	BootID       string // node B: required
	SitesKnown   Tri    // when a copy is present: whether SitesHome could be read with the database stopped
	SitesHome    string // who holds home in the copy's database ("" none); with the database stopped it comes from a sidecar inside the state written by adopt-home
	ContentRev   string // when a copy is present: the copy's revision identifier (subvolume generation)
	ContentID    string // when a copy is present: equal to its source's iff nothing was written since; must survive send|receive and snapshot
}

// Markers are node B's records under its role directory, each with the
// identity it was written under. A zero Ident is "the file does not exist".
// Stage is the one durable fact from which "node A is not past the point of no
// return" is positively provable: the freeze writes it as "pre", and the write
// that precedes the first state on node A (and so the point of no return)
// advances it to "promote-started". A missing stage is an error, not a "pre".
type Markers struct {
	StageID      Ident
	Stage        string // "pre" or "promote-started"
	AbortID      Ident
	HeadsID      Ident
	HeadsBootID  string
	FreezeFileOn Tri
}

const (
	StagePre            = "pre"
	StagePromoteStarted = "promote-started"
)

// FinalReading is the newest final snapshot on both sides (the one the shipping
// layer made last, not an earlier attempt's).
type FinalReading struct {
	OnB, OnA, PinB, PinA Tri
	Corrupt              Tri // a whole-check failed on either side
	Clean                Tri // PostgreSQL was shut down when it was taken
	ID                   string
	SourceRev            string
	BootID               string
	ContentID            string
	Claim                ClaimReading
	SitesHome            string
}

// ClaimWrite is a claim to write.
type ClaimWrite struct {
	Site  string
	Epoch int
	Phase string
}

// Host is the effects both hosts share. Every method is idempotent: doing it
// when it is already done succeeds and changes nothing. Each write is
// temp file, fsync, rename, fsync of the directory, read back. A method that
// is given the wrong host's name, an empty name or an unknown toplevel returns
// an error.
type Host interface {
	Read(ctx context.Context) (HostReading, error)
	WriteClaim(ctx context.Context, c ClaimWrite) error // node A's is written through the top-level mount while the state is unmounted
	WriteLeftMarker(ctx context.Context, epoch int) error
	SetReadOnly(ctx context.Context, ro bool) error
	Mount(ctx context.Context) error
	Unmount(ctx context.Context) error
	StopUnit(ctx context.Context, u homeswitch.Unit) error
	StartUnit(ctx context.Context, u homeswitch.Unit) error
	SetBootProfile(ctx context.Context, toplevel string) error
	Activate(ctx context.Context, toplevel string) error // switch-to-configuration switch
	// UserAbsent: whether the named user is gone (getent empty and no key file
	// remains). An error is "could not be checked".
	UserAbsent(ctx context.Context, name string) (bool, error)
}

// NodeB is node B's side: its role directory.
type NodeB interface {
	Host
	ReadMarkers(ctx context.Context) (Markers, error)
	WriteStage(ctx context.Context, id Ident, stage string) error // the freeze's "pre"
	WriteHeads(ctx context.Context, id Ident) error               // CHECKPOINT, read the heads in one read-only transaction, write heads.json
	WriteMark(ctx context.Context, id Ident) error                // advances the stage to promote-started; atomic; before any state on node A
	WriteAbortIntent(ctx context.Context, id Ident) error
	ClearAbortIntent(ctx context.Context, id Ident) error
	// ArchiveMarkers moves every marker of an earlier record (stage, abort,
	// heads) into an archive directory. It deletes nothing, and refuses a marker
	// whose id is at or above keep.
	ArchiveMarkers(ctx context.Context, keep Ident) error
	CredentialDigest(ctx context.Context) (string, error) // the one rotating credential that lives outside the state (U7)
}

// NodeA is node A's side.
type NodeA interface {
	Host
	// SnapshotState makes @state from the pinned final. finalID must be
	// non-empty, present and pinned on node A; the new subvolume's parent is
	// checked against it.
	SnapshotState(ctx context.Context, finalID string) error
	// DeleteState removes node A's @state. It refuses unless finalID is
	// non-empty and pinned on node A, the subvolume's parent is that final,
	// and nothing has it mounted or open.
	DeleteState(ctx context.Context, finalID string) error
	AdoptHome(ctx context.Context) error
	SyncServicePointers(ctx context.Context) error // the pointer sync, then every binary must resolve into the new system
	CredentialDigest(ctx context.Context) (string, error)
	CopyCredential(ctx context.Context) error
}

// Shipping is station B1 and B1b.
type Shipping interface {
	// ReadFinal returns the newest final (by creation), so an earlier attempt's
	// final is never the answer after a new one is made. It returns an error, not
	// a half answer, if node A drops while aReachable is true.
	ReadFinal(ctx context.Context, aReachable bool) (FinalReading, error)
	SnapshotFinal(ctx context.Context) error // on node B, pinned on creation
	PullFinal(ctx context.Context) error     // the final pass with the freeze override, pinned on receipt
	WarmUp(ctx context.Context) error        // the T-5 min pass
	SeedSource(ctx context.Context, finalID string) error
	SeedReplica(ctx context.Context, finalID string) error
	SeedsDone(ctx context.Context, finalID string) (bool, error)
}

// ComputersReading is the computers on node A: how many run of how many
// placed. Total 0 is an error, not "all running".
type ComputersReading struct{ Running, Total int }

// Controller is station B5: the computers.
type Controller interface {
	Running(ctx context.Context) (ComputersReading, error) // the kernel's view on node A
	StopAll(ctx context.Context) error                     // planned restart, left down
	// StartAll starts every computer under the home on `on`, the drill first,
	// and returns when all are ready or with an error.
	StartAll(ctx context.Context, on homeswitch.HostID) error
	VerifyAll(ctx context.Context) error // each ready, an append, a model call
}

// Fence is station B2b.
type Fence interface {
	// Admits returns an error when the unit's state cannot be read.
	Admits(ctx context.Context, on homeswitch.HostID, u homeswitch.Unit) (bool, error)
}

// FreezeRecord is what T-3 h writes on both hosts. Rev advances when the
// switch commit is rebased after a refused push (S', S'_A, S'_B); ID and Epoch
// never change with it, so the markers keep their identity.
type FreezeRecord struct {
	ID, Epoch, Rev           int
	AID, BID                 string // the host identities: the pair
	GA0, SA, GB0, SB         string // the four toplevels
	ABoot, ACur, BBoot, BCur string
	MainHead                 string
	SCommit                  string // the reviewed switch commit S
	At                       time.Time
}

func (r FreezeRecord) ident() Ident { return Ident{r.ID, r.Epoch} }
func (r FreezeRecord) pair() string { return r.AID + "|" + r.BID }

// Freeze is the freeze lock and main's state (B3, section 3.3).
type Freeze interface {
	FilePresent(ctx context.Context, on homeswitch.HostID) (bool, error)
	WriteFile(ctx context.Context, on homeswitch.HostID) error
	ReadRecord(ctx context.Context, on homeswitch.HostID) (*FreezeRecord, error) // nil with a nil error: none
	WriteRecord(ctx context.Context, on homeswitch.HostID, r FreezeRecord) error
	MainHead(ctx context.Context) (string, error)
	MainContains(ctx context.Context, commit string) (bool, error) // an error if the commit is unknown to the repository's view
	WorkflowDisabled(ctx context.Context) (bool, error)
}

// CheckID names the preconditions of section 4.2 and P16 of the remaining-path
// plan that need a host.
type CheckID string

const (
	P1  CheckID = "P1 state is one subvolume with no nested subvolume"
	P2  CheckID = "P2 ownership and modes of the state"
	P3  CheckID = "P3 toplevels, PostgreSQL package, selecting facts, ci.yml diff"
	P4  CheckID = "P4 shipping current, passes under 2 min"
	P5  CheckID = "P5 replica rehearsal under 6 h old"
	P6  CheckID = "P6 key manifest equal, activation's paths present on node A"
	P8  CheckID = "P8 no placement moving, recovering or stuck"
	P9  CheckID = "P9 node B holds no placement"
	P10 CheckID = "P10 node A memory"
	P11 CheckID = "P11 the byte model"
	P12 CheckID = "P12 certificates 35 days or more"
	P13 CheckID = "P13 reverse incremental passed (R0)"
	P15 CheckID = "P15 node A's private timers listed"
	P16 CheckID = "P16 fence audit says a home would start on node A; no service running"
)

// AllChecks is every host-backed precondition. P7 (freeze), P14 (the clock)
// and the facts half of P15 are the program's own.
var AllChecks = []CheckID{P1, P2, P3, P4, P5, P6, P8, P9, P10, P11, P12, P13, P15, P16}

// CheckResult is one precondition's answer. A check that could not be made is
// an error from Probe.Check; Known false is the same and refuses.
type CheckResult struct {
	Known  bool
	OK     bool
	Detail string
}

// Probe answers the host-backed preconditions.
type Probe interface {
	Check(ctx context.Context, id CheckID) (CheckResult, error)
}

// BusyListing is what is running that must not run beside the switch.
// Complete false means the listing could not be made (the deploy, the move or
// the snapshot send could be running unseen) and the program refuses.
type BusyListing struct {
	Complete bool
	Running  []string // "deploy", "move", "snapshot-send", "ci"
}

// Busy reports it.
type Busy interface {
	Running(ctx context.Context) (BusyListing, error)
}

// Scratch is W4 and W5: the checks on the final that touch nothing real.
type Scratch interface {
	CanRun(ctx context.Context) error // read-only: the namespaces and the room are there
	VerifyFinal(ctx context.Context, finalID string) error
	// AdoptHomeOnScratch creates, uses and removes its own scratch snapshot and
	// namespaces; it first removes any it left behind in a crashed invocation.
	AdoptHomeOnScratch(ctx context.Context, finalID string) error
}

// Edge is the check before W10.
type Edge interface {
	ResolveCheck(ctx context.Context, name string) error // off-host curl --resolve against node A: 200 and the expected certificate
}

// DNSAnswer is what the public resolvers say about one record type of a name.
type DNSAnswer struct {
	Known      bool // both resolvers answered
	Exists     bool // the record set is not empty
	AllAtNodeA bool // every record of it, at both resolvers, is node A's
}

// Resolver reads what two public resolvers answer.
type Resolver interface {
	Lookup(ctx context.Context, name, rtype string) (DNSAnswer, error) // rtype "A" or "AAAA"
}

// Build proves the no-op deploy (section 4.4).
type Build interface {
	NoopCheck(ctx context.Context, on homeswitch.HostID) error // building main gives that host's activated path
}

// Clock is injected so tests choose the time.
type Clock interface{ Now() time.Time }

// Locker is an exclusive lock by name; the second taker is refused, not queued.
// The command takes it before it opens the journal.
type Locker interface {
	Acquire(ctx context.Context, name string) (release func() error, err error)
}

// Deps is everything the program needs.
type Deps struct {
	Journal  Journal
	Locker   Locker
	Clock    Clock
	A        NodeA
	B        NodeB
	Ship     Shipping
	Ctl      Controller
	Fence    Fence
	Freeze   Freeze
	Probe    Probe
	Busy     Busy
	Scratch  Scratch
	Edge     Edge
	Resolver Resolver
	Build    Build
}
