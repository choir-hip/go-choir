package servicecontract

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"sort"
	"strconv"
	"strings"
)

const (
	MinServiceVCPU, MaxServiceVCPU       = 1, 8
	MinServiceMemMiB, MaxServiceMemMiB   = 128, 8192
	MinServiceDiskGiB, MaxServiceDiskGiB = 1, 256
	MinServiceGuestPort                  = 1024 // unprivileged; default 8085
	MaxServiceGuestPort                  = 65535
	DefaultServiceGuestPort              = 8085
	ServiceVMMOverheadMiB                = 64 // charged to the budget beside MemMiB
)

// ServiceLaunch is what home asks a host to run. It is the catalog entry as
// home resolved it for one placement and is the body of a service start. It
// carries NO VM id (derived), NO path, NO secret (revision 7: the SITE's
// ceiling names the secrets of a service; a launch that names one is refused by
// the strict decoder), NO credential and NO site (the verified instruction
// names the site).
type ServiceLaunch struct {
	Name        string              `json:"name"`                   // ServiceNameRE; the VM id and directory derive from it
	ImageID     string              `json:"image_id"`               // ReleaseIDRE; the site must hold it AND it must be built for Name
	VCPU        int                 `json:"vcpu"`                   // MinServiceVCPU..MaxServiceVCPU, and <= the site's ceiling
	MemMiB      int                 `json:"mem_mib"`                // bounds above, and <= the site's ceiling
	DiskGiB     int                 `json:"disk_gib"`               // bounds above, <= ceiling, and EQUAL to an existing image's size (disk_shrink: slice 1 neither shrinks nor grows)
	GuestPort   int                 `json:"guest_port"`             // MinServiceGuestPort..MaxServiceGuestPort; /health answers here
	Reach       ServiceReach        `json:"reach"`                  // revision 7: see ServiceReach.Validate; the site's ceiling must grant it (ServiceReach.Within)
	HTTPIngress *ServiceHTTPIngress `json:"http_ingress,omitempty"` // optional S7 inbound HTTP serving port + host loopback forwarder
}

// ServiceHTTPIngress declares an optional inbound HTTP serving port for a
// service VM, distinct from the health GuestPort. On the host, vmmanager binds
// a loopback-only forwarder at 127.0.0.1:<HostPort> -> <guestIP>:<GuestPort>
// and the service tap admits established TCP replies from sport GuestPort.
type ServiceHTTPIngress struct {
	GuestPort int `json:"guest_port"` // MinServiceGuestPort..MaxServiceGuestPort; must != ServiceLaunch.GuestPort
	HostPort  int `json:"host_port"`  // MinServiceGuestPort..MaxServiceGuestPort; loopback 127.0.0.1:<HostPort> only
}

// Validate checks port bounds and, when healthGuestPort > 0, refuses collision
// with the health responder port.
func (h *ServiceHTTPIngress) Validate(healthGuestPort int) error {
	if h == nil {
		return nil
	}
	if h.GuestPort < MinServiceGuestPort || h.GuestPort > MaxServiceGuestPort {
		return Refuse(CodeInvalidLaunch, "http_ingress.guest_port %d is outside %d..%d", h.GuestPort, MinServiceGuestPort, MaxServiceGuestPort)
	}
	if healthGuestPort > 0 && h.GuestPort == healthGuestPort {
		return Refuse(CodeInvalidLaunch, "http_ingress.guest_port %d collides with health guest_port %d", h.GuestPort, healthGuestPort)
	}
	if h.HostPort < MinServiceGuestPort || h.HostPort > MaxServiceGuestPort {
		return Refuse(CodeInvalidLaunch, "http_ingress.host_port %d is outside %d..%d", h.HostPort, MinServiceGuestPort, MaxServiceGuestPort)
	}
	return nil
}

// Clone returns a copy of h, or nil when h is nil.
func (h *ServiceHTTPIngress) Clone() *ServiceHTTPIngress {
	if h == nil {
		return nil
	}
	cp := *h
	return &cp
}

// Equal reports whether h and other declare the exact same ingress (including both nil).
func (h *ServiceHTTPIngress) Equal(other *ServiceHTTPIngress) bool {
	if h == nil || other == nil {
		return h == other
	}
	return h.GuestPort == other.GuestPort && h.HostPort == other.HostPort
}

