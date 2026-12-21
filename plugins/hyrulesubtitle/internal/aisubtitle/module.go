package aisubtitle

import (
	"context"
	"fmt"
)

func (s *Service) waitReady(ctx context.Context) error {
	select {
	case <-s.ready:
		return ctx.Err()
	case <-ctx.Done():
		return ctx.Err()
	}
}

// PrepareConfig validates before the application commits its single configuration save.
// The returned commit only publishes an already validated in-memory snapshot.
func (s *Service) PrepareConfig(cfg Config) (func(), error) {
	cfg, err := NormalizeConfig(cfg)
	if err != nil {
		return nil, err
	}
	old := s.config()
	if cfg.Workers != old.Workers || cfg.QueueCapacity != old.QueueCapacity || cfg.MaxCPUThreads != old.MaxCPUThreads {
		return nil, fmt.Errorf("修改workers/queue_capacity/max_cpu_threads后需要重启插件")
	}
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.cfg = cfg
		close(s.changed)
		s.changed = make(chan struct{})
	}, nil
}

// Status returns the same redacted runtime view as the HTTP adapter.
func (s *Service) Status() any { return s.status() }

// Jobs and Control expose queue operations without HTTP or plugin RPC.
func (s *Service) Jobs(queue string, limit int) (any, error) { return s.listJobs(queue, limit) }
func (s *Service) Control(operation, queue, id string) (any, error) {
	return s.control(operation, queue, id)
}
