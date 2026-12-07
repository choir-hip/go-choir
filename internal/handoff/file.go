package handoff

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strconv"
)

// FormatVersion is the format of a copy. A copy of another version is not
// whole for this build (it is reported "unsupported", never repaired over).
//
// Version 2: fields b, wb_path, wt_id and c3_pending were added and wgen removed (amendment +w1h). A build of one
// version reads a copy of the other as "unsupported", never as torn, and never rewrites it.
const FormatVersion = 2

// File is what a handoff copy holds (4.2, 4.3, A.1, A.8): the host it is for,
// the state and token, the layout, and the names and objects the operation in
// progress journalled before it made them.
type File struct {
	Host   string `json:"host"`
	State  State  `json:"state"`
	Token  int64  `json:"token"`
	Layout Layout `json:"layout,omitempty"`

	// objects (4.2); every one is named by a durable write before it is made
	S           string `json:"s,omitempty"`            // the state subvolume's uuid
	FinalID     string `json:"final_id,omitempty"`     // minted by shipping, created by s5
	F           string `json:"f,omitempty"`            // the final's uuid
	R           string `json:"r,omitempty"`            // node A's received copy
	W           string `json:"w,omitempty"`            // node A's writable state, or window 1's W
	B           string `json:"b,omitempty"`            // the building subvolume's uuid (m5); W is its read-only snapshot
	WbPath      string `json:"wb_path,omitempty"`      // B's path under the top level, named at m0
	WtID        string `json:"wt_id,omitempty"`        // the writable snapshot Wt's id, named at m0
	WPath       string `json:"w_path,omitempty"`       // the subvolume's path under the file system's top level
	PGRun       string `json:"pg_run,omitempty"`       // the private server's run directory
	HomeClosure string `json:"home_closure,omitempty"` // node A's home system
	SiteClosure string `json:"site_closure,omitempty"` // node B's site system
	C3Pending   bool   `json:"c3_pending,omitempty"`   // the third copy may be behind the roots: written by every deferred write, cleared by m12b and x5
	Cur0        string `json:"cur0,omitempty"`
	Prof0       string `json:"prof0,omitempty"`
	Switched    bool   `json:"switched,omitempty"`  // d1c
	Activated   bool   `json:"activated,omitempty"` // k7c

	// window 1 (A.8)
	S0         string            `json:"s0,omitempty"` // the read-only snapshot S0 (uuid), after m4
	S1         string            `json:"s1,omitempty"` // S1, after m11
	Pending    string            `json:"pending_digest,omitempty"`
	ExtraSnaps []string          `json:"extra_snaps,omitempty"` // m15's snapshot ids, written before the snapshot is made
	AsideID    string            `json:"aside_id,omitempty"`
	Names      []string          `json:"names,omitempty"`     // the journalled name set
	Snapshots  []string          `json:"snapshots,omitempty"` // snapshot ids, a sequence (s0_id, s1_id, s2_id, then m15's)
	Keys       map[string]string `json:"keys,omitempty"`      // digests of the key files (m8)
	Ack        string            `json:"acknowledged_digest,omitempty"`

	// the records an operation stored, by kind (4.3)
	Records map[string]json.RawMessage `json:"records,omitempty"`
}

// Clone is a deep copy.
func (f File) Clone() File {
	g := f
	g.Names = append([]string(nil), f.Names...)
	g.Snapshots = append([]string(nil), f.Snapshots...)
	g.ExtraSnaps = append([]string(nil), f.ExtraSnaps...)
	if f.Keys != nil {
		g.Keys = make(map[string]string, len(f.Keys))
		for k, v := range f.Keys {
			g.Keys[k] = v
		}
	}
	if f.Records != nil {
		g.Records = make(map[string]json.RawMessage, len(f.Records))
		for k, v := range f.Records {
			g.Records[k] = append(json.RawMessage(nil), v...)
		}
	}
	return g
}

