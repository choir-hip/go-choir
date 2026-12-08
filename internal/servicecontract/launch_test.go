package servicecontract

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"
)

// Failure list for ServiceLaunch.Validate (written before the code). Each is
// invalid_launch unless noted:
//
//	name: every hostile name; image id: empty, 31 and 33 characters, uppercase,
//	  a letter nix never uses (e, o, u, t), a path separator, a prefix of a
//	  longer hash; vcpu 0, -1, 9; mem 127, 8193, 0, negative; disk 0, 257;
//	  guest port 0, 1023, 65536, negative; a reach outside revision 7 (see
//	  reach_r7_test.go) is reach_not_supported (not invalid_launch) once the rest is valid;
//	  a valid launch with the zero reach passes at every minimum and maximum.

const goodImage = "abcdfghijklmnpqrsvwxyz0123456789"

func goodLaunch() ServiceLaunch {
	return ServiceLaunch{Name: "probe", ImageID: goodImage, VCPU: 1, MemMiB: 256, DiskGiB: 1, GuestPort: 8085}
}

func TestLaunchValidateAcceptsBounds(t *testing.T) {
	for _, mut := range []func(*ServiceLaunch){
		func(l *ServiceLaunch) {},
		func(l *ServiceLaunch) { l.VCPU = MinServiceVCPU },
		func(l *ServiceLaunch) { l.VCPU = MaxServiceVCPU },
		func(l *ServiceLaunch) { l.MemMiB = MinServiceMemMiB },
		func(l *ServiceLaunch) { l.MemMiB = MaxServiceMemMiB },
		func(l *ServiceLaunch) { l.DiskGiB = MinServiceDiskGiB },
		func(l *ServiceLaunch) { l.DiskGiB = MaxServiceDiskGiB },
		func(l *ServiceLaunch) { l.GuestPort = MinServiceGuestPort },
		func(l *ServiceLaunch) { l.GuestPort = MaxServiceGuestPort },
	} {
		l := goodLaunch()
		mut(&l)
		if err := l.Validate(); err != nil {
			t.Errorf("%+v: %v", l, err)
		}
	}
}

func TestLaunchValidateRefusals(t *testing.T) {
	bad := map[string]func(*ServiceLaunch){
		"empty image":      func(l *ServiceLaunch) { l.ImageID = "" },
		"31 char image":    func(l *ServiceLaunch) { l.ImageID = goodImage[:31] },
		"33 char image":    func(l *ServiceLaunch) { l.ImageID = goodImage + "a" },
		"uppercase image":  func(l *ServiceLaunch) { l.ImageID = strings.ToUpper(goodImage) },
		"image with e":     func(l *ServiceLaunch) { l.ImageID = "e" + goodImage[1:] },
		"image with o":     func(l *ServiceLaunch) { l.ImageID = "o" + goodImage[1:] },
		"image with u":     func(l *ServiceLaunch) { l.ImageID = "u" + goodImage[1:] },
		"image with t":     func(l *ServiceLaunch) { l.ImageID = "t" + goodImage[1:] },
		"image with slash": func(l *ServiceLaunch) { l.ImageID = goodImage[:31] + "/" },
		"image with dots":  func(l *ServiceLaunch) { l.ImageID = ".." + goodImage[2:] },
		"image newline":    func(l *ServiceLaunch) { l.ImageID = goodImage[:31] + "\n" },
		"vcpu 0":           func(l *ServiceLaunch) { l.VCPU = 0 },
		"vcpu -1":          func(l *ServiceLaunch) { l.VCPU = -1 },
		"vcpu 9":           func(l *ServiceLaunch) { l.VCPU = 9 },
		"mem 127":          func(l *ServiceLaunch) { l.MemMiB = 127 },
		"mem 0":            func(l *ServiceLaunch) { l.MemMiB = 0 },
		"mem -1":           func(l *ServiceLaunch) { l.MemMiB = -1 },
		"mem 8193":         func(l *ServiceLaunch) { l.MemMiB = 8193 },
		"disk 0":           func(l *ServiceLaunch) { l.DiskGiB = 0 },
		"disk -1":          func(l *ServiceLaunch) { l.DiskGiB = -1 },
		"disk 257":         func(l *ServiceLaunch) { l.DiskGiB = 257 },
		"port 0":           func(l *ServiceLaunch) { l.GuestPort = 0 },
		"port 1023":        func(l *ServiceLaunch) { l.GuestPort = 1023 },
		"port 65536":       func(l *ServiceLaunch) { l.GuestPort = 65536 },
		"port -1":          func(l *ServiceLaunch) { l.GuestPort = -1 },
		"name empty":       func(l *ServiceLaunch) { l.Name = "" },
	}
	for _, n := range hostileNames {
		n := n
		bad["name "+n] = func(l *ServiceLaunch) { l.Name = n }
	}
	for why, mut := range bad {
		l := goodLaunch()
		mut(&l)
		err := l.Validate()
		if err == nil {
			t.Errorf("%s: accepted %+v", why, l)
			continue
		}
		if CodeOf(err) != CodeInvalidLaunch {
			t.Errorf("%s: code %q", why, CodeOf(err))
		}
	}
}

