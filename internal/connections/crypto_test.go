package connections

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/db-manager/db-manager/internal/policy"
	"github.com/db-manager/db-manager/internal/storage"
	_ "modernc.org/sqlite"
)

func testMasterKey() []byte {
	return []byte("0123456789abcdef0123456789abcdef")
}

func TestEncryptDecryptSecret(t *testing.T) {
	key := testMasterKey()
	aad := profileAAD("conn-1", "mysql", "127.0.0.1")
	plain := "super-secret-db-password"

	c1, n1, err := EncryptSecret(key, aad, plain)
	if err != nil {
		t.Fatalf("EncryptSecret #1 failed: %v", err)
	}
	c2, n2, err := EncryptSecret(key, aad, plain)
	if err != nil {
		t.Fatalf("EncryptSecret #2 failed: %v", err)
	}
	if len(n1) != 12 || len(n2) != 12 {
		t.Fatalf("unexpected nonce lengths: %d, %d", len(n1), len(n2))
	}
	if bytes.Equal(n1, n2) {
		t.Fatal("EncryptSecret reused nonce across two encryptions")
	}
	if bytes.Equal(c1, c2) {
		t.Fatal("EncryptSecret produced identical ciphertext across random nonces")
	}
	if bytes.Contains(c1, []byte(plain)) {
		t.Fatal("ciphertext contains plaintext secret")
	}

	got, err := DecryptSecret(key, aad, c1, n1)
	if err != nil || got != plain {
		t.Fatalf("DecryptSecret got %q err=%v, want %q", got, err, plain)
	}

	if _, err := DecryptSecret(key, "conn-1|mysql|other-host", c1, n1); !errors.Is(err, ErrSecretDecrypt) {
		t.Fatalf("AAD mismatch got err=%v, want ErrSecretDecrypt", err)
	}

	tampered := append([]byte(nil), c1...)
	tampered[0] ^= 0xFF
	if _, err := DecryptSecret(key, aad, tampered, n1); !errors.Is(err, ErrSecretDecrypt) {
		t.Fatalf("tampered ciphertext got err=%v, want ErrSecretDecrypt", err)
	}

	if _, _, err := EncryptSecret([]byte("too-short"), aad, plain); !errors.Is(err, ErrMasterKeyRequired) {
		t.Fatalf("short key got err=%v, want ErrMasterKeyRequired", err)
	}
	if _, err := DecryptSecret([]byte("too-short"), aad, c1, n1); !errors.Is(err, ErrMasterKeyRequired) {
		t.Fatalf("short decrypt key got err=%v, want ErrMasterKeyRequired", err)
	}
}

