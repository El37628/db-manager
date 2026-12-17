package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/db-manager/db-manager/internal/audit"
	"github.com/db-manager/db-manager/internal/connections"
	"github.com/db-manager/db-manager/internal/observability"
	"github.com/db-manager/db-manager/internal/storage"
	"github.com/google/uuid"
)

type Service struct {
	repo        *storage.Repository
	connections *connections.Service
	pools       *connections.PoolRegistry
	spool       *spool
	audit       *audit.Recorder
	logger      *slog.Logger
	limits      Limits
	ctx         context.Context
	stop        context.CancelFunc
	workers     sync.WaitGroup
	closeOnce   sync.Once
	wake        chan struct{}
	uploads     chan struct{}
	downloads   chan struct{}
	events      chan struct{}

	mu      sync.Mutex
	running map[string]*execution
	staging map[string]bool
}

type execution struct {
	job          storage.Job
	cancel       context.CancelFunc
	lastProgress time.Time
}

func NewService(ctx context.Context, repo *storage.Repository, connections *connections.Service, pools *connections.PoolRegistry,
	recorder *audit.Recorder, logger *slog.Logger, dataDir string, limits Limits) (*Service, error) {
	if limits == (Limits{}) {
		limits = DefaultLimits()
	}
	spool, err := openSpool(ctx, dataDir, limits.SpoolBytes)
	if err != nil {
		return nil, err
	}
	background, stop := context.WithCancel(context.Background())
	s := &Service{
		repo: repo, connections: connections, pools: pools, spool: spool, audit: recorder, logger: logger,
		limits: limits, ctx: background, stop: stop, wake: make(chan struct{}, limits.Workers),
		uploads: make(chan struct{}, 4), downloads: make(chan struct{}, 8),
		events: make(chan struct{}, 24), running: make(map[string]*execution), staging: make(map[string]bool),
	}
	if err := repo.InterruptJobs(ctx, time.Now()); err != nil {
		stop()
		spool.close()
		return nil, err
	}
	if err := s.reap(ctx, true); err != nil {
		stop()
		spool.close()
		return nil, err
	}
	for range limits.Workers {
		s.workers.Go(s.worker)
	}
	s.workers.Go(s.maintain)
	return s, nil
}

func (s *Service) Close() {
	s.closeOnce.Do(func() {
		s.stop()
		s.workers.Wait()
		s.spool.close()
	})
}

func (s *Service) Stop() { s.stop() }

func (s *Service) Done() <-chan struct{} { return s.ctx.Done() }
func (s *Service) UploadLimit() int64    { return s.limits.UploadBytes }

func (s *Service) AcquireEvent() (func(), error)  { return takeSlot(s.events) }
func (s *Service) AcquireUpload() (func(), error) { return takeSlot(s.uploads) }

func takeSlot(slots chan struct{}) (func(), error) {
	select {
	case slots <- struct{}{}:
		return func() { <-slots }, nil
	default:
		return nil, ErrCapacity
	}
}

func (s *Service) SubmitExport(ctx context.Context, actor storage.User, input ExportRequest) (View, error) {
	if !validTarget(input.Target) {
		return View{}, ErrScope
	}
	spec := specification{Target: input.Target, Scope: "table", Consistency: "single_statement"}
	kind := exportCSV
	switch input.Format {
	case "csv":
		if (input.CSVMode != "raw" && input.CSVMode != "spreadsheet") || input.Scope != "" {
			return View{}, ErrScope
		}
		spec.CSVMode = input.CSVMode
	case "jsonl":
		if input.CSVMode != "" || input.Scope != "" {
			return View{}, ErrScope
		}
		kind = exportJSONL
	case "sql":
		if input.CSVMode != "" || (input.Scope != "schema" && input.Scope != "schema_and_data") {
			return View{}, ErrScope
		}
		kind, spec.Scope, spec.Consistency = exportSQL, input.Scope, "separate_schema_and_data"
		if input.Scope == "schema" {
			spec.Consistency = "schema_statement"
		}
	default:
		return View{}, ErrScope
	}

	profile, err := s.connections.GetForActor(ctx, actor, spec.ConnectionID)
	if err != nil {
		return View{}, err
	}
	spec.ProfileVersion = profile.UpdatedAt
	return s.enqueue(ctx, actor, uuid.NewString(), kind, spec)
}

