package handoff

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Claim is the claim file inside the state, `<state>/.choir-home.json`
// (scripts/choir-state-gate: {"schema":1,"site_id":...,"epoch":N,"phase":...}).
type Claim struct {
	Site  string
	Epoch int64
	Phase string
}

// ClaimFileName is the claim's name inside the state.
const ClaimFileName = ".choir-home.json"

// LeftMarkerName is the left marker's name in the role directory
// (scripts/choir-state-gate: <HSG_ROLE_DIR>/left.json, {"epoch":N}).
const LeftMarkerName = "left.json"

// Facts are the host facts the two repairs read (appendix A.1 and A.8). Each
// reading may fail; a reading that cannot be made refuses (4.5 item 12): the
// repairs treat an error as ReasonFactUnknown, never as false.
type Facts interface {
	// Inplace is A.8's `inplace`: every tree root of the table is a directory that is not empty, not
	// immutable and not a subvolume, every single-file record is a file without the immutable flag, each
	// of the two record names is a link to the directory its files live in, and no set-aside directory
	// exists. The string says what failed.
	Inplace() (bool, string, error)
	// SubvolumeAtWPath: a subvolume exists at the state subvolume's fixed name under the file system's
	// top level.
	SubvolumeAtWPath() (bool, error)
	// MountedAtStatePlace: anything is mounted at the state's place.
	MountedAtStatePlace() (bool, error)
	// Points is A.8's `points`: at each tree's name and at the two record names is a mount point or a
	// mount (read through the mount table, so it holds with W mounted or not).
	Points() (bool, string, error)
	// StateMount says what is mounted where the state's copy is read from, and whether it is W (see StateMount).
	StateMount() (StateMount, error)
	// SubvolAt is the identity of the subvolume whose root is at dir (an error when dir is not a subvolume root).
	SubvolAt(dir string) (SubvolInfo, error)
	// ClaimIn reads the claim inside the state mounted (privately or not) at dir.
	ClaimIn(dir string) (Claim, error)
	// LeftMarker reads the left marker in the role directory: its epoch and whether it exists.
	LeftMarker() (epoch int64, present bool, err error)
}

// StateMount is what the host says about the state subvolume W and the mount the copy inside the state is
// read from (the repair `restore-handoff` binds the one to the other; A.8 r0h).
type StateMount struct {
	Place          string // the mount point where W's subvolume is mounted; "" when it is mounted nowhere
	MountedUUID    string // the uuid of the subvolume mounted at Place
	WUUID          string // the uuid of the subvolume at w_path
	MountRW        bool   // the mount is read-write
	SubvolReadOnly bool   // the subvolume's read-only flag is set
	Received       bool   // the subvolume was received (a replica or a snapshot sent from elsewhere)
}

// ReadClaim reads <dir>/.choir-home.json.
func ReadClaim(dir string) (Claim, error) {
	data, err := os.ReadFile(filepath.Join(dir, ClaimFileName))
	if err != nil {
		return Claim{}, err
	}
	var c struct {
		Site  string `json:"site_id"`
		Epoch *int64 `json:"epoch"`
		Phase string `json:"phase"`
	}
	if err := json.Unmarshal(data, &c); err != nil {
		return Claim{}, fmt.Errorf("the claim does not parse: %w", err)
	}
	if c.Site == "" || c.Epoch == nil || c.Phase == "" {
		return Claim{}, fmt.Errorf("the claim lacks site_id, epoch or phase")
	}
	return Claim{Site: c.Site, Epoch: *c.Epoch, Phase: c.Phase}, nil
}

// ReadLeftMarker reads <roleDir>/left.json. Only a missing file in a
// traversable directory means "no left marker" (scripts/choir-state-gate).
func ReadLeftMarker(roleDir string) (int64, bool, error) {
	data, err := os.ReadFile(filepath.Join(roleDir, LeftMarkerName))
	if err != nil {
		if os.IsNotExist(err) {
			if _, serr := os.Stat(roleDir); serr != nil {
				return 0, false, serr
			}
			return 0, false, nil
		}
		return 0, false, err
	}
	var m struct {
		Epoch *int64 `json:"epoch"`
	}
	if err := json.Unmarshal(data, &m); err != nil || m.Epoch == nil {
		return 0, true, fmt.Errorf("the left marker does not parse as {epoch}")
	}
	return *m.Epoch, true, nil
}

// MountedAt reports whether mountinfo (the text of /proc/self/mountinfo)
// lists a mount at path. Fields: the fifth is the mount point; spaces in a
// path are escaped as \040.
func MountedAt(mountinfo, path string) bool {
	path = filepath.Clean(path)
	for _, line := range strings.Split(mountinfo, "\n") {
		f := strings.Fields(line)
		if len(f) < 5 {
			continue
		}
		mp := strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`).Replace(f[4])
		if filepath.Clean(mp) == path {
			return true
		}
	}
	return false
}

// MountRW reports whether the mount at path is read-write by its per-mount options (the sixth field of a
// mountinfo line). A path that is not mounted is false.
func MountRW(mountinfo, path string) bool {
	path = filepath.Clean(path)
	rw := false
	for _, line := range strings.Split(mountinfo, "\n") {
		f := strings.Fields(line)
		if len(f) < 6 {
			continue
		}
		mp := strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`).Replace(f[4])
		if filepath.Clean(mp) == path {
			rw = false // the last mount at a path is the one in force
			for _, o := range strings.Split(f[5], ",") {
				if o == "rw" {
					rw = true
				}
			}
		}
	}
	return rw
}
