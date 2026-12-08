package servicecontract

import (
	"encoding/json"
	"strings"
	"testing"
)

// Contract revision 7 (station R7 of docs/design/service-vm-worker-slice-2026-12-07.md,
// section 5.1 and 6). The failure list, written before the code; each line is
// a test below and the change that makes it fail is named.
//
//	R7-1  ServiceReach.Validate accepts the zero value (nil and empty lists), DNS,
//	      and public_tcp of 80 and/or 443 sorted and unique; it refuses, as
//	      reach_not_supported, any public_udp, any other port (0, 22, 25, 53,
//	      8080, negative), a repeat and an unsorted list.
//	      Fails if: UDP, another port, a repeat or an unsorted list is accepted.
//	R7-2  ServiceLaunch.Validate takes the worker's reach {dns, 80, 443} and refuses
//	      the same bad reaches; bounds are still checked first.
//	R7-3  ServiceReach.Within: DNS needs the ceiling's DNS; every TCP port of the
//	      launch needs the ceiling's; zero is within anything; nothing is within
//	      the zero ceiling but zero. Fails if a port or DNS not granted passes.
//	R7-4  The launch digest of the probe is unchanged by the revision (goldenDigest
//	      in launch_test.go) and the worker's launch has its own golden digest; the
//	      order of the lists never changes it.
//	R7-5  CheckSizes and Allows refuse a reach beyond the ceiling as
//	      service_ceiling_exceeded, after the size checks, and accept one within.
//	R7-6  DecodeCeiling takes reach and secrets, refuses a bad reach (udp, port, order,
//	      repeat), a bad secret name (case, separator, "..", length), a repeat or an
//	      unsorted list; a ceiling with neither re-encodes with neither key.
//	R7-7  secret_missing is a typed code with status 409 and is not an applied failure.
//	R7-8  A catalog row carries the worker's reach into the launch; a launch body that
//	      names `secrets` is refused by the strict decoder (home cannot name one).
//	R7-9  SecretNameRE is the name the ceiling and the site's directory use.

func workerLaunch() ServiceLaunch {
	l := goodLaunch()
	l.Name, l.VCPU, l.MemMiB, l.DiskGiB = "podcast-worker", 2, 4096, 8
	l.Reach = ServiceReach{DNS: true, PublicTCP: []int{80, 443}}
	return l
}

func TestR7ReachValidate(t *testing.T) {
	for why, r := range map[string]ServiceReach{
		"zero": {}, "empty lists": {PublicTCP: []int{}, PublicUDP: []int{}},
		"dns": {DNS: true}, "80": {PublicTCP: []int{80}}, "443": {PublicTCP: []int{443}},
		"both": {PublicTCP: []int{80, 443}}, "worker": {DNS: true, PublicTCP: []int{80, 443}},
	} {
		if err := r.Validate(); err != nil {
			t.Errorf("%s: %v", why, err)
		}
	}
	for why, r := range map[string]ServiceReach{
		"udp 123": {PublicUDP: []int{123}}, "udp 53": {PublicUDP: []int{53}}, "udp with dns": {DNS: true, PublicUDP: []int{443}},
		"port 0": {PublicTCP: []int{0}}, "port 22": {PublicTCP: []int{22}}, "port 25": {PublicTCP: []int{25}},
		"port 53": {PublicTCP: []int{53}}, "port 8080": {PublicTCP: []int{8080}}, "negative": {PublicTCP: []int{-80}},
		"one bad of two": {PublicTCP: []int{80, 8443}},
		"repeat":         {PublicTCP: []int{443, 443}}, "unsorted": {PublicTCP: []int{443, 80}}, "repeat 80": {PublicTCP: []int{80, 80, 443}},
	} {
		if got := CodeOf(r.Validate()); got != CodeReachNotSupported {
			t.Errorf("%s: code %q", why, got)
		}
	}
}