// ServiceReach names destination classes a service may reach (revision 7).
// The type is unchanged since slice 1; what changed is which values are
// accepted, anywhere: home's catalog validation, the site's StartService and
// the manager. HostPorts is a later, additive change (after plan U5).
type ServiceReach struct {
	DNS       bool  `json:"dns,omitempty"`        // TCP and UDP port 53 forwarded to public addresses (no resolver on the host)
	PublicTCP []int `json:"public_tcp,omitempty"` // only 80 and 443; sorted, unique
	PublicUDP []int `json:"public_udp,omitempty"` // must be empty in revision 7
	HostTCP   []int `json:"host_tcp,omitempty"`   // only 8082 (home proxy, when a service runs on home); sorted, unique
}

// IsZero reports the zero reach: nothing. An empty non-nil list is zero.
func (r ServiceReach) IsZero() bool {
	return !r.DNS && len(r.PublicTCP) == 0 && len(r.PublicUDP) == 0 && len(r.HostTCP) == 0
}

// Validate refuses, as reach_not_supported, a reach this revision does not
// carry: any public_udp, a public TCP port other than 80 or 443, a host TCP
// port other than 8082 (home proxy), a repeat, or a list that is not sorted.
// The zero value is valid. D-W3: widening the accepted ports is a contract
// change with its own review.
func (r ServiceReach) Validate() error {
	if len(r.PublicUDP) != 0 {
		return Refuse(CodeReachNotSupported, "public_udp is not supported: it must be empty")
	}
	prev := 0
	for _, p := range r.PublicTCP {
		if p != 80 && p != 443 {
			return Refuse(CodeReachNotSupported, "public_tcp port %d is not supported: only 80 and 443", p)
		}
		if p <= prev {
			return Refuse(CodeReachNotSupported, "public_tcp must be sorted and unique")
		}
		prev = p
	}
	prev = 0
	for _, p := range r.HostTCP {
		if p != 8082 {
			return Refuse(CodeReachNotSupported, "host_tcp port %d is not supported: only 8082", p)
		}
		if p <= prev {
			return Refuse(CodeReachNotSupported, "host_tcp must be sorted and unique")
		}
		prev = p
	}
	return nil
}

// Within reports whether r asks nothing the ceiling c does not grant: DNS
// needs c.DNS, and every port of r's lists is in c's. The zero reach is within
// every ceiling. It does not validate either side.
func (r ServiceReach) Within(c ServiceReach) bool {
	if r.DNS && !c.DNS {
		return false
	}
	return subsetInts(r.PublicTCP, c.PublicTCP) && subsetInts(r.PublicUDP, c.PublicUDP) && subsetInts(r.HostTCP, c.HostTCP)
}

