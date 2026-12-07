// Package vmrecords is the one place that knows where the controller's own
// records live: the files vmctl keeps about the computers (the ownership
// registry, recovery conditions, the ring walk, the pending refresh set, the
// host guard's state, the retention manifest, the snapshot vault's roots, the
// destructive-act log, the cold-move receipts, a site's instruction state).
//
// They are written in the root of the VM state directory (VM_STATE_DIR), beside
// the computers' own directories, which hold the disk images. The records are
// durable state of the cloud; the images are not (docs/reference/
// HOME-STATE-LAYOUT.md). VMCTL_RECORDS_DIR names a directory for the records
// alone. Unset (or blank) the records stay where they have always been: in the
// state directory the caller passes. Set, every record is in that directory,
// and the caller's state directory holds none of them.
//
// Every path to a record is made here. The guard test (vmrecords_test.go) fails when
// Go code outside this package names a record: a string equal to a record's name, or
// ending in "/<name>", whether written whole, split across a concatenation ("ring-"+
// "walk.json"), through a package-level constant, or as consecutive literal arguments of
// a path-building call (Join(dir, "ring-walk", ".json")); and when a script (scripts/) or
// a nix file (nix/) names a record without also naming the records setting. Its limits,
// stated: a name built at run time from data (read from a file, assembled from a
// non-constant), a name in a language or a directory it does not scan (.github/, mobile/,
// docs/), test files (_test.go build their own fixtures), and a path written by a tool other
// than these are invisible to it. Constants are folded wherever they are declared (a function
// body too), by name alone, so two constants of one name in one package are over-approximated,
// never missed. In scripts and nix the setting only has to appear somewhere in the file (a
// comment would do); "receipts" and "cold-moves" are not scanned there because they are also
// a word and a URL path, and a script that reads either as a file also names destructive.jsonl
// or another record.
package vmrecords

import (
	"os"
	"path/filepath"
	"strings"
)

// EnvDir is the one setting. The directory must exist and be writable by
// vmctl; Ensure makes it.
const EnvDir = "VMCTL_RECORDS_DIR"

const (
	ownershipsName           = "ownerships.json"
	recoveryConditionsName   = "recovery-conditions.json"
	ringWalkName             = "ring-walk.json"
	ringWalkHistoryName      = "ring-walk-history.jsonl"
	deployRefreshPendingName = "deploy-refresh-pending.json"
	hostOpsStateName         = "host-ops-state.json"
	retentionManifestName    = "retention-manifest.jsonl"
	snapshotVaultRootsName   = "snapshot-vault-roots"
	receiptsDirName          = "receipts"
	destructiveReceiptsName  = "destructive.jsonl"
	coldMovesDirName         = "cold-moves"
	siteInstructionsName     = ".site-instructions.json"
	switchHoldName           = ".switch-hold.json"
	homeFirstStartName       = ".home-first-start.json"
)

// RecordNames lists every file or directory name this package places in the
// records directory (the guard test reads it). "receipts" is generic as a word, so the
// guard flags it only in a path-building call that also names a state directory.
func RecordNames() []string {
	return []string{ownershipsName, recoveryConditionsName, ringWalkName, ringWalkHistoryName,
		deployRefreshPendingName, hostOpsStateName, retentionManifestName, snapshotVaultRootsName,
		receiptsDirName, destructiveReceiptsName, coldMovesDirName, siteInstructionsName,
		switchHoldName, homeFirstStartName}
}

// Dir is the directory the records are in: VMCTL_RECORDS_DIR when it is set to
// something, otherwise stateDir (the caller's VM state directory).
func Dir(stateDir string) string {
	if v := strings.TrimSpace(os.Getenv(EnvDir)); v != "" {
		return v
	}
	return stateDir
}

// Ensure makes the records directory when VMCTL_RECORDS_DIR names one. With it
// unset it does nothing: the state directory is the caller's.
func Ensure() error {
	if v := strings.TrimSpace(os.Getenv(EnvDir)); v != "" {
		return os.MkdirAll(v, 0o750)
	}
	return nil
}

func in(stateDir string, parts ...string) string {
	return filepath.Join(append([]string{Dir(stateDir)}, parts...)...)
}

func Ownerships(stateDir string) string         { return in(stateDir, ownershipsName) }
func RecoveryConditions(stateDir string) string { return in(stateDir, recoveryConditionsName) }
func RingWalk(stateDir string) string           { return in(stateDir, ringWalkName) }
func RingWalkHistory(stateDir string) string    { return in(stateDir, ringWalkHistoryName) }
func DeployRefreshPending(stateDir string) string {
	return in(stateDir, deployRefreshPendingName)
}
func HostOpsState(stateDir string) string      { return in(stateDir, hostOpsStateName) }
func RetentionManifest(stateDir string) string { return in(stateDir, retentionManifestName) }
func SnapshotVaultRoots(stateDir string) string {
	return in(stateDir, snapshotVaultRootsName)
}
func DestructiveReceipts(stateDir string) string {
	return in(stateDir, receiptsDirName, destructiveReceiptsName)
}
func ColdMovesDir(stateDir string) string     { return in(stateDir, coldMovesDirName) }
func SiteInstructions(stateDir string) string { return in(stateDir, siteInstructionsName) }

// SwitchHold is home's hold for a planned switch (station B5): while it exists, home
// starts no computer. It is in the records directory, so it travels with the state.
func SwitchHold(stateDir string) string { return in(stateDir, switchHoldName) }

// HomeFirstStart is the marker of a home's first start on a host that was a site
// (station B5): it names the site state file the first start has been made for.
func HomeFirstStart(stateDir string) string { return in(stateDir, homeFirstStartName) }

// SiteInstructionsInStateDir is where a site's instruction state file is in a state
// directory that was NOT given a records directory: the place a site has always
// kept it. A site that never set VMCTL_RECORDS_DIR keeps it there, and the same host
// as a home with VMCTL_RECORDS_DIR set looks for it elsewhere (SiteInstructions);
// the first start of a home on a former site (station B5) looks in both.
func SiteInstructionsInStateDir(stateDir string) string {
	return filepath.Join(stateDir, siteInstructionsName)
}
