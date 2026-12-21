package hyrule

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"path"
	"strings"

	"github.com/4Nest/moviepilot-neo-go/pkg/pluginsdk"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/contract"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/httpapi"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/subtitle"
)

type mutationRequest struct {
	Media   contract.Media `json:"media"`
	Path    string         `json:"path"`
	Default bool           `json:"default"`
}

func mutationTarget(m contract.Media) string {
	if strings.EqualFold(path.Ext(m.Path), ".strm") {
		return pluginsdk.StorageWriteTargetStrmDir
	}
	return pluginsdk.StorageWriteTargetLibraryLocal
}
func validateMutation(req mutationRequest) error {
	if err := contract.ValidateMedia(req.Media); err != nil {
		return err
	}
	if req.Media.Storage != "" && req.Media.Storage != "local" {
		return fmt.Errorf("云端字幕删除及改名暂未由宿主开放")
	}
	base := strings.TrimSuffix(path.Base(req.Media.Path), path.Ext(req.Media.Path))
	if path.Dir(req.Path) != path.Dir(req.Media.Path) || !subtitleCandidateName(base, path.Base(req.Path)) {
		return fmt.Errorf("只能操作所选媒体旁边的字幕")
	}
	return nil
}

func decodeMutation(w http.ResponseWriter, r *http.Request) (mutationRequest, bool) {
	var req mutationRequest
	if err := httpapi.Decode(w, r, &req, 1<<16); err != nil {
		httpapi.Error(w, 400, err)
		return req, false
	}
	if err := validateMutation(req); err != nil {
		httpapi.Error(w, 400, err)
		return req, false
	}
	return req, true
}
func mutationFailureStatus(err error) int {
	if errors.Is(err, os.ErrNotExist) {
		return http.StatusNotFound
	}
	if errors.Is(err, subtitle.ErrMissingCompanion) {
		return http.StatusConflict
	}
	return http.StatusBadGateway
}

func (s *Service) deleteSubtitle(w http.ResponseWriter, r *http.Request) {
	req, ok := decodeMutation(w, r)
	if !ok {
		return
	}
	pairedOperations.Lock()
	defer pairedOperations.Unlock()
	entries, err := s.host.ListStorageFiles(r.Context(), req.Media.Storage, path.Dir(req.Media.Path))
	if err != nil {
		httpapi.Error(w, 502, err)
		return
	}
	paths, err := s.mutationGroup(r.Context(), req.Media, req.Path, entries)
	if err != nil {
		httpapi.Error(w, mutationFailureStatus(err), err)
		return
	}
	for i, file := range paths {
		if err := r.Context().Err(); err != nil {
			httpapi.Error(w, 502, err)
			return
		}
		result, err := s.host.DeleteStorageFile(r.Context(), pluginsdk.StorageDeleteRequest{Target: mutationTarget(req.Media), Path: file})
		err = errors.Join(err, s.catalogSubtitlesChanged(req.Media))
		if err != nil {
			httpapi.Error(w, 502, fmt.Errorf("删除%s失败（已完成%d/%d）: %w", path.Base(file), i, len(paths), err))
			return
		}
		if result == nil || !result.Success {
			message := "宿主未确认删除成功"
			if result != nil && result.Message != "" {
				message = result.Message
			}
			httpapi.Error(w, 502, fmt.Errorf("删除%s失败（已完成%d/%d）: %s", path.Base(file), i, len(paths), message))
			return
		}
	}
	httpapi.OK(w, map[string]any{"deleted": paths})
}

func (s *Service) markDefault(w http.ResponseWriter, r *http.Request) {
	req, ok := decodeMutation(w, r)
	if !ok {
		return
	}
	pairedOperations.Lock()
	defer pairedOperations.Unlock()
	entries, err := s.host.ListStorageFiles(r.Context(), req.Media.Storage, path.Dir(req.Media.Path))
	if err != nil {
		httpapi.Error(w, 502, err)
		return
	}
	plan, err := s.defaultRenamePlan(r.Context(), req, entries)
	if err != nil {
		code := http.StatusConflict
		if errors.Is(err, os.ErrNotExist) {
			code = http.StatusNotFound
		}
		httpapi.Error(w, code, err)
		return
	}
	for i, rename := range plan {
		if err := r.Context().Err(); err != nil {
			httpapi.Error(w, 502, err)
			return
		}
		result, err := s.host.RenameStorageFile(r.Context(), pluginsdk.StorageRenameRequest{Target: mutationTarget(req.Media), Path: rename.from, NewPath: rename.to})
		err = errors.Join(err, s.catalogSubtitlesChanged(req.Media))
		if err != nil {
			httpapi.Error(w, 409, fmt.Errorf("改名%s失败（已完成%d/%d）: %w", path.Base(rename.from), i, len(plan), err))
			return
		}
		if result == nil || !result.Success {
			message := "宿主未确认改名成功"
			if result != nil && result.Message != "" {
				message = result.Message
			}
			httpapi.Error(w, 409, fmt.Errorf("改名%s失败（已完成%d/%d）: %s", path.Base(rename.from), i, len(plan), message))
			return
		}
	}
	httpapi.OK(w, map[string]any{"updated": true})
}