func TestLaunchReachOutsideRevision7IsNotSupported(t *testing.T) {
	for _, r := range []ServiceReach{
		{PublicUDP: []int{123}}, {PublicTCP: []int{}, PublicUDP: []int{1}}, {PublicTCP: []int{25}}, {PublicTCP: []int{443, 80}},
	} {
		l := goodLaunch()
		l.Reach = r
		err := l.Validate()
		if CodeOf(err) != CodeReachNotSupported {
			t.Errorf("reach %+v: %v", r, err)
		}
	}
	// An invalid bound outranks the reach refusal: the refusal names the first
	// thing wrong in a fixed order (name, image, bounds, then reach).
	l := goodLaunch()
	l.VCPU = 0
	l.Reach = ServiceReach{PublicUDP: []int{123}}
	if CodeOf(l.Validate()) != CodeInvalidLaunch {
		t.Error("bounds are checked before reach")
	}
	// Empty non-nil lists are the zero reach.
	l = goodLaunch()
	l.Reach = ServiceReach{PublicTCP: []int{}, PublicUDP: []int{}}
	if err := l.Validate(); err != nil || !l.Reach.IsZero() {
		t.Errorf("empty lists are zero: %v", err)
	}
}

func TestLaunchDigestChangesWithEveryField(t *testing.T) {
	base := goodLaunch().Digest()
	if len(base) != 64 || strings.Trim(base, "0123456789abcdef") != "" {
		t.Fatalf("digest %q is not lowercase hex sha256", base)
	}
	if goodLaunch().Digest() != base {
		t.Fatal("digest is not deterministic")
	}
	muts := map[string]func(*ServiceLaunch){
		"name":    func(l *ServiceLaunch) { l.Name = "probf" },
		"image":   func(l *ServiceLaunch) { l.ImageID = "b" + goodImage[1:] },
		"vcpu":    func(l *ServiceLaunch) { l.VCPU = 2 },
		"mem":     func(l *ServiceLaunch) { l.MemMiB = 257 },
		"disk":    func(l *ServiceLaunch) { l.DiskGiB = 2 },
		"port":    func(l *ServiceLaunch) { l.GuestPort = 8086 },
		"dns":     func(l *ServiceLaunch) { l.Reach.DNS = true },
		"tcp":     func(l *ServiceLaunch) { l.Reach.PublicTCP = []int{443} },
		"udp":     func(l *ServiceLaunch) { l.Reach.PublicUDP = []int{123} },
		"udp+tcp": func(l *ServiceLaunch) { l.Reach.PublicUDP = []int{123}; l.Reach.PublicTCP = []int{124} },
		"tcp+udp": func(l *ServiceLaunch) { l.Reach.PublicTCP = []int{123}; l.Reach.PublicUDP = []int{124} }, // the same two numbers moved between the lists are another reach
	}
	seen := map[string]string{base: "base"}
	for name, mut := range muts {
		l := goodLaunch()
		mut(&l)
		d := l.Digest()
		if prev, dup := seen[d]; dup {
			t.Errorf("%s has the digest of %s", name, prev)
		}
		seen[d] = name
	}
	// Moving a value between fields must not collide (no ambiguous framing).
	a := ServiceLaunch{Name: "ab", ImageID: "c" + goodImage[1:]}
	b := ServiceLaunch{Name: "a", ImageID: "bc" + goodImage[2:]}
	if a.Digest() == b.Digest() {
		t.Error("framing is ambiguous")
	}
}

