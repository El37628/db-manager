package connections

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/db-manager/db-manager/internal/policy"
	"github.com/db-manager/db-manager/internal/storage"
	"github.com/google/uuid"
)

func TestDatabaseLoginServersExposeOnlyOpaqueSelectors(t *testing.T) {
	manifest := `[{"name":"Local","host":"127.0.0.1"},{"name":"Reporting","host":"mysql.example","dialect":"mariadb","read_only":true}]`
	first := testDatabaseLoginService(t, time.Now, manifest, nil)
	second := testDatabaseLoginService(t, time.Now, manifest, nil)
	servers := first.DatabaseLoginServers()
	if len(servers) != 2 || servers[0].ID == "" || servers[0] != second.DatabaseLoginServers()[0] || servers[0].ID == servers[1].ID {
		t.Fatalf("invalid or unstable selectors: %+v", servers)
	}
	configured := first.databaseLogin.configured[servers[0].ID]
	if configured.Dialect != "mysql" || configured.Port != 3306 || configured.TLSMode != "verify_full" {
		t.Fatalf("incorrect login server defaults: %+v", configured)
	}
	serialized, err := json.Marshal(servers)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(serialized), "127.0.0.1") || strings.Contains(string(serialized), "mysql.example") {
		t.Fatalf("selector leaked a database host: %s", serialized)
	}
	servers[0].Name = "changed"
	if first.DatabaseLoginServers()[0].Name != "Local" {
		t.Fatal("caller mutated server selector")
	}
}

func TestDatabaseLoginManifestRejectsUnsafeEntries(t *testing.T) {
	for _, manifest := range []string{
		`null`, `[]`, `[{"name":"Server","host":"db"}] true`,
		`[{"name":"Server","host":"db","password":"unexpected"}]`,
		`[{"name":"Server","host":"db","host":"other"}]`,
		`[{"name":"Server","host":"db","port":null}]`,
		`[{"name":"Server","host":"db","port":0}]`,
		`[{"name":"Server","host":"db","ssl_ca_path":"../outside.pem"}]`,
		`[{"name":"Server","host":"db","tls_mode":"preferred"}]`,
		`[{"name":" Server ","host":"db"},{"name":"Server","host":"other"}]`,
	} {
		t.Run(manifest, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "servers.json")
			if err := os.WriteFile(path, []byte(manifest), 0o600); err != nil {
				t.Fatal(err)
			}
			svc := &Service{requireVerifiedTLS: true}
			if err := svc.EnableDatabaseLogin(path, nil); err == nil || svc.DatabaseLoginEnabled() {
				t.Fatal("accepted an invalid login manifest")
			}
		})
	}
}

func TestDatabaseLoginRuntimeProfileLifetimeAndIsolation(t *testing.T) {
	now := time.Date(2027, 1, 1, 1, 0, 0, 0, time.UTC)
	var nanos atomic.Int64
	nanos.Store(now.UnixNano())
	clock := func() time.Time { return time.Unix(0, nanos.Load()) }
	closed := make(chan string, 2)
	svc := testDatabaseLoginService(t, clock, `[{"name":"Local","host":"127.0.0.1"}]`, func(id string) { closed <- id })
	actor := storage.User{ID: storage.DatabaseSessionPrefix + uuid.NewString(), Role: storage.RoleOperator}
	other := storage.User{ID: storage.DatabaseSessionPrefix + uuid.NewString(), Role: storage.RoleOperator}
	profile := svc.databaseLogin.configured[svc.DatabaseLoginServers()[0].ID]
	profile.ID, profile.Username, profile.WriteUsername, profile.UpdatedAt = actor.ID, "operator", "operator", now
	const password = " password "
	if err := svc.RegisterDatabaseSession(profile, password, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	sessionCtx, ok := svc.DatabaseSessionContext(actor.ID)
	if !ok {
		t.Fatal("logged-in session is missing")
	}
	ctx := context.Background()
	list, err := svc.ListForActor(ctx, actor)
	if err != nil || len(list) != 1 || list[0].ID != actor.ID || !list[0].CanWrite || list[0].HasSavedPassword || list[0].HasWritePassword {
		t.Fatalf("unexpected runtime profiles: %+v, %v", list, err)
	}
	if _, err := svc.ResolveDialTarget(ctx, other, actor.ID); !errors.Is(err, ErrAccessDenied) {
		t.Fatalf("different actor received profile: %v", err)
	}
	for _, resolve := range []func(context.Context, storage.User, string) (DialTarget, error){
		svc.ResolveDialTarget, svc.ResolveWriteDialTarget,
	} {
		target, err := resolve(ctx, actor, actor.ID)
		if err != nil || target.Password != password || target.Profile.Username != profile.Username {
			t.Fatalf("runtime credentials were lost or adjusted: %v", err)
		}
	}

	svc.RevokeDatabaseSession(actor.ID)
	select {
	case <-sessionCtx.Done():
	default:
		t.Fatal("logout did not cancel the session context")
	}
	select {
	case id := <-closed:
		if id != actor.ID {
			t.Fatal("evicted the wrong profile")
		}
	default:
		t.Fatal("logout did not evict the runtime profile")
	}
	if _, err := svc.GetForActor(ctx, actor, actor.ID); !errors.Is(err, ErrAccessDenied) {
		t.Fatalf("logged out actor still had access: %v", err)
	}

	profile.ID, profile.ReadOnly = other.ID, true
	if err := svc.RegisterDatabaseSession(profile, password, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ResolveWriteDialTarget(ctx, other, other.ID); !errors.Is(err, ErrWriteAccessDenied) {
		t.Fatalf("server read-only policy was bypassed: %v", err)
	}
	now = now.Add(time.Minute)
	nanos.Store(now.UnixNano())
	if svc.TouchDatabaseSession(other.ID, now.Add(time.Minute)) {
		t.Fatal("a session revived at its expiration boundary")
	}
	if _, active := svc.DatabaseSessionContext(other.ID); active {
		t.Fatal("session remained active at its expiration boundary")
	}
}

func testDatabaseLoginService(t *testing.T, clock func() time.Time, manifest string, onEnd func(string)) *Service {
	t.Helper()
	path := filepath.Join(t.TempDir(), "servers.json")
	if err := os.WriteFile(path, []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}
	netPolicy, err := policy.NewNetworkPolicy(policy.NetworkPolicyOptions{AllowLoopback: true})
	if err != nil {
		t.Fatal(err)
	}
	svc := &Service{netPolicy: netPolicy, now: clock}
	if err := svc.EnableDatabaseLogin(path, onEnd); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc.CloseDatabaseSessions)
	return svc
}
