package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"sync"
	"time"

	"github.com/4Nest/moviepilot-neo-go/pkg/pluginsdk"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/curetmdbanime/internal/tmdbproxy"
)

// Plugin owns the lifecycle of rules, the remap cache and the SDK adapter.
type Plugin struct {
	manifest      pluginsdk.Manifest
	factory       Factory
	codec         RuleCodec
	mu            sync.RWMutex
	mutation      sync.Mutex
	state         diskState
	path          string
	current       *runtime
	host          *pluginsdk.HostClient
	superuser     string
	hookAvailable bool
	lastError     string
	history       []historyEntry
	client        *http.Client
	ctx           context.Context
	cancel        context.CancelFunc
	background    sync.WaitGroup
	proxy         *loopbackServer
}

type runtime struct {
	ctx      context.Context
	cancel   context.CancelFunc
	resolver Resolver
	mu       sync.Mutex
	cache    map[int]*cacheEntry
	slots    chan struct{}
	jobs     sync.WaitGroup
	metadata http.Handler
	rules    map[int]seriesView
}

// New constructs the plugin without touching the host or making network calls.
func New(manifest pluginsdk.Manifest, factory Factory, codec RuleCodec) *Plugin {
	return &Plugin{manifest: manifest, factory: factory, codec: codec, client: newSubscriptionClient()}
}

// Manifest returns the single manifest embedded by the plugin executable.
func (p *Plugin) Manifest() pluginsdk.Manifest { return p.manifest }

// Init loads only the plugin private data directory and probes the official hook.
func (p *Plugin) Init(ctx context.Context, host *pluginsdk.HostClient, req pluginsdk.InitRequest) (*pluginsdk.InitResponse, error) {
	if req.DataDir == "" {
		return nil, fmt.Errorf("宿主未提供插件数据目录")
	}
	p.path = filepath.Join(req.DataDir, "state.json")
	p.host = host
	p.superuser = req.Superuser
	state, err := loadState(p.path)
	if err != nil {
		return nil, err
	}
	if err = validateConfig(state.Config); err != nil {
		return nil, err
	}
	if err = p.codec.Validate(state.Rules); err != nil {
		return nil, fmt.Errorf("本地规则: %w", err)
	}
	p.ctx, p.cancel = context.WithCancel(context.Background())
	rt, err := p.buildRuntime(state)
	if err != nil {
		p.cancel()
		return nil, err
	}
	var ln net.Listener
	if proxyWanted(state.Config) {
		ln, err = bindProxy(state.Config)
		if err != nil {
			rt.close()
			p.cancel()
			return nil, err
		}
	}
	p.mu.Lock()
	p.state = state
	p.current = rt
	p.hookAvailable = req.HasHostFeature(pluginsdk.HostFeatureEpisodeRemapHook)
	if ln != nil {
		p.proxy = p.startProxy(ln, state.Config.MetadataProxyPort)
	}
	p.mu.Unlock()
	msg := ""
	if !p.hookAvailable {
		msg = "当前宿主尚未提供季集修正接口；规则编辑和预览可用，请更新宿主后启用自动接入"
	}
	if state.Config.Enabled {
		p.startRefresh()
	}
	return &pluginsdk.InitResponse{OK: true, Enabled: true, Message: msg}, nil
}

func (p *Plugin) buildRuntime(s diskState) (*runtime, error) {
	parts := make([]json.RawMessage, 0, len(s.Config.Sources)+1)
	labels := []string{}
	for _, src := range s.Config.Sources {
		if src.Enabled {
			if data, ok := s.Sources[src.ID]; ok && len(data.Rules) > 0 {
				parts = append(parts, data.Rules)
				labels = append(labels, "subscription:"+src.ID)
			}
		}
	}
	parts = append(parts, s.Rules) // Later documents override entire works, so local rules win.
	labels = append(labels, "local")
	rules, err := p.codec.Merge(parts)
	if err != nil {
		return nil, err
	}
	resolver, err := p.factory(s.Config, rules)
	if err != nil {
		return nil, err
	}
	parent := p.ctx
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithCancel(parent)
	rt := &runtime{ctx: ctx, cancel: cancel, resolver: resolver, cache: map[int]*cacheEntry{}, slots: make(chan struct{}, 4)}
	rt.rules, err = ruleViews(rules, parts, labels)
	if err != nil {
		rt.close()
		return nil, err
	}
	rt.metadata = tmdbproxy.New(metadataProvider{rt})
	return rt, nil
}

