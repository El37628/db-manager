package observability

import (
	"slices"
	"sync"
	"time"
)

const maxRequestSeries = 128

var latencyBounds = [...]uint64{1, 5, 10, 25, 50, 100, 250, 500, 1000, 5000, 30000}

// RequestSeries groups requests by a registered route template and supported method.
type RequestSeries struct {
	Route             string                         `json:"route"`
	Method            string                         `json:"method"`
	Total             uint64                         `json:"total"`
	ClientErrors      uint64                         `json:"client_errors"`
	ServerErrors      uint64                         `json:"server_errors"`
	RateLimited       uint64                         `json:"rate_limited"`
	Overloaded        uint64                         `json:"overloaded"`
	DurationMillis    uint64                         `json:"duration_millis"`
	LatencyBucketHits [len(latencyBounds) + 1]uint64 `json:"latency_bucket_hits"`
}

type HTTPStats struct {
	LatencyBoundsMillis [len(latencyBounds)]uint64 `json:"latency_bounds_millis"`
	Series              []RequestSeries            `json:"series"`
}

type requestKey struct {
	route  string
	method string
}

// HTTPMetrics retains only aggregate counts and fixed latency buckets.
type HTTPMetrics struct {
	mu     sync.Mutex
	series map[requestKey]*RequestSeries
}

func NewHTTPMetrics() *HTTPMetrics {
	return &HTTPMetrics{series: make(map[requestKey]*RequestSeries)}
}

func (m *HTTPMetrics) Observe(route, method string, status int, elapsed time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()

	key := requestKey{route, method}
	s := m.series[key]
	if s == nil {
		if len(m.series) >= maxRequestSeries-1 {
			key = requestKey{"other", "OTHER"}
			s = m.series[key]
		}
		if s == nil {
			s = &RequestSeries{Route: key.route, Method: key.method}
			m.series[key] = s
		}
	}
	s.Total++
	switch {
	case status >= 500:
		s.ServerErrors++
	case status >= 400:
		s.ClientErrors++
	}
	if status == 429 {
		s.RateLimited++
	}
	if status == 503 {
		s.Overloaded++
	}
	s.DurationMillis += uint64(max(0, elapsed.Milliseconds()))
	index := len(latencyBounds)
	for i, bound := range latencyBounds {
		if elapsed <= time.Duration(bound)*time.Millisecond {
			index = i
			break
		}
	}
	s.LatencyBucketHits[index]++
}

func (m *HTTPMetrics) Snapshot() HTTPStats {
	m.mu.Lock()
	out := HTTPStats{LatencyBoundsMillis: latencyBounds, Series: make([]RequestSeries, 0, len(m.series))}
	for _, s := range m.series {
		out.Series = append(out.Series, *s)
	}
	m.mu.Unlock()
	slices.SortFunc(out.Series, func(a, b RequestSeries) int {
		if a.Route < b.Route || a.Route == b.Route && a.Method < b.Method {
			return -1
		}
		if a.Route == b.Route && a.Method == b.Method {
			return 0
		}
		return 1
	})
	return out
}
