package storage

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const encPrefix = "enc:v1:"

// Cipher wraps AES-256-GCM encryption for secrets stored at rest in SQLite.
type Cipher struct {
	aead cipher.AEAD
	key  []byte
}

// LoadOrCreateCipher reads a 32-byte key from keyPath or generates one with 0600 permissions.
func LoadOrCreateCipher(keyPath string) (*Cipher, error) {
	if err := os.MkdirAll(filepath.Dir(keyPath), 0o700); err != nil {
		return nil, fmt.Errorf("create key dir: %w", err)
	}
	var key []byte
	data, err := os.ReadFile(keyPath)
	switch {
	case err == nil:
		decoded, decErr := base64.StdEncoding.DecodeString(strings.TrimSpace(string(data)))
		if decErr == nil && len(decoded) == 32 {
			key = decoded
		} else if len(data) == 32 {
			key = append([]byte(nil), data...)
		} else {
			return nil, errors.New("master key file has invalid length")
		}
	case errors.Is(err, os.ErrNotExist):
		key = make([]byte, 32)
		if _, rerr := io.ReadFull(rand.Reader, key); rerr != nil {
			return nil, fmt.Errorf("generate master key: %w", rerr)
		}
		encoded := []byte(base64.StdEncoding.EncodeToString(key) + "\n")
		if werr := writeAtomic0600(keyPath, encoded); werr != nil {
			return nil, fmt.Errorf("persist master key: %w", werr)
		}
	default:
		return nil, fmt.Errorf("read master key: %w", err)
	}
	_ = os.Chmod(keyPath, 0o600)
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Cipher{aead: aead, key: key}, nil
}

// MasterKeyCopy returns a defensive copy of the 32-byte master key (e.g., for HMAC signing).
func (c *Cipher) MasterKeyCopy() []byte {
	return append([]byte(nil), c.key...)
}

// Encrypt seals plaintext using AES-256-GCM. Empty strings pass through unchanged.
func (c *Cipher) Encrypt(plaintext string) (string, error) {
	if plaintext == "" {
		return "", nil
	}
	nonce := make([]byte, c.aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	ct := c.aead.Seal(nonce, nonce, []byte(plaintext), nil)
	return encPrefix + base64.StdEncoding.EncodeToString(ct), nil
}

// Decrypt opens an enc:v1: value. Empty strings pass through unchanged.
func (c *Cipher) Decrypt(encoded string) (string, error) {
	if encoded == "" {
		return "", nil
	}
	if !strings.HasPrefix(encoded, encPrefix) {
		return "", errors.New("stored secret missing enc:v1 prefix")
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(encoded, encPrefix))
	if err != nil {
		return "", fmt.Errorf("decode secret: %w", err)
	}
	ns := c.aead.NonceSize()
	if len(raw) < ns {
		return "", errors.New("stored secret too short")
	}
	pt, err := c.aead.Open(nil, raw[:ns], raw[ns:], nil)
	if err != nil {
		return "", fmt.Errorf("decrypt secret: %w", err)
	}
	return string(pt), nil
}

func writeAtomic0600(path string, content []byte) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(content); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}
