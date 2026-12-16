package owneract

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// The host generates the key with the same two openssl commands as the
// activation script in nix/node-b.nix; the proxy and corpusd must load
// what it writes, through the systemd credential names.
func TestKeysGeneratedLikeActivationLoadAndVerify(t *testing.T) {
	openssl, err := exec.LookPath("openssl")
	if err != nil {
		t.Skip("openssl not on PATH")
	}
	dir := t.TempDir()
	key := filepath.Join(dir, CredentialName)
	pub := filepath.Join(dir, PublicCredentialName)
	if out, err := exec.Command(openssl, "genpkey", "-algorithm", "ed25519", "-out", key).CombinedOutput(); err != nil {
		t.Skipf("openssl cannot generate ed25519: %v %s", err, out)
	}
	if out, err := exec.Command(openssl, "pkey", "-in", key, "-pubout", "-out", pub).CombinedOutput(); err != nil {
		t.Fatalf("openssl pubout: %v %s", err, out)
	}
	t.Setenv(EnvKeyFile, "")
	t.Setenv(EnvPublicKeyFile, "")
	t.Setenv("CREDENTIALS_DIRECTORY", dir)
	signer, path, err := LoadSignerFromEnv()
	if err != nil || signer == nil || path != key {
		t.Fatalf("load signer: %v %q", err, path)
	}
	verifier, path, err := LoadVerifierFromEnv()
	if err != nil || verifier == nil || path != pub {
		t.Fatalf("load verifier: %v %q", err, path)
	}
	if signer.KeyID() != verifier.KeyID() {
		t.Fatalf("key ids differ: %s %s", signer.KeyID(), verifier.KeyID())
	}
	receipt, err := signer.Mint(Act{
		Kind: ActSelfDevModeSet, OwnerUserID: "u", AuthMethod: AuthMethodSession, CredentialRef: "session-jwt-sha256:x",
		ComputerID: "computer-a", Subject: map[string]any{"mode": "off", "expected_generation": uint64(3)},
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := Encode(receipt)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := Decode(encoded)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := verifier.Verify(decoded, "computer-a", ActSelfDevModeSet, time.Now()); err != nil {
		t.Fatalf("round-tripped receipt does not verify: %v", err)
	}
	if _, err := verifier.Verify(decoded, "computer-a", ActSelfDevModeSet, time.Now().Add(TTL+time.Second)); err == nil {
		t.Fatal("expired receipt verified")
	}
	// No key file: the proxy runs without receipts rather than failing.
	if err := os.Remove(key); err != nil {
		t.Fatal(err)
	}
	if signer, _, err := LoadSignerFromEnv(); signer != nil || err != nil {
		t.Fatalf("absent key: %v %v", signer, err)
	}
}

func TestTexturePublishOwnerActRoundTripAndSubjectBinding(t *testing.T) {
	dir := t.TempDir()
	openssl, err := exec.LookPath("openssl")
	if err != nil {
		t.Skip("openssl not on PATH")
	}
	key := filepath.Join(dir, CredentialName)
	pub := filepath.Join(dir, PublicCredentialName)
	if out, err := exec.Command(openssl, "genpkey", "-algorithm", "ed25519", "-out", key).CombinedOutput(); err != nil {
		t.Skipf("openssl cannot generate ed25519: %v %s", err, out)
	}
	if out, err := exec.Command(openssl, "pkey", "-in", key, "-pubout", "-out", pub).CombinedOutput(); err != nil {
		t.Fatalf("openssl pubout: %v %s", err, out)
	}
	t.Setenv(EnvKeyFile, key)
	t.Setenv(EnvPublicKeyFile, pub)
	signer, _, err := LoadSignerFromEnv()
	if err != nil || signer == nil {
		t.Fatalf("load signer: %v", err)
	}
	verifier, _, err := LoadVerifierFromEnv()
	if err != nil || verifier == nil {
		t.Fatalf("load verifier: %v", err)
	}
	now := time.Now().UTC()
	receipt, err := signer.Mint(Act{
		Kind:          ActTexturePublish,
		OwnerUserID:   "owner-1",
		AuthMethod:    AuthMethodSession,
		CredentialRef: "session-jwt-sha256:abc",
		ComputerID:    "computer-personal-1",
		Subject:       TexturePublishSubject("doc-123", "rev-456"),
	}, now)
	if err != nil {
		t.Fatalf("mint texture publish act: %v", err)
	}
	encoded, err := Encode(receipt)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	decoded, err := Decode(encoded)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	verified, err := verifier.Verify(decoded, "computer-personal-1", ActTexturePublish, now)
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	if verified.OwnerUserID != "owner-1" || verified.SubjectString("doc_id") != "doc-123" || verified.SubjectString("revision_id") != "rev-456" {
		t.Fatalf("verified fields mismatch: %+v", verified)
	}
	if _, err := verifier.Verify(decoded, "computer-other", ActTexturePublish, now); err == nil {
		t.Fatal("verified receipt for wrong computer")
	}
	if _, err := verifier.Verify(decoded, "computer-personal-1", ActSelfDevModeSet, now); err == nil {
		t.Fatal("verified receipt for wrong act kind")
	}

	// Verify ActAnonAggregateSubmit round-trip & exact day_bucket binding.
	aggReceipt, err := signer.Mint(Act{
		Kind:          ActAnonAggregateSubmit,
		OwnerUserID:   "owner-1",
		AuthMethod:    AuthMethodSession,
		CredentialRef: "session-jwt-sha256:agg",
		ComputerID:    "computer-personal-1",
		Subject:       AnonAggregateSubmitSubject("2026-12-16"),
	}, now)
	if err != nil {
		t.Fatalf("mint anon aggregate submit act: %v", err)
	}
	aggEnc, err := Encode(aggReceipt)
	if err != nil {
		t.Fatalf("encode agg receipt: %v", err)
	}
	aggDec, err := Decode(aggEnc)
	if err != nil {
		t.Fatalf("decode agg receipt: %v", err)
	}
	aggVerified, err := verifier.Verify(aggDec, "computer-personal-1", ActAnonAggregateSubmit, now)
	if err != nil {
		t.Fatalf("verify agg receipt: %v", err)
	}
	if aggVerified.OwnerUserID != "owner-1" || aggVerified.SubjectString("day_bucket") != "2026-12-16" {
		t.Fatalf("verified agg fields mismatch: %+v", aggVerified)
	}
	if _, err := verifier.Verify(aggDec, "computer-personal-1", ActTexturePublish, now); err == nil {
		t.Fatal("agg receipt verified as texture publish")
	}
}
