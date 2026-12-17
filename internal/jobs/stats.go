package jobs

import "context"

type Stats struct {
	Queued       int   `json:"queued"`
	Running      int   `json:"running"`
	Records      int   `json:"records"`
	SpoolBytes   int64 `json:"spool_bytes"`
	SpoolFiles   int   `json:"spool_files"`
	Uploads      int   `json:"uploads"`
	Downloads    int   `json:"downloads"`
	EventStreams int   `json:"event_streams"`
}

func (s *Service) Stats(ctx context.Context) (Stats, error) {
	records, queued, _, err := s.repo.JobCounts(ctx, "")
	if err != nil {
		return Stats{}, err
	}
	s.mu.Lock()
	running := len(s.running)
	s.mu.Unlock()
	s.spool.mu.Lock()
	used, files := s.spool.used, len(s.spool.files)
	s.spool.mu.Unlock()
	return Stats{
		Queued: queued, Running: running, Records: records, SpoolBytes: used, SpoolFiles: files,
		Uploads: len(s.uploads), Downloads: len(s.downloads), EventStreams: len(s.events),
	}, nil
}
