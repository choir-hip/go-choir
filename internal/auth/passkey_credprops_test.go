package auth

import (
	"context"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// These tests use appEnv, which builds the WebAuthn instance with the same
// config shape cmd/auth uses: the zero-value ExtensionsUnsolicitedOutputPolicy
// (Reject). They must fail if production policy is weakened to ignore
// unsolicited outputs.
func assertRegistrationRequestsCredPropsAndPRF(t *testing.T, options map[string]any) {
	t.Helper()
	pk, ok := options["publicKey"].(map[string]any)
	if !ok {
		t.Fatalf("publicKey missing: %v", options)
	}
	exts, ok := pk["extensions"].(map[string]any)
	if !ok {
		t.Fatalf("publicKey.extensions missing: %v", pk)
	}
	if credProps, ok := exts["credProps"].(bool); !ok || !credProps {
		t.Fatalf("publicKey.extensions.credProps = %#v, want true", exts["credProps"])
	}
	if prf, ok := exts["prf"].(map[string]any); !ok || len(prf) != 0 {
		t.Fatalf("publicKey.extensions.prf = %#v, want the bare PRF probe object", exts["prf"])
	}
	if len(exts) != 2 {
		t.Fatalf("publicKey.extensions has unexpected requests: %#v", exts)
	}
}

// signedAppleRegistration builds the RegistrationResponseJSON shape pinned
// Exact's packages/passkeys/apple/Passkeys.swift returns: platform attachment,
// attestationObject plus authenticatorData/publicKeyAlgorithm/publicKey/
// transports, and caller-supplied clientExtensionResults. The packed
// self-attestation is signed by the credential key so verification exercises
// a real attestation signature, not only an unsigned "none" stub.
func (p *softPasskey) signedAppleRegistration(t *testing.T, options map[string]any, origin string, results map[string]any) []byte {
	t.Helper()
	pk := options["publicKey"].(map[string]any)
	challenge := pk["challenge"].(string)
	if u, ok := pk["user"].(map[string]any); ok {
		p.handle, _ = base64.RawURLEncoding.DecodeString(u["id"].(string))
	}
	x := p.key.PublicKey.X.FillBytes(make([]byte, 32))
	y := p.key.PublicKey.Y.FillBytes(make([]byte, 32))
	var cose []byte
	cose = append(cose, cborHead(5, 5)...)
	cose = append(cose, cborInt(1)...)
	cose = append(cose, cborInt(2)...)
	cose = append(cose, cborInt(3)...)
	cose = append(cose, cborInt(-7)...)
	cose = append(cose, cborInt(-1)...)
	cose = append(cose, cborInt(1)...)
	cose = append(cose, cborInt(-2)...)
	cose = append(cose, cborBytes(x)...)
	cose = append(cose, cborInt(-3)...)
	cose = append(cose, cborBytes(y)...)
	flags := byte(0x01 | 0x04 | 0x40 | 0x08 | 0x10) // UP, UV, AT, BE, BS: a synced platform passkey
	auth := append(rpHash(), flags, 0, 0, 0, 0)
	auth = append(auth, make([]byte, 16)...)
	auth = append(auth, byte(len(p.id)>>8), byte(len(p.id)))
	auth = append(auth, p.id...)
	auth = append(auth, cose...)
	cd := fmt.Sprintf(`{"type":"webauthn.create","challenge":%q,"origin":%q,"crossOrigin":false}`, challenge, origin)
	cdBytes := []byte(cd)
	cdHash := sha256.Sum256(cdBytes)
	digest := sha256.Sum256(append(append([]byte{}, auth...), cdHash[:]...))
	sig, err := ecdsa.SignASN1(rand.Reader, p.key, digest[:])
	if err != nil {
		t.Fatalf("sign packed self attestation: %v", err)
	}
	var attStmt []byte
	attStmt = append(attStmt, cborHead(5, 2)...)
	attStmt = append(attStmt, cborText("alg")...)
	attStmt = append(attStmt, cborInt(-7)...)
	attStmt = append(attStmt, cborText("sig")...)
	attStmt = append(attStmt, cborBytes(sig)...)
	var att []byte
	att = append(att, cborHead(5, 3)...)
	att = append(att, cborText("fmt")...)
	att = append(att, cborText("packed")...)
	att = append(att, cborText("attStmt")...)
	att = append(att, attStmt...)
	att = append(att, cborText("authData")...)
	att = append(att, cborBytes(auth)...)
	spki, err := x509.MarshalPKIXPublicKey(&p.key.PublicKey)
	if err != nil {
		t.Fatalf("marshall public key: %v", err)
	}
	out, err := json.Marshal(map[string]any{
		"id": b64(p.id), "rawId": b64(p.id), "type": "public-key",
		"authenticatorAttachment": "platform",
		"response": map[string]any{
			"clientDataJSON":      b64(cdBytes),
			"attestationObject":   b64(att),
			"authenticatorData":   b64(auth),
			"transports":          []string{"internal", "hybrid"},
			"publicKeyAlgorithm":  -7,
			"publicKey":           b64(spki),
		},
		"clientExtensionResults": results,
	})
	if err != nil {
		t.Fatalf("marshal Apple-shaped response: %v", err)
	}
	return out
}

// Register begin and recovery verify must explicitly solicit both extensions:
// Apple reports credProps.rk=true unconditionally and PRF only when probed, and
// go-webauthn v0.18 rejects any client extension output that was not requested.
func TestRegisterBeginRequestsCredPropsAndPRFProbe(t *testing.T) {
	h := appEnv(t)
	rec := registerBeginFor(t, h, "credprops-begin@example.com")
	if rec.Code != http.StatusOK {
		t.Fatalf("register/begin status = %d: %s", rec.Code, rec.Body.String())
	}
	assertRegistrationRequestsCredPropsAndPRF(t, decodeMap(t, rec))
}

func recoveryStartFor(t *testing.T, h *Handler, email string) (*User, map[string]any) {
	t.Helper()
	if rec := createAccount(t, h, email, newSoftPasskey(t), testOrigin); rec.Code != http.StatusOK {
		t.Fatalf("setup account = %d: %s", rec.Code, rec.Body.String())
	}
	user, err := h.store.GetUserByEmail(email)
	if err != nil {
		t.Fatalf("lookup recovery owner: %v", err)
	}
	token, err := h.store.CreateRecoveryToken(context.Background(), user.ID, user.Email, hashEmail(user.Email), hashIP("127.0.0.1"))
	if err != nil {
		t.Fatalf("create recovery token: %v", err)
	}
	rec := postRecoveryVerify(t, h, token)
	if rec.Code != http.StatusOK {
		t.Fatalf("recovery/verify status = %d: %s", rec.Code, rec.Body.String())
	}
	return user, decodeMap(t, rec)
}

func TestRecoveryVerifyRequestsCredPropsAndPRFProbe(t *testing.T) {
	h := appEnv(t)
	_, opts := recoveryStartFor(t, h, "credprops-recovery-begin@example.com")
	assertRegistrationRequestsCredPropsAndPRF(t, opts)
}

func TestRegisterFinishAcceptsSignedAppleCredPropsAndPRF(t *testing.T) {
	h := appEnv(t)
	email := "apple-register@example.com"
	begin := registerBeginFor(t, h, email)
	if begin.Code != http.StatusOK {
		t.Fatalf("register/begin = %d: %s", begin.Code, begin.Body.String())
	}
	p := newSoftPasskey(t)
	cred := p.signedAppleRegistration(t, decodeMap(t, begin), testOrigin, map[string]any{
		"credProps": map[string]any{"rk": true},
		"prf":       map[string]any{"enabled": true},
	})
	rec := postJSON(h.HandleAppRegisterFinish, appFinishBody(testApp, cred))
	if rec.Code != http.StatusOK {
		t.Fatalf("register/finish with Apple-shaped response = %d: %s", rec.Code, rec.Body.String())
	}
	user, err := h.store.GetUserByEmail(email)
	if err != nil {
		t.Fatalf("lookup registered user: %v", err)
	}
	creds, err := h.store.GetCredentialsByUserID(user.ID)
	if err != nil || len(creds) != 1 || creds[0].ID != b64(p.id) || creds[0].UserID != user.ID {
		t.Fatalf("stored credentials = %+v (err %v), want the Apple credential owned by %s", creds, err, user.ID)
	}
	capable, salt, err := h.store.GetCredentialPRFInfo(creds[0].ID)
	if err != nil || !capable || len(salt) != 32 {
		t.Fatalf("PRF capability = %v salt %d err %v, want a 32-byte PRF capability", capable, len(salt), err)
	}
	login := postJSON(h.HandleLoginBegin, map[string]string{"email": email})
	if login.Code != http.StatusOK {
		t.Fatalf("login/begin after Apple registration = %d: %s", login.Code, login.Body.String())
	}
	loginPK := decodeMap(t, login)["publicKey"].(map[string]any)
	prf := loginPK["extensions"].(map[string]any)["prf"].(map[string]any)
	eval := prf["eval"].(map[string]any)
	if eval["first"] != base64.RawURLEncoding.EncodeToString(salt) {
		t.Fatalf("login/begin PRF salt = %#v, want the stored %q", eval["first"], base64.RawURLEncoding.EncodeToString(salt))
	}
}

func TestRegisterFinishAcceptsOmittedCredProps(t *testing.T) {
	for i, tc := range []struct {
		name    string
		results map[string]any
		wantPRF bool
	}{
		{"prf only", map[string]any{"prf": map[string]any{"enabled": true}}, true},
		{"prf disabled", map[string]any{"prf": map[string]any{"enabled": false}}, false},
		{"no extension outputs", map[string]any{}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := appEnv(t)
			email := fmt.Sprintf("credprops-omitted-%d@example.com", i)
			begin := registerBeginFor(t, h, email)
			if begin.Code != http.StatusOK {
				t.Fatalf("register/begin = %d: %s", begin.Code, begin.Body.String())
			}
			p := newSoftPasskey(t)
			rec := postJSON(h.HandleAppRegisterFinish, appFinishBody(testApp, p.signedAppleRegistration(t, decodeMap(t, begin), testOrigin, tc.results)))
			if rec.Code != http.StatusOK {
				t.Fatalf("register/finish without credProps = %d: %s", rec.Code, rec.Body.String())
			}
			user, err := h.store.GetUserByEmail(email)
			if err != nil {
				t.Fatalf("lookup user: %v", err)
			}
			capable, salt, err := h.store.GetCredentialPRFInfo(b64(p.id))
			if err != nil || capable != tc.wantPRF {
				t.Fatalf("PRF capability = %v (want %v) err %v", capable, tc.wantPRF, err)
			}
			if tc.wantPRF && len(salt) != 32 {
				t.Fatalf("PRF salt bytes = %d, want 32", len(salt))
			}
			creds, err := h.store.GetCredentialsByUserID(user.ID)
			if err != nil || len(creds) != 1 {
				t.Fatalf("credentials = %d (err %v), want 1", len(creds), err)
			}
		})
	}
}

