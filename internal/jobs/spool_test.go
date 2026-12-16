package jobs

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/db-manager/db-manager/internal/storage"
	"github.com/google/uuid"
)

func TestSpoolQuotaAndDownloadPin(t *testing.T) {
	s, err := openSpool(context.Background(), t.TempDir(), 8)
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	id := uuid.NewString()
	out, err := s.create(id + ".tmp")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := out.Write([]byte("12345678")); err != nil {
		t.Fatal(err)
	}
	if _, err := out.Write([]byte("9")); !errors.Is(err, ErrQuota) {
		t.Fatalf("quota result = %v", err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.publish(id); err != nil {
		t.Fatal(err)
	}
	file, err := s.open(id + ".out")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.remove(id + ".out"); err != nil || s.used != 8 {
		t.Fatalf("pinned artifact freed quota: used = %d, err = %v", s.used, err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.remove(id + ".out"); err != nil || s.used != 0 {
		t.Fatalf("release artifact: used = %d, err = %v", s.used, err)
	}
}

func TestSpoolConcurrentQuotaAndContainment(t *testing.T) {
	base := t.TempDir()
	s, err := openSpool(context.Background(), base, 12)
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	if s2, err := openSpool(context.Background(), base, 12); err == nil {
		s2.close()
		t.Fatal("a second process owner acquired the spool")
	}
	if _, err := s.create("../escaped"); err == nil {
		t.Fatal("unexpected file outside generated names")
	}

	results := make(chan error, 2)
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			f, err := s.create(uuid.NewString() + ".tmp")
			if err == nil {
				_, err = f.Write(make([]byte, 8))
				_ = f.Close()
			}
			results <- err
		})
	}
	wg.Wait()
	close(results)
	succeeded, full := 0, 0
	for err := range results {
		switch {
		case err == nil:
			succeeded++
		case errors.Is(err, ErrQuota):
			full++
		default:
			t.Fatalf("unexpected write error: %v", err)
		}
	}
	if succeeded != 1 || full != 1 || s.used != 8 {
		t.Fatalf("successful=%d blocked=%d used=%d", succeeded, full, s.used)
	}

	outside := t.TempDir()
	badBase := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(badBase, "spool")); err != nil {
		t.Fatal(err)
	}
	if s2, err := openSpool(context.Background(), badBase, 12); err == nil {
		s2.close()
		t.Fatal("spool followed a symlink outside state")
	}
}

func TestRestartReconcilesRunningImportAndSpool(t *testing.T) {
	ctx := context.Background()
	base := t.TempDir()
	store, err := storage.Open(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	repo := storage.NewRepository(store)
	now := time.Now().UTC()
	actor := storage.User{ID: uuid.NewString(), Username: "restart", Role: storage.RoleAdmin,
		DisplayName: "Restart fixture", PasswordHash: "unused", IsActive: true, CreatedAt: now, UpdatedAt: now}
	if err := repo.CreateUser(ctx, actor); err != nil {
		t.Fatal(err)
	}
	id := uuid.NewString()
	job := storage.Job{ID: id, OwnerUserID: actor.ID, Kind: importCSV, Status: storage.JobRunning,
		CommittedRows: 100, Specification: "{}", CreatedAt: now, StartedAt: &now}
	if err := repo.CreateJob(ctx, job); err != nil {
		t.Fatal(err)
	}
	spool, err := openSpool(ctx, base, 4096)
	if err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{".in", ".tmp", ".out"} {
		f, err := spool.create(id + suffix)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(f, "disposable transfer content"); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}
	spool.close()

	s, err := NewService(ctx, repo, nil, nil, nil, nil, base, DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	interrupted, err := repo.GetJob(ctx, id)
	if err != nil || interrupted.Status != storage.JobInterrupted || interrupted.CommittedRows != 100 {
		t.Fatalf("persisted restart result: %+v, %v", interrupted, err)
	}
	if names := s.spool.names(); len(names) != 0 {
		t.Fatalf("restart left orphaned import files: %v", names)
	}
}