func (p *Plugin) commit(s diskState) error {
	rt, err := p.buildRuntime(s)
	if err != nil {
		return err
	}
	p.mu.RLock()
	previous := p.proxy
	p.mu.RUnlock()
	var ln net.Listener
	if proxyWanted(s.Config) && (previous == nil || previous.port != s.Config.MetadataProxyPort) {
		ln, err = bindProxy(s.Config)
		if err != nil {
			rt.close()
			return err
		}
	}
	if err = saveState(p.path, s); err != nil {
		if ln != nil {
			_ = ln.Close()
		}
		rt.close()
		return err
	}
	p.mu.Lock()
	old := p.current
	p.state = s
	p.current = rt
	if ln != nil {
		p.proxy = p.startProxy(ln, s.Config.MetadataProxyPort)
	} else if !proxyWanted(s.Config) {
		p.proxy = nil
	}
	next := p.proxy
	p.lastError = ""
	p.mu.Unlock()
	if previous != next {
		previous.close()
	}
	if old != nil {
		old.close()
	}
	return nil
}

func (rt *runtime) close() {
	rt.mu.Lock()
	rt.cancel()
	rt.mu.Unlock()
	rt.jobs.Wait()
	if err := rt.resolver.Close(); err != nil {
		slog.Error("CTMDbA 停止算法引擎失败", "error", err)
	}
}

func (rt *runtime) start(id int) *cacheEntry {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if e := rt.cache[id]; e != nil && (e.expires.IsZero() || time.Now().Before(e.expires)) {
		return e
	}
	e := &cacheEntry{ready: make(chan struct{})}
	rt.cache[id] = e
	if rt.ctx.Err() != nil {
		e.err = rt.ctx.Err()
		close(e.ready)
		return e
	}
	// Bound memory while retaining all in-flight work.
	if len(rt.cache) > 256 {
		for key, old := range rt.cache {
			select {
			case <-old.ready:
				if key != id {
					delete(rt.cache, key)
				}
			default:
			}
			if len(rt.cache) <= 192 {
				break
			}
		}
	}
	rt.jobs.Add(1)
	slog.Info("CTMDbA 正在构建作品分季映射", "tmdb_id", id)
	go func() {
		defer rt.jobs.Done()
		ctx, cancel := context.WithTimeout(rt.ctx, 45*time.Second)
		defer cancel()
		select {
		case rt.slots <- struct{}{}:
			defer func() { <-rt.slots }()
		case <-ctx.Done():
			rt.mu.Lock()
			e.err = ctx.Err()
			e.expires = time.Now().Add(30 * time.Second)
			close(e.ready)
			rt.mu.Unlock()
			return
		}
		e.mapping, e.err = rt.resolver.Resolve(ctx, id)
		rt.mu.Lock()
		if e.err != nil {
			e.expires = time.Now().Add(30 * time.Second)
			if !errors.Is(e.err, context.Canceled) {
				slog.Warn("CTMDbA 映射构建失败", "tmdb_id", id, "error", e.err)
			}
		} else {
			e.expires = time.Now().Add(5 * time.Hour)
		}
		close(e.ready)
		rt.mu.Unlock()
	}()
	return e
}