func TestR7LaunchValidateTakesTheWorkersReach(t *testing.T) {
	l := workerLaunch()
	if err := l.Validate(); err != nil {
		t.Fatalf("the worker's launch: %v", err)
	}
	for why, r := range map[string]ServiceReach{
		"udp": {DNS: true, PublicTCP: []int{80, 443}, PublicUDP: []int{123}}, "port": {PublicTCP: []int{22}}, "unsorted": {PublicTCP: []int{443, 80}},
	} {
		x := workerLaunch()
		x.Reach = r
		if got := CodeOf(x.Validate()); got != CodeReachNotSupported {
			t.Errorf("%s: %q", why, got)
		}
	}
	x := workerLaunch()
	x.VCPU = 0
	x.Reach = ServiceReach{PublicUDP: []int{1}}
	if CodeOf(x.Validate()) != CodeInvalidLaunch {
		t.Error("bounds are checked before reach")
	}
	// the start spec's Validate reaches it too
	if err := (ServiceStartSpec{Launch: workerLaunch(), BootEpoch: 1}).Validate(); err != nil {
		t.Errorf("spec: %v", err)
	}
}

func TestR7ReachWithin(t *testing.T) {
	worker := ServiceReach{DNS: true, PublicTCP: []int{80, 443}}
	for why, c := range map[string]struct {
		r, ceil ServiceReach
		want    bool
	}{
		"zero within zero":        {ServiceReach{}, ServiceReach{}, true},
		"zero within worker":      {ServiceReach{}, worker, true},
		"worker within worker":    {worker, worker, true},
		"443 within worker":       {ServiceReach{PublicTCP: []int{443}}, worker, true},
		"dns within worker":       {ServiceReach{DNS: true}, worker, true},
		"dns within zero":         {ServiceReach{DNS: true}, ServiceReach{}, false},
		"443 within zero":         {ServiceReach{PublicTCP: []int{443}}, ServiceReach{}, false},
		"80 within 443":           {ServiceReach{PublicTCP: []int{80}}, ServiceReach{PublicTCP: []int{443}}, false},
		"both within 443":         {ServiceReach{PublicTCP: []int{80, 443}}, ServiceReach{PublicTCP: []int{443}}, false},
		"dns without dns ceil":    {worker, ServiceReach{PublicTCP: []int{80, 443}}, false},
		"ports without port ceil": {worker, ServiceReach{DNS: true}, false},
		"empty lists are zero":    {ServiceReach{PublicTCP: []int{}}, ServiceReach{}, true},
		"udp within udp":          {ServiceReach{PublicUDP: []int{123}}, ServiceReach{PublicUDP: []int{123}}, true},
		"udp within none":         {ServiceReach{PublicUDP: []int{123}}, worker, false},
	} {
		if got := c.r.Within(c.ceil); got != c.want {
			t.Errorf("%s: %v, want %v", why, got, c.want)
		}
	}
}

func TestR7DigestPinned(t *testing.T) {
	if got := goodLaunch().Digest(); got != goldenDigest {
		t.Errorf("the zero-reach launch's digest moved with the revision: %s", got)
	}
	if got := workerLaunch().Digest(); got != goldenWorkerDigest {
		t.Errorf("the worker launch digest is %s", got)
	}
	a := workerLaunch()
	b := workerLaunch()
	b.Reach.PublicTCP = []int{443, 80}
	if a.Digest() != b.Digest() {
		t.Error("list order changed the digest")
	}
	if a.Digest() == goodLaunch().Digest() {
		t.Error("reach is not in the digest")
	}
}

const goldenWorkerDigest = "7ec9309273e3e773788137d5840e72078b274f532bcfabd5bde339dfe48bf01a" // computed outside Go

