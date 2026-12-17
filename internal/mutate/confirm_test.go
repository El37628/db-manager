package mutate

import (
	"errors"
	"testing"
	"time"
)

func TestConfirmationSignerRejectsTokensFromPreviousInstance(t *testing.T) {
	now := time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC)
	masterKey := []byte("01234567890123456789012345678901")
	first, err := NewConfirmationSigner(masterKey, time.Minute, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	second, err := NewConfirmationSigner(masterKey, time.Minute, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	token, err := first.Issue("actor", "connection", "delete", "target", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := first.VerifyAndConsume(token, "actor", "connection", "delete", "target", nil); err != nil {
		t.Fatal(err)
	}
	if err := second.VerifyAndConsume(token, "actor", "connection", "delete", "target", nil); !errors.Is(err, ErrInvalidConfirmation) {
		t.Fatalf("previous instance token: want invalid confirmation, got %v", err)
	}
}

func TestConfirmationSignerUsesExactExpiryForVerificationAndReplay(t *testing.T) {
	start := time.Date(2026, 12, 17, 0, 0, 0, int(250*time.Millisecond), time.UTC)
	now := start
	const ttl = 10*time.Second + 500*time.Millisecond
	signer, err := NewConfirmationSigner(nil, ttl, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	issue := func() string {
		t.Helper()
		token, err := signer.Issue("actor", "connection", "delete", "target", nil)
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
	verify := func(token string) error {
		return signer.VerifyAndConsume(token, "actor", "connection", "delete", "target", nil)
	}
	used, unused := issue(), issue()
	now = start.Add(ttl - time.Nanosecond)
	if err := verify(used); err != nil {
		t.Fatalf("one nanosecond before expiration: %v", err)
	}
	if err := verify(used); !errors.Is(err, ErrConfirmationReplayed) {
		t.Fatalf("replay within validity: want replay error, got %v", err)
	}
	now = start.Add(ttl)
	if err := verify(unused); !errors.Is(err, ErrInvalidConfirmation) {
		t.Fatalf("at exact expiration: want invalid confirmation, got %v", err)
	}
	if err := verify(issue()); err != nil {
		t.Fatal(err)
	}
	if len(signer.usedNonces) != 1 {
		t.Fatalf("expired nonce retained, got %d entries", len(signer.usedNonces))
	}
}
