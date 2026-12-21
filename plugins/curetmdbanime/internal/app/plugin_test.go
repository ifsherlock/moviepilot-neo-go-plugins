package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/4Nest/moviepilot-neo-go/pkg/pluginsdk"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/curetmdbanime/internal/curecore"
)

type testResolver struct {
	calls atomic.Int32
	wait  <-chan struct{}
}

func (r *testResolver) Resolve(ctx context.Context, _ int) (Mapping, error) {
	r.calls.Add(1)
	if r.wait != nil {
		select {
		case <-r.wait:
		case <-ctx.Done():
			return Mapping{}, ctx.Err()
		}
	}
	return fixtureMapping(), nil
}
func (r *testResolver) Close() error { return nil }

type testCodec struct{}

func (testCodec) Validate(b json.RawMessage) error {
	return curecore.ValidateRules(b)
}
func (testCodec) Merge(parts []json.RawMessage) (json.RawMessage, error) {
	return curecore.MergeRules(parts)
}
func (testCodec) Count(b json.RawMessage) int {
	return curecore.CountRules(b)
}

func newTestPlugin(t *testing.T, r *testResolver) *Plugin {
	t.Helper()
	p := New(pluginsdk.Manifest{ID: "CureTMDbAnime"}, func(Config, json.RawMessage) (Resolver, error) { return r, nil }, testCodec{})
	_, err := p.Init(context.Background(), nil, pluginsdk.InitRequest{DataDir: t.TempDir(), HostFeatures: []string{pluginsdk.HostFeatureEpisodeRemapHook}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Stop(context.Background()) })
	return p
}

func TestBatchUsesOneMappingAndSurvivesRestart(t *testing.T) {
	r := &testResolver{}
	p := newTestPlugin(t, r)
	p.mu.Lock()
	p.state.Config.Enabled = true
	p.mu.Unlock()
	req := pluginsdk.EpisodeRemapRequest{Scene: "search", Items: []pluginsdk.EpisodeRemapItem{{Index: 11, TMDBID: 123, BeginSeason: intp(1), BeginEpisode: intp(13)}, {Index: 88, TMDBID: 123, BeginSeason: intp(1), BeginEpisode: intp(15)}}}
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			out, err := p.OnEpisodeRemap(context.Background(), req)
			if err != nil || len(out.Results) != 2 {
				t.Errorf("%+v %v", out, err)
			}
		}()
	}
	wg.Wait()
	if r.calls.Load() != 1 {
		t.Fatalf("duplicate network resolution: %d", r.calls.Load())
	}
	_, code, err := p.action(context.Background(), http.MethodPut, "/config", []byte(`{"tmdb_api_key":"test-secret-value","sources":[]}`))
	if err != nil || code != 200 {
		t.Fatal(code, err)
	}
	encoded, _ := json.Marshal(p.configView())
	if strings.Contains(string(encoded), "test-secret-value") {
		t.Fatal("config leaked credential")
	}
	_, _, err = p.action(context.Background(), http.MethodPut, "/config", []byte(`{"tmdb_api_key":""}`))
	if err != nil {
		t.Fatal(err)
	}
	saved, err := loadState(p.path)
	if err != nil || saved.Config.TMDBAPIKey != "test-secret-value" {
		t.Fatal("blank secret must preserve", err)
	}
	_, _, err = p.action(context.Background(), http.MethodPut, "/config", []byte(`{"clear_tmdb_key":true}`))
	if err != nil {
		t.Fatal(err)
	}
	saved, err = loadState(p.path)
	if err != nil || saved.Config.TMDBAPIKey != "" {
		t.Fatal("explicit clear must persist", err)
	}
}

func TestStopCancelsColdMapping(t *testing.T) {
	block := make(chan struct{})
	r := &testResolver{wait: block}
	p := newTestPlugin(t, r)
	p.current.start(123)
	done := make(chan struct{})
	go func() { p.Stop(context.Background()); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("stop did not cancel worker")
	}
}

func TestProxyRequiresAdminAndCorrectMethods(t *testing.T) {
	p := newTestPlugin(t, &testResolver{})
	for _, tt := range []struct {
		method, path, role string
		code               int
	}{{"GET", "/config", "", 403}, {"DELETE", "/config", "admin", 405}, {"GET", "/missing", "admin", 404}, {"GET", "/ping", "", 200}} {
		req := httptest.NewRequest(tt.method, tt.path, nil)
		req.Header.Set(pluginsdk.HeaderRole, tt.role)
		w := httptest.NewRecorder()
		p.ServeProxyHTTP(w, req)
		if w.Code != tt.code {
			t.Fatalf("%s %s: %d %s", tt.method, tt.path, w.Code, w.Body.String())
		}
	}
}

func TestValidateSubscriptionTargets(t *testing.T) {
	for _, s := range []string{"http://127.0.0.1/a", "http://[::1]/a", "http://100.100.100.100/a", "http://10.0.0.1/a", "http://localhost/a", "file:///tmp/rules", "https://user:pass@example.org/a"} {
		if validateURL(s) == nil {
			t.Errorf("accepted %s", s)
		}
	}
	if err := validateURL("https://raw.githubusercontent.com/wikrin/CureTMDb/main/tv.json"); err != nil {
		t.Fatal(err)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestFailedSyncKeepsLastValidRulesAndShowsError(t *testing.T) {
	p := newTestPlugin(t, &testResolver{})
	p.mu.Lock()
	p.state.Sources["curetmdb"] = sourceState{ID: "curetmdb", Rules: json.RawMessage(`{"123":{"seasons":[{"season_number":1,"episode_count":1}]}}`), RuleCount: 1}
	p.mu.Unlock()
	p.client = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 502, Body: http.NoBody}, nil
	})}
	if err := p.syncSources(context.Background()); err == nil {
		t.Fatal("sync failure hidden")
	}
	p.mu.RLock()
	s := p.state.Sources["curetmdb"]
	p.mu.RUnlock()
	if s.RuleCount != 1 || s.LastError == "" || !strings.Contains(string(s.Rules), "123") {
		t.Fatalf("lost state %+v", s)
	}
}
