package jobs

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/db-manager/db-manager/internal/audit"
	"github.com/db-manager/db-manager/internal/connections"
	"github.com/db-manager/db-manager/internal/storage"
)

func (s *Service) worker() {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for s.ctx.Err() == nil {
		run, job, ctx := s.claim()
		if run != nil {
			s.execute(ctx, run, job)
			continue
		}
		select {
		case <-s.ctx.Done():
		case <-s.wake:
		case <-ticker.C:
		}
	}
}

func (s *Service) claim() (*execution, storage.Job, context.Context) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ctx.Err() != nil {
		return nil, storage.Job{}, nil
	}
	ctx, cancel := context.WithTimeout(s.ctx, 3*time.Second)
	defer cancel()
	queued, err := s.repo.ListQueuedJobs(ctx, s.limits.Queue)
	if err != nil {
		s.log("read transfer queue")
		return nil, storage.Job{}, nil
	}
	for _, job := range queued {
		inUse := false
		for _, run := range s.running {
			if run.job.ConnectionID == job.ConnectionID || run.job.OwnerUserID == job.OwnerUserID {
				inUse = true
				break
			}
		}
		if inUse {
			continue
		}
		now := time.Now().UTC()
		if now.Sub(job.CreatedAt) >= s.limits.Timeout {
			job.Status, job.FinishedAt = storage.JobFailed, &now
			job.ErrorCode, job.ErrorMessage = "queue_timeout", "The job waited too long in the queue. Start a new job to try again."
			if ok, err := s.repo.SaveJobState(ctx, job, storage.JobQueued); err != nil {
				s.log("expire queued transfer")
			} else if ok {
				s.remove(job.ID + ".in")
				var spec specification
				_ = json.Unmarshal([]byte(job.Specification), &spec)
				s.record(ctx, job, spec)
			}
			continue
		}
		job.Status, job.StartedAt = storage.JobRunning, &now
		ok, err := s.repo.SaveJobState(ctx, job, storage.JobQueued)
		if err != nil {
			s.log("claim transfer")
			break
		}
		if !ok {
			continue
		}
		runCtx, stop := context.WithTimeout(s.ctx, s.limits.Timeout)
		run := &execution{job: job, cancel: stop}
		s.running[job.ID] = run
		// Wake another worker to claim a job for a different owner and profile.
		s.kick()
		return run, job, runCtx
	}
	return nil, storage.Job{}, nil
}

func (s *Service) execute(ctx context.Context, run *execution, job storage.Job) {
	var spec specification
	var output bool
	err := json.Unmarshal([]byte(job.Specification), &spec)
	if err == nil {
		output, err = s.transfer(ctx, run, job, spec)
	}
	s.remove(job.ID + ".in")
	s.finish(ctx, run, spec, output, err)
}

func (s *Service) transfer(ctx context.Context, run *execution, job storage.Job, spec specification) (bool, error) {
	actor, err := s.repo.GetUserByID(ctx, job.OwnerUserID)
	if err != nil || !actor.IsActive || !validTarget(spec.Target) || spec.ConnectionID != job.ConnectionID {
		return false, &problem{"access_revoked", "Access to this job target is no longer available."}
	}
	if strings.HasPrefix(actor.ID, storage.DatabaseSessionPrefix) {
		sessionCtx, active := s.connections.DatabaseSessionContext(actor.ID)
		if !active {
			return false, &problem{"access_revoked", "Sign in to the database again to start a new transfer."}
		}
		jobCtx, cancel := context.WithCancel(ctx)
		defer cancel()
		stop := context.AfterFunc(sessionCtx, cancel)
		defer stop()
		ctx = jobCtx
	}
	mode := connections.PoolModeQueryRead
	if job.Kind == importCSV {
		mode = connections.PoolModeWrite
	}
	db, target, err := s.pools.GetOrOpen(ctx, actor, spec.ConnectionID, mode)
	if err != nil {
		return false, err
	}
	if !target.Profile.UpdatedAt.Equal(spec.ProfileVersion) {
		return false, ErrChanged
	}
	f, err := s.spool.create(job.ID + ".tmp")
	if err != nil {
		return false, err
	}

	if job.Kind == importCSV {
		err = s.importFile(ctx, db, run, job, spec, f)
	} else {
		err = runExport(ctx, db, spec, job.Kind, f, s.limits.MaxRows, func(rows int64) error {
			return s.progress(run, rows, f.Size(), 0, 0)
		})
	}
	if closeErr := f.Close(); closeErr != nil && err == nil {
		err = closeErr
	}
	if job.Kind != importCSV {
		// Include the CSV header or schema-only bytes even when the export has zero rows.
		s.mu.Lock()
		run.job.ProcessedBytes = f.Size()
		s.mu.Unlock()
		return err == nil, err
	}
	return f.Size() > 0, err
}