func subsetInts(a, of []int) bool {
	for _, x := range a {
		found := false
		for _, y := range of {
			if x == y {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

// Validate checks every field (name, image, bounds, then reach, in that
// order) and returns a typed refusal (invalid_launch, reach_not_supported).
// It never touches the filesystem.
func (l ServiceLaunch) Validate() error {
	if err := checkName(l.Name); err != nil {
		return err
	}
	if !ReleaseIDRE.MatchString(l.ImageID) {
		return Refuse(CodeInvalidLaunch, "image_id %q is not a 32-character release id", clip(l.ImageID))
	}
	for _, b := range []struct {
		what      string
		v, lo, hi int
	}{
		{"vcpu", l.VCPU, MinServiceVCPU, MaxServiceVCPU},
		{"mem_mib", l.MemMiB, MinServiceMemMiB, MaxServiceMemMiB},
		{"disk_gib", l.DiskGiB, MinServiceDiskGiB, MaxServiceDiskGiB},
		{"guest_port", l.GuestPort, MinServiceGuestPort, MaxServiceGuestPort},
	} {
		if b.v < b.lo || b.v > b.hi {
			return Refuse(CodeInvalidLaunch, "%s %d is outside %d..%d", b.what, b.v, b.lo, b.hi)
		}
	}
	if err := l.HTTPIngress.Validate(l.GuestPort); err != nil {
		return err
	}
	return l.Reach.Validate()
}

// digestVersion is the first line of the canonical encoding: a change of the
// encoding is a change of this string, never a silent re-hash.
const digestVersion = "choir-service-launch-v1\n"

// Digest is the lowercase hex SHA-256 of the canonical encoding of the
// launch: digestVersion, then the JSON of the fields in declared order with
// the reach lists sorted and nil and empty lists alike omitted. The canonical
// bytes come from this typed struct, never from a request's bytes, so key
// order and unknown fields in a request cannot reach it (the strict decoder
// refuses the latter). HostController.StartService records it; a start at
// the same epochs with another digest is a typed 409 launch_digest_mismatch.
//
// Any new field of ServiceLaunch or ServiceReach without omitempty changes
// every digest: bump digestVersion in the same change. TestDigestGolden pins
// two digests so that this is checked, not remembered. A list is sorted but
// not de-duplicated here: ServiceReach.Validate refuses duplicates and
// an unsorted list, so a valid launch has one canonical form.
func (l ServiceLaunch) Digest() string {
	c := l
	c.HTTPIngress = l.HTTPIngress.Clone()
	c.Reach = ServiceReach{
		DNS:       l.Reach.DNS,
		PublicTCP: sortedCopy(l.Reach.PublicTCP),
		PublicUDP: sortedCopy(l.Reach.PublicUDP),
		HostTCP:   sortedCopy(l.Reach.HostTCP),
	}
	raw, err := json.Marshal(c) // a struct of strings and ints cannot fail
	if err != nil {
		panic("servicecontract: marshal launch: " + err.Error())
	}
	sum := sha256.Sum256(append([]byte(digestVersion), raw...))
	return hex.EncodeToString(sum[:])
}

func sortedCopy(in []int) []int {
	if len(in) == 0 {
		return nil
	}
	out := append([]int(nil), in...)
	sort.Ints(out)
	return out
}

// ServiceStartSpec is the body of POST /internal/site/service/start. The
// instruction's ComputerID MUST be ServiceID(Launch.Name); its PlacementEpoch
// is THE placement epoch of the request (the body carries none: one
// authority, the signed instruction).
type ServiceStartSpec struct {
	Launch    ServiceLaunch `json:"launch"`
	BootEpoch int64         `json:"boot_epoch"` // > 0; the site reserves it; another held value is boot_epoch_held
	// Restart: the start half of a planned restart or of a recovery. Valid only
	// when the site's own record shows a boot at this placement epoch that is
	// proven down with no stop floor in force (the state machine, I0.14).
	Restart bool `json:"restart,omitempty"`
	// ReplacesBootEpoch is the boot being replaced: required (> 0) exactly when
	// Restart is true, and must equal the record's BootEpoch.
	ReplacesBootEpoch int64 `json:"replaces_boot_epoch,omitempty"`
}

// Validate checks the launch, BootEpoch > 0, and ReplacesBootEpoch > 0 iff
// Restart (and below BootEpoch: the replacing boot is a later one).
func (s ServiceStartSpec) Validate() error {
	if err := s.Launch.Validate(); err != nil {
		return err
	}
	if s.BootEpoch < 1 {
		return Refuse(CodeInvalidLaunch, "boot_epoch %d must be at least 1", s.BootEpoch)
	}
	if s.Restart != (s.ReplacesBootEpoch > 0) || s.ReplacesBootEpoch < 0 {
		return Refuse(CodeInvalidLaunch, "replaces_boot_epoch is required (> 0) exactly when restart is true")
	}
	if s.Restart && s.ReplacesBootEpoch >= s.BootEpoch {
		return Refuse(CodeInvalidLaunch, "replaces_boot_epoch %d must be below boot_epoch %d", s.ReplacesBootEpoch, s.BootEpoch)
	}
	return nil
}

// CheckInstruction compares the spec with the verified instruction's id,
// before anything in the spec is read. Not a service id: wrong_kind. A service
// id that is not this launch's: principal_vm_mismatch.
func (s ServiceStartSpec) CheckInstruction(computerID string) error {
	return checkBodyName(computerID, s.Launch.Name)
}

func checkBodyName(computerID, name string) error {
	if !IsServiceID(computerID) {
		return Refuse(CodeWrongKind, "a service call needs a service id")
	}
	want, err := ServiceID(name)
	if err != nil || computerID != want {
		return Refuse(CodePrincipalVMMismatch, "the instruction's id %q is not the body's service", clip(computerID))
	}
	return nil
}

// ServiceStopRequest is the body of POST /internal/site/service/stop. The
// instruction carries the id and the placement epoch; the body repeats the
// NAME and the site refuses any mismatch, so a body cannot name another service.
type ServiceStopRequest struct {
	Name string `json:"name"`
}

func (r ServiceStopRequest) Validate() error { return checkName(r.Name) }

func (r ServiceStopRequest) CheckInstruction(computerID string) error {
	return checkBodyName(computerID, r.Name)
}

// ServiceRestartRequest is the body of POST /internal/site/service/restart.
type ServiceRestartRequest struct {
	Name      string `json:"name"`
	BootEpoch int64  `json:"boot_epoch"` // the one boot the stop is for, as StopForRestart's bootEpoch
}

func (r ServiceRestartRequest) Validate() error {
	if err := checkName(r.Name); err != nil {
		return err
	}
	if r.BootEpoch < 1 {
		return Refuse(CodeInvalidLaunch, "boot_epoch %d must be at least 1", r.BootEpoch)
	}
	return nil
}

func (r ServiceRestartRequest) CheckInstruction(computerID string) error {
	return checkBodyName(computerID, r.Name)
}

// ServiceStatusQuery is the query of GET /internal/site/service/status?name=<name>.
// THE RULE: the signed instruction's id is the ONLY source of the service a status
// reads; the handler derives the name from the id (ServiceName) and a `name=`
// that disagrees with it is principal_vm_mismatch (never "the query wins").
// The query exists so the signed URI covers a name; it is checked, not obeyed.
// Retained text:
// the request has no body. The VM id is never a parameter of any service route.
// It returns the name, or a typed refusal.
func ServiceStatusQuery(rawQuery string) (string, error) {
	vals, err := url.ParseQuery(rawQuery)
	if err != nil || len(vals) != 1 || len(vals["name"]) != 1 {
		return "", Refuse(CodeInvalidLaunch, "service/status takes exactly one query parameter, name")
	}
	name := vals.Get("name")
	if err := checkName(name); err != nil {
		return "", err
	}
	return name, nil
}

// DecodeStrict decodes one JSON object into v: unknown fields, a duplicate
// key anywhere, trailing data, and a top level that is not an object are all
// refused (invalid_launch). Every body this contract defines is read with it.
func DecodeStrict(data []byte, v any) error {
	bad := func(format string, args ...any) error { return Refuse(CodeInvalidLaunch, format, args...) }
	if err := noDuplicateKeys(data); err != nil {
		return bad("%v", err)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return bad("decode: %v", err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return bad("trailing data after the object")
	}
	return nil
}

// noDuplicateKeys walks the tokens of one JSON value that must be an object
// and refuses a repeated key at any depth.
func noDuplicateKeys(data []byte) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	tok, err := dec.Token()
	if err != nil {
		return errors.New("empty or malformed JSON")
	}
	if d, ok := tok.(json.Delim); !ok || d != '{' {
		return errors.New("the top level is not an object")
	}
	return walkObject(dec)
}

// walkObject reads to the matching '}' of an object whose '{' was consumed.
func walkObject(dec *json.Decoder) error {
	var seen []string
	for dec.More() {
		kt, err := dec.Token()
		if err != nil {
			return err
		}
		// encoding/json matches keys by strings.EqualFold (simple Unicode folding:
		// "Name", "NAME", and a Kelvin sign for "k" are one key), so a repeat is
		// found the same way.
		key, _ := kt.(string)
		for _, prev := range seen {
			if strings.EqualFold(prev, key) {
				return errors.New("duplicate key " + strconv.Quote(key))
			}
		}
		seen = append(seen, key)
		if err := walkValue(dec); err != nil {
			return err
		}
	}
	_, err := dec.Token() // '}'
	return err
}

func walkValue(dec *json.Decoder) error {
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	d, ok := tok.(json.Delim)
	if !ok {
		return nil
	}
	switch d {
	case '{':
		return walkObject(dec)
	case '[':
		for dec.More() {
			if err := walkValue(dec); err != nil {
				return err
			}
		}
		_, err := dec.Token() // ']'
		return err
	}
	return nil
}