func TestRegisterFinishRejectsUnsolicitedExtensionOutput(t *testing.T) {
	for i, tc := range []struct {
		name    string
		results map[string]any
		want    string
	}{
		{"unrelated modelled output", map[string]any{"largeBlob": map[string]any{"supported": true}}, "largeBlob"},
		{"unrelated unmodelled output", map[string]any{"vendorThing": true}, "vendorThing"},
		{"authentication-only output", map[string]any{"appid": true}, "appid"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := appEnv(t)
			email := fmt.Sprintf("unsolicited-register-%d@example.com", i)
			begin := registerBeginFor(t, h, email)
			if begin.Code != http.StatusOK {
				t.Fatalf("register/begin = %d: %s", begin.Code, begin.Body.String())
			}
			p := newSoftPasskey(t)
			rec := postJSON(h.HandleAppRegisterFinish, appFinishBody(testApp, p.signedAppleRegistration(t, decodeMap(t, begin), testOrigin, tc.results)))
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("register/finish with unsolicited %s = %d, want 400: %s", tc.want, rec.Code, rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), tc.want) {
				t.Fatalf("refusal does not name %s: %s", tc.want, rec.Body.String())
			}
			if _, err := h.store.GetUserByEmail(email); err == nil {
				t.Fatalf("account was created despite unsolicited %s output", tc.want)
			}
			var creds int
			_ = h.store.DB().QueryRow(`SELECT COUNT(*) FROM credentials`).Scan(&creds)
			if creds != 0 {
				t.Fatalf("credentials = %d after refused registration, want 0", creds)
			}
		})
	}
}

