package youtubeoauth

import (
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"

	"golang.org/x/crypto/chacha20poly1305"
	"golang.org/x/crypto/hkdf"
)

// Sealing: XChaCha20-Poly1305 with a per-owner key derived (HKDF-SHA256) from
// the master key, a fresh random 24-byte nonce for every record, and the
// owner, purpose and caller binding as associated data, so a ciphertext copied
// to another owner, purpose or epoch fails to open.

func ownerKey(master []byte, ownerID, purpose string) ([]byte, error) {
	if len(master) != 32 {
		return nil, errors.New("youtube oauth: sealing key must be 32 bytes")
	}
	r := hkdf.New(sha256.New, master, []byte("choir-youtube-seal-v1"), []byte(purpose+"\x00"+ownerID))
	key := make([]byte, chacha20poly1305.KeySize)
	if _, err := io.ReadFull(r, key); err != nil {
		return nil, err
	}
	return key, nil
}

func aad(ownerID, purpose, binding string) []byte {
	return []byte(purpose + "\x00" + ownerID + "\x00" + binding)
}

// Seal encrypts plaintext for the owner. binding ties the record to its row
// (a state hash, a handle hash or "<epoch>").
func Seal(master []byte, ownerID, purpose, binding string, plaintext []byte) (nonce, ciphertext []byte, err error) {
	key, err := ownerKey(master, ownerID, purpose)
	if err != nil {
		return nil, nil, err
	}
	a, err := chacha20poly1305.NewX(key)
	if err != nil {
		return nil, nil, err
	}
	nonce = make([]byte, a.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, nil, fmt.Errorf("youtube oauth: nonce: %w", err)
	}
	return nonce, a.Seal(nil, nonce, plaintext, aad(ownerID, purpose, binding)), nil
}

// Open decrypts a sealed record.
func Open(master []byte, ownerID, purpose, binding string, nonce, ciphertext []byte) ([]byte, error) {
	key, err := ownerKey(master, ownerID, purpose)
	if err != nil {
		return nil, err
	}
	a, err := chacha20poly1305.NewX(key)
	if err != nil {
		return nil, err
	}
	if len(nonce) != a.NonceSize() {
		return nil, errors.New("youtube oauth: bad sealed record")
	}
	pt, err := a.Open(nil, nonce, ciphertext, aad(ownerID, purpose, binding))
	if err != nil {
		return nil, errors.New("youtube oauth: bad sealed record")
	}
	return pt, nil
}
