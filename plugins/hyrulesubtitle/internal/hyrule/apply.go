package hyrule

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/contract"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/host"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/httpapi"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/jobqueue"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/subtitle"
)

type Assignment struct {
	AssetID  string         `json:"asset_id"`
	Media    contract.Media `json:"media"`
	Language string         `json:"language"`
	Default  bool           `json:"default"`
	Forced   bool           `json:"forced"`
}
type ApplyRequest struct {
	SessionID       string       `json:"session_id"`
	Assignments     []Assignment `json:"assignments"`
	OverwritePolicy string       `json:"overwrite_policy"`
}

func (s *Service) apply(w http.ResponseWriter, r *http.Request) {
	var req ApplyRequest
	if err := httpapi.Decode(w, r, &req, 2<<20); err != nil {
		httpapi.Error(w, 400, err)
		return
	}
	session, err := s.session(req.SessionID)
	if err != nil {
		httpapi.Error(w, 400, err)
		return
	}
	if req.OverwritePolicy == "" {
		req.OverwritePolicy = s.config().OverwritePolicy
	}
	if err := validateAssignments(session, req); err != nil {
		httpapi.Error(w, 400, err)
		return
	}
	job, err := s.queue.Submit("apply", "session:"+session.ID, req)
	if err != nil {
		httpapi.Error(w, 409, err)
		return
	}
	httpapi.OK(w, job)
}

func validateAssignments(session Session, req ApplyRequest) error {
	if len(req.Assignments) == 0 || len(req.Assignments) > 512 {
		return fmt.Errorf("请选择1至512个字幕匹配结果")
	}
	if req.OverwritePolicy != host.Skip && req.OverwritePolicy != host.BackupReplace && req.OverwritePolicy != host.NewVariant {
		return fmt.Errorf("覆盖策略无效")
	}
	destinations := make(map[string]bool)
	for _, assignment := range req.Assignments {
		if err := contract.ValidateMedia(assignment.Media); err != nil {
			return err
		}
		a, err := sessionAsset(session, assignment.AssetID)
		if err != nil {
			return err
		}
		if a.CompanionID != "" {
			paired := false
			for _, other := range req.Assignments {
				if other.AssetID == a.CompanionID && other.Media.Path == assignment.Media.Path && other.Media.Storage == assignment.Media.Storage && other.Language == assignment.Language && other.Default == assignment.Default && other.Forced == assignment.Forced {
					paired = true
					break
				}
			}
			if !paired {
				return fmt.Errorf("VobSub的IDX和SUB必须配对写入同一媒体")
			}
		}
		if len(session.Media) > 0 {
			found := false
			for _, m := range session.Media {
				if m.Path == assignment.Media.Path && m.Storage == assignment.Media.Storage {
					found = true
					break
				}
			}
			if !found {
				return fmt.Errorf("目标媒体不属于这次上传会话")
			}
		}
		if _, err := subtitle.MatchTarget(subtitle.Asset{Season: a.Season, Episode: a.Episode, Episodes: a.Episodes}, []subtitle.Target{{Name: assignment.Media.Path, Season: assignment.Media.Season, Episode: assignment.Media.Episode}}); err != nil {
			return fmt.Errorf("%s与目标季集不匹配: %w", a.Name, err)
		}
		dest, err := destination(a, assignment, req.OverwritePolicy)
		if err != nil {
			return err
		}
		key := assignment.Media.Storage + "\x00" + dest
		if destinations[key] {
			return fmt.Errorf("多个字幕会写入同一路径，请调整语言或匹配目标")
		}
		destinations[key] = true
	}
	return nil
}

func sessionAsset(session Session, id string) (SessionAsset, error) {
	for _, a := range session.Assets {
		if a.ID == id {
			return a, nil
		}
	}
	return SessionAsset{}, fmt.Errorf("字幕文件不属于当前会话")
}

func destination(asset SessionAsset, a Assignment, policy string) (string, error) {
	language := a.Language
	if language == "" {
		language = asset.Language
	}
	name, err := subtitle.BuildName(path.Base(a.Media.Path), language, asset.Format, a.Default)
	if err != nil {
		return "", err
	}
	ext := path.Ext(name)
	if a.Forced {
		name = strings.TrimSuffix(name, ext) + ".forced" + ext
	}
	if policy == host.NewVariant {
		name = strings.TrimSuffix(name, ext) + ".hyrule" + ext
	}
	return path.Join(path.Dir(a.Media.Path), name), nil
}

func (s *Service) writeSession(ctx context.Context, job jobqueue.Job, report jobqueue.Reporter) (json.RawMessage, error) {
	var req ApplyRequest
	if err := json.Unmarshal(job.Payload, &req); err != nil {
		return nil, err
	}
	s.mu.RLock()
	session, ok := s.sessions[req.SessionID]
	s.mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("排队任务的上传会话不存在")
	}
	if err := validateAssignments(session, req); err != nil {
		return nil, err
	}
	records := make([]host.WriteRecord, 0, len(req.Assignments))
	for i, a := range req.Assignments {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		asset, err := sessionAsset(session, a.AssetID)
		if err != nil {
			return nil, err
		}
		content, err := os.ReadFile(filepath.Join(s.dir, "sessions", session.ID, asset.ID+".bin"))
		if err != nil {
			return nil, err
		}
		dest, err := destination(asset, a, req.OverwritePolicy)
		if err != nil {
			return nil, err
		}
		rec, err := s.writeSubtitle(ctx, job.ID, a.Media, dest, content, req.OverwritePolicy, "upload")
		if err != nil {
			return nil, err
		}
		rec.Backup = ""
		records = append(records, rec)
		if err := report(jobqueue.Progress{Percent: (i + 1) * 95 / len(req.Assignments), Stage: "write", Message: path.Base(dest)}); err != nil {
			return nil, err
		}
	}
	warnings := s.refreshWrites(ctx, records)
	return json.Marshal(map[string]any{"writes": records, "warnings": warnings})
}
