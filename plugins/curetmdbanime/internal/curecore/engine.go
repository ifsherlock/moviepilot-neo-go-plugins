package curecore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/curetmdbanime/internal/curecore/internal/model"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/curetmdbanime/internal/curecore/internal/processor"
)

// Options is copied at construction. Only a caller-supplied TMDB key enables
// automatic lookups. DataDir is optional and holds only season boundary history.
type Options struct {
	TMDBAPIKey, TVDBAPIKey string
	ReferencePriority      []string
	Rules                  json.RawMessage
	DataDir                string
}

// Mapping uses original TMDB coordinates as keys. References are kept separate
// because their source coordinates belong to other works and can collide.
type Mapping struct {
	TMDBID         int
	Episodes       []Episode
	Source, Reason string
	SeasonCounts   map[int]int
	References     []Episode
}

// Episode maps one source point to (Season, Episode). AirDate is YYYY-MM-DD
// when known. Movie references use (-1, movieID) as in upstream OrgMap.
type Episode struct {
	SourceSeason, SourceEpisode, Season, Episode int
	AirDate                                      string
	SourceTMDBID                                 int
	SourceType                                   string
}

var (
	ErrStopped         = errors.New("curecore: engine stopped")
	ErrTMDBKeyRequired = errors.New("需要单独配置 TMDB v3 API Key")
)

// Engine supports concurrent lookups. Replace it with New and stop the old
// instance when changing keys, storage or reference priority.
type Engine struct {
	mu        sync.Mutex
	active    sync.WaitGroup
	ctx       context.Context
	cancel    context.CancelFunc
	rules     map[int]*model.SeriesEntry
	splitter  *processor.SeasonSplitter
	transport http.RoundTripper
}

// New validates the entire snapshot without making any network requests.
func New(opts Options) (*Engine, error) {
	return newEngine(opts, &http.Transport{
		ForceAttemptHTTP2:     true,
		IdleConnTimeout:       30 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 20 * time.Second,
	})
}

func newEngine(opts Options, transport http.RoundTripper) (*Engine, error) {
	rules, err := parseRules(opts.Rules)
	if err != nil {
		return nil, err
	}
	priority := opts.ReferencePriority
	if priority == nil {
		priority = []string{"tvdb", "bangumi"}
	}
	seen := map[string]bool{}
	for _, p := range priority {
		if (p != "tvdb" && p != "bangumi") || seen[p] {
			return nil, fmt.Errorf("分季依据无效或重复: %q", p)
		}
		seen[p] = true
	}
	ctx, cancel := context.WithCancel(context.Background())
	e := &Engine{ctx: ctx, cancel: cancel, rules: rules, transport: transport}
	if key := strings.TrimSpace(opts.TMDBAPIKey); key != "" {
		e.splitter = processor.New(transport, key, strings.TrimSpace(opts.TVDBAPIKey), opts.DataDir, priority)
		e.splitter.PruneExpiredBoundaries()
	}
	return e, nil
}

// UpdateRules swaps a complete validated snapshot. Active requests finish
// against their original snapshot. Invalid updates leave the old rules intact.
func (e *Engine) UpdateRules(raw json.RawMessage) error {
	rules, err := parseRules(raw)
	if err != nil {
		return err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.ctx.Err() != nil {
		return ErrStopped
	}
	e.rules = rules
	return nil
}

// begin registers the operation before Stop can wait for it. Only the engine
// owns cancellation of the shared client; each caller gets a child deadline.
func (e *Engine) begin(ctx context.Context, id int) (context.Context, *model.SeriesEntry, func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, nil, err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.ctx.Err() != nil {
		return nil, nil, nil, ErrStopped
	}
	e.active.Add(1)
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	detach := context.AfterFunc(e.ctx, cancel)
	return ctx, e.rules[id], func() { detach(); cancel(); e.active.Done() }, nil
}

// FetchTMDB returns unchanged JSON from the fixed TMDB v3 endpoint. The path
// excludes the query string; only the plugin's own v3 API key is sent.
func (e *Engine) FetchTMDB(ctx context.Context, path string, params url.Values) (json.RawMessage, error) {
	ctx, _, done, err := e.begin(ctx, 0)
	if err != nil {
		return nil, err
	}
	defer done()
	if e.splitter == nil {
		return nil, ErrTMDBKeyRequired
	}
	data, err := e.splitter.FetchTMDB(ctx, path, params)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return data, err
}

// Resolve uses only explicit source coordinates offline. With a key it runs
// the complete upstream algorithm, including dates and unassigned episodes.
func (e *Engine) Resolve(ctx context.Context, id int) (Mapping, error) {
	if id <= 0 {
		return Mapping{}, fmt.Errorf("无效的 TMDB ID: %d", id)
	}
	ctx, rule, done, err := e.begin(ctx, id)
	if err != nil {
		return Mapping{}, err
	}
	defer done()
	if e.splitter == nil {
		return offlineMapping(ctx, id, rule)
	}
	logic, counts, err := e.splitter.Resolve(ctx, id, rule)
	if ctx.Err() != nil {
		return Mapping{}, ctx.Err()
	}
	if err != nil {
		return Mapping{}, err
	}
	if logic == nil {
		return Mapping{TMDBID: id, Source: "tmdb", Reason: "未命中分季修正，保留 TMDB 原始编号", SeasonCounts: counts}, nil
	}
	return logicalMapping(id, logic), nil
}

// Stop cancels network I/O, waits for in-flight work and releases connections.
func (e *Engine) Stop() {
	e.mu.Lock()
	e.cancel()
	e.mu.Unlock()
	e.active.Wait()
	if c, ok := e.transport.(interface{ CloseIdleConnections() }); ok {
		c.CloseIdleConnections()
	}
}

// Close implements io.Closer.
func (e *Engine) Close() error { e.Stop(); return nil }
