package platform

import "testing"

// The three key files the file store holds (signing-key, key-escrow-key and
// its sealed copy, which keyescrow.SealedPathFor puts beside the key) are in
// the artifacts root unless CORPUSD_KEY_DIR names another directory. Unset,
// nothing moves. Nothing here moves a file on disk.
func TestKeyFilesDefaultToTheArtifactsRoot(t *testing.T) {
	t.Setenv("CORPUSD_KEY_DIR", "")
	t.Setenv("CORPUSD_ARTIFACTS_ROOT", "")
	t.Setenv("PLATFORM_SIGNING_KEY_PATH", "")
	t.Setenv("CHOIR_KEY_ESCROW_KEY_PATH", "")
	if DefaultSigningKeyPath() != "/var/lib/go-choir/platform-artifacts/signing-key" {
		t.Fatalf("signing: %q", DefaultSigningKeyPath())
	}
	if DefaultEscrowKeyPath() != "/var/lib/go-choir/platform-artifacts/key-escrow-key" {
		t.Fatalf("escrow: %q", DefaultEscrowKeyPath())
	}
	t.Setenv("CORPUSD_ARTIFACTS_ROOT", "/a")
	if DefaultSigningKeyPath() != "/a/signing-key" {
		t.Fatalf("root: %q", DefaultSigningKeyPath())
	}
}

func TestKeyDirSettingMovesBothKeys(t *testing.T) {
	t.Setenv("CORPUSD_KEY_DIR", "/keys")
	t.Setenv("PLATFORM_SIGNING_KEY_PATH", "")
	t.Setenv("CHOIR_KEY_ESCROW_KEY_PATH", "")
	cfg := &Config{}
	cfg.SigningKeyPath, cfg.KeyEscrowKeyPath = signingKeyFromEnv(), escrowKeyFromEnv()
	if cfg.SigningKeyPath != "/keys/signing-key" || cfg.KeyEscrowKeyPath != "/keys/key-escrow-key" {
		t.Fatalf("%q %q", cfg.SigningKeyPath, cfg.KeyEscrowKeyPath)
	}
	t.Setenv("PLATFORM_SIGNING_KEY_PATH", "/explicit/sk")
	if signingKeyFromEnv() != "/explicit/sk" {
		t.Fatal("the file's own setting must win over the directory")
	}
}
