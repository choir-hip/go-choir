package servicecontract

import (
	"strings"
	"testing"
)

func TestServiceHTTPIngressValidation(t *testing.T) {
	base := ServiceLaunch{
		Name:        "matrix",
		ImageID:     strings.Repeat("a", 32),
		VCPU:        2,
		MemMiB:      1024,
		DiskGiB:   10,
		GuestPort: 8085,
	}
	if err := base.Validate(); err != nil {
		t.Fatalf("nil HTTPIngress must be valid: %v", err)
	}
	baseDigest := base.Digest()

	valid := base
	valid.HTTPIngress = &ServiceHTTPIngress{GuestPort: 8008, HostPort: 18008}
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid HTTPIngress refused: %v", err)
	}
	if valid.Digest() == baseDigest {
		t.Fatal("adding HTTPIngress must change ServiceLaunch.Digest()")
	}
	otherHost := base
	otherHost.HTTPIngress = &ServiceHTTPIngress{GuestPort: 8008, HostPort: 18009}
	if otherHost.Digest() == valid.Digest() {
		t.Fatal("changing HTTPIngress.HostPort must change ServiceLaunch.Digest()")
	}
	otherGuest := base
	otherGuest.HTTPIngress = &ServiceHTTPIngress{GuestPort: 8009, HostPort: 18008}
	if otherGuest.Digest() == valid.Digest() {
		t.Fatal("changing HTTPIngress.GuestPort must change ServiceLaunch.Digest()")
	}

	cases := map[string]*ServiceHTTPIngress{
		"guest port below 1024":    {GuestPort: 80, HostPort: 18008},
		"guest port above 65535":   {GuestPort: 70000, HostPort: 18008},
		"host port below 1024":     {GuestPort: 8008, HostPort: 443},
		"host port above 65535":    {GuestPort: 8008, HostPort: 65536},
		"collides with health":     {GuestPort: 8085, HostPort: 18008},
		"zero ports":               {GuestPort: 0, HostPort: 0},
	}
	for name, ing := range cases {
		t.Run(name, func(t *testing.T) {
			l := base
			l.HTTPIngress = ing
			err := l.Validate()
			if err == nil || CodeOf(err) != CodeInvalidLaunch {
				t.Fatalf("%s: got %v, want %s", name, err, CodeInvalidLaunch)
			}
		})
	}
}

func TestServiceCeilingHTTPIngressValidationAndCheckSizes(t *testing.T) {
	img := strings.Repeat("a", 32)
	okFile := ServiceCeilingFile{
		Schema: 1,
		Budget: ServiceBudget{MemMiB: 4096, DiskGiB: 64},
		Services: map[string]ServiceCeiling{
			"matrix": {
				Image: img, MaxVCPU: 2, MaxMemMiB: 1024, MaxDiskGiB: 10,
				HTTPIngress: &ServiceHTTPIngress{GuestPort: 8008, HostPort: 18008},
			},
			"other": {
				Image: img, MaxVCPU: 1, MaxMemMiB: 256, MaxDiskGiB: 1,
				HTTPIngress: &ServiceHTTPIngress{GuestPort: 8080, HostPort: 18080},
			},
		},
	}
	if err := okFile.Validate(); err != nil {
		t.Fatalf("distinct host ports refused: %v", err)
	}

	overlap := ServiceCeilingFile{
		Schema: 1,
		Budget: ServiceBudget{MemMiB: 4096, DiskGiB: 64},
		Services: map[string]ServiceCeiling{
			"alpha": {
				Image: img, MaxVCPU: 1, MaxMemMiB: 256, MaxDiskGiB: 1,
				HTTPIngress: &ServiceHTTPIngress{GuestPort: 8008, HostPort: 18008},
			},
			"beta": {
				Image: img, MaxVCPU: 1, MaxMemMiB: 256, MaxDiskGiB: 1,
				HTTPIngress: &ServiceHTTPIngress{GuestPort: 8009, HostPort: 18008},
			},
		},
	}
	if err := overlap.Validate(); err == nil {
		t.Fatal("overlapping host_port across declared services must be refused")
	}

	badPort := ServiceCeilingFile{
		Schema: 1,
		Budget: ServiceBudget{MemMiB: 4096, DiskGiB: 64},
		Services: map[string]ServiceCeiling{
			"alpha": {
				Image: img, MaxVCPU: 1, MaxMemMiB: 256, MaxDiskGiB: 1,
				HTTPIngress: &ServiceHTTPIngress{GuestPort: 80, HostPort: 18008},
			},
		},
	}
	if err := badPort.Validate(); err == nil {
		t.Fatal("privileged guest_port in ceiling must be refused")
	}

	launch := ServiceLaunch{
		Name: "matrix", ImageID: img, VCPU: 2, MemMiB: 1024, DiskGiB: 10,
		GuestPort:   8085,
		HTTPIngress: &ServiceHTTPIngress{GuestPort: 8008, HostPort: 18008},
	}
	if err := okFile.Services["matrix"].CheckSizes(launch); err != nil {
		t.Fatalf("matching HTTPIngress refused: %v", err)
	}

	noGrant := ServiceCeiling{Image: img, MaxVCPU: 2, MaxMemMiB: 1024, MaxDiskGiB: 10}
	if err := noGrant.CheckSizes(launch); CodeOf(err) != CodeServiceCeilingExceeded {
		t.Fatalf("ungranted HTTPIngress: got %v, want %s", err, CodeServiceCeilingExceeded)
	}

	wrongPort := launch
	wrongPort.HTTPIngress = &ServiceHTTPIngress{GuestPort: 8008, HostPort: 18009}
	if err := okFile.Services["matrix"].CheckSizes(wrongPort); CodeOf(err) != CodeServiceCeilingExceeded {
		t.Fatalf("mismatched hostPort: got %v, want %s", err, CodeServiceCeilingExceeded)
	}
}

