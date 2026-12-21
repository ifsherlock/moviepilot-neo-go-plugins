// Package hyrule implements subtitle management through the official host bridge.
package hyrule

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sync"

	"github.com/4Nest/moviepilot-neo-go/pkg/pluginsdk"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/aisubtitle"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/host"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/httpapi"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/jobqueue"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/online"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/pluginapp"
)

type Service struct {
	configMu        sync.Mutex
	requestMu       sync.Mutex
	ai              *aisubtitle.Service
	mu              sync.RWMutex
	transferMu      sync.Mutex
	host            Bridge
	cfg             Config
	dir             string
	mux             *http.ServeMux
	writer          *host.Writer
	queue           *jobqueue.Queue
	catalog         *mediaCatalog
	catalogProvider CatalogProvider
	sessions        map[string]Session
	online          *online.Client
	onlineCtx       context.Context
	onlineStop      context.CancelFunc
	onlineClosed    bool
	challenges      map[string]*boundOnlineChallenge
	candidates      map[string]online.Candidate
	ready           chan struct{}
}

// Bridge is the official capability surface this plugin needs.
type Bridge interface {
	host.Storage
	DeleteStorageFile(context.Context, pluginsdk.StorageDeleteRequest) (*pluginsdk.StorageMutationResponse, error)
	RenameStorageFile(context.Context, pluginsdk.StorageRenameRequest) (*pluginsdk.StorageMutationResponse, error)
	KVGet(context.Context, string, any) (bool, error)
	KVSet(context.Context, string, any) error
	SendMessage(context.Context, pluginsdk.NotifyMessageRequest) (*pluginsdk.NotifySendResponse, error)
	ConfigSave(context.Context, map[string]any) error
	ListDirectories(context.Context) ([]pluginsdk.DirectoryMapping, error)
	ListTransferHistorySince(context.Context, int64, int) (*pluginsdk.TransferHistoryPage, error)
	ListEmbyServers(context.Context) ([]pluginsdk.EmbyServerInfo, error)
	RefreshMediaServer(context.Context, pluginsdk.MediaServerRefreshRequest) (*pluginsdk.MediaServerRefreshResponse, error)
	RecognizeMedia(context.Context, pluginsdk.MediaRecognizeRequest) (*pluginsdk.MediaRecognizeResponse, error)
}

func New(ctx context.Context, client *pluginsdk.HostClient, req pluginsdk.InitRequest) (pluginapp.Service, error) {
	provider, err := newHostCatalogProvider(ctx, client, req.DataDir)
	if err != nil {
		return nil, err
	}
	return NewServiceWithOptions(client, req, Options{Catalog: provider})
}

// Options injects native AI boundaries while keeping a single application owner.
type Options struct {
	AI      aisubtitle.Options
	Catalog CatalogProvider
}

func NewService(client Bridge, req pluginsdk.InitRequest) (*Service, error) {
	return NewServiceWithOptions(client, req, Options{})
}

func NewServiceWithOptions(client Bridge, req pluginsdk.InitRequest, opts Options) (*Service, error) {
	cfg, err := decodeConfig(req.Config)
	if err != nil {
		return nil, err
	}
	if req.DataDir == "" {
		return nil, fmt.Errorf("宿主未分配插件数据目录")
	}
	if err := os.MkdirAll(filepath.Join(req.DataDir, "sessions"), 0700); err != nil {
		return nil, err
	}
	writer, err := host.NewWriter(client, req.DataDir)
	if err != nil {
		return nil, err
	}
	onlineClient, err := newOnline(cfg, req.DataDir)
	if err != nil {
		return nil, err
	}
	s := &Service{host: client, cfg: cfg, dir: req.DataDir, writer: writer, sessions: make(map[string]Session), online: onlineClient, candidates: make(map[string]online.Candidate), ready: make(chan struct{}), catalogProvider: opts.Catalog}
	s.onlineCtx, s.onlineStop = context.WithCancel(context.Background())
	s.challenges = make(map[string]*boundOnlineChallenge)
	if err := s.cleanChallengeCache(); err != nil {
		s.onlineStop()
		return nil, err
	}
	if err := s.loadSessions(); err != nil {
		s.onlineStop()
		return nil, err
	}
	s.queue, err = jobqueue.New(context.Background(), jobqueue.Config{DataDir: filepath.Join(req.DataDir, "jobs"), Workers: 1, Capacity: 256}, s.runOnlineJob)
	if err != nil {
		s.onlineStop()
		return nil, err
	}
	aiConfig, err := configDictionary(effectiveAIConfig(cfg))
	if err != nil {
		s.onlineStop()
		return nil, errors.Join(err, s.queue.Close())
	}
	tempDir := req.TempDir
	if tempDir == "" {
		tempDir = filepath.Join(req.DataDir, "tmp")
	}
	opts.AI.Ready, opts.AI.CompletionSink = s.ready, s.acceptAICompletion
	s.ai, err = aisubtitle.NewService(client, pluginsdk.InitRequest{PluginID: req.PluginID, DataDir: filepath.Join(req.DataDir, "ai"), TempDir: filepath.Join(tempDir, "ai"), Config: aiConfig}, opts.AI)
	if err != nil {
		s.onlineStop()
		return nil, errors.Join(err, s.queue.Close())
	}
	if _, err := s.queue.Submit("catchup", "", map[string]any{}); err != nil {
		s.onlineStop()
		return nil, errors.Join(err, s.ai.Close(context.Background()), s.queue.Close())
	}
	s.routes()
	close(s.ready)
	return s, nil
}