func (s *Service) PreviewImport(ctx context.Context, actor storage.User, input ImportRequest, data io.Reader) (Preview, error) {
	spec, err := parseImportRequest(input, false)
	if err != nil {
		return Preview{}, err
	}
	if _, err := s.connections.ResolveWriteDialTarget(ctx, actor, spec.ConnectionID); err != nil {
		return Preview{}, err
	}
	id := uuid.NewString()
	defer s.trackUpload(id)()
	if err := s.stageUpload(ctx, id, data); err != nil {
		return Preview{}, err
	}
	defer s.remove(id + ".in")
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	db, _, err := s.pools.GetOrOpen(ctx, actor, spec.ConnectionID, connections.PoolModeWrite)
	if err != nil {
		return Preview{}, err
	}
	f, err := s.spool.open(id + ".in")
	if err != nil {
		return Preview{}, err
	}
	defer f.Close()
	preview, err := previewImport(ctx, db, spec, f)
	preview.UploadLimit = s.limits.UploadBytes
	return preview, err
}

func (s *Service) SubmitImport(ctx context.Context, actor storage.User, input ImportRequest, data io.Reader) (View, error) {
	spec, err := parseImportRequest(input, true)
	if err != nil {
		return View{}, err
	}
	// Authorize before reading any file bytes, then validate the staged header against live metadata.
	target, err := s.connections.ResolveWriteDialTarget(ctx, actor, spec.ConnectionID)
	if err != nil {
		return View{}, err
	}
	spec.ProfileVersion = target.Profile.UpdatedAt

	id := uuid.NewString()
	defer s.trackUpload(id)()
	if err := s.stageUpload(ctx, id, data); err != nil {
		return View{}, err
	}
	accepted := false
	defer func() {
		if !accepted {
			s.remove(id + ".in")
		}
	}()
	if err := s.validateUpload(ctx, actor, spec, id); err != nil {
		return View{}, err
	}
	job, err := s.enqueue(ctx, actor, id, importCSV, spec)
	accepted = err == nil
	return job, err
}

func (s *Service) validateUpload(ctx context.Context, actor storage.User, spec specification, id string) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	db, target, err := s.pools.GetOrOpen(ctx, actor, spec.ConnectionID, connections.PoolModeWrite)
	if err != nil {
		return err
	}
	if !target.Profile.UpdatedAt.Equal(spec.ProfileVersion) {
		return ErrChanged
	}
	f, err := s.spool.open(id + ".in")
	if err != nil {
		return err
	}
	defer f.Close()
	return validateImport(ctx, db, spec, f)
}

func parseImportRequest(in ImportRequest, submit bool) (specification, error) {
	if !validTarget(in.Target) || (in.Encoding != "raw" && in.Encoding != "plain") {
		return specification{}, ErrScope
	}
	if submit {
		if in.Mode != "transactional" && in.Mode != "partial" {
			return specification{}, ErrScope
		}
		if len(in.Mapping) == 0 || len(in.Mapping) > maxColumns {
			return specification{}, ErrMapping
		}
	}
	return specification{Target: in.Target, Scope: "table", CSVMode: in.Encoding, Consistency: in.Mode, Mapping: in.Mapping}, nil
}

func validTarget(target Target) bool {
	switch strings.ToLower(target.Schema) {
	case "information_schema", "mysql", "performance_schema", "sys":
		return false
	}
	validName := func(name string) bool {
		return name != "" && len(name) <= 256 && !strings.ContainsRune(name, 0) &&
			utf8.ValidString(name) && utf8.RuneCountInString(name) <= 64
	}
	connectionID := strings.TrimPrefix(target.ConnectionID, storage.DatabaseSessionPrefix)
	return validID(connectionID) && validName(target.Schema) && validName(target.Table)
}

