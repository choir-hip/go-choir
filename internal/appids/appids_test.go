package appids

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// A name the server accepts is an app that can exist: the free-team lab app
// (QSGU6VRJL6) cannot carry Associated Domains, so it is not accepted, and the
// association file names exactly the accepted apps on their one team.
func TestAcceptedAppsAreTheOnesTheAssociationFileNames(t *testing.T) {
	for _, bundle := range []string{"news.choir.autoradio", "news.choir.autoradio.lab.one"} {
		if !Known(bundle) {
			t.Fatalf("%q should be accepted", bundle)
		}
	}
	for _, bundle := range []string{"news.choir.autoradio.lab", "", "evil.example", "S47GERGJZ3.news.choir.autoradio"} {
		if Known(bundle) {
			t.Fatalf("%q must not be accepted", bundle)
		}
	}
	got := WebCredentialApps()
	if len(got) != 2 || got[0] != "S47GERGJZ3.news.choir.autoradio" || got[1] != "S47GERGJZ3.news.choir.autoradio.lab.one" {
		t.Fatalf("association apps = %v", got)
	}
}

// The phone app reads its own list (mobile/AutoradioLab/passkey-apps.json) to say where
// passkeys cannot work; it must be the list the server accepts and serves.
func TestTheAppsOwnListIsTheServersList(t *testing.T) {
	raw, err := os.ReadFile("../../mobile/AutoradioLab/passkey-apps.json")
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		Apps    []struct{ Team, Bundle string } `json:"apps"`
		Android []string                       `json:"android"`
	}
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	if len(f.Apps) != len(PasskeyApps) {
		t.Fatalf("app list has %d apps, server has %d", len(f.Apps), len(PasskeyApps))
	}
	for i, a := range f.Apps {
		if a.Team != PasskeyApps[i].Team || a.Bundle != PasskeyApps[i].Bundle {
			t.Fatalf("app %d: %+v, server %+v", i, a, PasskeyApps[i])
		}
	}
	if len(f.Android) != len(AndroidPasskeyApps) {
		t.Fatalf("Android list has %d apps, server has %d", len(f.Android), len(AndroidPasskeyApps))
	}
	for i, pkg := range f.Android {
		if pkg != AndroidPasskeyApps[i].Package {
			t.Fatalf("Android app %d: %q, server %q", i, pkg, AndroidPasskeyApps[i].Package)
		}
	}
}

// The Android identities match their sources: news.choir.autoradio carries
// Google Play App Signing's three Quantum-ready + legacy certificates, and
// news.choir.autoradio.lab.one matches the physical A0 manifest and apksigner
// evidence.
func TestAndroidPasskeyIdentityMatchesManifestAndEvidence(t *testing.T) {
	if len(AndroidPasskeyApps) != 2 {
		t.Fatalf("Android passkey apps = %d, want 2", len(AndroidPasskeyApps))
	}

	prod := AndroidPasskeyApps[0]
	if prod.Package != "news.choir.autoradio" {
		t.Fatalf("production Android package = %q", prod.Package)
	}
	wantProdOrigins := []string{
		"android:apk-key-hash:jFCJYbh7n0cosQ_P0q2gR0HYGDVFn0QN4G9hevme60M",
		"android:apk-key-hash:FBSpswbrxUYUUXW8mq3eueCA3dAMFGC3QIpTbdDQ4xo",
		"android:apk-key-hash:enf6rWGscV3iU6AOx7vOP1-uvr_5LGEIqi3iCzeq6HA",
	}
	prodOrigins, err := AndroidAPKKeyHashOrigins(prod)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(prodOrigins, ",") != strings.Join(wantProdOrigins, ",") {
		t.Fatalf("production Android origins = %v, want %v", prodOrigins, wantProdOrigins)
	}
	wantProdFingerprints := []string{
		"8C:50:89:61:B8:7B:9F:47:28:B1:0F:CF:D2:AD:A0:47:41:D8:18:35:45:9F:44:0D:E0:6F:61:7A:F9:9E:EB:43",
		"14:14:A9:B3:06:EB:C5:46:14:51:75:BC:9A:AD:DE:B9:E0:80:DD:D0:0C:14:60:B7:40:8A:53:6D:D0:D0:E3:1A",
		"7A:77:FA:AD:61:AC:71:5D:E2:53:A0:0E:C7:BB:CE:3F:5F:AE:BE:BF:F9:2C:61:08:AA:2D:E2:0B:37:AA:E8:70",
	}
	if got := prod.SHA256Fingerprints(); strings.Join(got, ",") != strings.Join(wantProdFingerprints, ",") {
		t.Fatalf("production assetlinks fingerprints = %v, want %v", got, wantProdFingerprints)
	}

	got := AndroidPasskeyApps[1]
	if got.Package != "news.choir.autoradio.lab.one" {
		t.Fatalf("lab-one Android package = %q", got.Package)
	}
	if len(got.CertSHA256s) != 1 || got.CertSHA256s[0] != "dfe9767c642a2f864b297049bde97c0836cb58d5ce516ffe7a7da11f6fec9ea7" {
		t.Fatalf("lab-one Android certificates = %v", got.CertSHA256s)
	}

	raw, err := os.ReadFile("../../mobile/AutoradioLab/app.json")
	if err != nil {
		t.Fatal(err)
	}
	var manifest struct {
		App struct{ ID string } `json:"app"`
		Variants map[string]struct {
			IDSuffix string            `json:"idSuffix"`
			Env      map[string]string `json:"env"`
		} `json:"variants"`
	}
	if err := json.Unmarshal(raw, &manifest); err != nil {
		t.Fatal(err)
	}
	if manifest.App.ID != prod.Package {
		t.Fatalf("production manifest app.id = %q, want %q", manifest.App.ID, prod.Package)
	}
	lab := manifest.Variants["lab-one"]
	if lab.IDSuffix != ".lab.one" || manifest.App.ID+lab.IDSuffix != got.Package || lab.Env["APP_ID"] != got.Package {
		t.Fatalf("lab-one manifest = %q + %q / %q, want %q", manifest.App.ID, lab.IDSuffix, lab.Env["APP_ID"], got.Package)
	}

	evidence, err := os.ReadFile("../../docs/evidence/android-a0-2026-11-26/artifact.txt")
	if err != nil {
		t.Fatal(err)
	}
	var fingerprint string
	for _, line := range strings.Split(string(evidence), "\n") {
		if value, ok := strings.CutPrefix(line, "signing_certificate_sha256="); ok {
			fingerprint = value
		}
	}
	if fingerprint != got.CertSHA256s[0] {
		t.Fatalf("A0 signing certificate = %q, canonical %q", fingerprint, got.CertSHA256s[0])
	}
	labOrigins, err := AndroidAPKKeyHashOrigins(got)
	if err != nil {
		t.Fatal(err)
	}
	if want := "android:apk-key-hash:3-l2fGQqL4ZLKXBJvel8CDbLWNXOUW_-en2hH2_snqc"; len(labOrigins) != 1 || labOrigins[0] != want {
		t.Fatalf("lab-one Android origins = %v, want [%q]", labOrigins, want)
	}
	if want := "DF:E9:76:7C:64:2A:2F:86:4B:29:70:49:BD:E9:7C:08:36:CB:58:D5:CE:51:6F:FE:7A:7D:A1:1F:6F:EC:9E:A7"; len(got.SHA256Fingerprints()) != 1 || got.SHA256Fingerprints()[0] != want {
		t.Fatalf("lab-one assetlinks fingerprints = %v, want [%q]", got.SHA256Fingerprints(), want)
	}
	all, err := AllAndroidAPKKeyHashOrigins()
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 4 {
		t.Fatalf("total Android origins = %d, want 4", len(all))
	}
}