func TestLaunchDigestIgnoresReachOrderAndEmptiness(t *testing.T) {
	a, b := goodLaunch(), goodLaunch()
	a.Reach = ServiceReach{PublicTCP: []int{80, 443}, PublicUDP: []int{123, 124}}
	b.Reach = ServiceReach{PublicTCP: []int{443, 80}, PublicUDP: []int{124, 123}}
	if a.Digest() != b.Digest() {
		t.Error("reach lists are sorted before hashing")
	}
	c, d := goodLaunch(), goodLaunch()
	c.Reach = ServiceReach{}
	d.Reach = ServiceReach{PublicTCP: []int{}, PublicUDP: []int{}}
	if c.Digest() != d.Digest() {
		t.Error("nil and empty lists are one reach")
	}
	// Digest must not reorder the caller's slice.
	if !reflect.DeepEqual(b.Reach.PublicTCP, []int{443, 80}) {
		t.Error("Digest mutated its receiver's slice")
	}
}

func TestLaunchDecodeIsStrictAndOrderFree(t *testing.T) {
	canon, _ := json.Marshal(goodLaunch())
	permuted := `{"guest_port":8085,"disk_gib":1,"mem_mib":256,"vcpu":1,"image_id":"` + goodImage + `","reach":{},"name":"probe"}`
	var l1, l2 ServiceLaunch
	if err := DecodeStrict(canon, &l1); err != nil {
		t.Fatal(err)
	}
	if err := DecodeStrict([]byte(permuted), &l2); err != nil {
		t.Fatal(err)
	}
	if l1.Digest() != l2.Digest() {
		t.Error("JSON key order changed the digest")
	}
	for _, bad := range []string{
		`{"name":"probe","extra":1}`,
		strings.Replace(permuted, `"reach":{}`, `"reach":{"host_ports":[8082]}`, 1),
		strings.Replace(permuted, `"reach":{}`, `"reach":{"dns":true,"secrets":["x"]}`, 1),
		strings.Replace(permuted, `"vcpu":1`, `"vcpu":1.5`, 1),
		strings.Replace(permuted, `"vcpu":1`, `"vcpu":"1"`, 1),
		string(canon) + `{}`,
		string(canon) + ` x`,
		``,
		`null`,
		`[]`,
	} {
		var l ServiceLaunch
		err := DecodeStrict([]byte(bad), &l)
		if err == nil {
			t.Errorf("accepted %q", bad)
		}
		if err != nil && CodeOf(err) != CodeInvalidLaunch {
			t.Errorf("%q: untyped error %v", bad, err)
		}
	}
	// A duplicate key: the last wins in encoding/json, so the strict decoder
	// must refuse it or two bodies with one digest could mean two launches.
	var dup ServiceLaunch
	if err := DecodeStrict([]byte(`{"name":"a1","NAME":"probe"}`), &dup); err == nil {
		t.Error("a case-variant duplicate key was accepted")
	}
	if err := DecodeStrict([]byte(`{"name":"probe","reach":{"dns":true,"DNS":false}}`), &dup); err == nil {
		t.Error("a nested duplicate key was accepted")
	}
	if err := DecodeStrict([]byte(`{"name":"a1","name":"probe"}`), &dup); err == nil {
		t.Error("a duplicate key was accepted")
	}
}