// Validate is the file's own invariants: what no copy may violate whatever
// wrote it. A copy that violates one is not whole.
func (f *File) Validate() error {
	if f.Host == "" {
		return refuse(ReasonInvalidFile, "no host")
	}
	if !f.State.Valid() {
		return refuse(ReasonInvalidFile, "unknown state %q", string(f.State))
	}
	if f.Token < 0 {
		return refuse(ReasonInvalidFile, "negative token %d", f.Token)
	}
	switch f.Layout {
	case LayoutNone, LayoutDirs, LayoutSubvol:
	default:
		return refuse(ReasonInvalidFile, "unknown layout %q", string(f.Layout))
	}
	// The layout property (A.8): the old layout is named only where a writer could run on it or the move is
	// in progress; relaid is past the commit.
	if f.Layout == LayoutDirs {
		switch f.State {
		case StateHome, StateMoving, StateUnmoving:
		default:
			return refuse(ReasonInvalidFile, "layout dirs in state %s", f.State)
		}
	}
	if f.C3Pending && f.State != StateMoving && f.State != StateUnmoving && f.State != StateRelaid {
		return refuse(ReasonInvalidFile, "c3_pending in state %s", f.State)
	}
	switch f.State {
	case StateMoving, StateUnmoving:
		if f.Layout != LayoutDirs {
			return refuse(ReasonInvalidFile, "state %s with layout %s", f.State, f.Layout)
		}
	case StateRelaid:
		if f.Layout != LayoutSubvol {
			return refuse(ReasonInvalidFile, "state relaid with layout %s", f.Layout)
		}
	case StateHome:
		if f.Layout == LayoutNone {
			return refuse(ReasonInvalidFile, "home with no layout")
		}
	}
	return nil
}

// envelope is the bytes of one copy. The sequence number comes first and the
// checksum last, so a cut anywhere (head, body, or tail) leaves a copy that
// does not verify. The checksum covers the format, the sequence and the body
// bytes exactly as written.
type envelope struct {
	Format   int             `json:"format"`
	Sequence uint64          `json:"sequence"`
	Body     json.RawMessage `json:"body"`
	SHA256   string          `json:"sha256"`
}

func checksum(format int, seq uint64, body []byte) string {
	h := sha256.New()
	h.Write([]byte(strconv.Itoa(format)))
	h.Write([]byte{'\n'})
	h.Write([]byte(strconv.FormatUint(seq, 10)))
	h.Write([]byte{'\n'})
	h.Write(body)
	return hex.EncodeToString(h.Sum(nil))
}

// Encode is the bytes of a copy with this sequence number.
// maxSequence is not a sequence: a copy carries 1 to maxSequence-1 (a restore writes the sequence plus one).
const maxSequence = ^uint64(0)

func Encode(f File, seq uint64) ([]byte, error) {
	if seq == 0 || seq >= maxSequence {
		return nil, refuse(ReasonInvalidFile, "sequence %d", seq)
	}
	if err := f.Validate(); err != nil {
		return nil, err
	}
	body, err := json.Marshal(f)
	if err != nil {
		return nil, err
	}
	// written by hand, in this order, so the field order is the one the shell readers rely on
	var b bytes.Buffer
	fmt.Fprintf(&b, "{\"format\":%d,\"sequence\":%d,\"body\":", FormatVersion, seq)
	b.Write(body)
	fmt.Fprintf(&b, ",\"sha256\":%q}\n", checksum(FormatVersion, seq, body))
	return b.Bytes(), nil
}

// CopyState is the health of one copy.
type CopyState string

const (
	CopyWhole       CopyState = "whole"
	CopyAbsent      CopyState = "absent"
	CopyTorn        CopyState = "torn"        // present, unparsable or failing its checksum or invariants
	CopyUnsupported CopyState = "unsupported" // a whole copy of another format version
)

// Decode reads one copy. It returns CopyWhole with the file and its sequence,
// or the reason it is not whole.
func Decode(data []byte) (f File, seq uint64, st CopyState, err error) {
	if len(data) == 0 {
		return f, 0, CopyTorn, fmt.Errorf("empty")
	}
	var env envelope
	if e := json.Unmarshal(data, &env); e != nil {
		return f, 0, CopyTorn, fmt.Errorf("unparsable: %v", e)
	}
	if env.SHA256 == "" || env.Body == nil {
		return f, 0, CopyTorn, fmt.Errorf("no checksum or body")
	}
	if env.SHA256 != checksum(env.Format, env.Sequence, env.Body) {
		return f, 0, CopyTorn, fmt.Errorf("checksum mismatch")
	}
	if env.Sequence == 0 || env.Sequence >= maxSequence {
		return f, 0, CopyTorn, fmt.Errorf("sequence %d", env.Sequence)
	}
	if env.Format != FormatVersion {
		return f, env.Sequence, CopyUnsupported, fmt.Errorf("format %d", env.Format)
	}
	dec := json.NewDecoder(bytes.NewReader(env.Body))
	dec.DisallowUnknownFields()
	if e := dec.Decode(&f); e != nil {
		return File{}, 0, CopyTorn, fmt.Errorf("body: %v", e)
	}
	if e := f.Validate(); e != nil {
		return File{}, 0, CopyTorn, e
	}
	return f, env.Sequence, CopyWhole, nil
}
