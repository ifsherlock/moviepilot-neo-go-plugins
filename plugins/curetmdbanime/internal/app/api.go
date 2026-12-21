package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/4Nest/moviepilot-neo-go/pkg/pluginsdk"
)

const maxJSONBytes = 8 << 20

var sourceID = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)

func validateConfig(c Config) error {
	if c.MetadataProxyPort < 1024 || c.MetadataProxyPort > 65535 {
		return fmt.Errorf("元数据代理端口必须在 1024–65535 之间")
	}
	if c.MetadataProxyEnabled && c.TMDBAPIKey == "" {
		return fmt.Errorf("启用元数据代理需要单独配置 TMDB v3 API Key")
	}
	switch c.NumberingMode {
	case "auto", "source", "logical":
	default:
		return fmt.Errorf("编号方式必须是 auto、source 或 logical")
	}
	seen := map[string]bool{}
	for _, v := range c.ReferencePriority {
		if v != "tvdb" && v != "bangumi" {
			return fmt.Errorf("未知参照源: %s", v)
		}
		if seen[v] {
			return fmt.Errorf("参照源重复")
		}
		seen[v] = true
	}
	if len(c.Sources) > 8 {
		return fmt.Errorf("最多添加 8 个规则订阅源")
	}
	seen = map[string]bool{}
	for _, s := range c.Sources {
		if !sourceID.MatchString(s.ID) || seen[s.ID] {
			return fmt.Errorf("订阅源 ID 无效或重复")
		}
		seen[s.ID] = true
		if len(s.Name) > 128 {
			return fmt.Errorf("订阅源名称过长")
		}
		if err := validateURL(s.URL); err != nil {
			return err
		}
	}
	return nil
}

func (p *Plugin) configView() map[string]any {
	p.mu.RLock()
	cfg := p.state.Config
	proxyURL := p.proxyURLLocked()
	p.mu.RUnlock()
	hasTMDB, hasTVDB := cfg.TMDBAPIKey != "", cfg.TVDBAPIKey != ""
	cfg.TMDBAPIKey = ""
	cfg.TVDBAPIKey = ""
	return map[string]any{"enabled": cfg.Enabled, "auto_enabled": cfg.AutoEnabled, "tmdb_api_key": "", "tvdb_api_key": "", "reference_priority": cfg.ReferencePriority, "respect_episode_group": cfg.RespectEpisodeGroup, "numbering_mode": cfg.NumberingMode, "sources": cfg.Sources, "has_tmdb_key": hasTMDB, "has_tvdb_key": hasTVDB, "metadata_proxy_enabled": cfg.MetadataProxyEnabled, "metadata_proxy_port": cfg.MetadataProxyPort, "metadata_proxy_url": proxyURL}
}

func (p *Plugin) status() map[string]any {
	p.mu.RLock()
	defer p.mu.RUnlock()
	sources := make([]sourceState, 0, len(p.state.Config.Sources))
	for _, src := range p.state.Config.Sources {
		s := p.state.Sources[src.ID]
		s.ID = src.ID
		s.Name = src.Name
		s.Rules = nil
		sources = append(sources, s)
	}
	cached, pending := 0, 0
	if p.current != nil {
		p.current.mu.Lock()
		for _, e := range p.current.cache {
			select {
			case <-e.ready:
				if e.err == nil {
					cached++
				}
			default:
				pending++
			}
		}
		p.current.mu.Unlock()
	}
	return map[string]any{"hook_available": p.hookAvailable, "enabled": p.state.Config.Enabled, "auto_enabled": p.state.Config.AutoEnabled, "last_error": p.lastError, "rule_count": p.codec.Count(p.state.Rules), "sources": sources, "cached_series": cached, "pending_series": pending, "metadata_proxy_url": p.proxyURLLocked()}
}