func TestConnectionPersistenceAcrossReopenAndCAPathSafety(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	key := testMasterKey()
	now := time.Now().UTC()
	admin := storage.User{
		ID:           "admin-1",
		Username:     "admin",
		DisplayName:  "Admin",
		Role:         storage.RoleAdmin,
		PasswordHash: "$argon2id$v=19$m=65536,t=3,p=2$c2FsdA$aGFzaA",
		IsActive:     true,
		CreatedAt:    now,
		UpdatedAt:    now,
	}

	netPol, err := policy.NewNetworkPolicy(policy.NetworkPolicyOptions{
		AllowedCIDRs: []string{"192.0.2.0/24"},
		AllowedPorts: []int{3306},
	})
	if err != nil {
		t.Fatalf("NewNetworkPolicy failed: %v", err)
	}

	store1, err := storage.Open(ctx, dataDir)
	if err != nil {
		t.Fatalf("storage.Open #1 failed: %v", err)
	}
	repo1 := storage.NewRepository(store1)
	if err := repo1.CreateUser(ctx, admin); err != nil {
		t.Fatalf("CreateUser failed: %v", err)
	}
	svc1, err := NewService(ServiceOptions{
		Repo:      repo1,
		NetPolicy: netPol,
		MasterKey: key,
		DataDir:   dataDir,
	})
	if err != nil {
		t.Fatalf("NewService #1 failed: %v", err)
	}

	// CA path traversal outside certsDir must fail.
	if _, err := svc1.Create(ctx, admin, CreateInput{
		Name:      "bad-ca",
		Dialect:   "mysql",
		Host:      "192.0.2.10",
		Port:      3306,
		TLSMode:   "verify_ca",
		SSLCAPath: "../outside.pem",
		Username:  "dbm_viewer",
		Password:  "s3cr3t-db-pw!",
		ReadOnly:  true,
	}); !errors.Is(err, ErrInvalidProfile) {
		t.Fatalf("traversal ssl_ca_path got err=%v, want ErrInvalidProfile", err)
	}

	// Valid CA file stored inside <dataDir>/certs resolves safely.
	certsDir, err := storage.ResolveUnderDir(store1.DataDir(), "certs")
	if err != nil {
		t.Fatalf("ResolveUnderDir certs failed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(certsDir, "ca.pem"), []byte("dummy-ca"), 0o600); err != nil {
		t.Fatalf("write dummy ca.pem failed: %v", err)
	}

	created, err := svc1.Create(ctx, admin, CreateInput{
		Name:            "prod-ro",
		Dialect:         "mysql",
		Host:            "192.0.2.10",
		Port:            3306,
		DefaultDatabase: "dbmanager_sandbox",
		TLSMode:         "verify_full",
		SSLCAPath:       "ca.pem",
		Username:        "dbm_viewer",
		Password:        "s3cr3t-db-pw!",
		ReadOnly:        true,
	})
	if err != nil {
		t.Fatalf("Create failed: %v", err)
	}
	rawJSON, err := json.Marshal(created)
	if err != nil {
		t.Fatalf("json.Marshal(ProfileView) failed: %v", err)
	}
	if strings.Contains(string(rawJSON), "s3cr3t-db-pw!") || !created.HasSavedPassword {
		t.Fatalf("ProfileView JSON exposed password or missed HasSavedPassword: %s", rawJSON)
	}

	dbPath := store1.DBPath()
	if err := store1.Close(); err != nil {
		t.Fatalf("store1.Close failed: %v", err)
	}

	// Verify SQLite stores ciphertext, not plaintext password.
	rawDB, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("raw sql.Open failed: %v", err)
	}
	var encBlob, nonceBlob []byte
	if err := rawDB.QueryRow(`SELECT encrypted_secret, secret_nonce FROM connection_profiles WHERE id = ?`, created.ID).Scan(&encBlob, &nonceBlob); err != nil {
		_ = rawDB.Close()
		t.Fatalf("query raw encrypted_secret failed: %v", err)
	}
	_ = rawDB.Close()
	if len(encBlob) == 0 || len(nonceBlob) != 12 || bytes.Contains(encBlob, []byte("s3cr3t-db-pw!")) {
		t.Fatalf("SQLite stored invalid or unencrypted secret (len=%d nonce=%d)", len(encBlob), len(nonceBlob))
	}

	// Reopen SQLite and decrypt with matching master key.
	store2, err := storage.Open(ctx, dataDir)
	if err != nil {
		t.Fatalf("storage.Open #2 failed: %v", err)
	}
	defer store2.Close()

	svc2, err := NewService(ServiceOptions{
		Repo:      storage.NewRepository(store2),
		NetPolicy: netPol,
		MasterKey: key,
		DataDir:   dataDir,
	})
	if err != nil {
		t.Fatalf("NewService #2 failed: %v", err)
	}
	target, err := svc2.ResolveDialTarget(ctx, admin, created.ID)
	if err != nil {
		t.Fatalf("ResolveDialTarget after reopen failed: %v", err)
	}
	if target.Password != "s3cr3t-db-pw!" {
		t.Fatalf("decrypted password got %q, want %q", target.Password, "s3cr3t-db-pw!")
	}
	if target.SSLCAAbs != filepath.Join(certsDir, "ca.pem") {
		t.Fatalf("SSLCAAbs got %q, want %q", target.SSLCAAbs, filepath.Join(certsDir, "ca.pem"))
	}

	// Wrong master key cannot decrypt stored profile secret.
	wrongKeySvc, err := NewService(ServiceOptions{
		Repo:      storage.NewRepository(store2),
		NetPolicy: netPol,
		MasterKey: []byte("ffffffffffffffffffffffffffffffff"),
		DataDir:   dataDir,
	})
	if err != nil {
		t.Fatalf("NewService wrongKey failed: %v", err)
	}
	if _, err := wrongKeySvc.ResolveDialTarget(ctx, admin, created.ID); !errors.Is(err, ErrSecretDecrypt) {
		t.Fatalf("ResolveDialTarget with wrong master key got err=%v, want ErrSecretDecrypt", err)
	}
}
