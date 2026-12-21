package aisubtitle

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/contract"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/jobqueue"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/subtitle"
)

// CommandRunner runs one tool invocation; implementations must honor cancellation.
type CommandRunner func(context.Context, string, ...string) ([]byte, error)

type cappedBuffer struct {
	overflow bool
	b        bytes.Buffer
	limit    int
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	n := len(p)
	if n > b.limit-b.b.Len() {
		b.overflow = true
	}
	if b.b.Len() < b.limit {
		remaining := b.limit - b.b.Len()
		b.b.Write(p[:min(n, remaining)])
	}
	return n, nil
}

var toolURLRE = regexp.MustCompile(`https?://[^\s\x00]+`)

func runCommand(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = 2 * time.Second
	stdout, stderr := &cappedBuffer{limit: maxAPIResponse}, &cappedBuffer{limit: 16 << 10}
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		// Retain the actual tool error while removing signed media URLs.
		detail := toolURLRE.ReplaceAllString(stderr.b.String(), "[media URL]")
		return nil, fmt.Errorf("媒体工具 %s 执行失败: %v; %s", filepath.Base(name), err, redact(detail))
	}
	if stdout.overflow {
		return nil, fmt.Errorf("媒体工具输出超过16MiB限制")
	}
	return stdout.b.Bytes(), nil
}

type subtitleTrack struct {
	index        int
	language     string
	defaultTrack bool
}
type probeResult struct {
	duration   float64
	audioIndex int
	language   string
	subtitles  []subtitleTrack
}

func probeMedia(ctx context.Context, cfg Config, run CommandRunner, mediaURL, preferredLanguage string) (probeResult, error) {
	commandCtx, cancel := context.WithTimeout(ctx, time.Duration(cfg.CommandTimeoutSeconds)*time.Second)
	defer cancel()
	data, err := run(commandCtx, cfg.FFprobe, "-v", "error", "-show_streams", "-show_format", "-of", "json", mediaURL)
	if err != nil {
		return probeResult{}, err
	}
	var info struct {
		Format struct {
			Duration string `json:"duration"`
		} `json:"format"`
		Streams []struct {
			Index     int    `json:"index"`
			CodecType string `json:"codec_type"`
			CodecName string `json:"codec_name"`
			Duration  string `json:"duration"`
			Tags      struct {
				Language string `json:"language"`
			} `json:"tags"`
			Disposition struct {
				Default int `json:"default"`
				Forced  int `json:"forced"`
			} `json:"disposition"`
		} `json:"streams"`
	}
	if err = json.Unmarshal(data, &info); err != nil {
		return probeResult{}, fmt.Errorf("ffprobe响应不是有效JSON")
	}
	duration, _ := strconv.ParseFloat(info.Format.Duration, 64)
	result := probeResult{audioIndex: -1}
	audioCount, bestScore := 0, -1
	preferred := languageSuffix(preferredLanguage)
	for _, stream := range info.Streams {
		if stream.Index < 0 {
			return result, fmt.Errorf("ffprobe返回无效流索引")
		}
		if stream.CodecType == "subtitle" && stream.Disposition.Forced == 0 && textSubtitleCodec(stream.CodecName) && len(result.subtitles) < 8 {
			result.subtitles = append(result.subtitles, subtitleTrack{index: stream.Index, language: stream.Tags.Language, defaultTrack: stream.Disposition.Default != 0})
		}
		if stream.CodecType != "audio" {
			continue
		}
		score := 0
		if audioCount == 0 {
			score++
		}
		if stream.Disposition.Default != 0 {
			score += 2
		}
		if preferred != "und" && preferred != "auto" && preferred == languageSuffix(stream.Tags.Language) {
			score += 4
		}
		if score > bestScore {
			bestScore = score
			result.audioIndex = audioCount
			result.language = stream.Tags.Language
		}
		if d, err := strconv.ParseFloat(stream.Duration, 64); err == nil && d > duration {
			duration = d
		}
		audioCount++
	}
	if duration <= 0 || math.IsNaN(duration) || math.IsInf(duration, 0) || duration > 7*24*3600 {
		return result, fmt.Errorf("媒体时长无效或超过7天")
	}
	result.duration = duration
	return result, nil
}
func textSubtitleCodec(codec string) bool {
	switch codec {
	case "ass", "ssa", "subrip", "mov_text", "text", "webvtt":
		return true
	}
	return false
}