func (p *Plugin) action(ctx context.Context, method, path string, body []byte) (any, int, error) {
	u, err := url.ParseRequestURI(path)
	if err != nil {
		return nil, 400, fmt.Errorf("请求路径无效")
	}
	path = strings.TrimSuffix(u.Path, "/")
	switch {
	case path == "/catalog" && method == http.MethodGet:
		return p.catalog(), 200, nil
	case path == "/history" && method == http.MethodGet:
		return p.historyView(), 200, nil
	case path == "/mapping" && method == http.MethodGet:
		query, err := url.ParseQuery(u.RawQuery)
		if err != nil {
			return nil, 400, fmt.Errorf("查询参数无效")
		}
		values := query["tmdb_id"]
		if len(values) != 1 {
			return nil, 400, fmt.Errorf("请提供唯一的 TMDB ID")
		}
		id, err := strconv.Atoi(values[0])
		if err != nil || id <= 0 {
			return nil, 400, fmt.Errorf("TMDB ID 必须是正整数")
		}
		return p.mappingView(ctx, id)
	case path == "/ping" && method == http.MethodGet:
		return map[string]bool{"ok": true}, 200, nil
	case path == "/config" && method == http.MethodGet:
		return p.configView(), 200, nil
	case path == "/status" && method == http.MethodGet:
		return p.status(), 200, nil
	case path == "/rules" && method == http.MethodGet:
		p.mu.RLock()
		rules := append(json.RawMessage(nil), p.state.Rules...)
		p.mu.RUnlock()
		return map[string]any{"rules": rules}, 200, nil
	case path == "/config" && method == http.MethodPut:
		p.mutation.Lock()
		defer p.mutation.Unlock()
		p.mu.RLock()
		s := cloneState(p.state)
		p.mu.RUnlock()
		old := s.Config
		if err := json.Unmarshal(body, &s.Config); err != nil {
			return nil, 400, fmt.Errorf("配置 JSON 无效: %w", err)
		}
		var secrets struct {
			ClearTMDB bool `json:"clear_tmdb_key"`
			ClearTVDB bool `json:"clear_tvdb_key"`
		}
		if err := json.Unmarshal(body, &secrets); err != nil {
			return nil, 400, err
		}
		if s.Config.TMDBAPIKey == "" && !secrets.ClearTMDB {
			s.Config.TMDBAPIKey = old.TMDBAPIKey
		}
		if s.Config.TVDBAPIKey == "" && !secrets.ClearTVDB {
			s.Config.TVDBAPIKey = old.TVDBAPIKey
		}
		if secrets.ClearTMDB {
			s.Config.TMDBAPIKey = ""
		}
		if secrets.ClearTVDB {
			s.Config.TVDBAPIKey = ""
		}
		if err := validateConfig(s.Config); err != nil {
			return nil, 400, err
		}
		active := map[string]bool{}
		for _, src := range s.Config.Sources {
			active[src.ID] = true
			for _, prev := range old.Sources {
				if prev.ID == src.ID && prev.URL != src.URL {
					delete(s.Sources, src.ID)
				}
			}
		}
		for id := range s.Sources {
			if !active[id] {
				delete(s.Sources, id)
			}
		}
		if err := p.commit(s); err != nil {
			return nil, 500, err
		}
		if s.Config.Enabled {
			p.startRefresh()
		}
		return p.configView(), 200, nil
	case path == "/rules" && method == http.MethodPut:
		var req struct {
			Rules json.RawMessage `json:"rules"`
		}
		if err := json.Unmarshal(body, &req); err != nil {
			return nil, 400, err
		}
		if err := p.codec.Validate(req.Rules); err != nil {
			return nil, 400, err
		}
		p.mutation.Lock()
		defer p.mutation.Unlock()
		p.mu.RLock()
		s := cloneState(p.state)
		p.mu.RUnlock()
		s.Rules = req.Rules
		if err := p.commit(s); err != nil {
			return nil, 500, err
		}
		return map[string]any{"rules": req.Rules}, 200, nil
	case path == "/sync" && method == http.MethodPost:
		if err := p.syncSources(ctx); err != nil {
			return nil, 502, err
		}
		return p.status(), 200, nil
	case path == "/preview" && method == http.MethodPost:
		var req struct {
			TMDBID      int    `json:"tmdb_id"`
			Season      int    `json:"season"`
			Episodes    []int  `json:"episodes"`
			Title       string `json:"title"`
			PublishTime string `json:"publish_time"`
		}
		if err := json.Unmarshal(body, &req); err != nil {
			return nil, 400, err
		}
		if req.TMDBID <= 0 || req.Season < 0 || req.Season > 5000 || len(req.Episodes) == 0 || len(req.Episodes) > 5000 {
			return nil, 400, fmt.Errorf("请输入有效的 TMDB ID、季号和集号")
		}
		for _, e := range req.Episodes {
			if e < 0 || e > 5000 {
				return nil, 400, fmt.Errorf("集号必须在 0–5000 之间")
			}
		}
		p.mu.RLock()
		rt := p.current
		cfg := p.state.Config
		p.mu.RUnlock()
		if rt == nil {
			return nil, 503, fmt.Errorf("插件未初始化")
		}
		entry := rt.start(req.TMDBID)
		select {
		case <-entry.ready:
		case <-ctx.Done():
			return nil, 504, fmt.Errorf("映射仍在构建，请稍后重试预览")
		}
		if entry.err != nil {
			return nil, 502, entry.err
		}
		return decide(pluginsdk.EpisodeRemapItem{TMDBID: req.TMDBID, BeginSeason: &req.Season, EpisodeList: req.Episodes, Title: req.Title, PublishTime: req.PublishTime}, entry.mapping, cfg), 200, nil
	default:
		if path == "/catalog" || path == "/mapping" || path == "/history" || path == "/ping" || path == "/config" || path == "/rules" || path == "/status" || path == "/preview" || path == "/sync" {
			return nil, 405, fmt.Errorf("请求方法不支持")
		}
		return nil, 404, fmt.Errorf("接口不存在")
	}
}

// ServeProxyHTTP relies on the host route role checks and also rejects missing
// admin identity, so permissive or outdated proxy wiring cannot change rules.
func (p *Plugin) ServeProxyHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/ping" && r.Header.Get(pluginsdk.HeaderRole) != "admin" && r.Header.Get(pluginsdk.HeaderIsSuperuser) != "true" {
		writeError(w, 403, "需要管理员权限")
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxJSONBytes+1))
	if err != nil {
		writeError(w, 400, "读取请求失败")
		return
	}
	if len(body) > maxJSONBytes {
		writeError(w, 413, "规则文件超过 8 MiB")
		return
	}
	data, code, err := p.action(r.Context(), r.Method, r.URL.RequestURI(), body)
	if err != nil {
		writeError(w, code, err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if err = json.NewEncoder(w).Encode(map[string]any{"success": true, "data": data}); err != nil {
		p.recordError(fmt.Errorf("写入接口响应: %w", err))
	}
}

func writeError(w http.ResponseWriter, code int, message string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	if err := json.NewEncoder(w).Encode(map[string]any{"success": false, "message": message}); err != nil {
		return
	}
}
