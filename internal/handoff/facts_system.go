package handoff

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/yusefmosiah/go-choir/internal/vmrecords"
)

// RecordLink is one of the two record names of A.8: under the old layout a
// symbolic link to the directory the records' files live in.
type RecordLink struct {
	Name   string
	Target string
}

// SystemFacts reads the host. It implements Facts for a Linux host with a
// btrfs state; on another platform every reading that needs the platform is an
// error, which refuses. Every path is a field so a scratch run and a test can
// point it at a scratch tree: the defaults (DefaultSystemFacts) are node B's
// layout as the state-move program's table names it.
type SystemFacts struct {
	Trees       []string     // tree roots (A.8 `inplace`): non-empty directories, not immutable, not subvolumes
	RecordFiles []string     // single-file records: files without the immutable flag, where they exist
	RecordLinks []RecordLink // the two record names
	AsideGlobs  []string     // set-aside directories that must not exist
	PointNames  []string     // names that must be a mount point or a mount (`points`)
	WPath       string       // where the state subvolume is read by node A's and the repairs' own mount (top level)
	StatePlace  string       // the state's place: nothing may be mounted there for init-home
	RoleDir     string       // the left marker's directory
	MountInfo   string       // /proc/self/mountinfo

	mountInfoText string // tests: the mount table
	infoFn        func(string) (SubvolInfo, error)
	subvolFn      func(string) (bool, error)
}

// DefaultSystemFacts is the tree table of the state-move program and A.8, with
// the paths that the design leaves to the host module (see
// docs/reference/HANDOFF-FILE.md, "What the design does not fix"): WPath and
// the record names' places are the caller's to set.
// The places the system facts read. An empty field is the production default, so a host that sets none reads
// exactly the paths it always did; a test points every one at a scratch tree and so reads nothing of the host's.
const (
	DefaultGoChoir    = "/var/lib/go-choir"
	DefaultPGData     = "/var/lib/postgresql/17"
	DefaultStatePlace = "/var/lib/choir-state"
	DefaultMountInfo  = "/proc/self/mountinfo"
)

// Roots are the settable places (flags and CHOIR_HANDOFF_* variables of choir-handoff).
type Roots struct {
	GoChoir    string // the go-choir state root: the trees, the single-file records and the two record names live under it
	PGData     string // the PostgreSQL data directory (a tree)
	StatePlace string // where W is mounted by the gate
	MountInfo  string // the mount table
}

// Resolved is the roots with every empty field replaced by its production default.
func (r Roots) Resolved() Roots {
	return Roots{GoChoir: or(r.GoChoir, DefaultGoChoir), PGData: or(r.PGData, DefaultPGData), StatePlace: or(r.StatePlace, DefaultStatePlace), MountInfo: or(r.MountInfo, DefaultMountInfo)}
}

