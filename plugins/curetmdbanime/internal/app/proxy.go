package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"time"

	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/curetmdbanime/internal/tmdbproxy"
)

type metadataProvider struct{ rt *runtime }

func (m metadataProvider) Fetch(ctx context.Context, path string, params url.Values) (json.RawMessage, error) {
	fetcher, ok := m.rt.resolver.(MetadataFetcher)
	if !ok {
		return nil, fmt.Errorf("当前算法引擎不支持元数据读取")
	}
	return fetcher.FetchTMDB(ctx, path, params)
}

func (m metadataProvider) Mapping(ctx context.Context, id int) (tmdbproxy.Mapping, error) {
	e := m.rt.start(id)
	select {
	case <-e.ready:
	case <-ctx.Done():
		return tmdbproxy.Mapping{}, ctx.Err()
	}
	if e.err != nil {
		return tmdbproxy.Mapping{}, e.err
	}
	out := tmdbproxy.Mapping{Source: e.mapping.Source, SeasonCounts: e.mapping.SeasonCounts}
	for _, v := range e.mapping.Episodes {
		out.Episodes = append(out.Episodes, tmdbproxy.Episode{SourceSeason: v.SourceSeason, SourceEpisode: v.SourceEpisode, Season: v.Season, Episode: v.Episode})
	}
	return out, nil
}

type loopbackServer struct {
	port   int
	server *http.Server
	done   chan struct{}
}

func proxyWanted(c Config) bool { return c.Enabled && c.MetadataProxyEnabled }

func bindProxy(c Config) (net.Listener, error) {
	ln, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", c.MetadataProxyPort))
	if err != nil {
		return nil, fmt.Errorf("元数据代理端口 %d 无法监听: %w", c.MetadataProxyPort, err)
	}
	return ln, nil
}

// One request fixes its runtime snapshot; configuration changes never mix an
// old mapping with new credentials or reuse a previous response cache.
func (p *Plugin) serveMetadata(w http.ResponseWriter, r *http.Request) {
	p.mu.RLock()
	rt := p.current
	p.mu.RUnlock()
	if rt == nil {
		writeError(w, 503, "插件未初始化")
		return
	}
	rt.metadata.ServeHTTP(w, r)
}

func (p *Plugin) startProxy(ln net.Listener, port int) *loopbackServer {
	s := &loopbackServer{port: port, done: make(chan struct{})}
	s.server = &http.Server{Handler: http.HandlerFunc(p.serveMetadata), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 50 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16 << 10}
	go func() {
		defer close(s.done)
		if err := s.server.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			p.recordError(fmt.Errorf("元数据代理停止: %w", err))
		}
	}()
	return s
}

func (s *loopbackServer) close() {
	if s == nil {
		return
	}
	_ = s.server.Close()
	<-s.done
}

func (p *Plugin) proxyURLLocked() string {
	if p.proxy == nil {
		return ""
	}
	return fmt.Sprintf("http://127.0.0.1:%d", p.proxy.port)
}
