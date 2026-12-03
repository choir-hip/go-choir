package keyescrow

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// V2 of the vaults design (docs/design/vaults-2026-12-02.md): the escrow key
// is always sealed at rest and the host never invents a key beside existing
// wraps. These tests were written before Provision.Open; the failure list:
//
//	P1 missing key, wraps present            -> refuses, creates nothing
//	P2 missing key, wraps unknown (db error) -> refuses, creates nothing
//	P3 missing key, no wraps                 -> creates a key, sealed, no plaintext
//	P4 sealed file present                   -> used; the plaintext is not read
//	P5 sealed file corrupt / wrong KEK       -> refuses; no fallback, no new key
//	P6 plaintext only                        -> sealed beside it, plaintext untouched
//	P7 the migration twice                   -> same key, same sealed bytes
//	P8 the previous release                  -> still reads the untouched plaintext
//	P9 wrong permissions, absent or wrong KEK, a link or FIFO in the way -> refuses
//	P10 a crash before the rename            -> next start migrates cleanly

type provisionFixture struct {
	dir       string
	keyPath   string
	kekPath   string
	kek       []byte
	wraps     bool
	wrapsErr  error
	wrapAsked int
}

func newProvisionFixture(t *testing.T) *provisionFixture {
	t.Helper()
	dir := t.TempDir()
	f := &provisionFixture{dir: dir, keyPath: filepath.Join(dir, "key-escrow-key"), kek: testKEK(t, 0x41)}
	f.kekPath = writeKEKFile(t, dir, f.kek, 0o400, true)
	return f
}

func (f *provisionFixture) provision() Provision {
	return Provision{
		KeyPath: f.keyPath,
		KEKPath: f.kekPath,
		WrapsExist: func(context.Context) (bool, error) {
			f.wrapAsked++
			return f.wraps, f.wrapsErr
		},
	}
}

func (f *provisionFixture) open(t *testing.T) (PrivateKey, KeyFileState, error) {
	t.Helper()
	return f.provision().Open(context.Background())
}

func (f *provisionFixture) sealedPath() string { return SealedPathFor(f.keyPath) }

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func assertNothingCreated(t *testing.T, f *provisionFixture) {
	t.Helper()
	for _, p := range []string{f.keyPath, f.sealedPath()} {
		if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("a key file was created at %s (err=%v)", filepath.Base(p), err)
		}
	}
	entries, _ := os.ReadDir(f.dir)
	for _, e := range entries {
		if strings.Contains(e.Name(), ".tmp-") {
			t.Fatalf("a temporary key file was left: %s", e.Name())
		}
	}
}

func TestProvisionMissingKeyWithWrapsRefuses(t *testing.T) {
	f := newProvisionFixture(t)
	f.wraps = true
	_, _, err := f.open(t)
	if err == nil {
		t.Fatal("P1: a missing key with existing wraps started")
	}
	for _, want := range []string{"unrecoverable", f.keyPath, f.sealedPath()} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("P1: the refusal does not say %q: %v", want, err)
		}
	}
	assertNothingCreated(t, f)
}

func TestProvisionMissingKeyWhenWrapsUnknownRefuses(t *testing.T) {
	f := newProvisionFixture(t)
	f.wrapsErr = errors.New("connection refused")
	if _, _, err := f.open(t); err == nil || !strings.Contains(err.Error(), "unrecoverable") {
		t.Fatalf("P2: err = %v", err)
	}
	assertNothingCreated(t, f)
	// No way to ask at all is the same: cannot tell.
	p := f.provision()
	p.WrapsExist = nil
	if _, _, err := p.Open(context.Background()); err == nil {
		t.Fatal("P2: started with no way to know whether wraps exist")
	}
	assertNothingCreated(t, f)
}

func TestProvisionFreshInstallCreatesASealedKeyOnly(t *testing.T) {
	f := newProvisionFixture(t)
	priv, state, err := f.open(t)
	if err != nil || state != KeyFileGenerated {
		t.Fatalf("P3: state=%s err=%v", state, err)
	}
	if _, err := os.Stat(f.keyPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("P3: a plaintext key was written")
	}
	sealed := mustRead(t, f.sealedPath())
	got, err := OpenSealedPrivateKey(sealed, f.kek)
	if err != nil || got != priv {
		t.Fatalf("P3: the sealed file does not hold the key returned: %v", err)
	}
	if info, _ := os.Stat(f.sealedPath()); info.Mode().Perm() != 0o600 {
		t.Fatalf("P3: sealed file mode %v", info.Mode().Perm())
	}
	// The second start reads it back and does not ask the database.
	f.wrapAsked = 0
	again, state, err := f.open(t)
	if err != nil || state != KeyFileSealed || again != priv || f.wrapAsked != 0 {
		t.Fatalf("P3: restart: state=%s err=%v asked=%d", state, err, f.wrapAsked)
	}
}

