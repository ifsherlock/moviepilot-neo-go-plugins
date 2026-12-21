// Package pluginapp connects business services to the official Neo-Go SDK.
package pluginapp

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sync"

	"github.com/4Nest/moviepilot-neo-go/pkg/pluginsdk"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/httpapi"
)

// Service owns one plugin's business behavior and task lifecycle.
type Service interface {
	http.Handler
	Enabled() bool
	Configure(context.Context, map[string]any) error
	Action(context.Context, *pluginsdk.ActionRequest) *pluginsdk.ActionResponse
	Close(context.Context) error
}

// Factory constructs a service inside its assigned private directories.
type Factory func(context.Context, *pluginsdk.HostClient, pluginsdk.InitRequest) (Service, error)

// Plugin delegates process transport and authentication to pluginsdk.
type Plugin struct {
	mu       sync.RWMutex
	initMu   sync.Mutex
	manifest pluginsdk.Manifest
	factory  Factory
	service  Service
}

// New reads the installed manifest when running under the host.
func New(embedded []byte, factory Factory) (*Plugin, error) {
	manifest, err := pluginsdk.ParseManifest(embedded)
	if err != nil {
		return nil, err
	}
	if dir := os.Getenv(pluginsdk.EnvPluginDir); dir != "" {
		installed, err := pluginsdk.LoadManifestFile(filepath.Join(dir, "manifest.yaml"))
		if err != nil {
			return nil, err
		}
		if installed.ID != manifest.ID {
			return nil, fmt.Errorf("插件清单 ID 与程序不一致: %s", installed.ID)
		}
		manifest = installed
	}
	return &Plugin{manifest: *manifest, factory: factory}, nil
}

// Manifest returns the single manifest used for transport and navigation.
func (p *Plugin) Manifest() pluginsdk.Manifest { return p.manifest }

// Init initializes once; subsequent calls update live configuration.
func (p *Plugin) Init(ctx context.Context, host *pluginsdk.HostClient, req pluginsdk.InitRequest) (*pluginsdk.InitResponse, error) {
	p.initMu.Lock()
	defer p.initMu.Unlock()
	service := p.current()
	if service == nil {
		service, err := p.factory(ctx, host, req)
		if err != nil {
			return nil, err
		}
		p.mu.Lock()
		p.service = service
		p.mu.Unlock()
	} else if err := service.Configure(ctx, req.Config); err != nil {
		return nil, err
	}
	return &pluginsdk.InitResponse{OK: true, Enabled: p.service.Enabled(), SidebarNav: p.sidebarNav(p.current()), CronJobs: p.manifest.CronJobs}, nil
}

// RuntimeStatus keeps host navigation and event delivery aligned with live configuration.
func (p *Plugin) RuntimeStatus(context.Context) (bool, []pluginsdk.SidebarNavItem, []pluginsdk.CronJobSpec) {
	s := p.current()
	return s != nil && s.Enabled(), p.sidebarNav(s), p.manifest.CronJobs
}

// UISchema delegates configuration presentation to the service when supplied.
func (p *Plugin) UISchema(ctx context.Context) (*pluginsdk.UISchema, error) {
	if s, ok := p.current().(pluginsdk.UISchemaPlugin); ok {
		return s.UISchema(ctx)
	}
	return &pluginsdk.UISchema{SchemaVersion: pluginsdk.UISchemaVersion, PluginID: p.manifest.ID, Title: p.manifest.Name, RenderMode: p.manifest.UI.Mode}, nil
}

func (p *Plugin) current() Service { p.mu.RLock(); defer p.mu.RUnlock(); return p.service }

// ServeProxyHTTP receives already-authenticated requests from the SDK.
func (p *Plugin) ServeProxyHTTP(w http.ResponseWriter, r *http.Request) {
	service := p.current()
	if service == nil {
		httpapi.Error(w, http.StatusServiceUnavailable, fmt.Errorf("插件尚未初始化"))
		return
	}
	service.ServeHTTP(w, r)
}

// HandleAction forwards workflow, MCP and exported RPC actions.
func (p *Plugin) HandleAction(ctx context.Context, req *pluginsdk.ActionRequest) *pluginsdk.ActionResponse {
	service := p.current()
	if service == nil {
		return pluginsdk.JSON(http.StatusServiceUnavailable, httpapi.Response{Message: "插件尚未初始化"})
	}
	return service.Action(ctx, req)
}

// OnEvent forwards events; services enqueue slow work.
func (p *Plugin) OnEvent(ctx context.Context, event pluginsdk.PluginEvent) error {
	if h, ok := p.current().(interface {
		OnEvent(context.Context, pluginsdk.PluginEvent) error
	}); ok {
		return h.OnEvent(ctx, event)
	}
	return nil
}

// OnCron forwards host-scheduled maintenance.
func (p *Plugin) OnCron(ctx context.Context, id string) error {
	if h, ok := p.current().(interface {
		OnCron(context.Context, string) error
	}); ok {
		return h.OnCron(ctx, id)
	}
	return nil
}

// Stop waits for workers and external commands to terminate.
func (p *Plugin) Stop(ctx context.Context) error {
	service := p.current()
	if service == nil {
		return nil
	}
	return service.Close(ctx)
}
