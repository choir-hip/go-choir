package auth

import (
	"bytes"
	"context"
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
// transports, and caller-supplied clientExtensionResults. The server asks for
// attestation "none", so the attestation object carries no statement.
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
	var att []byte
	att = append(att, cborHead(5, 3)...)
	att = append(att, cborText("fmt")...)
	att = append(att, cborText("none")...)
	att = append(att, cborText("attStmt")...)
	att = append(att, cborHead(5, 0)...)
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
			"clientDataJSON":     b64(cdBytes),
			"attestationObject":  b64(att),
			"authenticatorData":  b64(auth),
			"transports":         []string{"internal", "hybrid"},
			"publicKeyAlgorithm": -7,
			"publicKey":          b64(spki),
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

// Recovery must not probe PRF: a second PRF-capable passkey would carry a salt
// login begin does not send.
func TestRecoveryVerifyRequestsOnlyCredProps(t *testing.T) {
	h := appEnv(t)
	_, opts := recoveryStartFor(t, h, "credprops-recovery-begin@example.com")
	exts, ok := opts["publicKey"].(map[string]any)["extensions"].(map[string]any)
	if !ok || len(exts) != 1 || exts["credProps"] != true {
		t.Fatalf("publicKey.extensions = %#v, want only credProps", exts)
	}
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
	if err != nil || len(creds) != 1 || creds[0].ID != string(p.id) || creds[0].UserID != user.ID {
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
			capable, salt, err := h.store.GetCredentialPRFInfo(string(p.id))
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

// assertWithPRF signs a login assertion that asks to unwrap the owner root and
// carries the given PRF output, as a client that evaluated the request does.
func (p *softPasskey) assertWithPRF(t *testing.T, options map[string]any, secret []byte) []byte {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal(p.assert(t, options, testOrigin), &body); err != nil {
		t.Fatalf("unmarshal assertion: %v", err)
	}
	body["unwrap_root"] = true
	body["clientExtensionResults"] = map[string]any{"prf": map[string]any{"results": map[string]any{"first": b64(secret)}}}
	out, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("marshal assertion: %v", err)
	}
	return out
}

// loginBeginFor checks the salt login begin evaluates and the passkeys it
// allows, in their base64url wire form.
func loginBeginFor(t *testing.T, h *Handler, email string, salt []byte, passkeys ...*softPasskey) map[string]any {
	t.Helper()
	rec := postJSON(h.HandleLoginBegin, map[string]string{"email": email})
	if rec.Code != http.StatusOK {
		t.Fatalf("login/begin = %d: %s", rec.Code, rec.Body.String())
	}
	options := decodeMap(t, rec)
	pk := options["publicKey"].(map[string]any)
	eval := pk["extensions"].(map[string]any)["prf"].(map[string]any)["eval"].(map[string]any)
	if eval["first"] != b64(salt) {
		t.Fatalf("login/begin PRF salt = %#v, want the original %q", eval["first"], b64(salt))
	}
	allowed := map[any]bool{}
	for _, c := range pk["allowCredentials"].([]any) {
		allowed[c.(map[string]any)["id"]] = true
	}
	if len(allowed) != len(passkeys) {
		t.Fatalf("allowCredentials = %#v, want %d passkeys", pk["allowCredentials"], len(passkeys))
	}
	for _, p := range passkeys {
		if !allowed[b64(p.id)] {
			t.Fatalf("allowCredentials = %#v, missing %q", pk["allowCredentials"], b64(p.id))
		}
	}
	return options
}

// An account with a PRF-capable passkey that recovers with an Apple passkey
// keeps its salt, its owner root and both ways in.
func TestRecoveryKeepsOriginalPRFSaltAndOwnerRoot(t *testing.T) {
	h := appEnv(t)
	email := "apple-recovery@example.com"
	begin := registerBeginFor(t, h, email)
	if begin.Code != http.StatusOK {
		t.Fatalf("register/begin = %d: %s", begin.Code, begin.Body.String())
	}
	original := newSoftPasskey(t)
	rec := postJSON(h.HandleAppRegisterFinish, appFinishBody(testApp, original.signedAppleRegistration(t, decodeMap(t, begin), testOrigin, map[string]any{
		"credProps": map[string]any{"rk": true},
		"prf":       map[string]any{"enabled": true},
	})))
	if rec.Code != http.StatusOK {
		t.Fatalf("register/finish = %d: %s", rec.Code, rec.Body.String())
	}
	user, err := h.store.GetUserByEmail(email)
	if err != nil {
		t.Fatalf("lookup user: %v", err)
	}
	capable, salt, err := h.store.GetCredentialPRFInfo(string(original.id))
	if err != nil || !capable || len(salt) != 32 {
		t.Fatalf("original PRF capability = %v salt %d err %v", capable, len(salt), err)
	}
	secret := bytes.Repeat([]byte{0x2a}, 32)
	held := []*softPasskey{original}
	login := func(p *softPasskey, secret []byte) map[string]any {
		t.Helper()
		options := loginBeginFor(t, h, email, salt, held...)
		rec := postJSON(h.HandleLoginFinish, p.assertWithPRF(t, options, secret))
		if rec.Code != http.StatusOK {
			t.Fatalf("login/finish = %d: %s", rec.Code, rec.Body.String())
		}
		return decodeMap(t, rec)
	}
	root, _ := login(original, secret)["root_key"].(string)
	if root == "" {
		t.Fatal("original passkey did not unwrap an owner root before recovery")
	}

	token, err := h.store.CreateRecoveryToken(context.Background(), user.ID, user.Email, hashEmail(user.Email), hashIP("127.0.0.1"))
	if err != nil {
		t.Fatalf("create recovery token: %v", err)
	}
	verify := postRecoveryVerify(t, h, token)
	if verify.Code != http.StatusOK {
		t.Fatalf("recovery/verify = %d: %s", verify.Code, verify.Body.String())
	}
	recovered := newSoftPasskey(t)
	rec = postJSON(h.HandleRegisterFinish, recovered.signedAppleRegistration(t, decodeMap(t, verify), testOrigin, map[string]any{
		"credProps": map[string]any{"rk": true},
	}))
	if rec.Code != http.StatusOK {
		t.Fatalf("recovery register/finish = %d: %s", rec.Code, rec.Body.String())
	}
	if got := decodeMap(t, rec)["user"].(map[string]any)["id"]; got != user.ID {
		t.Fatalf("recovery finish issued user %#v, want %s", got, user.ID)
	}

	creds, err := h.store.GetCredentialsByUserID(user.ID)
	if err != nil || len(creds) != 2 {
		t.Fatalf("credentials = %d (err %v), want 2 after recovery", len(creds), err)
	}
	ids := map[string]bool{creds[0].ID: true, creds[1].ID: true}
	if !ids[string(original.id)] || !ids[string(recovered.id)] {
		t.Fatalf("credential ids = %q, want the raw ids of both passkeys", ids)
	}
	capable, after, err := h.store.GetCredentialPRFInfo(string(original.id))
	if err != nil || !capable || !bytes.Equal(after, salt) {
		t.Fatalf("original PRF after recovery = %v salt %x err %v, want %x", capable, after, err, salt)
	}
	capable, after, err = h.store.GetCredentialPRFInfo(string(recovered.id))
	if err != nil || capable || after != nil {
		t.Fatalf("recovered PRF = %v salt %x err %v, want not capable", capable, after, err)
	}

	held = append(held, recovered)

	// The recovered passkey signs in even when its authenticator evaluates the
	// original salt, and gets and writes no root.
	answer := login(recovered, bytes.Repeat([]byte{0x7b}, 32))
	if got, _ := answer["root_key"].(string); got != "" {
		t.Fatalf("recovered passkey received root %q", got)
	}
	if got, _ := login(original, secret)["root_key"].(string); got != root {
		t.Fatalf("original passkey root after recovery = %q, want %q", got, root)
	}
	var wraps int
	if err := h.store.DB().QueryRow(`SELECT COUNT(*) FROM owner_root_key_wraps WHERE owner_id = ?`, user.ID).Scan(&wraps); err != nil || wraps != 1 {
		t.Fatalf("owner root wraps = %d (err %v), want 1", wraps, err)
	}
}

// A client that answers no extension output, as the web client does, recovers.
func TestRecoveryFinishAcceptsOmittedCredProps(t *testing.T) {
	h := appEnv(t)
	user, opts := recoveryStartFor(t, h, "credprops-recovery-omitted@example.com")
	p := newSoftPasskey(t)
	rec := postJSON(h.HandleRegisterFinish, p.signedAppleRegistration(t, opts, testOrigin, map[string]any{}))
	if rec.Code != http.StatusOK {
		t.Fatalf("recovery register/finish without credProps = %d: %s", rec.Code, rec.Body.String())
	}
	creds, err := h.store.GetCredentialsByUserID(user.ID)
	if err != nil || len(creds) != 2 {
		t.Fatalf("credentials = %d (err %v), want 2 after recovery", len(creds), err)
	}
	capable, salt, err := h.store.GetCredentialPRFInfo(string(p.id))
	if err != nil || capable || salt != nil {
		t.Fatalf("recovered PRF = %v salt %x err %v, want not capable", capable, salt, err)
	}
}

func TestRecoveryFinishRejectsWrongOrigin(t *testing.T) {
	h := appEnv(t)
	user, opts := recoveryStartFor(t, h, "apple-recovery-wrong-origin@example.com")
	p := newSoftPasskey(t)
	rec := postJSON(h.HandleRegisterFinish, p.signedAppleRegistration(t, opts, "https://evil.example", map[string]any{
		"credProps": map[string]any{"rk": true},
	}))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("recovery register/finish with wrong origin = %d, want 400: %s", rec.Code, rec.Body.String())
	}
	creds, err := h.store.GetCredentialsByUserID(user.ID)
	if err != nil || len(creds) != 1 {
		t.Fatalf("credentials = %d (err %v) after refused recovery, want 1", len(creds), err)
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
		{"unrequested PRF enabled", map[string]any{"credProps": map[string]any{"rk": true}, "prf": map[string]any{"enabled": true}}, "prf"},
		{"unrequested PRF disabled", map[string]any{"prf": map[string]any{"enabled": false}}, "prf"},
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
