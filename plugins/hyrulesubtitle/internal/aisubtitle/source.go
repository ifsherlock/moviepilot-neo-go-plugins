package aisubtitle

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/contract"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/jobqueue"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/mediaio"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/state"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/subtitle"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/timeline"
)

func validSourcePolicy(policy string) bool {
	switch policy {
	case "auto", "matched_external", "local_external", "embedded", "asr", "reuse":
		return true
	}
	return false
}
func validLanguagePreference(preference string) bool {
	switch preference {
	case "english_only", "english_first", "origin_first":
		return true
	}
	return false
}

type sourceAsset struct {
	Media     contract.Media   `json:"media"`
	Kind      string           `json:"kind"`
	Language  string           `json:"language"`
	Name      string           `json:"name,omitempty"`
	Cues      []Segment        `json:"cues"`
	Alignment *timeline.Result `json:"alignment,omitempty"`
}

func (s *Service) sourcePath(id string) string {
	return filepath.Join(s.sourceDir, filepath.Base(s.resultPath(id)))
}
func (s *Service) loadSource(id string, media contract.Media) (sourceAsset, bool, error) {
	var source sourceAsset
	found, err := state.Read(s.sourcePath(id), &source)
	if err != nil || !found {
		return source, found, err
	}
	if source.Media.Path != media.Path || source.Media.Storage != media.Storage {
		return source, false, fmt.Errorf("重用来源与当前媒体不一致")
	}
	if !validSourcePolicy(source.Kind) || source.Kind == "auto" || source.Kind == "reuse" {
		return source, false, fmt.Errorf("缓存来源类型无效")
	}
	if _, err := segmentsDocument(source.Cues); err != nil {
		return source, false, err
	}
	return source, true, nil
}
func (s *Service) resolveSource(ctx context.Context, id string, req contract.GenerateRequest, cfg Config, p Profile, report jobqueue.Reporter) (source sourceAsset, err error) {
	// A completed source snapshot survives cancellation and translation failures.
	if existing, found, err := s.loadSource(id, req.Media); err != nil {
		return source, err
	} else if found {
		return existing, nil
	}
	policy := req.SourcePolicy
	if policy == "" {
		policy = cfg.SourcePolicy
	}
	if policy == "reuse" {
		if req.ReuseJobID != "" {
			existing, found, err := s.loadSource(req.ReuseJobID, req.Media)
			if err != nil {
				return source, err
			}
			if !found {
				return source, fmt.Errorf("重用任务没有已保存的原文来源")
			}
			if err = state.Write(s.sourcePath(id), existing); err != nil {
				return source, err
			}
			return existing, nil
		}
		policy = "auto"
	}
	if (policy == "auto" || policy == "matched_external") && req.SourceSubtitle != nil {
		data, err := s.sourceSubtitle(ctx, req)
		if err != nil {
			return source, err
		}
		source.Cues, err = parseSource(*req.SourceSubtitle, data)
		if err != nil {
			return source, err
		}
		source.Kind = "matched_external"
		source.Name = req.SourceSubtitle.Name
		source.Language = req.SourceLanguage
		if source.Language == "" || source.Language == "auto" {
			source.Language = req.SourceSubtitle.Language
		}
		if source.Language == "" {
			source.Language = subtitle.DetectLanguage(sourceName(*req.SourceSubtitle), data).Suffix
		}
	} else {
		if policy == "matched_external" {
			return source, fmt.Errorf("matched_external缺少指定字幕")
		}
		source, err = s.resolveMediaSource(ctx, req, cfg, p, policy, report)
		if err != nil {
			return source, err
		}
	}
	source.Media = req.Media
	if len(source.Cues) == 0 {
		return source, fmt.Errorf("未检测到有效语音或字幕")
	}
	if req.AlignTimeline && (source.Kind == "matched_external" || source.Kind == "local_external") {
		var mediaURL *mediaio.Source
		mediaURL, err = mediaio.OpenURL(ctx, s.host, req.Media)
		if err != nil {
			return source, err
		}
		defer func() { err = errors.Join(err, mediaURL.Close()) }()
		doc, err := segmentsDocument(source.Cues)
		if err != nil {
			return source, err
		}
		aligned, err := timeline.AlignMedia(ctx, mediaURL.URL, doc, timeline.MediaOptions{FFmpegPath: cfg.FFmpeg, FFprobePath: cfg.FFprobe, Timeout: time.Duration(cfg.CommandTimeoutSeconds) * time.Second})
		if err != nil {
			return source, fmt.Errorf("来源字幕调轴失败: %w", err)
		}
		if !aligned.Applied && aligned.Reason != "offset below threshold" {
			return source, fmt.Errorf("来源字幕调轴未通过: %s", aligned.Reason)
		}
		source.Cues, err = documentSegments(aligned.Document)
		if err != nil {
			return source, err
		}
		source.Alignment = &aligned
	}
	if err = ctx.Err(); err != nil {
		return source, err
	}
	if err = state.Write(s.sourcePath(id), source); err != nil {
		return source, err
	}
	return source, nil
}
func sourceName(sub contract.Subtitle) string {
	if sub.Name != "" {
		return sub.Name
	}
	if sub.Path != "" {
		return path.Base(sub.Path)
	}
	return "source." + sub.Format
}

