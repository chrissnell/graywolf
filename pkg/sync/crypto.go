package sync

import (
	"bytes"
	"compress/gzip"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"fmt"
	"io"

	"golang.org/x/crypto/argon2"
)

const (
	cipherVersion   byte = 0x01
	maxPlaintextLen      = 16 * 1024 * 1024
)

var (
	argonSalt        = []byte("graywolf-e2e-sync-v1")
	ErrDecryptFailed = errors.New("sync: decryption failed (check sync passphrase)")
)

// DeriveKey derives a 32-byte AES-256 key from an operator passphrase.
func DeriveKey(passphrase string) []byte {
	return argon2.IDKey([]byte(passphrase), argonSalt, 3, 64*1024, 2, 32)
}

// Encrypt compresses plaintext with gzip and encrypts with AES-256-GCM.
func Encrypt(key, plaintext []byte) ([]byte, error) {
	if len(key) != 32 {
		return nil, fmt.Errorf("sync: invalid key length %d", len(key))
	}
	var gzBuf bytes.Buffer
	gz := gzip.NewWriter(&gzBuf)
	if _, err := gz.Write(plaintext); err != nil {
		_ = gz.Close()
		return nil, err
	}
	if err := gz.Close(); err != nil {
		return nil, err
	}

	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}

	out := make([]byte, 1+len(nonce), 1+len(nonce)+gzBuf.Len()+gcm.Overhead())
	out[0] = cipherVersion
	copy(out[1:], nonce)
	out = gcm.Seal(out, nonce, gzBuf.Bytes(), []byte{cipherVersion})
	return out, nil
}

// Decrypt verifies ciphertext version, decrypts AES-256-GCM, and gunzips.
func Decrypt(key, ciphertext []byte) ([]byte, error) {
	if len(key) != 32 {
		return nil, ErrDecryptFailed
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonceSize := gcm.NonceSize()
	if len(ciphertext) < 1+nonceSize+gcm.Overhead() || ciphertext[0] != cipherVersion {
		return nil, ErrDecryptFailed
	}
	nonce := ciphertext[1 : 1+nonceSize]
	sealed := ciphertext[1+nonceSize:]
	compressed, err := gcm.Open(nil, nonce, sealed, []byte{cipherVersion})
	if err != nil {
		return nil, ErrDecryptFailed
	}
	zr, err := gzip.NewReader(bytes.NewReader(compressed))
	if err != nil {
		return nil, fmt.Errorf("sync: gunzip header: %w", err)
	}
	defer zr.Close()
	plain, err := io.ReadAll(io.LimitReader(zr, maxPlaintextLen+1))
	if err != nil {
		return nil, fmt.Errorf("sync: gunzip body: %w", err)
	}
	if len(plain) > maxPlaintextLen {
		return nil, fmt.Errorf("sync: decompressed payload exceeds limit")
	}
	return plain, nil
}
