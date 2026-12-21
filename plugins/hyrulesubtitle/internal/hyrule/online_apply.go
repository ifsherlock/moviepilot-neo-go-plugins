package hyrule

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/contract"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/httpapi"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/jobqueue"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/online"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/subtitle"
)

type OnlineRequest struct {
	Candidate        online.Candidate `json:"candidate"`
	Media            contract.Media   `json:"media"`
	Language         string           `json:"language"`
	Translate        bool             `json:"translate"`
	Bilingual        bool             `json:"bilingual"`
	Align            bool             `json:"align"`
	AllowRiskyOffset bool             `json:"allow_risky_offset"`
}

func (s *Service) applyOnline(w http.ResponseWriter, r *http.Request) {
	var req OnlineRequest
	if err := httpapi.Decode(w, r, &req, 1<<20); err != nil {
		httpapi.Error(w, 400, err)
		return
	}
	if err := contract.ValidateMedia(req.Media); err != nil {
		httpapi.Error(w, 400, err)
		return
	}
	s.mu.RLock()
	known, ok := s.candidates[req.Candidate.Provider+":"+req.Candidate.ID]
	s.mu.RUnlock()
	if !ok {
		httpapi.Error(w, 400, fmt.Errorf("请先搜索并选择字幕候选"))
		return
	}
	req.Candidate = known
	job, err := s.queue.Submit("online", "", req)
	if err != nil {
		httpapi.Error(w, 409, err)
		return
	}
	httpapi.OK(w, job)
}

func (s *Service) writeOnline(ctx context.Context, job jobqueue.Job, report jobqueue.Reporter) (json.RawMessage, error) {
	var req OnlineRequest
	if err := json.Unmarshal(job.Payload, &req); err != nil {
		return nil, err
	}
	if err := report(jobqueue.Progress{Percent: 5, Stage: "download", Message: req.Candidate.Provider}); err != nil {
		return nil, err
	}
	assets, err := s.downloadAssets(ctx, req.Candidate)
	if err != nil {
		return nil, err
	}
	group, err := chooseAssetGroup(assets, req.Media, req.Language)
	if err != nil {
		return nil, err
	}
	if req.Translate {
		if len(group) > 1 {
			return nil, fmt.Errorf("%w: VobSub不支持翻译", subtitle.ErrBitmapSubtitle)
		}
		return s.onlineToAI(ctx, job, req, group[0], report)
	}
	if req.Align {
		if len(group) > 1 {
			return nil, fmt.Errorf("%w: VobSub不支持调轴", subtitle.ErrBitmapSubtitle)
		}
		group[0], err = s.alignAsset(ctx, req.Media, group[0], req.AllowRiskyOffset)
		if err != nil {
			return nil, err
		}
	}
	records, err := s.writeAssetGroup(ctx, job.ID, req.Media, group, req.Language, s.config(), "online:"+req.Candidate.Provider)
	if err != nil {
		return nil, err
	}
	warnings := s.refreshWrites(ctx, records)
	return json.Marshal(map[string]any{"writes": records, "warnings": warnings})
}