type sourceCandidate struct {
	asset     sourceAsset
	track     *subtitleTrack
	preferred bool
	score     int
}

func (s *Service) resolveMediaSource(ctx context.Context, req contract.GenerateRequest, cfg Config, p Profile, policy string, report jobqueue.Reporter) (source sourceAsset, err error) {
	mediaURL, err := mediaio.OpenURL(ctx, s.host, req.Media)
	if err != nil {
		return source, err
	}
	defer func() { err = errors.Join(err, mediaURL.Close()) }()
	info, err := probeMedia(ctx, cfg, s.run, mediaURL.URL, req.SourceLanguage)
	if err != nil {
		return source, err
	}
	if policy == "asr" {
		return s.asrSource(ctx, req, cfg, p, info, mediaURL.URL, report)
	}
	preference := req.LanguagePreference
	if preference == "" {
		preference = cfg.LanguagePreference
	}
	preferred := "eng"
	if preference == "origin_first" {
		if normalized, err := subtitle.NormalizeLanguage(info.language); err == nil && normalized != "und" {
			preferred = languageSuffix(normalized)
		}
	}
	var candidates []sourceCandidate
	if policy == "auto" || policy == "local_external" {
		local, err := s.localSources(ctx, req, preferred, preference == "english_only")
		if err != nil {
			return source, err
		}
		candidates = append(candidates, local...)
	}
	if policy == "auto" || policy == "embedded" {
		for i := range info.subtitles {
			track := &info.subtitles[i]
			isPreferred := languageSuffix(track.language) == preferred
			if preference == "english_only" && !isPreferred {
				continue
			}
			score := 0
			if isPreferred {
				score += 4
			}
			if track.defaultTrack {
				score += 2
			}
			if i == 0 {
				score++
			}
			candidates = append(candidates, sourceCandidate{asset: sourceAsset{Kind: "embedded", Language: track.language, Name: fmt.Sprintf("stream:%d", track.index)}, track: track, preferred: isPreferred, score: score})
		}
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		a, b := candidates[i], candidates[j]
		if a.preferred != b.preferred {
			return a.preferred
		}
		if (a.track == nil) != (b.track == nil) {
			return a.track == nil
		}
		return a.score > b.score
	})
	if len(candidates) == 0 {
		if policy != "auto" {
			return source, fmt.Errorf("%s未找到符合语言偏好的文字字幕", policy)
		}
		return s.asrSource(ctx, req, cfg, p, info, mediaURL.URL, report)
	}
	selected := candidates[0]
	source = selected.asset
	if selected.track != nil {
		commandCtx, cancel := context.WithTimeout(ctx, time.Duration(cfg.CommandTimeoutSeconds)*time.Second)
		defer cancel()
		data, err := s.run(commandCtx, cfg.FFmpeg, "-nostdin", "-hide_banner", "-loglevel", "error", "-i", mediaURL.URL, "-map", fmt.Sprintf("0:%d", selected.track.index), "-c:s", "srt", "-f", "srt", "pipe:1")
		if err != nil {
			return source, fmt.Errorf("内嵌字幕提取失败: %w", err)
		}
		if len(data) > maxSubtitleBytes {
			return source, fmt.Errorf("内嵌字幕超过8MiB")
		}
		source.Cues, err = parseSRT(data)
		if err != nil {
			return source, fmt.Errorf("内嵌字幕无效: %w", err)
		}
	}
	return source, nil
}
func (s *Service) localSources(ctx context.Context, req contract.GenerateRequest, preferred string, strict bool) ([]sourceCandidate, error) {
	entries, err := s.host.ListStorageFiles(ctx, req.Media.Storage, path.Dir(req.Media.Path))
	if err != nil {
		return nil, fmt.Errorf("枚举同视频字幕: %w", err)
	}
	stem := strings.TrimSuffix(path.Base(req.Media.Path), path.Ext(req.Media.Path))
	var names []string
	for _, entry := range entries {
		if entry.IsDir || path.Dir(entry.Path) != path.Dir(req.Media.Path) {
			continue
		}
		name := path.Base(entry.Path)
		lower := strings.ToLower(name)
		base := strings.TrimSuffix(name, path.Ext(name))
		if base != stem && !strings.HasPrefix(base, stem+".") {
			continue
		}
		if !subtitle.SupportedExtension(name) || strings.HasSuffix(lower, ".txt") || strings.HasSuffix(lower, ".sup") || strings.HasSuffix(lower, ".idx") {
			continue
		}
		if strings.Contains(lower, ".ai.") || strings.Contains(lower, ".aiasr.") || strings.Contains(lower, ".aiembedded.") || strings.Contains(lower, ".aimatch.") || strings.Contains(lower, ".ailocal.") {
			continue
		}
		names = append(names, entry.Path)
	}
	sort.Strings(names)
	if len(names) > 32 {
		return nil, fmt.Errorf("同视频外挂字幕超过32份，请显式指定来源")
	}
	var candidates []sourceCandidate
	for _, name := range names {
		sub := contract.Subtitle{Name: path.Base(name), Path: name}
		sourceReq := req
		sourceReq.SourceSubtitle = &sub
		data, err := s.sourceSubtitle(ctx, sourceReq)
		if err != nil {
			return nil, err
		}
		info, err := subtitle.Classify(sub.Name, data)
		if err != nil {
			return nil, err
		}
		if info.Bitmap {
			continue
		}
		cues, err := parseSource(sub, data)
		if err != nil {
			return nil, fmt.Errorf("外挂字幕 %s 无效: %w", sub.Name, err)
		}
		language := subtitle.DetectLanguage(sub.Name, data).Suffix
		isPreferred := languageSuffix(language) == preferred
		if strict && !isPreferred {
			continue
		}
		candidates = append(candidates, sourceCandidate{asset: sourceAsset{Kind: "local_external", Language: language, Name: sub.Name, Cues: cues}, preferred: isPreferred})
	}
	return candidates, nil
}
func (s *Service) asrSource(ctx context.Context, req contract.GenerateRequest, cfg Config, p Profile, info probeResult, mediaURL string, report jobqueue.Reporter) (sourceAsset, error) {
	if info.audioIndex < 0 {
		return sourceAsset{}, fmt.Errorf("媒体没有可识别的音轨")
	}
	if err := p.Transcription.validate(); err != nil {
		return sourceAsset{}, err
	}
	cues, language, err := s.transcribeMedia(ctx, req, cfg, p, info, mediaURL, report)
	if err != nil {
		return sourceAsset{}, err
	}
	return sourceAsset{Kind: "asr", Language: language, Cues: cues}, nil
}

func (s *Service) sourceSubtitle(ctx context.Context, req contract.GenerateRequest) ([]byte, error) {
	sub := req.SourceSubtitle
	if len(sub.Content) > 0 {
		return sub.Content, nil
	}
	response, err := s.host.ReadStorageStream(ctx, req.Media.Storage, sub.Path, "", "")
	if err != nil {
		return nil, fmt.Errorf("读取宿主字幕源: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("读取字幕源HTTP %d", response.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, maxSubtitleBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxSubtitleBytes {
		return nil, fmt.Errorf("字幕源超过8MiB")
	}
	return data, nil
}
