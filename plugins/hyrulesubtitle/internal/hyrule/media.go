package hyrule

import (
	"errors"
	"fmt"
	"net/http"
	"path"
	"strings"

	"github.com/4Nest/moviepilot-neo-go/pkg/pluginsdk"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/contract"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/host"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/httpapi"
)

func (s *Service) directories(w http.ResponseWriter, r *http.Request) {
	result, err := s.host.ListDirectories(r.Context())
	if err != nil {
		httpapi.Error(w, 502, err)
		return
	}
	httpapi.OK(w, result)
}

func (s *Service) browse(w http.ResponseWriter, r *http.Request) {
	dir := r.URL.Query().Get("path")
	if !strings.HasPrefix(dir, "/") {
		httpapi.Error(w, 400, fmt.Errorf("请选择媒体根目录"))
		return
	}
	result, err := s.host.ListStorageFiles(r.Context(), r.URL.Query().Get("storage"), dir)
	if err != nil {
		httpapi.Error(w, 502, err)
		return
	}
	httpapi.OK(w, result)
}

func queryMedia(r *http.Request) (contract.Media, error) {
	m := contract.Media{Path: r.URL.Query().Get("path"), Storage: r.URL.Query().Get("storage"), PickCode: r.URL.Query().Get("pick_code")}
	return m, contract.ValidateMedia(m)
}

func (s *Service) inventory(w http.ResponseWriter, r *http.Request) {
	m, err := queryMedia(r)
	if err != nil {
		httpapi.Error(w, 400, err)
		return
	}
	entries, err := s.host.ListStorageFiles(r.Context(), m.Storage, path.Dir(m.Path))
	if err != nil {
		httpapi.Error(w, 502, err)
		return
	}
	matched := catalogInventory(m, entries)
	httpapi.OK(w, map[string]any{"media": m, "subtitles": matched})
}

func (s *Service) recognize(w http.ResponseWriter, r *http.Request) {
	var req pluginsdk.MediaRecognizeRequest
	if err := httpapi.Decode(w, r, &req, 1<<20); err != nil {
		httpapi.Error(w, 400, err)
		return
	}
	result, err := s.host.RecognizeMedia(r.Context(), req)
	if err != nil {
		httpapi.Error(w, 502, err)
		return
	}
	httpapi.OK(w, result)
}

func (s *Service) restore(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID string `json:"id"`
	}
	if err := httpapi.Decode(w, r, &req, 1<<16); err != nil {
		httpapi.Error(w, 400, err)
		return
	}
	rec, err := s.writer.Restore(r.Context(), req.ID)
	if rec.Path != "" {
		err = errors.Join(err, s.catalogSubtitlesChanged(rec.Media))
	}
	if err != nil {
		httpapi.Error(w, 409, err)
		return
	}
	rec.Backup = ""
	warnings := s.refreshWrites(r.Context(), []host.WriteRecord{rec})
	httpapi.OK(w, map[string]any{"write": rec, "warnings": warnings})
}