// P4: with a sealed file the sealed key is the one used, and a plaintext
// beside it must be the same key: a divergent plaintext silently breaks the
// rollback, a divergent sealed file breaks the wraps (review 2026-12-02).
func TestProvisionSealedAndPlaintextMustAgree(t *testing.T) {
	f := newProvisionFixture(t)
	priv := writePlainKey(t, f.keyPath)
	if _, _, err := f.open(t); err != nil { // migrate
		t.Fatal(err)
	}
	plain := mustRead(t, f.keyPath)
	f.wraps = true // must not matter
	got, state, err := f.open(t)
	if err != nil || state != KeyFileSealed || got != priv {
		t.Fatalf("P4: agreeing files: state=%s err=%v", state, err)
	}
	if !bytes.Equal(mustRead(t, f.keyPath), plain) {
		t.Fatal("P4: the plaintext file was rewritten")
	}
	other, _, _ := GenerateKeyPair()
	for name, content := range map[string][]byte{
		"another key": []byte(base64.RawStdEncoding.EncodeToString(other[:]) + "\n"),
		"garbage":     []byte("not-the-key-secret-looking\n"),
	} {
		if err := os.WriteFile(f.keyPath, content, 0o600); err != nil {
			t.Fatal(err)
		}
		_, _, err := f.open(t)
		if err == nil || !strings.Contains(err.Error(), "disagree") || !strings.Contains(err.Error(), f.keyPath) || !strings.Contains(err.Error(), f.sealedPath()) {
			t.Fatalf("P4: plaintext %s: err=%v", name, err)
		}
		assertNoSecretInError(t, err, other[:], priv[:])
		if strings.Contains(err.Error(), "secret-looking") {
			t.Fatal("P4: the refusal quotes the file")
		}
	}
	// A sealed file holding another key under the same KEK, plaintext intact.
	if err := os.WriteFile(f.keyPath, plain, 0o600); err != nil {
		t.Fatal(err)
	}
	rec, _ := SealPrivateKey(other, f.kek)
	if err := os.WriteFile(f.sealedPath(), rec, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.open(t); err == nil || !strings.Contains(err.Error(), "disagree") {
		t.Fatalf("P4: divergent sealed file: err=%v", err)
	}
}

func TestProvisionCorruptOrWrongKEKSealedFileRefuses(t *testing.T) {
	f := newProvisionFixture(t)
	priv := writePlainKey(t, f.keyPath)
	if _, _, err := f.open(t); err != nil {
		t.Fatal(err)
	}
	sealed := mustRead(t, f.sealedPath())

	// Corrupt: the plaintext is intact beside it and must NOT be a fallback.
	bad := append([]byte(nil), sealed...)
	bad[len(bad)/2] ^= 0x01
	if err := os.WriteFile(f.sealedPath(), bad, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, wraps := range []bool{true, false} {
		f.wraps = wraps
		if got, _, err := f.open(t); err == nil || got == priv {
			t.Fatalf("P5: corrupt sealed file (wraps=%v): err=%v", wraps, err)
		}
	}
	if !bytes.Equal(mustRead(t, f.sealedPath()), bad) {
		t.Fatal("P5: the corrupt file was replaced")
	}
	// Truncated to nothing and a different record both refuse.
	for _, content := range [][]byte{nil, []byte("{}\n"), []byte("garbage")} {
		if err := os.WriteFile(f.sealedPath(), content, 0o600); err != nil {
			t.Fatal(err)
		}
		f.wraps = false
		if _, _, err := f.open(t); err == nil {
			t.Fatalf("P5: sealed file %q accepted or fell back to the plaintext", content)
		}
	}
	// Wrong KEK.
	if err := os.WriteFile(f.sealedPath(), sealed, 0o600); err != nil {
		t.Fatal(err)
	}
	f.kekPath = writeKEKFile(t, t.TempDir(), testKEK(t, 0x42), 0o400, true)
	if _, _, err := f.open(t); err == nil {
		t.Fatal("P5: the wrong KEK opened the sealed key")
	}
}

func TestProvisionMigratesPlaintextAndKeepsIt(t *testing.T) {
	f := newProvisionFixture(t)
	priv := writePlainKey(t, f.keyPath)
	before := mustRead(t, f.keyPath)
	beforeInfo, _ := os.Stat(f.keyPath)
	f.wraps = true // existing wraps and an intact plaintext key: the usual Node B
	got, state, err := f.open(t)
	if err != nil || state != KeyFileMigrated || got != priv {
		t.Fatalf("P6: state=%s err=%v", state, err)
	}
	if f.wrapAsked != 0 {
		t.Fatal("P6: a key that exists is not a question for the database")
	}
	opened, err := OpenSealedPrivateKey(mustRead(t, f.sealedPath()), f.kek)
	if err != nil || opened != priv {
		t.Fatalf("P6: the sealed file does not hold the same key: %v", err)
	}
	afterInfo, _ := os.Stat(f.keyPath)
	if !bytes.Equal(mustRead(t, f.keyPath), before) || afterInfo.Mode() != beforeInfo.Mode() || !afterInfo.ModTime().Equal(beforeInfo.ModTime()) {
		t.Fatal("P6: the plaintext key was changed; deleting it is the owner's act")
	}
	if info, _ := os.Stat(f.sealedPath()); info.Mode().Perm() != 0o600 {
		t.Fatalf("P6: sealed file mode %v", info.Mode().Perm())
	}
}

func TestProvisionMigrationTwiceIsTheSame(t *testing.T) {
	f := newProvisionFixture(t)
	priv := writePlainKey(t, f.keyPath)
	first, state, err := f.open(t)
	if err != nil || state != KeyFileMigrated || first != priv {
		t.Fatal(state, err)
	}
	sealed := mustRead(t, f.sealedPath())
	second, state, err := f.open(t)
	if err != nil || state != KeyFileSealed || second != priv {
		t.Fatalf("P7: state=%s err=%v", state, err)
	}
	if !bytes.Equal(mustRead(t, f.sealedPath()), sealed) {
		t.Fatal("P7: the second start rewrote the sealed file")
	}
}

// P8: the release before this one knows only the plaintext file, by the
// same name; it must still find the same key there after a migration.
func TestProvisionLeavesThePreviousReleaseItsKey(t *testing.T) {
	f := newProvisionFixture(t)
	priv := writePlainKey(t, f.keyPath)
	if _, _, err := f.open(t); err != nil {
		t.Fatal(err)
	}
	old, err := previousReleaseLoad(f.keyPath)
	if err != nil || old != priv {
		t.Fatalf("P8: the previous release's loader does not find the key: %v", err)
	}
}

func TestProvisionRefusesBadKEK(t *testing.T) {
	// A loose KEK, an absent KEK, a misnamed KEK and a relative path all
	// refuse before anything is read or created, for a fresh install and
	// for a migration alike.
	for _, withPlain := range []bool{false, true} {
		f := newProvisionFixture(t)
		if withPlain {
			writePlainKey(t, f.keyPath)
		}
		loose := writeKEKFile(t, t.TempDir(), f.kek, 0o644, true)
		absent := filepath.Join(t.TempDir(), "key-escrow-kek")
		misnamed := filepath.Join(t.TempDir(), "custom-kek")
		if err := os.WriteFile(misnamed, f.kek, 0o400); err != nil {
			t.Fatal(err)
		}
		for name, path := range map[string]string{"loose": loose, "absent": absent, "misnamed": misnamed, "relative": "key-escrow-kek", "unset": ""} {
			f.kekPath = path
			if _, _, err := f.open(t); err == nil {
				t.Fatalf("P9: %s KEK accepted (plain=%v)", name, withPlain)
			}
			if _, err := os.Stat(f.sealedPath()); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("P9: %s KEK: a sealed file was written", name)
			}
		}
		if !withPlain {
			if _, err := os.Stat(f.keyPath); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("P9: a key was created without a KEK")
			}
		}
	}
}