func TestDecodeCatalogHTTPIngress(t *testing.T) {
	img := strings.Repeat("a", 32)
	raw := `{
		"schema": 1,
		"services": [
			{"name":"matrix-a","image":"` + img + `","site":"node-a","vcpu":2,"mem_mib":1024,"disk_gib":10,"guest_port":8085,"persistence":"cache","reach":{},"http_ingress":{"guest_port":8008,"host_port":18008},"desired":"running"},
			{"name":"matrix-b","image":"` + img + `","site":"node-b","vcpu":2,"mem_mib":1024,"disk_gib":10,"guest_port":8085,"persistence":"cache","reach":{},"http_ingress":{"guest_port":8008,"host_port":18008},"desired":"running"},
			{"name":"collide-a","image":"` + img + `","site":"node-a","vcpu":1,"mem_mib":256,"disk_gib":1,"guest_port":8085,"persistence":"cache","reach":{},"http_ingress":{"guest_port":8009,"host_port":18008},"desired":"running"},
			{"name":"health-clash","image":"` + img + `","site":"node-a","vcpu":1,"mem_mib":256,"disk_gib":1,"guest_port":8085,"persistence":"cache","reach":{},"http_ingress":{"guest_port":8085,"host_port":18099},"desired":"running"}
		]
	}`
	entries, skipped, err := DecodeCatalog([]byte(raw), func(site string) bool { return true })
	if err != nil {
		t.Fatalf("DecodeCatalog: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("got %d entries, want 2: %+v (skipped=%+v)", len(entries), entries, skipped)
	}
	if entries[0].Name != "matrix-a" || entries[0].HTTPIngress == nil || entries[0].HTTPIngress.HostPort != 18008 || entries[0].HTTPIngress.GuestPort != 8008 {
		t.Fatalf("unexpected entry 0: %+v", entries[0])
	}
	if entries[1].Name != "matrix-b" || entries[1].Site != "node-b" {
		t.Fatalf("same host_port on different site must load: %+v", entries[1])
	}
	l := entries[0].Launch()
	if l.HTTPIngress == nil || l.HTTPIngress.GuestPort != 8008 || l.HTTPIngress.HostPort != 18008 {
		t.Fatalf("Launch() lost HTTPIngress: %+v", l)
	}
	if len(skipped) != 2 {
		t.Fatalf("want 2 skipped (same-site host_port overlap + health collision), got %+v", skipped)
	}
}
