package hyrule

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"

	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/aisubtitle"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/httpapi"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/online"
)

type preparedConfig struct {
	config   Config
	online   *online.Client
	commitAI func()
}

func configDictionary(value any) (map[string]any, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	var raw map[string]any
	if err = json.Unmarshal(data, &raw); err != nil {
		return nil, err
	}
	return raw, nil
}

func effectiveAIConfig(cfg Config) aisubtitle.Config {
	ai := cfg.AI
	ai.Enabled = cfg.Enabled && ai.Enabled
	return ai
}

func (s *Service) prepareConfig(raw map[string]any) (preparedConfig, error) {
	cfg, err := decodeConfig(raw)
	if err != nil {
		return preparedConfig{}, err
	}
	client, err := newOnline(cfg, s.dir)
	if err != nil {
		return preparedConfig{}, err
	}
	commit, err := s.ai.PrepareConfig(effectiveAIConfig(cfg))
	if err != nil {
		return preparedConfig{}, err
	}
	return preparedConfig{config: cfg, online: client, commitAI: commit}, nil
}

// publish has no I/O or validation: persistence is the sole fallible commit point.
func (p preparedConfig) publish(s *Service) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !reflect.DeepEqual(s.cfg.Providers, p.config.Providers) {
		s.onlineStop()
		s.onlineCtx, s.onlineStop = context.WithCancel(context.Background())
		s.online = p.online
		s.candidates = make(map[string]online.Candidate)
	}
	p.commitAI()
	s.cfg = p.config
}

func (s *Service) Configure(ctx context.Context, raw map[string]any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.configMu.Lock()
	defer s.configMu.Unlock()
	prepared, err := s.prepareConfig(raw)
	if err != nil {
		return err
	}
	prepared.publish(s)
	return nil
}

func (s *Service) saveConfig(w http.ResponseWriter, r *http.Request) {
	var raw map[string]any
	if err := httpapi.Decode(w, r, &raw, 1<<20); err != nil {
		httpapi.Error(w, 400, err)
		return
	}
	s.configMu.Lock()
	defer s.configMu.Unlock()
	old := s.config()
	preserveProviderSecrets(raw, old)
	if ai, ok := raw["ai"].(map[string]any); ok {
		aisubtitle.PreserveSecrets(ai, old.AI)
	}
	prepared, err := s.prepareConfig(raw)
	if err != nil {
		httpapi.Error(w, 400, err)
		return
	}
	canonical, err := configDictionary(prepared.config)
	if err != nil {
		httpapi.Error(w, 500, err)
		return
	}
	if err = s.host.ConfigSave(r.Context(), canonical); err != nil {
		httpapi.Error(w, 502, fmt.Errorf("保存插件配置: %w", err))
		return
	}
	prepared.publish(s)
	httpapi.OK(w, s.configView())
}

func preserveProviderSecrets(raw map[string]any, old Config) {
	providers, ok := raw["providers"].(map[string]any)
	if !ok {
		return
	}
	for name, provider := range providers {
		fields, ok := provider.(map[string]any)
		if !ok {
			continue
		}
		for key, value := range old.Providers[name] {
			if secretKey(key) && fields[key] == "" {
				fields[key] = value
			}
		}
	}
}