func (s *Service) Close(ctx context.Context) error {
	var err error
	if s.ai != nil {
		err = s.ai.Close(ctx)
	}
	err = errors.Join(err, s.queue.Close())
	s.mu.Lock()
	s.onlineClosed = true
	s.onlineStop()
	s.mu.Unlock()
	return errors.Join(err, s.cleanChallengeCache())
}
func (s *Service) ServeHTTP(w http.ResponseWriter, r *http.Request) { s.mux.ServeHTTP(w, r) }

func (s *Service) routes() {
	s.mux = http.NewServeMux()
	s.mux.HandleFunc("GET /ping", func(w http.ResponseWriter, r *http.Request) {
		httpapi.OK(w, map[string]any{"plugin_id": "HyruleSubtitle"})
	})
	s.mux.HandleFunc("GET /status", s.status)
	s.mux.HandleFunc("GET /config", func(w http.ResponseWriter, r *http.Request) { httpapi.OK(w, s.configView()) })
	s.mux.HandleFunc("POST /config", s.saveConfig)
	s.mux.HandleFunc("GET /directories", s.directories)
	s.mux.HandleFunc("GET /media", s.browse)
	s.mux.HandleFunc("GET /subtitles", s.inventory)
	s.mux.HandleFunc("POST /subtitles/delete", s.deleteSubtitle)
	s.mux.HandleFunc("POST /subtitles/default", s.markDefault)
	s.mux.HandleFunc("GET /history", func(w http.ResponseWriter, r *http.Request) { httpapi.OK(w, s.writer.History()) })
	s.mux.HandleFunc("POST /restore", s.restore)
	s.mux.HandleFunc("POST /upload", s.upload)
	s.mux.HandleFunc("POST /apply", s.apply)
	s.aiRoutes()
	s.mux.HandleFunc("GET /jobs", func(w http.ResponseWriter, r *http.Request) { httpapi.OK(w, s.queue.List()) })
	s.mux.HandleFunc("POST /jobs/{id}/{operation}", s.controlOnlineJob)
	s.mux.HandleFunc("POST /catchup", s.catchupHTTP)
	s.mux.HandleFunc("POST /recognize", s.recognize)
	s.onlineRoutes()
	s.catalogRoutes()
}

func (s *Service) status(w http.ResponseWriter, r *http.Request) {
	counts := map[string]int{}
	for _, job := range s.queue.List() {
		counts[job.State]++
	}
	httpapi.OK(w, map[string]any{"enabled": s.Enabled(), "auto_search_on_transfer": s.config().AutoSearchOnTransfer, "auto_strategy": s.config().AutoStrategy, "counts": counts, "writes": len(s.writer.History())})
}

func (s *Service) controlJob(w http.ResponseWriter, r *http.Request) {
	var result any
	var err error
	switch r.PathValue("operation") {
	case "cancel":
		err = s.queue.Cancel(r.PathValue("id"))
	case "retry":
		result, err = s.queue.Retry(r.PathValue("id"))
	default:
		httpapi.Error(w, 400, fmt.Errorf("未知任务操作"))
		return
	}
	if err != nil {
		httpapi.Error(w, 409, err)
		return
	}
	httpapi.OK(w, result)
}

func decodeAction(req *pluginsdk.ActionRequest, value any) error {
	if len(req.Body) == 0 {
		return fmt.Errorf("动作参数不能为空")
	}
	return json.Unmarshal(req.Body, value)
}
