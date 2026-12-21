package aisubtitle

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sync"

	"github.com/4Nest/moviepilot-neo-go/pkg/pluginsdk"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/contract"
	hostbridge "github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/host"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/jobqueue"
)

const maxSubtitleBytes = 8 << 20

// Host is the authorized SDK surface; no host credentials are inspected.
type Host interface {
	hostbridge.Storage
	ListDirectories(context.Context) ([]pluginsdk.DirectoryMapping, error)
}

// CompletionSink durably accepts generated subtitles in the owning application.
type CompletionSink func(context.Context, contract.Completion) (contract.Receipt, error)

// Options injects external boundaries for deterministic tests.
type Options struct {
	HTTPClient     *http.Client
	Run            CommandRunner
	Ready          <-chan struct{}
	CompletionSink CompletionSink
}

// Service owns a private durable generation queue and callback outbox.
type Service struct {
	transferMu     sync.Mutex
	transferCursor string
	mu             sync.RWMutex
	cfg            Config
	changed        chan struct{}
	host           Host
	writer         *hostbridge.Writer
	mux            *http.ServeMux
	client         *http.Client
	run            CommandRunner
	jobs           *jobqueue.Queue
	callbacks      *jobqueue.Queue
	cancel         context.CancelFunc
	tempDir        string
	resultDir      string
	sourceDir      string
	modelDir       string
	cpuMu          sync.Mutex
	cpuUsed        int
	cpuChanged     chan struct{}
	closeOnce      sync.Once
	closeDone      chan struct{}
	closeErr       error
	ready          <-chan struct{}
	completionSink CompletionSink
}

// NewService starts workers under a service-owned context independent of Init.
func NewService(host Host, req pluginsdk.InitRequest, opts Options) (*Service, error) {
	if host == nil {
		return nil, fmt.Errorf("SDK HostClient 不能为空")
	}
	if req.DataDir == "" || req.TempDir == "" {
		return nil, fmt.Errorf("宿主必须分配data_dir和temp_dir")
	}
	cfg, err := parseConfig(req.Config)
	if err != nil {
		return nil, err
	}
	for _, dir := range []string{req.DataDir, req.TempDir, filepath.Join(req.DataDir, "results"), filepath.Join(req.DataDir, "sources"), filepath.Join(req.DataDir, "models")} {
		if err = os.MkdirAll(dir, 0700); err != nil {
			return nil, err
		}
	}
	client := opts.HTTPClient
	if client == nil {
		client = &http.Client{CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}
	}
	run := opts.Run
	if run == nil {
		run = runCommand
	}
	var writer *hostbridge.Writer
	if opts.CompletionSink == nil {
		writer, err = hostbridge.NewWriter(host, req.DataDir)
		if err != nil {
			return nil, err
		}
	}
	var ownReady chan struct{}
	if opts.Ready == nil {
		ownReady = make(chan struct{})
		opts.Ready = ownReady
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := &Service{transferCursor: filepath.Join(req.DataDir, "transfer-cursor.json"), cfg: cfg, changed: make(chan struct{}), cpuChanged: make(chan struct{}), sourceDir: filepath.Join(req.DataDir, "sources"), modelDir: filepath.Join(req.DataDir, "models"), writer: writer, host: host, client: client, run: run, tempDir: req.TempDir, resultDir: filepath.Join(req.DataDir, "results"), cancel: cancel, closeDone: make(chan struct{})}
	s.ready, s.completionSink = opts.Ready, opts.CompletionSink
	s.callbacks, err = jobqueue.New(ctx, jobqueue.Config{DataDir: filepath.Join(req.DataDir, "callbacks"), Workers: 1, Capacity: max(cfg.QueueCapacity, 1024)}, s.deliver)
	if err != nil {
		cancel()
		return nil, err
	}
	s.jobs, err = jobqueue.New(ctx, jobqueue.Config{DataDir: req.DataDir, Workers: cfg.Workers, Capacity: cfg.QueueCapacity}, s.runJob)
	if err != nil {
		cancel()
		return nil, errors.Join(err, s.callbacks.Close())
	}
	s.routes()
	if ownReady != nil {
		close(ownReady)
	}
	return s, nil
}

// Enabled exposes the single normalized configuration state.
func (s *Service) Enabled() bool  { s.mu.RLock(); defer s.mu.RUnlock(); return s.cfg.Enabled }
func (s *Service) config() Config { s.mu.RLock(); defer s.mu.RUnlock(); return s.cfg }

// Configure atomically replaces validated live profiles; worker sizing requires restart.
func (s *Service) Configure(ctx context.Context, raw map[string]any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	cfg, err := parseConfig(raw)
	if err != nil {
		return err
	}
	commit, err := s.PrepareConfig(cfg)
	if err != nil {
		return err
	}
	commit()
	return nil
}

// Close cancels media tools, upstream requests and callback delivery, then waits.
func (s *Service) Close(ctx context.Context) error {
	s.closeOnce.Do(func() {
		s.cancel()
		go func() { s.closeErr = errors.Join(s.jobs.Close(), s.callbacks.Close()); close(s.closeDone) }()
	})
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-s.closeDone:
		return s.closeErr
	}
}

func (s *Service) sanitize(text string) string {
	cfg := s.config()
	var endpoints []Endpoint
	for _, p := range cfg.Profiles {
		endpoints = append(endpoints, p.Transcription, p.Translation)
	}
	return redact(text, endpoints...)
}

func (s *Service) waitEnabled(ctx context.Context) error {
	for {
		s.mu.RLock()
		enabled, changed := s.cfg.Enabled, s.changed
		s.mu.RUnlock()
		if enabled {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-changed:
		}
	}
}
