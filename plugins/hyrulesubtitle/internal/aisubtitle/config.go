// Package aisubtitle implements the native asynchronous subtitle generation service.
package aisubtitle

import (
	"encoding/json"
	"fmt"
	"net/url"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// Endpoint describes a user-configured OpenAI-compatible endpoint.
type Endpoint struct {
	Engine           string `json:"engine,omitempty"`
	ModelPath        string `json:"model_path,omitempty"`
	Binary           string `json:"binary,omitempty"`
	Threads          int    `json:"threads,omitempty"`
	WordTimestamps   bool   `json:"word_timestamps"`
	BaseURL          string `json:"base_url"`
	APIKey           string `json:"api_key"`
	APIKeyConfigured bool   `json:"api_key_configured,omitempty"`
	Model            string `json:"model"`
}

func (e *Endpoint) UnmarshalJSON(data []byte) error {
	type endpoint Endpoint
	value := endpoint{WordTimestamps: true}
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	*e = Endpoint(value)
	return nil
}

// Profile binds transcription and translation without persisting credentials in jobs.
type Profile struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	Transcription Endpoint `json:"transcription"`
	Translation   Endpoint `json:"translation"`
}

// Config is the single source for runtime and UI configuration defaults.
type Config struct {
	AutoOnTransfer        bool      `json:"auto_on_transfer"`
	TargetLanguage        string    `json:"target_language"`
	SourcePolicy          string    `json:"source_policy"`
	LanguagePreference    string    `json:"language_preference"`
	MaxCPUThreads         int       `json:"max_cpu_threads"`
	ModelTimeoutSeconds   int       `json:"model_timeout_seconds"`
	ModelMaxBytes         int64     `json:"model_max_bytes"`
	Enabled               bool      `json:"enabled"`
	WritePolicy           string    `json:"write_policy"`
	Profiles              []Profile `json:"profiles"`
	DefaultProfile        string    `json:"default_profile"`
	SegmentSeconds        int       `json:"segment_seconds"`
	MaxRetries            int       `json:"max_retries"`
	RetryDelayMS          int       `json:"retry_delay_ms"`
	RequestTimeoutSeconds int       `json:"request_timeout_seconds"`
	CommandTimeoutSeconds int       `json:"command_timeout_seconds"`
	Workers               int       `json:"workers"`
	QueueCapacity         int       `json:"queue_capacity"`
	FFmpeg                string    `json:"ffmpeg"`
	FFprobe               string    `json:"ffprobe"`
	BatchSize             int       `json:"batch_size"`
	Bilingual             bool      `json:"bilingual"`
	Translate             bool      `json:"translate"`
}

// DefaultConfig returns conservative defaults for remote transcription.
func DefaultConfig() Config {
	return Config{TargetLanguage: "zh", SourcePolicy: "auto", LanguagePreference: "english_first", MaxCPUThreads: min(8, runtime.NumCPU()), ModelTimeoutSeconds: 3600, ModelMaxBytes: 8 << 30, WritePolicy: "skip", SegmentSeconds: 300, MaxRetries: 3, RetryDelayMS: 500, RequestTimeoutSeconds: 120,
		CommandTimeoutSeconds: 600, Workers: 1, QueueCapacity: 128, FFmpeg: "ffmpeg", FFprobe: "ffprobe", BatchSize: 20, Translate: true, Bilingual: true}
}

func parseConfig(raw map[string]any) (Config, error) {
	cfg := DefaultConfig()
	data, err := json.Marshal(raw)
	if err != nil {
		return cfg, fmt.Errorf("编码配置: %w", err)
	}
	if raw != nil {
		if err = json.Unmarshal(data, &cfg); err != nil {
			return cfg, fmt.Errorf("解析配置: %w", err)
		}
	}
	return NormalizeConfig(cfg)
}