func TestAppleShapedRegistrationStillRejectsWrongOrigin(t *testing.T) {
	h := appEnv(t)
	email := "apple-wrong-origin@example.com"
	begin := registerBeginFor(t, h, email)
	if begin.Code != http.StatusOK {
		t.Fatalf("register/begin = %d: %s", begin.Code, begin.Body.String())
	}
	p := newSoftPasskey(t)
	cred := p.signedAppleRegistration(t, decodeMap(t, begin), "https://evil.example", map[string]any{
		"credProps": map[string]any{"rk": true},
		"prf":       map[string]any{"enabled": true},
	})
	rec := postJSON(h.HandleAppRegisterFinish, appFinishBody(testApp, cred))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("register/finish with wrong origin = %d, want 400: %s", rec.Code, rec.Body.String())
	}
	if _, err := h.store.GetUserByEmail(email); err == nil {
		t.Fatal("account was created from a wrong-origin Apple-shaped response")
	}
}

func TestRecoveryFinishAcceptsSignedAppleCredPropsAndPRF(t *testing.T) {
	h := appEnv(t)
	user, opts := recoveryStartFor(t, h, "apple-recovery@example.com")
	p := newSoftPasskey(t)
	cred := p.signedAppleRegistration(t, opts, testOrigin, map[string]any{
		"credProps": map[string]any{"rk": true},
		"prf":       map[string]any{"enabled": true},
	})
	rec := postJSON(h.HandleRegisterFinish, cred)
	if rec.Code != http.StatusOK {
		t.Fatalf("recovery register/finish with Apple-shaped response = %d: %s", rec.Code, rec.Body.String())
	}
	if got := decodeMap(t, rec)["user"].(map[string]any)["id"]; got != user.ID {
		t.Fatalf("recovery finish issued user %#v, want %s", got, user.ID)
	}
	creds, err := h.store.GetCredentialsByUserID(user.ID)
	if err != nil || len(creds) != 2 {
		t.Fatalf("credentials = %d (err %v), want 2 after recovery", len(creds), err)
	}
	var found *Credential
	for i := range creds {
		if creds[i].ID == b64(p.id) {
			found = &creds[i]
		}
	}
	if found == nil || found.UserID != user.ID {
		t.Fatalf("recovered credential = %+v, want %s owned by %s", found, b64(p.id), user.ID)
	}
	capable, salt, err := h.store.GetCredentialPRFInfo(found.ID)
	if err != nil || !capable || len(salt) != 32 {
		t.Fatalf("recovered PRF capability = %v salt %d err %v, want a 32-byte PRF capability", capable, len(salt), err)
	}
}