const workerCeiling = `{"schema":1,"budget":{"mem_mib":8192,"disk_gib":64,"min_free_disk_gib":5,"min_free_mem_mib":100},"services":{"podcast-worker":{"image":"abcdfghijklmnpqrsvwxyz0123456789","max_vcpu":2,"max_mem_mib":4096,"max_disk_gib":8,"reach":{"dns":true,"public_tcp":[80,443]},"secrets":["podcast-api-key"]}}}`

func TestR7CeilingChecksReach(t *testing.T) {
	f, err := DecodeCeiling([]byte(workerCeiling))
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Allows(workerLaunch()); err != nil {
		t.Fatalf("the worker within its ceiling: %v", err)
	}
	for why, mut := range map[string]func(*ServiceLaunch){
		"udp":       func(l *ServiceLaunch) { l.Reach.PublicUDP = []int{123} }, // Validate refuses it first; CheckSizes must as well
		"8080":      func(l *ServiceLaunch) { l.Reach.PublicTCP = []int{8080} },
		"vcpu over": func(l *ServiceLaunch) { l.VCPU = 3 },
	} {
		x := workerLaunch()
		mut(&x)
		if got := CodeOf(f.Allows(x)); got != CodeServiceCeilingExceeded {
			t.Errorf("%s: %q", why, got)
		}
	}
	// a ceiling that grants less than the launch asks
	for why, doc := range map[string]string{
		"no dns":   strings.Replace(workerCeiling, `"dns":true,`, ``, 1),
		"only 443": strings.Replace(workerCeiling, `[80,443]`, `[443]`, 1),
		"no reach": strings.Replace(workerCeiling, `"reach":{"dns":true,"public_tcp":[80,443]},`, ``, 1),
	} {
		g, err := DecodeCeiling([]byte(doc))
		if err != nil {
			t.Fatalf("%s: %v", why, err)
		}
		if got := CodeOf(g.Allows(workerLaunch())); got != CodeServiceCeilingExceeded {
			t.Errorf("%s: %q", why, got)
		}
		// the probe (zero reach) is always within
		c := g.Services["podcast-worker"]
		if err := c.CheckSizes(goodLaunchSizedFor(c)); err != nil {
			t.Errorf("%s: a zero reach is refused: %v", why, err)
		}
	}
	// the size refusal comes first, so a launch over on both names the size
	x := workerLaunch()
	x.VCPU, x.Reach.PublicTCP = 3, []int{8080}
	if err := f.Services["podcast-worker"].CheckSizes(x); err == nil || !strings.Contains(err.Error(), "vcpu") {
		t.Errorf("sizes are checked before reach: %v", err)
	}
}

func goodLaunchSizedFor(c ServiceCeiling) ServiceLaunch {
	l := goodLaunch()
	l.VCPU, l.MemMiB, l.DiskGiB = 1, c.MaxMemMiB, 1
	return l
}

