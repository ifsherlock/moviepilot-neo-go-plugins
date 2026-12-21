package hyrule

import (
	"context"
	"encoding/json"
	"fmt"
	"path"
	"strings"

	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/contract"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/jobqueue"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/mediaio"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/subtitle"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/timeline"
)

func (s *Service) alignAsset(ctx context.Context, media contract.Media, asset subtitle.Asset, allowRisky bool) (subtitle.Asset, error) {
	if asset.Bitmap {
		return asset, fmt.Errorf("图片字幕不支持自动调轴")
	}
	if strings.EqualFold(path.Ext(media.Path), ".strm") {
		return asset, fmt.Errorf("STRM在线字幕不支持调轴转AI，请选择实际视频")
	}
	doc, err := subtitle.Parse(asset.Name, asset.Content)
	if err != nil {
		return asset, err
	}
	source, err := mediaio.OpenURL(ctx, s.host, media)
	if err != nil {
		return asset, err
	}
	defer source.Close()
	result, err := timeline.AlignMedia(ctx, source.URL, doc, timeline.MediaOptions{Alignment: timeline.Options{AllowRiskyOffset: allowRisky}})
	if err != nil {
		return asset, err
	}
	if !result.Applied {
		return asset, fmt.Errorf("字幕调轴未通过: %s，可信度%s", result.Reason, result.Confidence)
	}
	asset.Content, err = result.Document.Encode(subtitle.SRT)
	if err != nil {
		return asset, err
	}
	asset.Format = subtitle.SRT
	asset.Name = strings.TrimSuffix(asset.Name, path.Ext(asset.Name)) + ".srt"
	return asset, nil
}

func (s *Service) onlineToAI(ctx context.Context, job jobqueue.Job, req OnlineRequest, asset subtitle.Asset, report jobqueue.Reporter) (json.RawMessage, error) {
	if err := report(jobqueue.Progress{Percent: 35, Stage: "align", Message: "校验在线字幕时间轴"}); err != nil {
		return nil, err
	}
	aligned, err := s.alignAsset(ctx, req.Media, asset, req.AllowRiskyOffset)
	if err != nil {
		return nil, err
	}
	if err := report(jobqueue.Progress{Percent: 90, Stage: "ai_submit", Message: "提交已对齐的字幕翻译"}); err != nil {
		return nil, err
	}
	receipt, err := s.submitAI(ctx, contract.GenerateRequest{RequestID: job.ID, Media: req.Media, Translate: true, Bilingual: req.Bilingual, SourceLanguage: aligned.Language.Suffix, SourceSubtitle: &contract.Subtitle{Name: aligned.Name, Language: aligned.Language.Suffix, Format: "srt", Content: aligned.Content}})
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{"state": "ai_submitted", "receipt": receipt})
}
