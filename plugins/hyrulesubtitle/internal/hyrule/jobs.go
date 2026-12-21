package hyrule

import (
	"context"
	"encoding/json"
	"fmt"
	"path"
	"strings"

	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/contract"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/host"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/jobqueue"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/subtitle"
)

func (s *Service) runJob(ctx context.Context, job jobqueue.Job, report jobqueue.Reporter) (json.RawMessage, error) {
	select {
	case <-s.ready:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	switch job.Kind {
	case "catalog":
		return s.runCatalogJob(ctx, job, report)
	case catalogSubtitlesKind:
		return s.runCatalogSubtitlesJob(ctx, job)
	case "catchup":
		return s.catchupResult(ctx)
	case "apply":
		return s.writeSession(ctx, job, report)
	case "ai_completed":
		return s.writeAI(ctx, job, report)
	case "auto":
		var media contract.Media
		if err := json.Unmarshal(job.Payload, &media); err != nil {
			return nil, err
		}
		return s.autoProcess(ctx, job, media, report)
	case "online":
		return s.writeOnline(ctx, job, report)
	default:
		return nil, fmt.Errorf("未知任务类型: %s", job.Kind)
	}
}

func (s *Service) writeAI(ctx context.Context, job jobqueue.Job, report jobqueue.Reporter) (json.RawMessage, error) {
	var done contract.Completion
	if err := json.Unmarshal(job.Payload, &done); err != nil {
		return nil, err
	}
	if done.Error != "" {
		return nil, fmt.Errorf("AI字幕生成失败: %s", done.Error)
	}
	if len(done.Subtitles) == 0 {
		return nil, fmt.Errorf("AI任务没有返回字幕")
	}
	if err := report(jobqueue.Progress{Percent: 10, Stage: "validate", Message: "检查AI字幕"}); err != nil {
		return nil, err
	}
	var records []host.WriteRecord
	for _, sub := range done.Subtitles {
		asset, err := subtitle.Prepare(sub.Name, sub.Content, subtitle.Options{})
		if err != nil {
			return nil, err
		}
		if asset.Bitmap {
			return nil, fmt.Errorf("AI回调不能返回图片字幕")
		}
		name, err := subtitle.BuildName(path.Base(done.Media.Path), asset.Language.Suffix, asset.Format, s.config().DefaultSubtitle)
		if err != nil {
			return nil, err
		}
		ext := path.Ext(name)
		name = strings.TrimSuffix(name, ext) + ".ai" + ext
		rec, err := s.writeSubtitle(ctx, done.RequestID, done.Media, path.Join(path.Dir(done.Media.Path), name), asset.Content, s.config().OverwritePolicy, "ai")
		if err != nil {
			return nil, err
		}
		rec.Backup = ""
		records = append(records, rec)
	}
	warnings := s.refreshWrites(ctx, records)
	return json.Marshal(map[string]any{"writes": records, "warnings": warnings, "request_id": done.RequestID})
}