func TestR7DecodeCeilingReachAndSecrets(t *testing.T) {
	f, err := DecodeCeiling([]byte(workerCeiling))
	if err != nil {
		t.Fatal(err)
	}
	c := f.Services["podcast-worker"]
	if !c.Reach.DNS || len(c.Reach.PublicTCP) != 2 || len(c.Secrets) != 1 || c.Secrets[0] != "podcast-api-key" {
		t.Fatalf("%+v", c)
	}
	if again, _ := json.Marshal(f); string(again) != workerCeiling {
		t.Errorf("re-encoded %s", again)
	}
	// byte for byte today's: neither key is written when empty
	raw, _ := json.Marshal(ServiceCeiling{Image: goodImage, MaxVCPU: 1, MaxMemMiB: 256, MaxDiskGiB: 1, Secrets: []string{}, Reach: ServiceReach{PublicTCP: []int{}}})
	if string(raw) != `{"image":"`+goodImage+`","max_vcpu":1,"max_mem_mib":256,"max_disk_gib":1}` {
		t.Errorf("a ceiling with no reach and no secrets: %s", raw)
	}
	rep := func(old, new string) string { return strings.Replace(workerCeiling, old, new, 1) }
	for why, doc := range map[string]string{
		"udp":              rep(`"public_tcp"`, `"public_udp":[123],"public_tcp"`),
		"port 22":          rep(`[80,443]`, `[22,80]`),
		"unsorted":         rep(`[80,443]`, `[443,80]`),
		"repeat":           rep(`[80,443]`, `[443,443]`),
		"unknown reach":    rep(`"dns":true,`, `"dns":true,"host_ports":[8082],`),
		"upper secret":     rep(`podcast-api-key`, `Podcast-api-key`),
		"slash secret":     rep(`podcast-api-key`, `podcast/key`),
		"dotdot secret":    rep(`podcast-api-key`, `..`),
		"one char":         rep(`podcast-api-key`, `k`),
		"digit first":      rep(`podcast-api-key`, `1key`),
		"underscore":       rep(`podcast-api-key`, `api_key`),
		"32 chars":         rep(`podcast-api-key`, "a"+strings.Repeat("b", 31)),
		"empty secret":     rep(`podcast-api-key`, ``),
		"repeat secret":    rep(`["podcast-api-key"]`, `["podcast-api-key","podcast-api-key"]`),
		"unsorted secrets": rep(`["podcast-api-key"]`, `["zz","podcast-api-key"]`),
		"secrets object":   rep(`["podcast-api-key"]`, `{}`),
	} {
		if _, err := DecodeCeiling([]byte(doc)); err == nil {
			t.Errorf("%s: accepted", why)
		}
	}
	// 31 characters is the longest name
	long := "a" + strings.Repeat("b", 30)
	if _, err := DecodeCeiling([]byte(rep(`podcast-api-key`, long))); err != nil {
		t.Errorf("a 31 character secret name: %v", err)
	}
}

func TestR7SecretMissingIsTyped(t *testing.T) {
	if CodeSecretMissing != "secret_missing" || StatusOf(CodeSecretMissing) != 409 || Applied(CodeSecretMissing) {
		t.Errorf("%q %d %v", CodeSecretMissing, StatusOf(CodeSecretMissing), Applied(CodeSecretMissing))
	}
	if r := Refuse(CodeSecretMissing, "x"); r.Status != 409 {
		t.Errorf("%+v", r)
	}
}

func TestR7CatalogCarriesTheWorkersReachAndHomeCannotNameASecret(t *testing.T) {
	r := strings.Replace(row("podcast-worker"), `"reach":{}`, `"reach":{"dns":true,"public_tcp":[80,443]}`, 1)
	rows, skipped, err := DecodeCatalog([]byte(doc(r)), active)
	if err != nil || len(skipped) != 0 || len(rows) != 1 {
		t.Fatalf("%v %v %v", rows, skipped, err)
	}
	if l := rows[0].Launch(); !l.Reach.DNS || len(l.Reach.PublicTCP) != 2 {
		t.Errorf("%+v", l)
	}
	body := `{"name":"probe","image_id":"` + goodImage + `","vcpu":1,"mem_mib":256,"disk_gib":1,"guest_port":8085,"reach":{},"secrets":["podcast-api-key"]}`
	var l ServiceLaunch
	if err := DecodeStrict([]byte(body), &l); CodeOf(err) != CodeInvalidLaunch {
		t.Errorf("a launch naming a secret: %v", err)
	}
}

func TestR7SecretNameRE(t *testing.T) {
	for _, ok := range []string{"ab", "podcast-api-key", "a1", "a" + strings.Repeat("b", 30)} {
		if !SecretNameRE.MatchString(ok) {
			t.Errorf("%q refused", ok)
		}
	}
	for _, bad := range []string{"", "a", "A1", "1a", "-a", "a_b", "a/b", "..", "a.b", "a\n", "a b", "a" + strings.Repeat("b", 31)} {
		if SecretNameRE.MatchString(bad) {
			t.Errorf("%q accepted", bad)
		}
	}
}