func or(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

// DefaultSystemFacts reads the production places.
func DefaultSystemFacts() *SystemFacts { return NewSystemFacts(Roots{}) }

// NewSystemFacts is the facts for these roots (an empty one is the production default).
func NewSystemFacts(r Roots) *SystemFacts {
	gc := or(r.GoChoir, DefaultGoChoir)
	trees := []string{
		or(r.PGData, DefaultPGData),
		gc + "/platform-artifacts", gc + "/auth", gc + "/mail", gc + "/gateway", gc + "/front-importance",
		gc + "/vm-state/receipts", vmrecords.ColdMovesDir(gc + "/vm-state"),
	}
	links := []RecordLink{
		{Name: gc + "/gateway-files", Target: gc},
		{Name: gc + "/vm-state/vmctl-records", Target: gc + "/vm-state"},
	}
	names := append([]string(nil), trees...)
	for _, l := range links {
		names = append(names, l.Name)
	}
	return &SystemFacts{
		Trees:       trees,
		RecordFiles: []string{gc + "/gateway-identities.json", gc + "/anthropic-relay-spend.json", gc + "/paid-spend.json"},
		RecordLinks: links,
		AsideGlobs:  []string{gc + "/../.choir-aside-*", gc + "/.choir-aside-*"},
		PointNames:  names,
		StatePlace:  or(r.StatePlace, DefaultStatePlace),
		RoleDir:     DefaultRoleDir,
		MountInfo:   or(r.MountInfo, DefaultMountInfo),
	}
}

func (f *SystemFacts) mountinfo() (string, error) {
	if f.mountInfoText != "" {
		return f.mountInfoText, nil
	}
	b, err := os.ReadFile(f.MountInfo)
	if err != nil {
		return "", fmt.Errorf("the mount table: %w", err)
	}
	return string(b), nil
}

// Inplace is A.8's `inplace`.
func (f *SystemFacts) Inplace() (bool, string, error) {
	for _, t := range f.Trees {
		fi, err := os.Lstat(t)
		if err != nil {
			return false, "", fmt.Errorf("%s: %w", t, err)
		}
		if !fi.IsDir() {
			return false, t + " is not a real directory", nil
		}
		ents, err := os.ReadDir(t)
		if err != nil {
			return false, "", fmt.Errorf("list %s: %w", t, err)
		}
		if len(ents) == 0 {
			return false, t + " is empty", nil
		}
		imm, err := isImmutable(t)
		if err != nil {
			return false, "", fmt.Errorf("flags of %s: %w", t, err)
		}
		if imm {
			return false, t + " is immutable", nil
		}
		sub, err := isSubvolume(t)
		if err != nil {
			return false, "", fmt.Errorf("%s: %w", t, err)
		}
		if sub {
			return false, t + " is a subvolume", nil
		}
	}
	for _, p := range f.RecordFiles {
		fi, err := os.Lstat(p)
		if err != nil {
			if os.IsNotExist(err) {
				continue // a single-file record that does not exist yet
			}
			return false, "", fmt.Errorf("%s: %w", p, err)
		}
		if !fi.Mode().IsRegular() {
			return false, p + " is not a regular file", nil
		}
		imm, err := isImmutable(p)
		if err != nil {
			return false, "", fmt.Errorf("flags of %s: %w", p, err)
		}
		if imm {
			return false, p + " is immutable (a tombstone)", nil
		}
	}
	for _, l := range f.RecordLinks {
		fi, err := os.Lstat(l.Name)
		if err != nil {
			return false, "", fmt.Errorf("%s: %w", l.Name, err)
		}
		if fi.Mode()&os.ModeSymlink == 0 {
			return false, l.Name + " is not a link", nil
		}
		dest, err := filepath.EvalSymlinks(l.Name)
		if err != nil {
			return false, "", fmt.Errorf("%s: %w", l.Name, err)
		}
		want, err := filepath.EvalSymlinks(l.Target)
		if err != nil {
			return false, "", fmt.Errorf("%s: %w", l.Target, err)
		}
		if dest != want {
			return false, l.Name + " does not point at " + l.Target, nil
		}
	}
	for _, g := range f.AsideGlobs {
		m, err := filepath.Glob(g)
		if err != nil {
			return false, "", err
		}
		if len(m) > 0 {
			return false, "a set-aside directory exists: " + m[0], nil
		}
	}
	return true, "", nil
}

// SubvolumeAtWPath reports a subvolume at WPath. An unset WPath is an error:
// it is not guessed.
func (f *SystemFacts) SubvolumeAtWPath() (bool, error) {
	if f.WPath == "" {
		return false, fmt.Errorf("no w_path was given")
	}
	if _, err := os.Lstat(f.WPath); err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	return isSubvolume(f.WPath)
}

// MountedAtStatePlace reads the mount table.
func (f *SystemFacts) MountedAtStatePlace() (bool, error) {
	mi, err := f.mountinfo()
	if err != nil {
		return false, err
	}
	return MountedAt(mi, f.StatePlace), nil
}

// Points is A.8's `points`: each name is a mount (in the mount table) or a
// mount point (an empty immutable directory, or an empty immutable file for a
// tombstone).
func (f *SystemFacts) Points() (bool, string, error) {
	mi, err := f.mountinfo()
	if err != nil {
		return false, "", err
	}
	for _, n := range f.PointNames {
		if MountedAt(mi, n) {
			continue
		}
		fi, err := os.Lstat(n)
		if err != nil {
			return false, "", fmt.Errorf("%s: %w", n, err)
		}
		imm, err := isImmutable(n)
		if err != nil {
			return false, "", fmt.Errorf("flags of %s: %w", n, err)
		}
		if !imm {
			return false, n + " is neither mounted nor an immutable mount point", nil
		}
		if fi.IsDir() {
			ents, err := os.ReadDir(n)
			if err != nil {
				return false, "", fmt.Errorf("list %s: %w", n, err)
			}
			if len(ents) > 0 {
				return false, n + " is an immutable directory that is not empty", nil
			}
		}
	}
	return true, "", nil
}

func (f *SystemFacts) ClaimIn(dir string) (Claim, error) { return ReadClaim(dir) }

func (f *SystemFacts) LeftMarker() (int64, bool, error) { return ReadLeftMarker(f.RoleDir) }

// StateMount reads the mount table and the identity of the subvolume at WPath and of the one mounted at
// StatePlace (btrfs; Linux only, an error elsewhere). W's own uuid, its read-only flag and whether it was
// received come from the file system (BTRFS_IOC_GET_SUBVOL_INFO), never from a name or a file.
func (f *SystemFacts) StateMount() (StateMount, error) {
	if f.WPath == "" {
		return StateMount{}, fmt.Errorf("no w_path was given")
	}
	isSub, info := f.subvolFn, f.infoFn
	if isSub == nil {
		isSub = isSubvolume
	}
	if info == nil {
		info = subvolInfo
	}
	w, err := f.infoOfRoot(f.WPath, isSub, info)
	if err != nil {
		if os.IsNotExist(err) {
			return StateMount{}, nil // no subvolume at the state's name
		}
		return StateMount{}, fmt.Errorf("the subvolume at %s: %w", f.WPath, err)
	}
	mi, err := f.mountinfo()
	if err != nil {
		return StateMount{}, err
	}
	out := StateMount{WUUID: w.UUID}
	if !MountedAt(mi, f.StatePlace) {
		return out, nil
	}
	m, err := f.infoOfRoot(f.StatePlace, isSub, info)
	if err != nil {
		return StateMount{}, fmt.Errorf("the subvolume mounted at %s: %w", f.StatePlace, err)
	}
	out.Place, out.MountedUUID = f.StatePlace, m.UUID
	out.MountRW = MountRW(mi, f.StatePlace)
	out.SubvolReadOnly, out.Received = m.ReadOnly, m.Received
	return out, nil
}

// SubvolInfo is what the file system says about a subvolume.
type SubvolInfo struct {
	UUID     string
	ReadOnly bool
	Received bool
}

// infoOfRoot is the identity of the subvolume whose ROOT is at path: a plain directory inside a subvolume would
// answer with the containing subvolume's identity, so the path must be a subvolume root (inode 256).
func (f *SystemFacts) infoOfRoot(path string, isSub func(string) (bool, error), info func(string) (SubvolInfo, error)) (SubvolInfo, error) {
	if _, err := os.Lstat(path); err != nil && f.infoFn == nil {
		return SubvolInfo{}, err
	}
	ok, err := isSub(path)
	if err != nil {
		return SubvolInfo{}, err
	}
	if !ok {
		return SubvolInfo{}, fmt.Errorf("%s is not the root of a subvolume", path)
	}
	return info(path)
}

// SubvolAt is the identity of the subvolume whose root is at dir (the repairs and the verbs bind a directory the
// caller names to the subvolume the file records).
func (f *SystemFacts) SubvolAt(dir string) (SubvolInfo, error) {
	isSub, info := f.subvolFn, f.infoFn
	if isSub == nil {
		isSub = isSubvolume
	}
	if info == nil {
		info = subvolInfo
	}
	return f.infoOfRoot(dir, isSub, info)
}
