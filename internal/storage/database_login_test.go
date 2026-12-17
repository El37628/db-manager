package storage

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestDatabaseLoginStateIsPrivateAndDoesNotBlockSetup(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	repo := NewRepository(store)
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	user, session, profile := databaseLoginRecords("private", now, now.Add(time.Hour))
	if err := repo.CreateDatabaseLoginSession(ctx, user, session, profile); err != nil {
		t.Fatal(err)
	}
	if count, err := repo.CountUsers(ctx); err != nil || count != 0 {
		t.Fatalf("managed user count = %d, %v", count, err)
	}
	if users, err := repo.ListUsers(ctx, 10); err != nil || len(users) != 0 {
		t.Fatalf("managed user list count = %d, %v", len(users), err)
	}
	if _, err := repo.GetUserByUsername(ctx, user.Username); !errors.Is(err, ErrNotFound) {
		t.Fatalf("managed username lookup: %v", err)
	}
	if actual, err := repo.GetUserByID(ctx, user.ID); err != nil || actual.ID != user.ID || actual.PasswordHash != "" {
		t.Fatalf("session actor lookup: %v", err)
	}
	if actual, err := repo.GetSessionByTokenHash(ctx, session.TokenHash); err != nil || actual.UserID != user.ID {
		t.Fatalf("database login session lookup: %v", err)
	}
	if _, err := repo.GetConnectionProfile(ctx, profile.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("managed connection lookup: %v", err)
	}
	if profiles, err := repo.ListConnectionProfiles(ctx); err != nil || len(profiles) != 0 {
		t.Fatalf("managed connection list count = %d, %v", len(profiles), err)
	}
	if err := repo.UpdateConnectionProfile(ctx, profile); !errors.Is(err, ErrNotFound) {
		t.Fatalf("managed connection update: %v", err)
	}
	if err := repo.DeleteConnectionProfile(ctx, profile.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("managed connection delete: %v", err)
	}
	if err := repo.UpdateUser(ctx, user.ID, "Hidden", RoleAdmin, true, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("managed user update: %v", err)
	}

	admin := User{ID: "admin", Username: "admin", DisplayName: "First admin", Role: RoleAdmin, IsActive: true,
		PasswordHash: "fixture-password-hash", CreatedAt: now, UpdatedAt: now}
	adminSession := Session{ID: "admin-session", UserID: admin.ID, TokenHash: "admin-token-hash",
		CSRFTokenHash: "admin-csrf-hash", CreatedAt: now, LastSeenAt: now, ExpiresAt: now.Add(time.Hour)}
	if created, err := repo.CreateInitialUser(ctx, admin, adminSession); err != nil || !created {
		t.Fatalf("set up first managed administrator: %t, %v", created, err)
	}
	if count, err := repo.CountUsers(ctx); err != nil || count != 1 {
		t.Fatalf("post-setup managed user count = %d, %v", count, err)
	}
	if err := repo.UpsertConnectionGrant(ctx, ConnectionGrant{ID: "no-grant", UserID: admin.ID, ConnectionID: profile.ID}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("managed grant to placeholder: %v", err)
	}
}

func TestPruneDatabaseLoginStatePreservesActiveAndJobLinkedRecords(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	repo := NewRepository(store)
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	for _, fixture := range []struct {
		name    string
		expires time.Time
		revoked time.Time
		hasJob  bool
		want    bool
	}{
		{name: "active", expires: now.Add(time.Hour), want: true},
		{name: "expires-at-cutoff", expires: now, want: true},
		{name: "recently-revoked", expires: now.Add(time.Hour), revoked: now.Add(time.Minute), want: true},
		{name: "expired", expires: now.Add(-time.Minute)},
		{name: "revoked", expires: now.Add(time.Hour), revoked: now.Add(-time.Minute)},
		{name: "job-linked", expires: now.Add(-time.Minute), hasJob: true, want: true},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			user, session, profile := databaseLoginRecords(fixture.name, now.Add(-time.Hour), fixture.expires)
			if err := repo.CreateDatabaseLoginSession(ctx, user, session, profile); err != nil {
				t.Fatal(err)
			}
			if !fixture.revoked.IsZero() {
				if err := repo.RevokeAllUserSessions(ctx, user.ID, fixture.revoked); err != nil {
					t.Fatal(err)
				}
			}
			if fixture.hasJob {
				job := Job{ID: "finished-job", OwnerUserID: user.ID, ConnectionID: profile.ID, Kind: "export_csv",
					Status: JobCompleted, CreatedAt: now.Add(-time.Minute), FinishedAt: &now}
				if err := repo.CreateJob(ctx, job); err != nil {
					t.Fatal(err)
				}
			}
			if err := repo.PruneDatabaseLoginState(ctx, now); err != nil {
				t.Fatal(err)
			}
			_, actorErr := repo.GetUserByID(ctx, user.ID)
			_, sessionErr := repo.GetSessionByTokenHash(ctx, session.TokenHash)
			var profiles int
			if err := store.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM connection_profiles WHERE id = ?`, profile.ID).Scan(&profiles); err != nil {
				t.Fatal(err)
			}
			if fixture.want {
				if actorErr != nil || sessionErr != nil || profiles != 1 {
					t.Fatalf("retained state = user %v, session %v, profiles %d", actorErr, sessionErr, profiles)
				}
			} else if !errors.Is(actorErr, ErrNotFound) || !errors.Is(sessionErr, ErrNotFound) || profiles != 0 {
				t.Fatalf("pruned state = user %v, session %v, profiles %d", actorErr, sessionErr, profiles)
			}
		})
	}
}

func TestDatabaseLoginStateRollsBackWithoutPlaceholder(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	repo := NewRepository(store)
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	user, session, profile := databaseLoginRecords("broken", now, now.Add(time.Hour))
	profile.Port = 0
	if err := repo.CreateDatabaseLoginSession(ctx, user, session, profile); err == nil {
		t.Fatal("invalid placeholder unexpectedly persisted")
	}
	if _, err := repo.GetUserByID(ctx, user.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("partial user insert survived: %v", err)
	}
	if _, err := repo.GetSessionByTokenHash(ctx, session.TokenHash); !errors.Is(err, ErrNotFound) {
		t.Fatalf("partial session insert survived: %v", err)
	}
}

func databaseLoginRecords(suffix string, created, expires time.Time) (User, Session, ConnectionProfile) {
	id := DatabaseSessionPrefix + suffix
	user := User{ID: id, Username: id, DisplayName: "Database operator", Role: RoleOperator, IsActive: true,
		CreatedAt: created, UpdatedAt: created}
	session := Session{ID: "session-" + suffix, UserID: id, TokenHash: "token-" + suffix, CSRFTokenHash: "csrf-" + suffix,
		CreatedAt: created, LastSeenAt: created, ExpiresAt: expires}
	profile := ConnectionProfile{ID: id, Name: id, Dialect: "mysql", Host: "127.0.0.1", Port: 3306, TLSMode: "verify_full",
		ReadOnly: true, CreatedBy: id, CreatedAt: created, UpdatedAt: created}
	return user, session, profile
}
