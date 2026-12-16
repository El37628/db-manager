package connections

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"fmt"
)

const masterKeyBytes = 32

var (
	ErrMasterKeyRequired = errors.New("APP_MASTER_KEY or APP_MASTER_KEY_FILE (32 bytes) is required to store encrypted credentials")
	ErrSecretDecrypt     = errors.New("failed to decrypt saved database credential")
)

// EncryptSecret encrypts plaintext with AES-256-GCM and a fresh 12-byte random nonce bound to AAD.
func EncryptSecret(masterKey []byte, aad, plaintext string) (ciphertext []byte, nonce []byte, err error) {
	if len(masterKey) != masterKeyBytes {
		return nil, nil, ErrMasterKeyRequired
	}
	block, err := aes.NewCipher(masterKey)
	if err != nil {
		return nil, nil, fmt.Errorf("create cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, nil, fmt.Errorf("create gcm: %w", err)
	}
	nonce = make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, nil, fmt.Errorf("generate nonce: %w", err)
	}
	ciphertext = gcm.Seal(nil, nonce, []byte(plaintext), []byte(aad))
	return ciphertext, nonce, nil
}

// DecryptSecret decrypts AES-256-GCM ciphertext verifying the bound AAD.
func DecryptSecret(masterKey []byte, aad string, ciphertext, nonce []byte) (string, error) {
	if len(masterKey) != masterKeyBytes {
		return "", ErrMasterKeyRequired
	}
	if len(ciphertext) == 0 || len(nonce) == 0 {
		return "", ErrSecretDecrypt
	}
	block, err := aes.NewCipher(masterKey)
	if err != nil {
		return "", ErrSecretDecrypt
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", ErrSecretDecrypt
	}
	if len(nonce) != gcm.NonceSize() {
		return "", ErrSecretDecrypt
	}
	plain, err := gcm.Open(nil, nonce, ciphertext, []byte(aad))
	if err != nil {
		return "", ErrSecretDecrypt
	}
	return string(plain), nil
}

func profileAAD(id, dialect, host string) string {
	return id + "|" + dialect + "|" + host
}

func profileWriteAAD(id, dialect, host string) string {
	return "v1|write|" + id + "|" + dialect + "|" + host
}