func (s *Service) importFile(ctx context.Context, db *sql.DB, run *execution, job storage.Job, spec specification, out *spoolWriter) error {
	input, err := s.spool.open(job.ID + ".in")
	if err != nil {
		return err
	}
	defer input.Close()
	authorize := func() error {
		actor, err := s.repo.GetUserByID(ctx, job.OwnerUserID)
		if err != nil || !actor.IsActive {
			return connections.ErrWriteAccessDenied
		}
		profile, err := s.connections.GetForActor(ctx, actor, spec.ConnectionID)
		if err != nil {
			return err
		}
		if !profile.CanWrite {
			return connections.ErrWriteAccessDenied
		}
		if !profile.UpdatedAt.Equal(spec.ProfileVersion) {
			return ErrChanged
		}
		return nil
	}
	return runImport(ctx, db, spec, input, out, s.limits, authorize, func(rows, bytes, committed, rejected int64) error {
		return s.progress(run, rows, bytes, committed, rejected)
	})
}

func (s *Service) progress(run *execution, rows, bytes, committed, rejected int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	commitChanged := committed != run.job.CommittedRows
	run.job.ProcessedRows, run.job.ProcessedBytes = rows, bytes
	run.job.CommittedRows, run.job.RejectedRows = committed, rejected
	if !commitChanged && now.Sub(run.lastProgress) < time.Second {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	saved, err := s.repo.SaveJobState(ctx, run.job, storage.JobRunning)
	if err != nil {
		return err
	}
	if !saved {
		return storage.ErrNotFound
	}
	run.lastProgress = now
	return nil
}

func (s *Service) finish(runCtx context.Context, run *execution, spec specification, output bool, workErr error) {
	defer run.cancel()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	s.mu.Lock()
	defer s.mu.Unlock()
	j := run.job
	defer func() {
		delete(s.running, j.ID)
		s.kick()
	}()

	if j.Kind != importCSV && runCtx.Err() != nil {
		output = false
		if workErr == nil {
			workErr = runCtx.Err()
		}
	}
	now := time.Now().UTC()
	j.FinishedAt = &now
	switch {
	case workErr == nil:
		j.Status = storage.JobCompleted
	case errors.Is(workErr, errCommitUnknown):
		j.Status = storage.JobInterrupted
		j.ErrorCode, j.ErrorMessage = errCommitUnknown.Code, errCommitUnknown.Message
	case s.ctx.Err() != nil:
		j.Status = storage.JobInterrupted
		j.ErrorCode, j.ErrorMessage = "interrupted", "The server stopped during this job. Verify the target before retrying an import."
	case j.CancelRequested:
		j.Status = storage.JobCancelled
		j.ErrorCode, j.ErrorMessage = "cancelled", "The worker stopped."
		if j.Kind == importCSV && j.CommittedRows > 0 {
			j.ErrorMessage = "The worker stopped. Previously committed rows remain in the target."
		}
	case errors.Is(runCtx.Err(), context.DeadlineExceeded):
		j.Status = storage.JobFailed
		j.ErrorCode, j.ErrorMessage = errTimeout.Code, errTimeout.Message
	default:
		j.Status = storage.JobFailed
		j.ErrorCode, j.ErrorMessage = safeJobProblem(workErr)
	}

	if output {
		if err := s.spool.publish(j.ID); err == nil {
			expires := now.Add(s.limits.ArtifactTTL)
			j.SpoolRelPath, j.ExpiresAt = j.ID+".out", &expires
		} else if j.Kind != importCSV {
			j.Status = storage.JobFailed
			j.ErrorCode, j.ErrorMessage = errFailure.Code, errFailure.Message
		}
	}
	s.remove(j.ID + ".tmp")
	saved, err := s.repo.SaveJobState(ctx, j, storage.JobRunning)
	if err != nil || !saved {
		s.remove(j.ID + ".out")
		s.log("save terminal transfer state")
		return
	}
	s.record(ctx, j, spec)
}

func safeJobProblem(err error) (string, string) {
	var detail *problem
	if errors.As(err, &detail) {
		return detail.Code, detail.Message
	}
	if errors.Is(err, connections.ErrAccessDenied) || errors.Is(err, connections.ErrWriteAccessDenied) ||
		errors.Is(err, connections.ErrProfileNotFound) || errors.Is(err, storage.ErrNotFound) {
		return "access_revoked", "Access to this job target is no longer available."
	}
	return errFailure.Code, errFailure.Message
}

func (s *Service) maintain() {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-ticker.C:
			s.mu.Lock()
			ctx, cancel := context.WithTimeout(s.ctx, 3*time.Second)
			if err := s.reap(ctx, false); err != nil {
				s.log("reap transfer files")
			}
			cancel()
			s.mu.Unlock()
		}
	}
}