func TestProvisionRefusesALinkOrFifoAtEitherPath(t *testing.T) {
	f := newProvisionFixture(t)
	target := filepath.Join(f.dir, "elsewhere")
	if err := os.WriteFile(target, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, f.sealedPath()); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.open(t); err == nil {
		t.Fatal("P9: a symlink at the sealed path was followed")
	}
	os.Remove(f.sealedPath())
	if err := os.Symlink(target, f.keyPath); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.open(t); err == nil {
		t.Fatal("P9: a symlink at the plaintext path was followed")
	}
	if _, err := os.Stat(f.sealedPath()); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("P9: a sealed file was written from a link")
	}
}

func TestProvisionAPlaintextFileThatIsNotAKeyRefuses(t *testing.T) {
	f := newProvisionFixture(t)
	if err := os.WriteFile(f.keyPath, []byte("secret-looking-but-not-a-key\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, _, err := f.open(t)
	if err == nil || strings.Contains(err.Error(), "secret-looking") {
		t.Fatalf("err = %v", err)
	}
	if _, err := os.Stat(f.sealedPath()); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a sealed file was made from a file that is not a key")
	}
	// A sealed record sitting at the plaintext path (an in-place `escrowkey
	// seal`) is not a plaintext key and the previous release could not read
	// it either: refuse by name rather than mint another.
	priv, _, _ := GenerateKeyPair()
	rec, _ := SealPrivateKey(priv, f.kek)
	if err := os.WriteFile(f.keyPath, rec, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.open(t); err == nil {
		t.Fatal("a sealed record at the plaintext path started")
	}
}

// P10: a crash after the temporary file is written and before the link
// leaves the plaintext as it was and a stray temporary file; the next start
// migrates and removes the stray once it is stale. A fresh temporary file
// may be another start's work in progress and is left alone.
func TestProvisionRecoversFromACrashBeforeTheLink(t *testing.T) {
	f := newProvisionFixture(t)
	priv := writePlainKey(t, f.keyPath)
	prefix := "." + filepath.Base(f.sealedPath()) + ".tmp-"
	stale := filepath.Join(f.dir, prefix+"stale")
	fresh := filepath.Join(f.dir, prefix+"fresh")
	for _, p := range []string{stale, fresh} {
		if err := os.WriteFile(p, []byte("half a record"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	old := time.Now().Add(-3 * time.Hour)
	if err := os.Chtimes(stale, old, old); err != nil {
		t.Fatal(err)
	}
	got, state, err := f.open(t)
	if err != nil || state != KeyFileMigrated || got != priv {
		t.Fatalf("P10: state=%s err=%v", state, err)
	}
	if _, err := os.Stat(stale); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("P10: the stale temporary file was left")
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Fatal("P10: a fresh temporary file (another start's) was removed")
	}
}

// P11: two starts racing on a fresh installation: the one that loses the
// link reads the winner's file instead of failing (as the migration does).
func TestProvisionFreshInstallLosingTheRaceUsesTheWinnersKey(t *testing.T) {
	f := newProvisionFixture(t)
	winner, _, _ := GenerateKeyPair()
	p := f.provision()
	p.beforeLink = func() {
		rec, _ := SealPrivateKey(winner, f.kek)
		if err := os.WriteFile(f.sealedPath(), rec, 0o600); err != nil {
			t.Fatal(err)
		}
		p.beforeLink = nil
	}
	got, state, err := p.Open(context.Background())
	if err != nil || state != KeyFileSealed || got != winner {
		t.Fatalf("P11: state=%s err=%v", state, err)
	}
}

// P12: the migration and the fresh install race the same way.
func TestProvisionMigrationLosingTheRaceUsesTheWinnersKey(t *testing.T) {
	f := newProvisionFixture(t)
	priv := writePlainKey(t, f.keyPath)
	p := f.provision()
	p.beforeLink = func() {
		rec, _ := SealPrivateKey(priv, f.kek)
		if err := os.WriteFile(f.sealedPath(), rec, 0o600); err != nil {
			t.Fatal(err)
		}
		p.beforeLink = nil
	}
	got, state, err := p.Open(context.Background())
	if err != nil || state != KeyFileSealed || got != priv {
		t.Fatalf("P12: state=%s err=%v", state, err)
	}
}

// P13: the refusals for a lost KEK or an unopenable sealed file give the
// exact recovery (the plaintext still there), and do not automate it.
func TestProvisionRefusalsSayHowToRecoverFromALostKEK(t *testing.T) {
	f := newProvisionFixture(t)
	writePlainKey(t, f.keyPath)
	if _, _, err := f.open(t); err != nil {
		t.Fatal(err)
	}
	for name, kek := range map[string]string{
		"absent":    filepath.Join(t.TempDir(), "key-escrow-kek"),
		"different": writeKEKFile(t, t.TempDir(), testKEK(t, 0x42), 0o400, true),
	} {
		f.kekPath = kek
		_, _, err := f.open(t)
		if err == nil {
			t.Fatalf("P13: %s KEK started", name)
		}
		for _, want := range []string{f.sealedPath(), "kek-generate", "move", "plaintext"} {
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("P13: %s KEK: the refusal does not say %q: %v", name, want, err)
			}
		}
	}
	// And nothing was automated: the sealed file is where it was.
	if _, err := os.Stat(f.sealedPath()); err != nil {
		t.Fatal("P13: the sealed file was moved")
	}
}

func TestProvisionErrorsCarryNoKeyMaterial(t *testing.T) {
	f := newProvisionFixture(t)
	priv := writePlainKey(t, f.keyPath)
	_, _, err := f.open(t)
	if err != nil {
		t.Fatal(err)
	}
	f.kekPath = writeKEKFile(t, t.TempDir(), testKEK(t, 0x42), 0o400, true)
	_, _, err = f.open(t)
	assertNoSecretInError(t, err, priv[:], f.kek)
}

// previousReleaseLoad is what the release before this one did with an
// existing file: read it, trim, decode raw base64 to 32 bytes
// (LoadOrGeneratePrivateKey at 0cb66b4cb..a201bda97, existing-file branch).
func previousReleaseLoad(path string) (PrivateKey, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return PrivateKey{}, err
	}
	return decodePlainKey(raw)
}
