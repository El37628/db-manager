package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
)

const (
	argon2MemoryKiB = uint32(64 * 1024)
	argon2Time      = uint32(3)
	argon2Threads   = uint8(2)
	argon2SaltLen   = 16
	argon2KeyLen    = uint32(32)

	MinPasswordRunes = 12
	MaxPasswordBytes = 128
)

var (
	// ErrWeakPassword indicates a password fails minimum length or maximum byte policy.
	ErrWeakPassword = errors.New("password must be at least 12 characters and at most 128 bytes")
	// ErrInvalidHashFormat indicates a stored password hash cannot be parsed safely.
	ErrInvalidHashFormat = errors.New("invalid password hash format")
)

var dummySalt = []byte("0123456789abcdef")

// TODO(security): Consider integrating OAuth/OIDC, MFA, and leaked-password corpus validation in a future security hardening phase.

// ValidatePasswordPolicy checks length bounds without restricting character classes.
func ValidatePasswordPolicy(password string) error {
	if !utf8.ValidString(password) {
		return ErrWeakPassword
	}
	if utf8.RuneCountInString(password) < MinPasswordRunes || len(password) > MaxPasswordBytes {
		return ErrWeakPassword
	}
	return nil
}

// HashPassword derives an Argon2id PHC-encoded password hash using a cryptographic OS salt.
func HashPassword(password string) (string, error) {
	if err := ValidatePasswordPolicy(password); err != nil {
		return "", err
	}
	salt := make([]byte, argon2SaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("generate password salt: %w", err)
	}
	hash := argon2.IDKey([]byte(password), salt, argon2Time, argon2MemoryKiB, argon2Threads, argon2KeyLen)
	b64Salt := base64.RawStdEncoding.EncodeToString(salt)
	b64Hash := base64.RawStdEncoding.EncodeToString(hash)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, argon2MemoryKiB, argon2Time, argon2Threads, b64Salt, b64Hash,
	), nil
}

// VerifyPassword performs constant-time verification of password against an Argon2id PHC string.
func VerifyPassword(password, encodedHash string) (bool, error) {
	parts := strings.Split(encodedHash, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false, ErrInvalidHashFormat
	}

	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil || version != argon2.Version {
		return false, ErrInvalidHashFormat
	}

	memory, timeCost, threads, err := parseArgon2Params(parts[3])
	if err != nil {
		return false, err
	}

	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil || len(salt) == 0 {
		return false, ErrInvalidHashFormat
	}
	expectedHash, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil || len(expectedHash) == 0 {
		return false, ErrInvalidHashFormat
	}

	computed := argon2.IDKey([]byte(password), salt, timeCost, memory, threads, uint32(len(expectedHash)))
	return subtle.ConstantTimeCompare(computed, expectedHash) == 1, nil
}

// DummyVerify performs equivalent Argon2id work when a username does not exist to blunt timing probes.
func DummyVerify(password string) {
	_ = argon2.IDKey([]byte(password), dummySalt, argon2Time, argon2MemoryKiB, argon2Threads, argon2KeyLen)
}

func parseArgon2Params(segment string) (uint32, uint32, uint8, error) {
	var memory uint32
	var timeCost uint32
	var threads uint8
	for _, kv := range strings.Split(segment, ",") {
		pair := strings.SplitN(kv, "=", 2)
		if len(pair) != 2 {
			return 0, 0, 0, ErrInvalidHashFormat
		}
		val, err := strconv.ParseUint(pair[1], 10, 32)
		if err != nil {
			return 0, 0, 0, ErrInvalidHashFormat
		}
		switch pair[0] {
		case "m":
			memory = uint32(val)
		case "t":
			timeCost = uint32(val)
		case "p":
			if val == 0 || val > 255 {
				return 0, 0, 0, ErrInvalidHashFormat
			}
			threads = uint8(val)
		default:
			return 0, 0, 0, ErrInvalidHashFormat
		}
	}
	if memory == 0 || timeCost == 0 || threads == 0 {
		return 0, 0, 0, ErrInvalidHashFormat
	}
	return memory, timeCost, threads, nil
}
