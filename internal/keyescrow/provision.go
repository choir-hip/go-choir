package keyescrow

// Provision is how the host escrow private key is found at start (station V2
// of docs/design/vaults-2026-12-02.md). The rules, none of them selectable:
//
//  1. The KEK must load (owner-only, named key-escrow-kek*). Without it the
//     host does not start; nothing below is tried.
//  2. A sealed file beside the key path ("<key path>.sealed") is the key. It
//     is opened under the KEK and used; the plaintext file is not read. A
//     sealed file that does not open is a refusal: no fallback to the
//     plaintext, no new key.
//  3. No sealed file but a plaintext file (today's Node B): the key is read,
//     sealed to "<key path>.sealed" (written aside, read back, compared, then
//     linked into place without replacing anything) and used. The plaintext
//     file is not changed, moved or deleted: the release before this one
//     reads it by the same name, and deleting an unencrypted key is the
//     owner's act after the recovery drill.
//  4. Neither file: a key is created only if the control database holds no
//     wrap at all (a fresh installation). Any wrap, or no answer from the
//     database, is a refusal that says existing computers' keys would be
//     unrecoverable. A created key is written sealed and never as plaintext.
//
// Errors never carry key material.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// SealedSuffix is added to the key path to name the sealed file.
const SealedSuffix = ".sealed"

// SealedPathFor is where the sealed copy of the key at keyPath rests.
func SealedPathFor(keyPath string) string { return keyPath + SealedSuffix }

// Provision names the files and the one question the rules need answered.
type Provision struct {
	// KeyPath is the plaintext key file (today's path, kept as it is).
	KeyPath string
	// KEKPath is the absolute path of the KEK (a systemd credential).
	KEKPath string
	// WrapsExist says whether the control database holds any escrow wrap. It
	// is asked only when neither key file exists. An error means "cannot
	// tell" and refuses.
	WrapsExist func(context.Context) (bool, error)
}

