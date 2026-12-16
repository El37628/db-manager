package mutate

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"
)

type confirmClaims struct {
	ActorID     string `json:"a"`
	ConnID      string `json:"c"`
	Operation   string `json:"o"`
	Target      string `json:"t"`
	PayloadHash string `json:"h"`
	Nonce       string `json:"n"`
	ExpiresUnix int64  `json:"e"`
}

// ConfirmationSigner issues and single-use verifies HMAC-SHA256 tokens bound to actor, connection, target, and payload.
type ConfirmationSigner struct {
	key []byte
	ttl time.Duration
	now func() time.Time

	mu         sync.Mutex
	usedNonces map[string]time.Time
}

// NewConfirmationSigner creates a ConfirmationSigner derived from masterKey,
// or generates an ephemeral 32-byte random key when masterKey is omitted.
func NewConfirmationSigner(masterKey []byte, ttl time.Duration, now func() time.Time) (*ConfirmationSigner, error) {
	if ttl <= 0 {
		ttl = 5 * time.Minute
	}
	if now == nil {
		now = time.Now
	}
	var derived []byte
	if len(masterKey) > 0 {
		mac := hmac.New(sha256.New, masterKey)
		mac.Write([]byte("db-manager:phase5:confirmation-signer-v1"))
		derived = mac.Sum(nil)
	} else {
		derived = make([]byte, 32)
		if _, err := rand.Read(derived); err != nil {
			return nil, fmt.Errorf("generate ephemeral confirmation key: %w", err)
		}
	}

	return &ConfirmationSigner{
		key:        derived,
		ttl:        ttl,
		now:        now,
		usedNonces: make(map[string]time.Time),
	}, nil
}

// Issue signs a single-use token binding actorID, connID, operation, target, and deterministic JSON payload hash.
func (s *ConfirmationSigner) Issue(actorID, connID, operation, target string, payload any) (string, error) {
	pHash, err := hashCanonicalPayload(payload)
	if err != nil {
		return "", fmt.Errorf("%w: encode confirmation payload: %v", ErrInvalidMutation, err)
	}
	nonceBytes := make([]byte, 16)
	if _, err := rand.Read(nonceBytes); err != nil {
		return "", fmt.Errorf("generate confirmation nonce: %w", err)
	}
	claims := confirmClaims{
		ActorID:     actorID,
		ConnID:      connID,
		Operation:   operation,
		Target:      target,
		PayloadHash: pHash,
		Nonce:       hex.EncodeToString(nonceBytes),
		ExpiresUnix: s.now().UTC().Add(s.ttl).Unix(),
	}
	rawClaims, err := json.Marshal(claims)
	if err != nil {
		return "", fmt.Errorf("marshal confirmation claims: %w", err)
	}
	encoded := base64.RawURLEncoding.EncodeToString(rawClaims)
	sig := s.sign(encoded)
	return encoded + "." + base64.RawURLEncoding.EncodeToString(sig), nil
}

// VerifyAndConsume verifies signature, expiry, exact binding, and consumes nonce to prevent replay.
func (s *ConfirmationSigner) VerifyAndConsume(token, actorID, connID, operation, target string, payload any) error {
	parts := strings.Split(strings.TrimSpace(token), ".")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return fmt.Errorf("%w: malformed confirmation token", ErrInvalidConfirmation)
	}
	sigBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return fmt.Errorf("%w: malformed confirmation signature", ErrInvalidConfirmation)
	}
	expectedSig := s.sign(parts[0])
	if !hmac.Equal(sigBytes, expectedSig) {
		return fmt.Errorf("%w: confirmation signature mismatch", ErrInvalidConfirmation)
	}
	rawClaims, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return fmt.Errorf("%w: invalid confirmation claims", ErrInvalidConfirmation)
	}
	var claims confirmClaims
	if err := json.Unmarshal(rawClaims, &claims); err != nil {
		return fmt.Errorf("%w: invalid confirmation claims", ErrInvalidConfirmation)
	}
	now := s.now().UTC()
	if now.Unix() > claims.ExpiresUnix {
		return fmt.Errorf("%w: confirmation token expired; generate a fresh preview", ErrInvalidConfirmation)
	}
	if claims.ActorID != actorID || claims.ConnID != connID || claims.Operation != operation || claims.Target != target {
		return fmt.Errorf("%w: confirmation token does not match the active user, connection, or target", ErrInvalidConfirmation)
	}
	pHash, err := hashCanonicalPayload(payload)
	if err != nil {
		return fmt.Errorf("%w: unable to verify confirmation payload", ErrInvalidConfirmation)
	}
	if !hmac.Equal([]byte(claims.PayloadHash), []byte(pHash)) {
		return fmt.Errorf("%w: request parameters changed after confirmation preview", ErrInvalidConfirmation)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	for k, exp := range s.usedNonces {
		if now.After(exp) {
			delete(s.usedNonces, k)
		}
	}
	if _, replayed := s.usedNonces[claims.Nonce]; replayed {
		return ErrConfirmationReplayed
	}
	s.usedNonces[claims.Nonce] = time.Unix(claims.ExpiresUnix, 0).UTC()
	return nil
}

func (s *ConfirmationSigner) sign(encodedPayload string) []byte {
	mac := hmac.New(sha256.New, s.key)
	mac.Write([]byte(encodedPayload))
	return mac.Sum(nil)
}

func hashCanonicalPayload(payload any) (string, error) {
	// Go encoding/json sorts struct fields deterministically and sorts map[string]* keys lexicographically.
	raw, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}