func TestAndroidAPKKeyHashOriginsRefusesInvalidCertificates(t *testing.T) {
	if origins, err := AndroidAPKKeyHashOrigins(AndroidApp{Package: "", CertSHA256s: []string{strings.Repeat("0", 64)}}); err == nil || len(origins) != 0 {
		t.Fatalf("empty package produced origins %v, error %v", origins, err)
	}
	if origins, err := AndroidAPKKeyHashOrigins(AndroidApp{Package: "news.choir.autoradio", CertSHA256s: nil}); err == nil || len(origins) != 0 {
		t.Fatalf("empty cert list produced origins %v, error %v", origins, err)
	}
	dup := strings.Repeat("a", 64)
	if origins, err := AndroidAPKKeyHashOrigins(AndroidApp{Package: "news.choir.autoradio", CertSHA256s: []string{dup, strings.ToUpper(dup)}}); err == nil || len(origins) != 0 {
		t.Fatalf("duplicate cert produced origins %v, error %v", origins, err)
	}
	for _, cert := range []string{"", "abc", strings.Repeat("0", 63), strings.Repeat("g", 64)} {
		if origins, err := AndroidAPKKeyHashOrigins(AndroidApp{Package: "news.choir.autoradio.lab.one", CertSHA256s: []string{cert}}); err == nil || len(origins) != 0 {
			t.Fatalf("certificate %q produced origins %v, error %v", cert, origins, err)
		}
	}
	certA := strings.Repeat("a", 64)
	certB := strings.Repeat("b", 64)
	if origins, err := allAndroidAPKKeyHashOrigins([]AndroidApp{
		{Package: "news.choir.autoradio", CertSHA256s: []string{certA}},
		{Package: "news.choir.autoradio", CertSHA256s: []string{certB}},
	}); err == nil || len(origins) != 0 {
		t.Fatalf("duplicate package produced origins %v, error %v", origins, err)
	}
	if origins, err := allAndroidAPKKeyHashOrigins([]AndroidApp{
		{Package: "news.choir.autoradio", CertSHA256s: []string{certA}},
		{Package: "news.choir.autoradio.lab.one", CertSHA256s: []string{certA}},
	}); err == nil || len(origins) != 0 {
		t.Fatalf("cross-package duplicate cert produced origins %v, error %v", origins, err)
	}
}

// The Android record adds an association and an accepted origin. It does not
// turn the finish route's client-supplied app label into an authorization or
// add a production Android package to the fixed Apple list.
func TestAndroidRecordDoesNotChangeAppLabelAuthorization(t *testing.T) {
	if !Known("news.choir.autoradio.lab.one") || Known("news.choir.autoradio") != true || Known("news.choir.autoradio.lab") {
		t.Fatal("the fixed app-label list changed")
	}
	got := WebCredentialApps()
	if len(got) != 2 || got[0] != "S47GERGJZ3.news.choir.autoradio" || got[1] != "S47GERGJZ3.news.choir.autoradio.lab.one" {
		t.Fatalf("Apple association apps = %v", got)
	}
}