// Open loads the escrow private key by the rules above and reports which
// file it came from.
func (p Provision) Open(ctx context.Context) (PrivateKey, KeyFileState, error) {
	if !filepath.IsAbs(p.KeyPath) {
		return PrivateKey{}, "", fmt.Errorf("keyescrow: private key path must be absolute")
	}
	sealedPath := SealedPathFor(p.KeyPath)
	if strings.TrimSpace(p.KEKPath) == "" {
		return PrivateKey{}, "", fmt.Errorf("keyescrow: %s is not set: the escrow key is sealed and the host does not start without its KEK", EnvKEKPath)
	}
	kek, err := LoadKEK(p.KEKPath)
	if err != nil {
		return PrivateKey{}, "", fmt.Errorf("keyescrow: the KEK that opens the sealed escrow key is unusable, so the host does not start: %w", err)
	}
	defer clear(kek)
	removeStrayTemps(sealedPath)

	// 2. A sealed file is the key.
	raw, _, err := readBounded(sealedPath)
	if err == nil {
		defer clear(raw)
		priv, err := OpenSealedPrivateKey(raw, kek)
		if err != nil {
			return PrivateKey{}, "", fmt.Errorf("keyescrow: sealed escrow key %s does not open; it is not replaced and no other key is tried or made: %w", sealedPath, err)
		}
		return priv, KeyFileSealed, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return PrivateKey{}, "", fmt.Errorf("keyescrow: read sealed escrow key %s: %v", sealedPath, sanitizeFileErr(err))
	}

	// 3. No sealed file; a plaintext file is sealed beside itself.
	plain, _, err := readBounded(p.KeyPath)
	if err == nil {
		defer clear(plain)
		if isSealedText(plain) {
			return PrivateKey{}, "", fmt.Errorf("keyescrow: %s holds a sealed record, not a plaintext key; the sealed copy belongs at %s", p.KeyPath, sealedPath)
		}
		priv, err := decodePlainKey(plain)
		if err != nil {
			return PrivateKey{}, "", err
		}
		sealed, err := SealPrivateKey(priv, kek)
		if err != nil {
			clear(priv[:])
			return PrivateKey{}, "", err
		}
		if err := createVerified(sealedPath, sealed, func(data []byte) error {
			got, err := OpenSealedPrivateKey(data, kek)
			if err != nil {
				return err
			}
			defer clear(got[:])
			if got != priv {
				return fmt.Errorf("keyescrow: sealed key differs from the original")
			}
			return nil
		}); err != nil {
			clear(priv[:])
			if errors.Is(err, os.ErrExist) {
				// Another start sealed it first; that file is the key.
				return p.Open(ctx)
			}
			return PrivateKey{}, "", err
		}
		return priv, KeyFileMigrated, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return PrivateKey{}, "", fmt.Errorf("keyescrow: read escrow private key %s: %v", p.KeyPath, sanitizeFileErr(err))
	}

	// 4. Neither file. Only a fresh installation may make a key.
	unrecoverable := fmt.Sprintf("the escrow private key is missing (neither %s nor %s exists) and a new key would open none of the existing computers' wraps, so their keys would be unrecoverable: restore the key from the recovery copy (or the sealed file and its KEK) and start again", p.KeyPath, sealedPath)
	if p.WrapsExist == nil {
		return PrivateKey{}, "", fmt.Errorf("keyescrow: %s; and the host cannot tell whether any wrap exists", unrecoverable)
	}
	exist, err := p.WrapsExist(ctx)
	if err != nil {
		return PrivateKey{}, "", fmt.Errorf("keyescrow: %s; and the host cannot tell whether any wrap exists: %v", unrecoverable, err)
	}
	if exist {
		return PrivateKey{}, "", fmt.Errorf("keyescrow: %s", unrecoverable)
	}
	priv, _, err := GenerateKeyPair()
	if err != nil {
		return PrivateKey{}, "", err
	}
	sealed, err := SealPrivateKey(priv, kek)
	if err != nil {
		clear(priv[:])
		return PrivateKey{}, "", err
	}
	if err := os.MkdirAll(filepath.Dir(sealedPath), 0o700); err != nil {
		clear(priv[:])
		return PrivateKey{}, "", fmt.Errorf("keyescrow: create key dir: %v", sanitizeFileErr(err))
	}
	if err := createVerified(sealedPath, sealed, func(data []byte) error {
		got, err := OpenSealedPrivateKey(data, kek)
		if err != nil {
			return err
		}
		defer clear(got[:])
		if got != priv {
			return fmt.Errorf("keyescrow: sealed key differs from the original")
		}
		return nil
	}); err != nil {
		clear(priv[:])
		return PrivateKey{}, "", err
	}
	return priv, KeyFileGenerated, nil
}

func tempPrefix(path string) string { return "." + filepath.Base(path) + ".tmp-" }

// removeStrayTemps deletes temporary files an interrupted start left beside
// the sealed path. They hold only ciphertext; they are never read.
func removeStrayTemps(path string) {
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.Type().IsRegular() && strings.HasPrefix(e.Name(), tempPrefix(path)) {
			_ = os.Remove(filepath.Join(filepath.Dir(path), e.Name()))
		}
	}
}

// createVerified writes data to a temporary file beside path (0600), syncs
// it, reads it back through verify and links it to path, which must not
// exist (os.ErrExist otherwise; nothing is replaced). The directory is
// synced. On failure no file is left at path.
func createVerified(path string, data []byte, verify func([]byte) error) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, tempPrefix(path)+"*")
	if err != nil {
		return fmt.Errorf("keyescrow: create temporary key file: %v", sanitizeFileErr(err))
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return fmt.Errorf("keyescrow: chmod temporary key file")
	}
	_, err = tmp.Write(data)
	if err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return fmt.Errorf("keyescrow: write temporary key file: %v", sanitizeFileErr(err))
	}
	back, _, err := readBounded(tmpPath)
	if err != nil {
		return fmt.Errorf("keyescrow: read back temporary key file: %v", sanitizeFileErr(err))
	}
	verifyErr := verify(back)
	clear(back)
	if verifyErr != nil {
		return verifyErr
	}
	if err := os.Link(tmpPath, path); err != nil {
		if errors.Is(err, os.ErrExist) {
			return os.ErrExist
		}
		return fmt.Errorf("keyescrow: place sealed key file: %v", sanitizeFileErr(err))
	}
	return syncDir(dir)
}