type contextReader struct {
	ctx context.Context
	io.Reader
}

func (r contextReader) Read(data []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(data)
}

func (s *Service) trackUpload(id string) func() {
	s.mu.Lock()
	s.staging[id] = true
	s.mu.Unlock()
	return func() {
		s.mu.Lock()
		delete(s.staging, id)
		s.mu.Unlock()
	}
}

func (s *Service) stageUpload(ctx context.Context, id string, data io.Reader) error {
	f, err := s.spool.create(id + ".in")
	if err != nil {
		return err
	}
	source := contextReader{ctx, data}
	n, err := io.Copy(f, io.LimitReader(source, s.limits.UploadBytes))
	if err == nil && n == s.limits.UploadBytes {
		var overflow [1]byte
		if read, readErr := io.ReadFull(source, overflow[:]); read > 0 {
			err = ErrUploadLimit
		} else if readErr != io.EOF {
			err = readErr
		}
	}
	closeErr := f.Close()
	switch {
	case err == nil && n == 0:
		err = ErrCSV
	case err == nil:
		err = closeErr
	}
	if err != nil {
		s.remove(id + ".in")
	}
	return err
}

func (s *Service) enqueue(ctx context.Context, actor storage.User, id, kind string, spec specification) (View, error) {
	encoded, err := json.Marshal(spec)
	if err != nil {
		return View{}, err
	}
	j := storage.Job{
		ID: id, OwnerUserID: actor.ID, ConnectionID: spec.ConnectionID,
		Kind: kind, Status: storage.JobQueued, Specification: string(encoded),
		RequestID: observability.RequestIDFromContext(ctx), CreatedAt: time.Now().UTC(),
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ctx.Err() != nil {
		return View{}, ErrCapacity
	}
	total, queued, owned, err := s.repo.JobCounts(ctx, actor.ID)
	if err != nil {
		return View{}, err
	}
	if queued >= s.limits.Queue || owned >= s.limits.PerOwner {
		return View{}, ErrCapacity
	}
	if total >= maxHistory {
		evicted, err := s.repo.EvictOldestJob(ctx)
		if err != nil {
			return View{}, err
		}
		if !evicted {
			return View{}, ErrCapacity
		}
	}
	if err := s.repo.CreateJob(ctx, j); err != nil {
		return View{}, err
	}
	s.kick()
	return viewOf(j, spec, true), nil
}

func (s *Service) kick() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func (s *Service) List(ctx context.Context, actor storage.User) ([]View, error) {
	profiles, err := s.connections.ListForActor(ctx, actor)
	if err != nil {
		return nil, err
	}
	visible := make(map[string]connections.ProfileView, len(profiles))
	for _, p := range profiles {
		visible[p.ID] = p
	}
	records, err := s.repo.ListOwnerJobs(ctx, actor.ID, listLimit)
	if err != nil {
		return nil, err
	}
	out := make([]View, 0, len(records))
	for _, j := range records {
		profile, ok := visible[j.ConnectionID]
		if !ok || (j.Kind == importCSV && !profile.CanWrite) {
			continue
		}
		var spec specification
		if json.Unmarshal([]byte(j.Specification), &spec) == nil {
			out = append(out, viewOf(j, spec, profile.UpdatedAt.Equal(spec.ProfileVersion)))
		}
	}
	return out, nil
}

func (s *Service) Get(ctx context.Context, actor storage.User, id string) (View, error) {
	j, spec, current, err := s.ownedJob(ctx, actor, id)
	if err != nil {
		return View{}, err
	}
	return viewOf(j, spec, current), nil
}

func (s *Service) ownedJob(ctx context.Context, actor storage.User, id string) (storage.Job, specification, bool, error) {
	var spec specification
	if !validID(id) {
		return storage.Job{}, spec, false, storage.ErrNotFound
	}
	j, err := s.repo.GetJob(ctx, id)
	if err != nil {
		return storage.Job{}, spec, false, err
	}
	if j.OwnerUserID != actor.ID || j.ConnectionID == "" {
		return storage.Job{}, spec, false, storage.ErrNotFound
	}
	profile, err := s.connections.GetForActor(ctx, actor, j.ConnectionID)
	if errors.Is(err, connections.ErrAccessDenied) || errors.Is(err, connections.ErrProfileNotFound) ||
		(err == nil && j.Kind == importCSV && !profile.CanWrite) {
		return storage.Job{}, spec, false, storage.ErrNotFound
	}
	if err != nil {
		return storage.Job{}, spec, false, err
	}
	if err := json.Unmarshal([]byte(j.Specification), &spec); err != nil {
		return storage.Job{}, spec, false, err
	}
	return j, spec, profile.UpdatedAt.Equal(spec.ProfileVersion), nil
}

func viewOf(j storage.Job, spec specification, current bool) View {
	return View{
		ID: j.ID, Target: spec.Target, Kind: j.Kind, Status: j.Status, Scope: spec.Scope,
		Consistency: spec.Consistency, CSVMode: spec.CSVMode, ProcessedRows: j.ProcessedRows,
		ProcessedBytes: j.ProcessedBytes, CommittedRows: j.CommittedRows, RejectedRows: j.RejectedRows,
		CancelRequested: j.CancelRequested, CreatedAt: j.CreatedAt, ExpiresAt: j.ExpiresAt,
		DownloadAvailable: current && j.SpoolRelPath == j.ID+".out" && j.ExpiresAt != nil && time.Now().Before(*j.ExpiresAt),
		ErrorCode:         j.ErrorCode, ErrorMessage: j.ErrorMessage,
	}
}

func (s *Service) Cancel(ctx context.Context, actor storage.User, id string) (View, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	j, spec, current, err := s.ownedJob(ctx, actor, id)
	if err != nil {
		return View{}, err
	}
	switch j.Status {
	case storage.JobQueued:
		now := time.Now().UTC()
		j.Status, j.FinishedAt = storage.JobCancelled, &now
		ok, err := s.repo.SaveJobState(ctx, j, storage.JobQueued)
		if err != nil {
			return View{}, err
		}
		if !ok {
			return View{}, storage.ErrNotFound
		}
		s.remove(id + ".in")
		s.record(ctx, j, spec)
	case storage.JobRunning:
		running := s.running[id]
		if running == nil {
			return View{}, storage.ErrNotFound
		}
		j.CancelRequested = true
		ok, err := s.repo.SaveJobState(ctx, j, storage.JobRunning)
		if err != nil {
			return View{}, err
		}
		if !ok {
			return View{}, storage.ErrNotFound
		}
		running.job.CancelRequested = true
		running.cancel()
	}
	return viewOf(j, spec, current), nil
}

type Download struct {
	io.ReadSeekCloser
	Name        string
	ContentType string
}

func (s *Service) OpenDownload(ctx context.Context, actor storage.User, id string) (*Download, error) {
	release, err := takeSlot(s.downloads)
	if err != nil {
		return nil, err
	}
	success := false
	defer func() {
		if !success {
			release()
		}
	}()
	j, spec, current, err := s.ownedJob(ctx, actor, id)
	if err != nil {
		return nil, err
	}
	if !viewOf(j, spec, current).DownloadAvailable {
		return nil, ErrExpired
	}
	f, err := s.spool.open(j.SpoolRelPath)
	if err != nil {
		return nil, err
	}
	name, mime := "export-"+id+".csv", "text/csv; charset=utf-8"
	switch j.Kind {
	case exportJSONL:
		name, mime = "export-"+id+".jsonl", "application/x-ndjson"
	case exportSQL:
		name, mime = "export-"+id+".sql", "application/octet-stream"
	case importCSV:
		name, mime = "import-errors-"+id+".jsonl", "application/x-ndjson"
	}
	success = true
	return &Download{ReadSeekCloser: &releaseDownload{artifact: f, release: sync.OnceFunc(release)}, Name: name, ContentType: mime}, nil
}

type releaseDownload struct {
	*artifact
	release func()
}

func (d *releaseDownload) Close() error {
	err := d.artifact.Close()
	d.release()
	return err
}
