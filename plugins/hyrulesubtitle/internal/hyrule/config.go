package hyrule

import (
	"encoding/json"
	"fmt"

	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/aisubtitle"
)

type Config struct {
	ShowSidebar          bool                      `json:"show_sidebar"`
	AI                   aisubtitle.Config         `json:"ai"`
	Enabled              bool                      `json:"enabled"`
	AutoRefresh          bool                      `json:"auto_refresh"`
	AutoSearchOnTransfer bool                      `json:"auto_search_on_transfer"`
	AutoStrategy         string                    `json:"auto_strategy"`
	Language             string                    `json:"language"`
	Simplify             bool                      `json:"simplify"`
	OverwritePolicy      string                    `json:"overwrite_policy"`
	DefaultSubtitle      bool                      `json:"default_subtitle"`
	Providers            map[string]map[string]any `json:"providers"`
}

func decodeConfig(raw map[string]any) (Config, error) {
	c := Config{ShowSidebar: true, AI: aisubtitle.DefaultConfig(), Enabled: true, AutoRefresh: true, AutoStrategy: "online_then_ai_source", Language: "zh", OverwritePolicy: "skip", Providers: make(map[string]map[string]any)}
	b, err := json.Marshal(raw)
	if err != nil {
		return c, err
	}
	if err = json.Unmarshal(b, &c); err != nil {
		return c, err
	}
	if value, exists := raw["ai"]; exists && value == nil {
		return c, fmt.Errorf("ai配置必须是对象")
	}
	c.AI, err = aisubtitle.NormalizeConfig(c.AI)
	if err != nil {
		return c, fmt.Errorf("AI配置: %w", err)
	}
	switch c.AutoStrategy {
	case "online_then_ai_source", "online_source_only", "ai_source_only":
	default:
		return c, fmt.Errorf("自动字幕策略无效")
	}
	switch c.OverwritePolicy {
	case "skip", "backup_replace", "new_variant":
	default:
		return c, fmt.Errorf("字幕覆盖策略无效")
	}
	return c, nil
}

func (s *Service) config() Config    { s.mu.RLock(); defer s.mu.RUnlock(); return s.cfg }
func (s *Service) Enabled() bool     { return s.config().Enabled }
func (s *Service) ShowSidebar() bool { return s.config().ShowSidebar }

func (s *Service) configView() Config {
	c := s.config()
	providers := make(map[string]map[string]any, len(c.Providers))
	for name, provider := range c.Providers {
		fields := make(map[string]any, len(provider))
		for key, value := range provider {
			if secretKey(key) {
				fields[key] = ""
				fields[key+"_configured"] = value != nil && value != ""
			} else {
				fields[key] = value
			}
		}
		providers[name] = fields
	}
	c.Providers = providers
	c.AI = c.AI.Redacted()
	return c
}

func secretKey(key string) bool {
	return key == "api_key" || key == "token" || key == "password" || key == "cookie"
}