func extractAudio(ctx context.Context, cfg Config, run CommandRunner, mediaURL, path string, index int, start, duration float64) error {
	commandCtx, cancel := context.WithTimeout(ctx, time.Duration(cfg.CommandTimeoutSeconds)*time.Second)
	defer cancel()
	_, err := run(commandCtx, cfg.FFmpeg, "-nostdin", "-hide_banner", "-loglevel", "error", "-y", "-ss", strconv.FormatFloat(start, 'f', 3, 64), "-i", mediaURL, "-t", strconv.FormatFloat(duration, 'f', 3, 64), "-map", fmt.Sprintf("0:a:%d", index), "-vn", "-acodec", "pcm_s16le", "-ac", "1", "-ar", "16000", path)
	if err != nil {
		return err
	}
	stat, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("分段音频未生成: %w", err)
	}
	if stat.Size() <= 44 {
		return fmt.Errorf("分段音频为空")
	}
	if stat.Size() > 25<<20 {
		return fmt.Errorf("分段音频超过25MiB")
	}
	return nil
}

func languageSuffix(language string) string {
	if normalized, err := subtitle.NormalizeLanguage(language); err == nil {
		switch normalized {
		case "chs", "cht", "chi":
			return "chi"
		case "jpn":
			return "jp"
		case "kor":
			return "kr"
		default:
			return normalized
		}
	}
	switch strings.ToLower(strings.Split(language, "-")[0]) {
	case "en", "eng", "english":
		return "eng"
	case "ja", "jpn", "japanese":
		return "jp"
	case "ko", "kor", "korean":
		return "kr"
	case "zh", "chi", "zho", "chinese":
		return "chi"
	case "":
		return "und"
	default:
		suffix := strings.ToLower(language)
		if len(suffix) > 12 {
			return "und"
		}
		for _, r := range suffix {
			if r < 'a' || r > 'z' {
				return "und"
			}
		}
		return suffix
	}
}

func (s *Service) transcribeMedia(ctx context.Context, req contract.GenerateRequest, cfg Config, p Profile, info probeResult, mediaURL string, report jobqueue.Reporter) (cues []Segment, language string, err error) {
	dir, err := os.MkdirTemp(s.tempDir, "ai-audio-")
	if err != nil {
		return nil, "", err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(dir)) }()
	language = req.SourceLanguage
	client := apiClient{http: s.client, cfg: cfg}
	for start := 0.0; start < info.duration; start += float64(cfg.SegmentSeconds) {
		if err = ctx.Err(); err != nil {
			return nil, "", err
		}
		length := min(float64(cfg.SegmentSeconds), info.duration-start)
		audio := filepath.Join(dir, "segment.wav")
		if err = report(jobqueue.Progress{Percent: 5 + int(start/info.duration*60), Stage: "transcription", Message: fmt.Sprintf("识别音频 %.0f/%.0f 秒", start, info.duration)}); err != nil {
			return nil, "", err
		}
		if err = extractAudio(ctx, cfg, s.run, mediaURL, audio, info.audioIndex, start, length); err != nil {
			return nil, "", err
		}
		var part []Segment
		var detected string
		if p.Transcription.Engine == "whisper_cpp" {
			part, detected, err = s.transcribeCLI(ctx, cfg, p.Transcription, audio, req.SourceLanguage, length)
		} else {
			part, detected, err = client.transcribe(ctx, p, audio, req.SourceLanguage, length)
		}
		if err != nil {
			return nil, "", err
		}
		if language == "" || language == "auto" {
			if detected != "" {
				language = detected
			}
		}
		for _, cue := range part {
			cue.Start += start
			cue.End += start
			cues = append(cues, cue)
		}
	}
	if language == "" || language == "auto" {
		language = info.language
	}
	return cues, language, nil
}
