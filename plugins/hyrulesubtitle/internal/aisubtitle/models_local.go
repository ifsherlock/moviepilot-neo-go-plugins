package aisubtitle

import (
	"errors"
	"fmt"
	"net/http"
	"os"

	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/httpapi"
)

type modelFileStatus struct {
	State string `json:"state"`
	Bytes int64  `json:"bytes"`
	Error string `json:"error,omitempty"`
}

type localModelItem struct {
	ID string `json:"id"`
	modelFileStatus
	Download *jobView `json:"download,omitempty"`
}

type localModelInventory struct {
	Models []localModelItem `json:"models"`
	Custom *modelFileStatus `json:"custom,omitempty"`
}

func modelStatus(file string) modelFileStatus {
	size, err := checkModelFile(file)
	switch {
	case err == nil:
		return modelFileStatus{State: "downloaded", Bytes: size}
	case errors.Is(err, os.ErrNotExist):
		return modelFileStatus{State: "missing"}
	default:
		return modelFileStatus{State: "invalid", Bytes: size, Error: err.Error()}
	}
}

func (s *Service) localModelsHTTP(w http.ResponseWriter, r *http.Request) {
	var inventory localModelInventory
	if id := r.URL.Query().Get("profile_id"); id != "" {
		p, err := s.config().profile(id)
		if err != nil {
			s.httpError(w, err)
			return
		}
		if e := p.Transcription; e.Engine == "whisper_cpp" && e.ModelPath != "" {
			custom := modelStatus(e.ModelPath)
			inventory.Custom = &custom
		}
	}
	if _, err := os.ReadDir(s.modelDir); err != nil {
		httpapi.Error(w, http.StatusInternalServerError, fmt.Errorf("读取本地模型目录失败: %w", err))
		return
	}

	// List returns jobs in creation order, so the last entry per model wins.
	latest := make(map[string]*jobView)
	for _, job := range s.jobs.List() {
		if job.Kind == downloadModelKind {
			view := viewJob(job, false)
			latest[view.Model] = &view
		}
	}
	for _, id := range modelNames {
		inventory.Models = append(inventory.Models, localModelItem{
			ID: id, modelFileStatus: modelStatus(s.managedModelPath(id)), Download: latest[id],
		})
	}
	httpapi.OK(w, inventory)
}
