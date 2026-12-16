package browse

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

const (
	cursorVersion = 1
	cursorMaxAge  = 2 * time.Hour
)

// CursorToken represents an authenticated, tamper-evident pagination state bound to an actor and query scope.
type CursorToken struct {
	V            int      `json:"v"`
	ActorID      string   `json:"actor_id"`
	ConnectionID string   `json:"connection_id"`
	Schema       string   `json:"schema"`
	Table        string   `json:"table"`
	Strategy     string   `json:"strategy"`
	Direction    string   `json:"direction"`
	SortHash     string   `json:"sort_hash"`
	FilterHash   string   `json:"filter_hash"`
	Values       []string `json:"values,omitempty"`
	BinaryMask   []bool   `json:"binary_mask,omitempty"`
	Offset       int64    `json:"offset"`
	IssuedAt     int64    `json:"issued_at"`
}

// CursorSigner signs and verifies browse cursors using HMAC-SHA256.
type CursorSigner struct {
	key []byte
	now func() time.Time
}

// NewCursorSigner creates a CursorSigner deriving a dedicated HMAC key from masterKey,
// or generating an ephemeral 32-byte random key if masterKey is absent.
func NewCursorSigner(masterKey []byte, nowFn func() time.Time) (*CursorSigner, error) {
	if nowFn == nil {
		nowFn = time.Now
	}
	var key [32]byte
	if len(masterKey) > 0 {
		h := sha256.New()
		_, _ = h.Write([]byte("db-manager-browse-cursor-v1|"))
		_, _ = h.Write(masterKey)
		copy(key[:], h.Sum(nil))
	} else {
		if _, err := rand.Read(key[:]); err != nil {
			return nil, fmt.Errorf("generate ephemeral cursor key: %w", err)
		}
	}
	return &CursorSigner{
		key: key[:],
		now: nowFn,
	}, nil
}

// Encode serializes and HMAC-signs a CursorToken into a compact base64url string.
func (s *CursorSigner) Encode(tok CursorToken) (string, error) {
	tok.V = cursorVersion
	if tok.IssuedAt == 0 {
		tok.IssuedAt = s.now().UTC().Unix()
	}
	payload, err := json.Marshal(tok)
	if err != nil {
		return "", fmt.Errorf("marshal cursor: %w", err)
	}
	b64Payload := base64.RawURLEncoding.EncodeToString(payload)
	mac := s.computeMAC(b64Payload)
	b64MAC := base64.RawURLEncoding.EncodeToString(mac)
	return b64Payload + "." + b64MAC, nil
}

// DecodeAndVerify validates signature, expiry, actor, target object, sort, and filter bindings.
func (s *CursorSigner) DecodeAndVerify(
	raw string,
	expectedActorID string,
	expectedConnectionID string,
	expectedSchema string,
	expectedTable string,
	expectedSortHash string,
	expectedFilterHash string,
) (CursorToken, error) {
	parts := strings.Split(strings.TrimSpace(raw), ".")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return CursorToken{}, ErrInvalidCursor
	}

	providedMAC, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return CursorToken{}, ErrInvalidCursor
	}
	expectedMAC := s.computeMAC(parts[0])
	if subtle.ConstantTimeCompare(providedMAC, expectedMAC) != 1 {
		return CursorToken{}, ErrInvalidCursor
	}

	payload, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return CursorToken{}, ErrInvalidCursor
	}
	var tok CursorToken
	if err := json.Unmarshal(payload, &tok); err != nil {
		return CursorToken{}, ErrInvalidCursor
	}

	if tok.V != cursorVersion {
		return CursorToken{}, ErrInvalidCursor
	}
	nowUnix := s.now().UTC().Unix()
	if tok.IssuedAt <= 0 || nowUnix-tok.IssuedAt > int64(cursorMaxAge.Seconds()) || tok.IssuedAt-nowUnix > 300 {
		return CursorToken{}, ErrInvalidCursor
	}
	if tok.ActorID != expectedActorID ||
		tok.ConnectionID != expectedConnectionID ||
		tok.Schema != expectedSchema ||
		tok.Table != expectedTable ||
		tok.SortHash != expectedSortHash ||
		tok.FilterHash != expectedFilterHash {
		return CursorToken{}, ErrInvalidCursor
	}
	return tok, nil
}

func (s *CursorSigner) computeMAC(encodedPayload string) []byte {
	mac := hmac.New(sha256.New, s.key)
	_, _ = mac.Write([]byte(encodedPayload))
	return mac.Sum(nil)
}
