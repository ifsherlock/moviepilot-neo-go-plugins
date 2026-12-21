package aisubtitle

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net/http"
	"path"
	"strings"

	"github.com/4Nest/moviepilot-neo-go/pkg/pluginsdk"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/contract"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/httpapi"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/jobqueue"
)

func (s *Service) ServeHTTP(w http.ResponseWriter, r *http.Request) { s.mux.ServeHTTP(w, r) }
func (s *Service) routes() {
	s.mux = http.NewServeMux()
	s.mux.HandleFunc("GET /ping", func(w http.ResponseWriter, r *http.Request) {
		httpapi.OK(w, map[string]string{"plugin_id": contract.AIPlugin})
	})
	s.mux.HandleFunc("GET /status", func(w http.ResponseWriter, r *http.Request) { httpapi.OK(w, s.status()) })
	s.mux.HandleFunc("GET /config", func(w http.ResponseWriter, r *http.Request) { httpapi.OK(w, s.config().Redacted()) })
	s.mux.HandleFunc("GET /directories", s.directoriesHTTP)
	s.mux.HandleFunc("GET /media", s.browse)
	s.mux.HandleFunc("POST /generate", s.generateHTTP)
	s.mux.HandleFunc("GET /jobs", s.jobsHTTP)
	s.mux.HandleFunc("GET /jobs/{id}", s.jobHTTP)
	s.mux.HandleFunc("POST /jobs/{id}/{operation}", s.controlHTTP)
	s.mux.HandleFunc("GET /models", s.modelsHTTP)
	s.mux.HandleFunc("GET /models/local", s.localModelsHTTP)
	s.mux.HandleFunc("POST /models/download", s.downloadModelHTTP)
	s.mux.HandleFunc("POST /test_model", s.testModelHTTP)
}

func (s *Service) status() any {
	counts := func(q *jobqueue.Queue) map[string]int {
		out := map[string]int{}
		for _, j := range q.List() {
			out[j.State]++
		}
		return out
	}
	cfg := s.config()
	writes := 0
	if s.writer != nil {
		writes = len(s.writer.History())
	}
	return map[string]any{"enabled": cfg.Enabled, "default_profile": cfg.DefaultProfile, "profiles": len(cfg.Profiles), "counts": counts(s.jobs), "callbacks": counts(s.callbacks), "writes": writes, "translate": cfg.Translate, "bilingual": cfg.Bilingual}
}

func (s *Service) directoriesHTTP(w http.ResponseWriter, r *http.Request) {
	mappings, err := s.host.ListDirectories(r.Context())
	if err != nil {
		httpapi.Error(w, http.StatusBadGateway, errors.New(s.sanitize(err.Error())))
		return
	}
	if mappings == nil {
		mappings = []pluginsdk.DirectoryMapping{}
	}
	httpapi.OK(w, mappings)
}

func (s *Service) browse(w http.ResponseWriter, r *http.Request) {
	storage, dir := r.URL.Query().Get("storage"), r.URL.Query().Get("path")
	if storage == "" {
		storage = "local"
	}
	if dir == "" {
		httpapi.Error(w, http.StatusBadRequest, fmt.Errorf("请选择媒体根目录，path 不能为空"))
		return
	}
	if !strings.HasPrefix(dir, "/") || path.Clean(dir) != dir || strings.ContainsAny(dir, "\\\x00\r\n") {
		httpapi.Error(w, 400, fmt.Errorf("目录必须为存储内的绝对路径"))
		return
	}
	entries, err := s.host.ListStorageFiles(r.Context(), storage, dir)
	if err != nil {
		httpapi.Error(w, 502, errors.New(s.sanitize(err.Error())))
		return
	}
	out := make([]pluginsdk.StorageEntry, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir {
			out = append(out, entry)
			continue
		}
		if err := contract.ValidateMedia(contract.Media{Path: entry.Path}); err == nil && !strings.EqualFold(path.Ext(entry.Path), ".strm") {
			out = append(out, entry)
		}
	}
	httpapi.OK(w, out)
}

func (s *Service) generateHTTP(w http.ResponseWriter, r *http.Request) {
	cfg := s.config()
	req := contract.GenerateRequest{Version: contract.Version, Translate: cfg.Translate, Bilingual: cfg.Bilingual}
	if err := httpapi.Decode(w, r, &req, 12<<20); err != nil {
		httpapi.Error(w, 400, err)
		return
	}
	if req.RequestID == "" {
		req.RequestID = rand.Text()
	}
	receipt, err := s.Submit(r.Context(), req)
	if err != nil {
		s.httpError(w, err)
		return
	}
	httpapi.OK(w, receipt)
}

func (s *Service) httpError(w http.ResponseWriter, err error) {
	httpapi.Error(w, errorStatus(err), errors.New(s.sanitize(err.Error())))
}
func errorStatus(err error) int {
	switch {
	case errors.Is(err, jobqueue.ErrNotFound):
		return 404
	case errors.Is(err, jobqueue.ErrQueueFull):
		return 429
	case errors.Is(err, jobqueue.ErrClosed):
		return 503
	case errors.Is(err, jobqueue.ErrNotRetryable):
		return 409
	case errors.Is(err, context.Canceled):
		return 408
	case errors.Is(err, context.DeadlineExceeded):
		return 504
	default:
		return 400
	}
}
