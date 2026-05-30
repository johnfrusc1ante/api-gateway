package router

import (
	"log/slog"
	"sync"
	"time"

	"diplo/internal/config"
)

type upstreamHealth struct {
	failures  int
	unhealthy bool
	downSince time.Time
}

type healthTracker struct {
	mu        sync.Mutex
	states    map[string]*upstreamHealth
	threshold int
	cooldown  time.Duration
	logger    *slog.Logger
}

func newHealthTracker(threshold int, cooldown time.Duration, logger *slog.Logger) *healthTracker {
	if logger == nil {
		logger = slog.Default()
	}
	if threshold <= 0 {
		threshold = 3
	}
	if cooldown <= 0 {
		cooldown = 10 * time.Second
	}
	return &healthTracker{
		states:    make(map[string]*upstreamHealth),
		threshold: threshold,
		cooldown:  cooldown,
		logger:    logger,
	}
}

func (h *healthTracker) state(url string) *upstreamHealth {
	s, ok := h.states[url]
	if !ok {
		s = &upstreamHealth{}
		h.states[url] = s
	}
	return s
}

func (h *healthTracker) markFailure(url string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.state(url)
	s.failures++
	if s.failures >= h.threshold && !s.unhealthy {
		s.unhealthy = true
		s.downSince = time.Now()
		h.logger.Warn("upstream marked unhealthy", "url", url, "failures", s.failures)
	}
}

func (h *healthTracker) markSuccess(url string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.state(url)
	s.failures = 0
	s.unhealthy = false
}

func (h *healthTracker) usable(url string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	s, ok := h.states[url]
	if !ok || !s.unhealthy {
		return true
	}
	if time.Since(s.downSince) >= h.cooldown {
		s.unhealthy = false
		s.failures = 0
		h.logger.Info("upstream recovered, back in rotation", "url", url)
		return true
	}
	return false
}

func (h *healthTracker) healthy(upstreams []config.UpstreamConfig) []config.UpstreamConfig {
	result := make([]config.UpstreamConfig, 0, len(upstreams))
	for _, u := range upstreams {
		if h.usable(u.URL) {
			result = append(result, u)
		}
	}
	if len(result) == 0 {
		return upstreams
	}
	return result
}