// reap runs before workers start or under the scheduler's mutex.
func (s *Service) reap(ctx context.Context, startup bool) error {
	jobs, err := s.repo.ListJobArtifacts(ctx)
	if err != nil {
		return err
	}
	now := time.Now()
	names := s.spool.names()
	existing := make(map[string]bool, len(names))
	for _, name := range names {
		existing[name] = true
	}
	keep := make(map[string]bool, len(jobs))
	for _, j := range jobs {
		name := j.SpoolRelPath
		if name == j.ID+".out" && existing[name] && j.ExpiresAt != nil && now.Before(*j.ExpiresAt) && j.ConnectionID != "" {
			keep[name] = true
			continue
		}
		j.SpoolRelPath = ""
		if _, err := s.repo.SaveJobState(ctx, j, j.Status); err != nil {
			return err
		}
	}
	if !startup {
		if err := s.reconcileRunning(ctx, now); err != nil {
			return err
		}
		queued, err := s.repo.ListQueuedJobs(ctx, s.limits.Queue)
		if err != nil {
			return err
		}
		for _, j := range queued {
			keep[j.ID+".in"] = true
		}
		for id := range s.running {
			keep[id+".in"] = true
			keep[id+".tmp"] = true
		}
		for id := range s.staging {
			keep[id+".in"] = true
		}
	}
	for _, name := range names {
		if !keep[name] {
			if err := s.spool.remove(name); err != nil {
				return err
			}
		}
	}
	return s.repo.PruneJobHistory(ctx, now.Add(-7*24*time.Hour))
}

// Recover an orphaned running record if a worker could not persist its terminal state.
func (s *Service) reconcileRunning(ctx context.Context, now time.Time) error {
	records, err := s.repo.ListRunningJobs(ctx)
	if err != nil {
		return err
	}
	for _, j := range records {
		if s.running[j.ID] != nil {
			continue
		}
		j.Status, j.FinishedAt = storage.JobInterrupted, &now
		j.ErrorCode = "interrupted"
		j.ErrorMessage = "The final transfer state could not be recorded. Verify the target before retrying an import."
		saved, err := s.repo.SaveJobState(ctx, j, storage.JobRunning)
		if err != nil {
			return err
		}
		if saved {
			var spec specification
			_ = json.Unmarshal([]byte(j.Specification), &spec)
			s.record(ctx, j, spec)
		}
	}
	return nil
}

func (s *Service) remove(name string) {
	if err := s.spool.remove(name); err != nil {
		s.log("remove transfer file")
	}
}

func (s *Service) record(ctx context.Context, j storage.Job, spec specification) {
	var elapsed int64
	if j.StartedAt != nil && j.FinishedAt != nil {
		elapsed = j.FinishedAt.Sub(*j.StartedAt).Milliseconds()
	}
	s.audit.Record(ctx, audit.EventInput{
		RequestID: j.RequestID, ActorUserID: j.OwnerUserID, ConnectionID: j.ConnectionID,
		DatabaseName: spec.Schema, OperationCategory: "job_" + strings.SplitN(j.Kind, "_", 2)[0],
		Status: string(j.Status), DurationMS: elapsed,
	})
}

func (s *Service) log(operation string) {
	if s.logger != nil {
		s.logger.Warn("background transfer operation failed", "operation", operation)
	}
}
