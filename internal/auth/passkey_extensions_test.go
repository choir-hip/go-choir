package auth

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
)

func decodeExtensionOutputs(t *testing.T, raw string) protocol.AuthenticationExtensionsClientOutputs {
	t.Helper()
	var results protocol.AuthenticationExtensionsClientOutputs
	if err := json.Unmarshal([]byte(raw), &results); err != nil {
		t.Fatalf("unmarshal client extension results %s: %v", raw, err)
	}
	return results
}

// The PRF capability recorded at registration is read from the
// clientExtensionResults.prf.enabled member emitted by real passkey clients.
func TestPasskeyPRFEnabledReadsPRFOutput(t *testing.T) {
	for _, tc := range []struct {
		name string
		raw  string
		want bool
	}{
		{"enabled true", `{"prf":{"enabled":true}}`, true},
		{"enabled false", `{"prf":{"enabled":false}}`, false},
		{"prf without enabled", `{"prf":{}}`, false},
		{"other extension", `{"credProps":{"rk":true}}`, false},
		{"empty", `{}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := passkeyPRFEnabled(decodeExtensionOutputs(t, tc.raw)); got != tc.want {
				t.Fatalf("passkeyPRFEnabled(%s) = %v, want %v", tc.raw, got, tc.want)
			}
		})
	}
}

// Login root unwrap reads the base64url PRF first result bound by the client
// and accepts only a 32-byte secret.
func TestPRFResultFirstReadsAndValidatesJSONOutput(t *testing.T) {
	secret := bytes.Repeat([]byte{0x2a}, 32)
	valid := `{"prf":{"results":{"first":"` + base64.RawURLEncoding.EncodeToString(secret) + `"}}}`
	got, err := prfResultFirst(decodeExtensionOutputs(t, valid))
	if err != nil {
		t.Fatalf("prfResultFirst(valid): %v", err)
	}
	if !bytes.Equal(got, secret) {
		t.Fatalf("prfResultFirst(valid) = %x, want %x", got, secret)
	}

	short := base64.RawURLEncoding.EncodeToString(secret[:31])
	for _, tc := range []struct {
		name string
		raw  string
	}{
		{"missing prf", `{}`},
		{"missing results", `{"prf":{"enabled":true}}`},
		{"missing first", `{"prf":{"results":{}}}`},
		{"short secret", `{"prf":{"results":{"first":"` + short + `"}}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := prfResultFirst(decodeExtensionOutputs(t, tc.raw)); err == nil {
				t.Fatalf("prfResultFirst(%s) succeeded, want an error", tc.raw)
			}
		})
	}
}

// Registration requests the bare PRF probe that tells the client to report
// credential support.
func TestRegisterBeginRequestsBarePRFProbe(t *testing.T) {
	h, _ := testHandlerEnv(t)
	rec := registerBeginFor(t, h, "prf-probe@example.com")
	if rec.Code != http.StatusOK {
		t.Fatalf("register/begin status = %d: %s", rec.Code, rec.Body.String())
	}
	body := decodeMap(t, rec)
	pk, ok := body["publicKey"].(map[string]any)
	if !ok {
		t.Fatalf("publicKey missing: %v", body)
	}
	exts, ok := pk["extensions"].(map[string]any)
	if !ok {
		t.Fatalf("publicKey.extensions missing: %v", pk)
	}
	prf, ok := exts["prf"].(map[string]any)
	if !ok || len(prf) != 0 {
		t.Fatalf("publicKey.extensions.prf = %#v, want an empty PRF probe object", exts["prf"])
	}
}

// A PRF-capable credential's login begin request carries the stored 32-byte
// salt as the base64url first evaluation input.
func TestLoginBeginRequestsPRFEvaluationWithStoredSalt(t *testing.T) {
	h, _ := testHandlerEnv(t)
	user, err := h.store.CreateUser("prf-begin-owner", "prf-begin@example.com")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	credential := &Credential{
		ID:              "prf-begin-credential",
		UserID:          user.ID,
		PublicKey:       []byte("fake-public-key"),
		AttestationType: "none",
		Transport:       `["internal"]`,
		AAGUID:          make([]byte, 16),
		Flags:           "{}",
		CreatedAt:       time.Now().UTC(),
	}
	if err := h.store.CreateCredential(credential); err != nil {
		t.Fatalf("CreateCredential: %v", err)
	}
	salt := bytes.Repeat([]byte{0x5c}, 32)
	if err := h.store.SetCredentialPRFCapable(credential.ID, salt); err != nil {
		t.Fatalf("SetCredentialPRFCapable: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/auth/login/begin", bytes.NewBufferString(`{"email":"prf-begin@example.com"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.HandleLoginBegin(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("login/begin status = %d: %s", rec.Code, rec.Body.String())
	}
	body := decodeMap(t, rec)
	pk, ok := body["publicKey"].(map[string]any)
	if !ok {
		t.Fatalf("publicKey missing: %v", body)
	}
	exts, ok := pk["extensions"].(map[string]any)
	if !ok {
		t.Fatalf("publicKey.extensions missing: %v", pk)
	}
	prf, ok := exts["prf"].(map[string]any)
	if !ok {
		t.Fatalf("publicKey.extensions.prf missing: %#v", exts)
	}
	eval, ok := prf["eval"].(map[string]any)
	if !ok {
		t.Fatalf("prf.eval missing: %#v", prf)
	}
	if eval["first"] != base64.RawURLEncoding.EncodeToString(salt) {
		t.Fatalf("prf.eval.first = %#v, want base64url salt %q", eval["first"], base64.RawURLEncoding.EncodeToString(salt))
	}
	if _, present := eval["second"]; present {
		t.Fatalf("prf.eval unexpectedly carried second: %#v", eval)
	}
}