// Stop cancels and joins all plugin-owned work before closing the resolver.
func (p *Plugin) Stop(context.Context) error {
	p.mu.Lock()
	if p.cancel != nil {
		p.cancel()
	}
	p.mu.Unlock()
	p.background.Wait()
	p.mutation.Lock()
	defer p.mutation.Unlock()
	p.mu.Lock()
	rt := p.current
	proxy := p.proxy
	p.current = nil
	p.proxy = nil
	p.mu.Unlock()
	proxy.close()
	if rt != nil {
		rt.close()
	}
	if t, ok := p.client.Transport.(*http.Transport); ok {
		t.CloseIdleConnections()
	}
	return nil
}

// OnEpisodeRemap batches series lookups and never performs sequential network
// work on the host hook deadline. Slow cold mappings continue in a bounded cache.
func (p *Plugin) OnEpisodeRemap(ctx context.Context, req pluginsdk.EpisodeRemapRequest) (pluginsdk.EpisodeRemapResponse, error) {
	p.mu.RLock()
	cfg := p.state.Config
	rt := p.current
	p.mu.RUnlock()
	out := pluginsdk.EpisodeRemapResponse{}
	if !cfg.Enabled || rt == nil {
		return out, nil
	}
	if len(req.Items) > 200 {
		return out, fmt.Errorf("单批资源超过 200 条")
	}
	entries := map[int]*cacheEntry{}
	for _, it := range req.Items {
		if it.TMDBID > 0 && isTV(it.MediaType) && (!cfg.RespectEpisodeGroup || it.EpisodeGroup == "") {
			entries[it.TMDBID] = rt.start(it.TMDBID)
		}
	}
	wait, cancel := context.WithTimeout(ctx, 1400*time.Millisecond)
	defer cancel()
	for _, e := range entries {
		select {
		case <-e.ready:
		case <-wait.Done():
		}
	}
	for _, it := range req.Items {
		e := entries[it.TMDBID]
		if e == nil {
			continue
		}
		select {
		case <-e.ready:
			if e.err != nil {
				p.recordError(fmt.Errorf("作品 %d: %w", it.TMDBID, e.err))
				continue
			}
			d := decide(it, e.mapping, cfg)
			p.recordDecision(req.Scene, it, d)
			if d.Updated {
				out.Results = append(out.Results, pluginsdk.EpisodeRemapResult{Index: it.Index, Updated: true, Source: "CureTMDbAnime: " + d.Source, Segments: d.Segments})
			}
		default:
			// The pending counter and construction log expose cold work without
			// turning a normal cache miss into a persistent configuration error.
		}
	}
	return out, nil
}

func (p *Plugin) recordError(err error) { p.mu.Lock(); p.lastError = err.Error(); p.mu.Unlock() }

// HandleAction exposes the same endpoints as the authenticated proxy.
func (p *Plugin) HandleAction(ctx context.Context, req *pluginsdk.ActionRequest) *pluginsdk.ActionResponse {
	if req == nil {
		return pluginsdk.JSON(400, map[string]any{"success": false, "message": "请求为空"})
	}
	if req.Role != "admin" && !req.IsSuperuser && req.Action != "/ping" {
		return pluginsdk.JSON(403, map[string]any{"success": false, "message": "需要管理员权限"})
	}
	target, err := url.ParseRequestURI(req.Action)
	if err != nil {
		return pluginsdk.JSON(400, map[string]any{"success": false, "message": "请求路径无效"})
	}
	query, err := url.ParseQuery(target.RawQuery)
	if err != nil {
		return pluginsdk.JSON(400, map[string]any{"success": false, "message": "查询参数无效"})
	}
	for key, value := range req.Query {
		if values, ok := query[key]; ok {
			if len(values) != 1 || values[0] != value {
				return pluginsdk.JSON(400, map[string]any{"success": false, "message": "查询参数冲突"})
			}
		} else {
			query.Set(key, value)
		}
	}
	target.RawQuery = query.Encode()
	data, code, err := p.action(ctx, req.Method, target.RequestURI(), req.Body)
	if err != nil {
		return pluginsdk.JSON(code, map[string]any{"success": false, "message": err.Error()})
	}
	return pluginsdk.OK(data)
}
