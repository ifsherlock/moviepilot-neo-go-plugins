package hyrule

import (
	"context"
	"encoding/json"
	"fmt"
	"path"
	"strings"

	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/contract"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/jobqueue"
)

func (s *Service) autoProcess(ctx context.Context, job jobqueue.Job, media contract.Media, report jobqueue.Reporter) (json.RawMessage, error) {
	cfg := s.config()
	if !cfg.Enabled {
		return nil, fmt.Errorf("海拉鲁字幕已停用")
	}
	chinese, err := s.hasChinese(ctx, media)
	if err != nil {
		return nil, err
	}
	if chinese {
		return json.Marshal(map[string]string{"state": "skipped", "reason": "已有中文字幕"})
	}
	var searchErr error
	if cfg.AutoStrategy != "ai_source_only" || strings.EqualFold(path.Ext(media.Path), ".strm") {
		if err := report(jobqueue.Progress{Percent: 5, Stage: "search", Message: "搜索在线字幕"}); err != nil {
			return nil, err
		}
		result, err := s.search(ctx, SearchRequest{Media: media, Query: media.Title})
		if err != nil {
			searchErr = err
		} else {
			var candidateErrs []error
			for _, candidate := range result.Candidates {
				assets, err := s.downloadAssets(ctx, candidate)
				if err != nil {
					candidateErrs = append(candidateErrs, err)
					continue
				}
				group, err := chooseAssetGroup(assets, media, cfg.Language)
				if err != nil {
					candidateErrs = append(candidateErrs, err)
					continue
				}
				if !group[0].Language.Chinese {
					if cfg.AutoStrategy == "online_source_only" || !cfg.AI.Enabled {
						continue
					}
					return s.onlineToAI(ctx, job, OnlineRequest{Media: media, Translate: true, Bilingual: true}, group[0], report)
				}
				records, err := s.writeAssetGroup(ctx, job.ID, media, group, "", cfg, "auto:"+candidate.Provider)
				if err != nil {
					return nil, err
				}
				return json.Marshal(map[string]any{"writes": records, "warnings": s.refreshWrites(ctx, records)})
			}
			searchErr = combineErrors(candidateErrs)
		}
	}
	if cfg.AutoStrategy == "online_source_only" || strings.EqualFold(path.Ext(media.Path), ".strm") || !cfg.AI.Enabled {
		if searchErr != nil {
			return nil, searchErr
		}
		return nil, fmt.Errorf("没有找到可用的在线字幕")
	}
	if err := report(jobqueue.Progress{Percent: 80, Stage: "ai_submit", Message: "提交AI生成字幕"}); err != nil {
		return nil, err
	}
	receipt, err := s.submitAI(ctx, contract.GenerateRequest{RequestID: job.ID, Media: media, Translate: true, Bilingual: true})
	if err != nil {
		return nil, combineErrors([]error{searchErr, err})
	}
	return json.Marshal(map[string]any{"state": "ai_submitted", "receipt": receipt})
}