func TestRecoveryFinishAcceptsOmittedCredProps(t *testing.T) {
	for i, tc := range []struct {
		name    string
		results map[string]any
		wantPRF bool
	}{
		{"prf only", map[string]any{"prf": map[string]any{"enabled": true}}, true},
		{"no extension outputs", map[string]any{}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := appEnv(t)
			user, opts := recoveryStartFor(t, h, fmt.Sprintf("credprops-recovery-omitted-%d@example.com", i))
			p := newSoftPasskey(t)
			rec := postJSON(h.HandleRegisterFinish, p.signedAppleRegistration(t, opts, testOrigin, tc.results))
			if rec.Code != http.StatusOK {
				t.Fatalf("recovery register/finish without credProps = %d: %s", rec.Code, rec.Body.String())
			}
			creds, err := h.store.GetCredentialsByUserID(user.ID)
			if err != nil || len(creds) != 2 {
				t.Fatalf("credentials = %d (err %v), want 2 after recovery", len(creds), err)
			}
			capable, salt, err := h.store.GetCredentialPRFInfo(b64(p.id))
			if err != nil || capable != tc.wantPRF {
				t.Fatalf("recovered PRF capability = %v (want %v) err %v", capable, tc.wantPRF, err)
			}
			if tc.wantPRF && len(salt) != 32 {
				t.Fatalf("recovered PRF salt bytes = %d, want 32", len(salt))
			}
		})
	}
}

func TestRecoveryFinishRejectsUnsolicitedExtensionOutput(t *testing.T) {
	for i, tc := range []struct {
		name    string
		results map[string]any
		want    string
	}{
		{"unrelated modelled output", map[string]any{"largeBlob": map[string]any{"supported": true}}, "largeBlob"},
		{"unrelated unmodelled output", map[string]any{"vendorThing": true}, "vendorThing"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := appEnv(t)
			user, opts := recoveryStartFor(t, h, fmt.Sprintf("unsolicited-recovery-%d@example.com", i))
			p := newSoftPasskey(t)
			rec := postJSON(h.HandleRegisterFinish, p.signedAppleRegistration(t, opts, testOrigin, tc.results))
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("recovery register/finish with unsolicited %s = %d, want 400: %s", tc.want, rec.Code, rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), tc.want) {
				t.Fatalf("recovery refusal does not name %s: %s", tc.want, rec.Body.String())
			}
			creds, err := h.store.GetCredentialsByUserID(user.ID)
			if err != nil || len(creds) != 1 {
				t.Fatalf("credentials = %d (err %v) after refused recovery, want 1", len(creds), err)
			}
		})
	}
}
