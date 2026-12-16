package jobs

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"

	"github.com/db-manager/db-manager/internal/storage"
	"github.com/google/uuid"
)

type spoolFile struct {
	size    int64
	readers int
}

type spool struct {
	root     *os.Root
	lockDB   *sql.DB
	lockConn *sql.Conn
	limit    int64

	mu    sync.Mutex
	used  int64
	files map[string]*spoolFile
}

func openSpool(ctx context.Context, stateDir string, limit int64) (*spool, error) {
	path, err := storage.ResolveUnderDir(stateDir, "spool")
	if err != nil {
		return nil, err
	}
	if info, err := os.Lstat(path); err == nil && !info.IsDir() {
		return nil, errors.New("spool must be a directory inside application state")
	}
	path, err = storage.EnsurePrivateDir(path)
	if err != nil {
		return nil, err
	}
	lockPath, err := storage.ResolveUnderDir(path, ".worker-lock.db")
	if err != nil {
		return nil, err
	}
	lockFile, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := lockFile.Close(); err != nil {
		return nil, err
	}
	lockDB, err := sql.Open("sqlite", lockPath)
	if err != nil {
		return nil, err
	}
	conn, err := lockDB.Conn(ctx)
	if err != nil {
		lockDB.Close()
		return nil, err
	}
	// SQLite's exclusive file lock is released by the OS after process death.
	if _, err := conn.ExecContext(ctx, `BEGIN EXCLUSIVE`); err != nil {
		conn.Close()
		lockDB.Close()
		return nil, errors.New("another process is using this transfer spool")
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		conn.Close()
		lockDB.Close()
		return nil, err
	}

	s := &spool{root: root, lockDB: lockDB, lockConn: conn, limit: limit, files: make(map[string]*spoolFile)}
	dir, err := root.Open(".")
	if err != nil {
		s.close()
		return nil, err
	}
	defer dir.Close()
	for {
		entries, err := dir.ReadDir(128)
		for _, entry := range entries {
			name := entry.Name()
			if !validSpoolName(name) {
				continue
			}
			info, statErr := entry.Info()
			if statErr != nil || !info.Mode().IsRegular() {
				s.close()
				return nil, errors.New("unexpected entry in private transfer spool")
			}
			s.files[name] = &spoolFile{size: info.Size()}
			s.used += info.Size()
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			s.close()
			return nil, err
		}
	}
	return s, nil
}

func validID(id string) bool {
	u, err := uuid.Parse(id)
	return err == nil && u.String() == id
}

func validSpoolName(name string) bool {
	id, suffix, ok := strings.Cut(name, ".")
	return ok && validID(id) && (suffix == "in" || suffix == "tmp" || suffix == "out")
}

func (s *spool) close() {
	s.root.Close()
	_, _ = s.lockConn.ExecContext(context.Background(), `ROLLBACK`)
	s.lockConn.Close()
	s.lockDB.Close()
}

type spoolWriter struct {
	io.Closer
	file  *os.File
	spool *spool
	entry *spoolFile
}

func (s *spool) create(name string) (*spoolWriter, error) {
	if !validSpoolName(name) {
		return nil, errors.New("invalid transfer artifact name")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	entry := &spoolFile{}
	s.files[name] = entry
	return &spoolWriter{Closer: f, file: f, spool: s, entry: entry}, nil
}

func (w *spoolWriter) Write(data []byte) (int, error) {
	s := w.spool
	reserved := int64(len(data))
	s.mu.Lock()
	if reserved > s.limit-s.used {
		s.mu.Unlock()
		return 0, ErrQuota
	}
	s.used += reserved
	w.entry.size += reserved
	s.mu.Unlock()

	n, err := w.file.Write(data)
	if n != len(data) {
		unused := reserved - int64(n)
		s.mu.Lock()
		s.used -= unused
		w.entry.size -= unused
		s.mu.Unlock()
	}
	return n, err
}

func (w *spoolWriter) Size() int64 {
	w.spool.mu.Lock()
	defer w.spool.mu.Unlock()
	return w.entry.size
}

func (s *spool) publish(id string) error {
	if !validID(id) {
		return ErrScope
	}
	old, new := id+".tmp", id+".out"
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.files[old] == nil || s.files[new] != nil {
		return errors.New("transfer artifact is unavailable")
	}
	if err := s.root.Rename(old, new); err != nil {
		return err
	}
	s.files[new] = s.files[old]
	delete(s.files, old)
	return nil
}

func (s *spool) remove(name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry := s.files[name]
	if entry == nil || entry.readers > 0 {
		return nil
	}
	if err := s.root.Remove(name); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	delete(s.files, name)
	s.used -= entry.size
	return nil
}

func (s *spool) names() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	names := make([]string, 0, len(s.files))
	for name := range s.files {
		names = append(names, name)
	}
	return names
}

type artifact struct {
	*os.File
	Size    int64
	release func()
}

func (a *artifact) Close() error {
	err := a.File.Close()
	a.release()
	return err
}

func (s *spool) open(name string) (*artifact, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry := s.files[name]
	if entry == nil {
		return nil, ErrExpired
	}
	info, err := s.root.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || info.Size() != entry.size {
		return nil, ErrExpired
	}
	f, err := s.root.Open(name)
	if err != nil {
		return nil, fmt.Errorf("open transfer artifact: %w", err)
	}
	entry.readers++
	return &artifact{File: f, Size: entry.size, release: sync.OnceFunc(func() {
		s.mu.Lock()
		entry.readers--
		s.mu.Unlock()
	})}, nil
}
