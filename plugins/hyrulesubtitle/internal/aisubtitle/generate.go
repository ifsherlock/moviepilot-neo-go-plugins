package aisubtitle

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"strings"

	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/contract"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/jobqueue"
)

// Submit validates and durably accepts asynchronous work, deduplicated by request_id.
func (s *Service) Submit(ctx context.Context, req contract.GenerateRequest) (contract.Receipt, error) {
	if err := ctx.Err(); err != nil {
		return contract.Receipt{}, err
	}
	cfg := s.config()
	if !cfg.Enabled {
		return contract.Receipt{}, fmt.Errorf("AI字幕插件未启用")
	}
	if req.Version != contract.Version {
		return contract.Receipt{}, fmt.Errorf("不支持的字幕契约版本")
	}
	if !validRequestID(req.RequestID) {
		return contract.Receipt{}, fmt.Errorf("request_id必须为1~128位字母、数字、横线或下划线")
	}
	if strings.TrimSpace(req.Media.Storage) == "" {
		return contract.Receipt{}, fmt.Errorf("必须提供宿主媒体storage")
	}
	if err := contract.ValidateMedia(req.Media); err != nil {
		return contract.Receipt{}, err
	}
	if strings.EqualFold(filepath.Ext(req.Media.Path), ".strm") {
		return contract.Receipt{}, fmt.Errorf("STRM暂不支持AI字幕")
	}
	if len(req.SourceLanguage) > 40 || len(req.TargetLanguage) > 40 {
		return contract.Receipt{}, fmt.Errorf("语言标识过长")
	}
	p, err := cfg.profile(req.ProfileID)
	if err != nil {
		return contract.Receipt{}, err
	}
	req.ProfileID = p.ID
	if req.SourcePolicy == "" {
		req.SourcePolicy = cfg.SourcePolicy
	}
	if !validSourcePolicy(req.SourcePolicy) {
		return contract.Receipt{}, fmt.Errorf("source_policy无效")
	}
	if req.LanguagePreference == "" {
		req.LanguagePreference = cfg.LanguagePreference
	}
	if !validLanguagePreference(req.LanguagePreference) {
		return contract.Receipt{}, fmt.Errorf("language_preference无效")
	}
	if req.ReuseJobID != "" && !validRequestID(req.ReuseJobID) {
		return contract.Receipt{}, fmt.Errorf("reuse_job_id无效")
	}
	if req.SourcePolicy == "matched_external" && req.SourceSubtitle == nil {
		return contract.Receipt{}, fmt.Errorf("matched_external需要source_subtitle")
	}
	if req.SourcePolicy == "asr" {
		if err = p.Transcription.validate(); err != nil {
			return contract.Receipt{}, err
		}
	}
	if req.SourceSubtitle != nil && req.SourcePolicy != "asr" {
		sub := req.SourceSubtitle

		if len(sub.Content) > maxSubtitleBytes {
			return contract.Receipt{}, fmt.Errorf("字幕源超过8MiB")
		}
		if len(sub.Content) == 0 {
			if !strings.HasPrefix(sub.Path, "/") || path.Clean(sub.Path) != sub.Path || strings.ContainsAny(sub.Path, "\\\x00\r\n") {
				return contract.Receipt{}, fmt.Errorf("字幕源必须是存储内的绝对路径")
			}
		}
		if len(sub.Content) > 0 {
			if _, err = parseSource(*sub, sub.Content); err != nil {
				return contract.Receipt{}, err
			}
		}
	}
	if req.Translate {
		if err = p.Translation.validate(); err != nil {
			return contract.Receipt{}, err
		}
	}
	if req.TargetLanguage == "" {
		req.TargetLanguage = cfg.TargetLanguage
	}
	job, err := s.jobs.Submit(contract.ActionGenerate, "generate:"+req.RequestID, req)
	if err != nil {
		return contract.Receipt{}, err
	}
	return contract.Receipt{JobID: job.ID, RequestID: req.RequestID, State: job.State}, nil
}

func (s *Service) generate(ctx context.Context, job jobqueue.Job, report jobqueue.Reporter) (json.RawMessage, error) {
	var req contract.GenerateRequest
	if err := json.Unmarshal(job.Payload, &req); err != nil {
		return nil, err
	}
	if err := s.waitEnabled(ctx); err != nil {
		return nil, err
	}
	if done, ok, err := s.loadResult(job.ID); err != nil {
		return nil, err
	} else if ok {
		return s.finish(ctx, req, done)
	}
	cfg := s.config()
	profile, err := cfg.profile(req.ProfileID)
	if err != nil {
		return nil, err
	}
	completion, err := s.pipeline(ctx, job.ID, req, cfg, profile, report)
	if err != nil {
		safeErr := redact(err.Error(), profile.Transcription, profile.Translation)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New(safeErr)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err = s.saveResult(job.ID, completion); err != nil {
		return nil, err
	}
	return s.finish(ctx, req, completion)
}

func (s *Service) pipeline(ctx context.Context, id string, req contract.GenerateRequest, cfg Config, p Profile, report jobqueue.Reporter) (contract.Completion, error) {
	completion := contract.Completion{Version: contract.Version, RequestID: req.RequestID, JobID: id, Media: req.Media}
	if err := report(jobqueue.Progress{Percent: 1, Stage: "source", Message: "准备字幕来源"}); err != nil {
		return completion, err
	}
	source, err := s.resolveSource(ctx, id, req, cfg, p, report)
	if err != nil {
		return completion, err
	}
	cues, language := source.Cues, source.Language
	completion.ResolvedSource = source.Kind
	completion.SourceLanguage = language
	if req.Translate {
		client := apiClient{http: s.client, cfg: cfg}
		cues, err = client.translate(ctx, p, cues, req.TargetLanguage, req.Bilingual, func(percent int) error {
			return report(jobqueue.Progress{Percent: 70 + percent*25/100, Stage: "translation", Message: "翻译字幕"})
		})
		if err != nil {
			return completion, err
		}
	}
	content, err := formatSRT(cues)
	if err != nil {
		return completion, err
	}
	if len(content) > maxSubtitleBytes {
		return completion, fmt.Errorf("字幕输出超过8MiB")
	}
	suffix := languageSuffix(language)
	outputLanguage := language
	if req.Translate {
		suffix = languageSuffix(req.TargetLanguage)
		outputLanguage = req.TargetLanguage
		original := languageSuffix(language)
		if req.Bilingual && suffix != original && (original == "eng" || original == "jp" || original == "kr") {
			suffix += "&" + languageSuffix(language)
		}
	}
	base := strings.TrimSuffix(filepath.Base(strings.ReplaceAll(req.Media.Path, "\\", "/")), filepath.Ext(req.Media.Path))
	completion.Subtitles = []contract.Subtitle{{Name: base + "." + suffix + ".ai.srt", Language: outputLanguage, Format: "srt", Content: content}}
	if err = report(jobqueue.Progress{Percent: 98, Stage: "result", Message: "字幕已生成，准备完成回调"}); err != nil {
		return completion, err
	}
	return completion, nil
}

func validRequestID(id string) bool {
	if len(id) < 1 || len(id) > 128 {
		return false
	}
	for _, r := range id {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return false
		}
	}
	return true
}