func TestLaunchRoundTripIsCanonical(t *testing.T) {
	l := goodLaunch()
	l.Reach = ServiceReach{DNS: true, PublicTCP: []int{80}, PublicUDP: []int{123}}
	raw, _ := json.Marshal(l)
	var back ServiceLaunch
	if err := DecodeStrict(raw, &back); err != nil {
		t.Fatal(err)
	}
	again, _ := json.Marshal(back)
	if !bytes.Equal(raw, again) || !reflect.DeepEqual(l, back) {
		t.Errorf("round trip %s vs %s", raw, again)
	}
}

func TestStartSpecValidate(t *testing.T) {
	good := ServiceStartSpec{Launch: goodLaunch(), BootEpoch: 1}
	if err := good.Validate(); err != nil {
		t.Fatal(err)
	}
	restart := ServiceStartSpec{Launch: goodLaunch(), BootEpoch: 2, Restart: true, ReplacesBootEpoch: 1}
	if err := restart.Validate(); err != nil {
		t.Fatal(err)
	}
	for why, mut := range map[string]func(*ServiceStartSpec){
		"boot 0":              func(s *ServiceStartSpec) { s.BootEpoch = 0 },
		"boot -1":             func(s *ServiceStartSpec) { s.BootEpoch = -1 },
		"bad launch":          func(s *ServiceStartSpec) { s.Launch.VCPU = 0 },
		"empty":               func(s *ServiceStartSpec) { *s = ServiceStartSpec{} },
		"replaces without r":  func(s *ServiceStartSpec) { s.ReplacesBootEpoch = 1 },
		"restart no replaces": func(s *ServiceStartSpec) { s.Restart = true },
		"negative replaces":   func(s *ServiceStartSpec) { s.ReplacesBootEpoch = -1 },
	} {
		s := good
		mut(&s)
		if s.Validate() == nil {
			t.Errorf("%s accepted", why)
		}
	}
	for why, mut := range map[string]func(*ServiceStartSpec){
		"replaces == boot": func(s *ServiceStartSpec) { s.ReplacesBootEpoch = 2 },
		"replaces > boot":  func(s *ServiceStartSpec) { s.ReplacesBootEpoch = 3 },
		"replaces 0":       func(s *ServiceStartSpec) { s.ReplacesBootEpoch = 0 },
	} {
		s := restart
		mut(&s)
		if s.Validate() == nil {
			t.Errorf("%s accepted", why)
		}
	}
	reach := good
	reach.Launch.Reach.PublicUDP = []int{123}
	if CodeOf(reach.Validate()) != CodeReachNotSupported {
		t.Error("reach code passes through")
	}
}

func TestRequestBodiesCheckTheInstructionID(t *testing.T) {
	type checker interface{ CheckInstruction(string) error }
	for _, c := range []checker{
		ServiceStartSpec{Launch: goodLaunch(), BootEpoch: 1},
		ServiceStopRequest{Name: "probe"},
		ServiceRestartRequest{Name: "probe", BootEpoch: 1},
	} {
		if err := c.CheckInstruction("service:probe"); err != nil {
			t.Errorf("%T: %v", c, err)
		}
		for id, code := range map[string]string{
			"computer-1": CodeWrongKind, "": CodeWrongKind, "Service:probe": CodeWrongKind,
			"service:other": CodePrincipalVMMismatch, "service:": CodePrincipalVMMismatch,
		} {
			if got := CodeOf(c.CheckInstruction(id)); got != code {
				t.Errorf("%T %q: %q, want %q", c, id, got, code)
			}
		}
	}
	if (ServiceStopRequest{Name: "../x"}).Validate() == nil || (ServiceRestartRequest{Name: "probe"}).Validate() == nil ||
		(ServiceRestartRequest{Name: "probe", BootEpoch: 1}).Validate() != nil {
		t.Error("request validation")
	}
}

