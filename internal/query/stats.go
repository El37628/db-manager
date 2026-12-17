package query

type Stats struct {
	Queued        int `json:"queued"`
	Running       int `json:"running"`
	Retained      int `json:"retained"`
	RetainedLimit int `json:"retained_limit"`
}

func (s *Service) Stats() Stats {
	r := s.registry
	r.mu.Lock()
	defer r.mu.Unlock()
	out := Stats{Retained: len(r.entries), RetainedLimit: maxQueryRecords}
	for _, entry := range r.entries {
		switch entry.status {
		case StatusQueued:
			out.Queued++
		case StatusRunning:
			out.Running++
		}
	}
	return out
}