// NormalizeConfig validates an AI partition without saving application configuration.
func NormalizeConfig(cfg Config) (Config, error) {
	cfg.Profiles = append([]Profile{}, cfg.Profiles...)
	if cfg.TargetLanguage == "" || len(cfg.TargetLanguage) > 40 {
		return cfg, fmt.Errorf("target_language不能为空或超过40字符")
	}
	if cfg.SegmentSeconds < 1 || cfg.SegmentSeconds > 600 {
		return cfg, fmt.Errorf("segment_seconds 必须在 1~600 之间")
	}
	if cfg.MaxRetries < 0 || cfg.MaxRetries > 8 || cfg.RetryDelayMS < 1 || cfg.RetryDelayMS > 30000 {
		return cfg, fmt.Errorf("重试次数应为 0~8，等待应为 1~30000 毫秒")
	}
	if cfg.RequestTimeoutSeconds < 1 || cfg.RequestTimeoutSeconds > 3600 || cfg.CommandTimeoutSeconds < 1 || cfg.CommandTimeoutSeconds > 7200 {
		return cfg, fmt.Errorf("请求或命令超时超出允许范围")
	}
	if cfg.Workers < 1 || cfg.Workers > 4 || cfg.QueueCapacity < 1 || cfg.QueueCapacity > 10000 || cfg.BatchSize < 1 || cfg.BatchSize > 100 {
		return cfg, fmt.Errorf("队列或翻译批大小超出允许范围")
	}
	if strings.TrimSpace(cfg.FFmpeg) == "" || strings.TrimSpace(cfg.FFprobe) == "" {
		return cfg, fmt.Errorf("ffmpeg/ffprobe 程序路径不能为空")
	}
	if cfg.WritePolicy != "skip" && cfg.WritePolicy != "backup_replace" && cfg.WritePolicy != "new_variant" {
		return cfg, fmt.Errorf("write_policy不受支持")
	}
	if !validSourcePolicy(cfg.SourcePolicy) || !validLanguagePreference(cfg.LanguagePreference) {
		return cfg, fmt.Errorf("来源策略或语言偏好无效")
	}
	if cfg.MaxCPUThreads < 1 || cfg.MaxCPUThreads > min(32, runtime.NumCPU()) {
		return cfg, fmt.Errorf("max_cpu_threads超出本机CPU上限")
	}
	if cfg.ModelTimeoutSeconds < 1 || cfg.ModelTimeoutSeconds > 86400 || cfg.ModelMaxBytes < 4 || cfg.ModelMaxBytes > 10<<30 {
		return cfg, fmt.Errorf("模型下载时限或大小上限无效")
	}
	ids := map[string]bool{}
	for i := range cfg.Profiles {
		p := &cfg.Profiles[i]
		p.ID = strings.TrimSpace(p.ID)
		if p.ID == "" || ids[p.ID] {
			return cfg, fmt.Errorf("profile ID 不能为空或重复")
		}
		ids[p.ID] = true
		if p.Transcription.Engine == "whisper-cli" {
			p.Transcription.Engine = "whisper_cpp"
		}
		if p.Transcription.Engine == "" {
			p.Transcription.Engine = "openai"
		}
		if p.Translation.Engine == "" {
			p.Translation.Engine = "openai"
		}
		if p.Transcription.Engine != "openai" && p.Transcription.Engine != "whisper_cpp" || p.Translation.Engine != "openai" {
			return cfg, fmt.Errorf("profile %s引擎类型无效", p.ID)
		}
		if p.Transcription.Engine == "whisper_cpp" {
			e := &p.Transcription
			if e.ModelPath != "" && !filepath.IsAbs(e.ModelPath) {
				return cfg, fmt.Errorf("model_path必须为绝对路径")
			}
			if e.ModelPath == "" && e.Model == "" {
				e.Model = "base"
			}
			if e.Binary == "" {
				e.Binary = "whisper-cli"
			}
			if e.Threads == 0 {
				e.Threads = min(4, cfg.MaxCPUThreads)
			}
			if e.Threads < 1 || e.Threads > cfg.MaxCPUThreads {
				return cfg, fmt.Errorf("whisper线程数超过max_cpu_threads")
			}
			if e.ModelPath == "" && !knownModel(e.Model) {
				return cfg, fmt.Errorf("未知模型应指定model_path")
			}
		}
		for _, e := range []*Endpoint{&p.Transcription, &p.Translation} {
			e.APIKeyConfigured = false
			e.BaseURL = strings.TrimRight(strings.TrimSpace(e.BaseURL), "/")
			e.Model = strings.TrimSpace(e.Model)
			if e.BaseURL != "" {
				u, err := url.Parse(e.BaseURL)
				if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
					return cfg, fmt.Errorf("profile %s 的 base_url 必须为无凭据及查询参数的 HTTP 地址", p.ID)
				}
			}
		}
	}
	if cfg.DefaultProfile == "" && len(cfg.Profiles) > 0 {
		cfg.DefaultProfile = cfg.Profiles[0].ID
	}
	if cfg.DefaultProfile != "" && !ids[cfg.DefaultProfile] {
		return cfg, fmt.Errorf("默认 profile 不存在")
	}
	return cfg, nil
}

func (c Config) profile(id string) (Profile, error) {
	if id == "" {
		id = c.DefaultProfile
	}
	for _, p := range c.Profiles {
		if p.ID == id {
			return p, nil
		}
	}
	return Profile{}, fmt.Errorf("未配置可用的 AI profile")
}

func (e Endpoint) validate() error {
	if e.Engine == "whisper_cpp" {
		if e.ModelPath == "" && !knownModel(e.Model) {
			return fmt.Errorf("请配置whisper.cpp模型")
		}
		return nil
	}
	if e.BaseURL == "" || e.Model == "" {
		return fmt.Errorf("请配置 API base_url 和 model")
	}
	return nil
}

func (c Config) requestTimeout() time.Duration {
	return time.Duration(c.RequestTimeoutSeconds) * time.Second
}
