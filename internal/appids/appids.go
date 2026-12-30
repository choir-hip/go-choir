// Package appids is the one list of the phone app builds that may use
// choir.news passkeys. The association file (internal/proxy) serves it and
// the passkey finish routes (internal/auth) accept only the bundle ids on it,
// so a name the server accepts is always an app that can exist. A client names
// its app by one of these and never supplies free text. Adding an app is a
// change here, and a build signed with an App ID that carries Associated
// Domains.
package appids

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strings"
)

// App is one signed build: the Apple team that signs it and its bundle id. The
// association file names an app by "<team>.<bundle id>".
type App struct {
	Team   string
	Bundle string
}

// AppID is the signed application identifier, "<team>.<bundle id>".
func (a App) AppID() string { return a.Team + "." + a.Bundle }

// PasskeyApps are the builds that can use choir.news passkeys, all on team
// S47GERGJZ3.
//   - news.choir.autoradio: the App Store app; its App ID has Associated
//     Domains enabled in the developer account.
//   - news.choir.autoradio.lab.one: the development app on the same team. It
//     matches only in a build signed with an explicit App ID that carries
//     Associated Domains; a wildcard profile does not.
//
// The first development app, news.choir.autoradio.lab, is NOT listed: it is
// signed by a free team (QSGU6VRJL6, mobile/README.md), which cannot carry
// Associated Domains, so no entry could ever match it and no passkey can be
// made in it. Apple caches the association file for about a day; remove an
// entry when its app is retired.
var PasskeyApps = []App{
	{Team: "S47GERGJZ3", Bundle: "news.choir.autoradio"},
	{Team: "S47GERGJZ3", Bundle: "news.choir.autoradio.lab.one"},
}

// AndroidApp is one installed Android package and the SHA-256 digests of the
// certificates that sign it (Google Play App Signing with Quantum-ready hybrid
// signing exposes multiple active signing certificates for one package). The
// fingerprints are public; no private key belongs in this repository.
type AndroidApp struct {
	Package     string
	CertSHA256s []string
}

// AndroidPasskeyApps is the canonical Android association list.
//   - news.choir.autoradio: the Google Play release app, signed by Play App
//     Signing (Quantum-ready hybrid Classical + Post-quantum keys and legacy
//     pre-Android 17 signing key).
//   - news.choir.autoradio.lab.one: the A0 physical-device build, signed with
//     this Mac's Android debug certificate.
//
// The finish route's `app` field remains a label from PasskeyApps; this record
// adds no label authorization.
var AndroidPasskeyApps = []AndroidApp{
	{
		Package: "news.choir.autoradio",
		CertSHA256s: []string{
			"8c508961b87b9f4728b10fcfd2ada04741d81835459f440de06f617af99eeb43",
			"1414a9b306ebc546145175bc9aaddeb9e080ddd00c1460b7408a536dd0d0e31a",
			"7a77faad61ac715de253a00ec7bbce3f5faebebff92c6108aa2de20b37aae870",
		},
	},
	{
		Package: "news.choir.autoradio.lab.one",
		CertSHA256s: []string{
			"dfe9767c642a2f864b297049bde97c0836cb58d5ce516ffe7a7da11f6fec9ea7",
		},
	},
}

func formatSHA256Fingerprint(cert string) string {
	s := strings.ToUpper(cert)
	var out strings.Builder
	for i := 0; i+1 < len(s); i += 2 {
		if i != 0 {
			out.WriteByte(':')
		}
		out.WriteString(s[i : i+2])
	}
	return out.String()
}

// SHA256Fingerprints returns the colon-separated uppercase forms Digital Asset
// Links uses. AndroidAPKKeyHashOrigins validates the same bytes before deriving
// origins.
func (a AndroidApp) SHA256Fingerprints() []string {
	out := make([]string, 0, len(a.CertSHA256s))
	for _, cert := range a.CertSHA256s {
		out = append(out, formatSHA256Fingerprint(cert))
	}
	return out
}

// AndroidAPKKeyHashOrigins returns the Credential Manager origins for every
// signing certificate of an Android package:
// android:apk-key-hash:<base64url(certificate SHA-256 bytes)>.
// Each fingerprint is already the SHA-256 digest; it is encoded, not hashed a
// second time. Any missing, malformed or duplicate certificate is an error
// rather than a partially trusted origin list.
func AndroidAPKKeyHashOrigins(a AndroidApp) ([]string, error) {
	if a.Package == "" {
		return nil, fmt.Errorf("Android passkey app has no package")
	}
	if len(a.CertSHA256s) == 0 {
		return nil, fmt.Errorf("Android passkey app %q has no certificates", a.Package)
	}
	seen := make(map[string]struct{}, len(a.CertSHA256s))
	out := make([]string, 0, len(a.CertSHA256s))
	for _, cert := range a.CertSHA256s {
		raw, err := hex.DecodeString(cert)
		if err != nil {
			return nil, fmt.Errorf("Android passkey certificate is not hex: %w", err)
		}
		if len(raw) != sha256.Size {
			return nil, fmt.Errorf("Android passkey certificate has %d bytes, want %d", len(raw), sha256.Size)
		}
		key := strings.ToLower(cert)
		if _, dup := seen[key]; dup {
			return nil, fmt.Errorf("Android passkey app %q has duplicate certificate %s", a.Package, cert)
		}
		seen[key] = struct{}{}
		out = append(out, "android:apk-key-hash:"+base64.RawURLEncoding.EncodeToString(raw))
	}
	return out, nil
}

// AllAndroidAPKKeyHashOrigins returns every configured Android Credential
// Manager origin in canonical AndroidPasskeyApps order, refusing duplicate
// packages or duplicate origins.
func AllAndroidAPKKeyHashOrigins() ([]string, error) {
	return allAndroidAPKKeyHashOrigins(AndroidPasskeyApps)
}

func allAndroidAPKKeyHashOrigins(apps []AndroidApp) ([]string, error) {
	seenPackages := make(map[string]struct{}, len(apps))
	seenOrigins := make(map[string]struct{})
	var out []string
	for _, app := range apps {
		if _, dup := seenPackages[app.Package]; dup {
			return nil, fmt.Errorf("duplicate Android passkey package %q", app.Package)
		}
		seenPackages[app.Package] = struct{}{}
		origins, err := AndroidAPKKeyHashOrigins(app)
		if err != nil {
			return nil, err
		}
		for _, o := range origins {
			if _, dup := seenOrigins[o]; dup {
				return nil, fmt.Errorf("duplicate Android passkey origin %s", o)
			}
			seenOrigins[o] = struct{}{}
			out = append(out, o)
		}
	}
	return out, nil
}

// Known reports whether bundle is the bundle id of one of PasskeyApps.
func Known(bundle string) bool {
	for _, a := range PasskeyApps {
		if a.Bundle == bundle {
			return true
		}
	}
	return false
}

// WebCredentialApps are the `webcredentials.apps` entries of the
// apple-app-site-association file.
func WebCredentialApps() []string {
	out := make([]string, 0, len(PasskeyApps))
	for _, a := range PasskeyApps {
		out = append(out, a.AppID())
	}
	return out
}