func TestStatusQuery(t *testing.T) {
	if n, err := ServiceStatusQuery("name=probe"); err != nil || n != "probe" {
		t.Errorf("%q %v", n, err)
	}
	for _, q := range []string{"", "name=", "name=Probe", "name=probe&vm_id=vm-1", "name=a&name=b", "vm_id=service-probe", "name=%2e%2e", "name=pro%00be", "%zz"} {
		if n, err := ServiceStatusQuery(q); err == nil || n != "" {
			t.Errorf("query %q accepted as %q", q, n)
		}
	}
}

// The canonical fixtures of I0.2: each decodes strictly and re-encodes byte for byte.
func TestRequestFixtures(t *testing.T) {
	img := `"abcdfghijklmnpqrsvwxyz0123456789"`
	launch := `{"name":"probe","image_id":` + img + `,"vcpu":1,"mem_mib":256,"disk_gib":1,"guest_port":8085,"reach":{}}`
	for _, f := range []struct {
		doc string
		v   any
	}{
		{`{"launch":` + launch + `,"boot_epoch":1}`, new(ServiceStartSpec)},
		{`{"launch":` + launch + `,"boot_epoch":2,"restart":true,"replaces_boot_epoch":1}`, new(ServiceStartSpec)},
		{`{"name":"probe"}`, new(ServiceStopRequest)},
		{`{"name":"probe","boot_epoch":1}`, new(ServiceRestartRequest)},
	} {
		if err := DecodeStrict([]byte(f.doc), f.v); err != nil {
			t.Errorf("%s: %v", f.doc, err)
			continue
		}
		again, _ := json.Marshal(f.v)
		if string(again) != f.doc {
			t.Errorf("re-encoded\n got %s\nwant %s", again, f.doc)
		}
	}
	// The body carries no placement epoch: one authority, the instruction.
	if err := DecodeStrict([]byte(`{"launch":`+launch+`,"boot_epoch":1,"placement_epoch":1}`), new(ServiceStartSpec)); err == nil {
		t.Error("a placement_epoch in the body was accepted")
	}
}

// The Unicode fold cases of encoding/json: its key match is EqualFold, so the
// duplicate check must be.
func TestDuplicateKeysByFolding(t *testing.T) {
	for _, doc := range []string{
		`{"name":"a1","Name":"b2"}`,
		"{\"name\":\"a1\",\"N\u0041ME\":\"b2\"}",
		"{\"vcpu\":1,\"VCPU\":2}",
		"{\"a\u212a\":1,\"ak\":2}", // KELVIN SIGN folds to k
		"{\"\u017f\":1,\"s\":2}",   // LATIN SMALL LETTER LONG S folds to s
	} {
		if err := DecodeStrict([]byte(doc), &map[string]any{}); err == nil {
			t.Errorf("%q accepted", doc)
		}
	}
}

// Golden digests: a new field without omitempty, or a changed encoding, changes
// these, and the author must bump digestVersion and update them on purpose.
func TestDigestGolden(t *testing.T) {
	if got := goodLaunch().Digest(); got != goldenDigest {
		t.Errorf("digest of the good launch is %s; if the encoding changed on purpose, bump digestVersion and update goldenDigest", got)
	}
}

func TestHeldNowAndApplyRestartFailClosedOnBadMax(t *testing.T) {
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	if !HeldNow(nil, now, time.Hour, 0) {
		t.Error("HeldNow with max 0 must be held")
	}
	if _, held := ApplyRestart(nil, now, time.Hour, 0); !held {
		t.Error("ApplyRestart with max 0 must be held")
	}
}

const goldenDigest = "ed520bea9d1ef6007994ae4bad7bc57a6ce59aa71a9e5c8c1f498da8bf2ada9b" // sha256 of digestVersion + the compact JSON, computed outside Go
