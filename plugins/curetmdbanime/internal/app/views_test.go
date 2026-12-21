package app

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/4Nest/moviepilot-neo-go/pkg/pluginsdk"
)

func TestCatalogUsesMergedRulesAndCachedSeriesWithoutResolving(t *testing.T) {
	r := &testResolver{}
	p := newTestPlugin(t, r)
	p.mu.RLock()
	s := cloneState(p.state)
	p.mu.RUnlock()
	s.Config.Sources = []Source{
		{ID: "a", Enabled: true}, {ID: "b", Enabled: true}, {ID: "off", Enabled: false},
	}
	s.Sources = map[string]sourceState{
		"a":   {Rules: json.RawMessage(`{"10":{"name":"remote","seasons":[{"season_number":1,"episode_count":12}]},"20":{"seasons":[{"season_number":1,"episode_count":2}]}}`)},
		"b":   {Rules: json.RawMessage(`{"20":{"name":"later","seasons":[{"season_number":2,"episode_count":3}]}}`)},
		"off": {Rules: json.RawMessage(`{"30":{"seasons":[{"season_number":1,"episode_count":4}]}}`)},
	}
	s.Rules = json.RawMessage(`{"10":{"title":"local","seasons":[{"season_number":3,"episode_count":5}]}}`)
	if err := p.commit(s); err != nil {
		t.Fatal(err)
	}
	rows := p.catalog()["series"].([]seriesView)
	if len(rows) != 2 || rows[0].TMDBID != 10 || rows[0].Title != "local" || rows[0].RuleSource != "local" || rows[0].Seasons[0].SeasonNumber != 3 || rows[1].RuleSource != "subscription:b" || rows[1].Seasons[0].EpisodeCount != 3 {
		t.Fatalf("wrong merge/provenance: %+v", rows)
	}
	if r.calls.Load() != 0 {
		t.Fatal("catalog started network work")
	}
	_, code, err := p.mappingView(context.Background(), 99)
	if code != 200 || err != nil {
		t.Fatal(code, err)
	}
	rows = p.catalog()["series"].([]seriesView)
	if len(rows) != 3 || rows[2].TMDBID != 99 || !rows[2].Ready || len(rows[2].Mappings) == 0 {
		t.Fatalf("%+v", rows)
	}
	before := r.calls.Load()
	p.catalog()
	if r.calls.Load() != before {
		t.Fatal("catalog rebuilt cached series")
	}
}

func TestMappingValidationAndTransportQuery(t *testing.T) {
	p := newTestPlugin(t, &testResolver{})
	for _, path := range []string{"/mapping", "/mapping?tmdb_id=", "/mapping?tmdb_id=0", "/mapping?tmdb_id=-1", "/mapping?tmdb_id=abc", "/mapping?tmdb_id=1&tmdb_id=2", "/mapping?tmdb_id=999999999999999999999", "/mapping?tmdb_id=%zz", "/mapping?tmdb_id=1;bad"} {
		_, code, err := p.action(context.Background(), "GET", path, nil)
		if code != 400 || err == nil {
			t.Fatalf("%s: %d %v", path, code, err)
		}
	}
	req := httptest.NewRequest("GET", "/mapping?tmdb_id=123", nil)
	req.Header.Set(pluginsdk.HeaderRole, "admin")
	w := httptest.NewRecorder()
	p.ServeProxyHTTP(w, req)
	var response struct {
		Success bool       `json:"success"`
		Data    seriesView `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if w.Code != 200 || !response.Success || response.Data.TMDBID != 123 || !response.Data.Ready {
		t.Fatal(w.Code, w.Body.String())
	}
	for _, request := range []*pluginsdk.ActionRequest{
		{Method: "GET", Action: "/mapping", Query: map[string]string{"tmdb_id": "123"}, Role: "admin"},
		{Method: "GET", Action: "/mapping?tmdb_id=123", Role: "admin"},
		{Method: "GET", Action: "/mapping?tmdb_id=123", Query: map[string]string{"tmdb_id": "123"}, IsSuperuser: true},
	} {
		res := p.HandleAction(context.Background(), request)
		if res.StatusCode != 200 {
			t.Fatal(res.StatusCode, string(res.Body))
		}
		if err := json.Unmarshal(res.Body, &response); err != nil {
			t.Fatal(err)
		}
		if !response.Success || response.Data.TMDBID != 123 {
			t.Fatal(string(res.Body))
		}
	}
	conflict := p.HandleAction(context.Background(), &pluginsdk.ActionRequest{Method: "GET", Action: "/mapping?tmdb_id=123", Query: map[string]string{"tmdb_id": "456"}, Role: "admin"})
	if conflict.StatusCode != 400 {
		t.Fatal("conflicting queries accepted")
	}
}

func TestPanelEndpointsRequireAdmin(t *testing.T) {
	p := newTestPlugin(t, &testResolver{})
	for _, path := range []string{"/catalog", "/mapping?tmdb_id=123", "/history"} {
		for _, role := range []string{"", "user"} {
			req := httptest.NewRequest("GET", path, nil)
			req.Header.Set(pluginsdk.HeaderRole, role)
			w := httptest.NewRecorder()
			p.ServeProxyHTTP(w, req)
			if w.Code != 403 {
				t.Fatalf("%s: %d", path, w.Code)
			}
			res := p.HandleAction(context.Background(), &pluginsdk.ActionRequest{Method: "GET", Action: path, Role: role})
			if res.StatusCode != 403 {
				t.Fatal(path, res.StatusCode)
			}
		}
		for _, role := range []string{"admin", "superuser"} {
			req := httptest.NewRequest("GET", path, nil)
			if role == "admin" {
				req.Header.Set(pluginsdk.HeaderRole, role)
			} else {
				req.Header.Set(pluginsdk.HeaderIsSuperuser, "true")
			}
			w := httptest.NewRecorder()
			p.ServeProxyHTTP(w, req)
			if w.Code != 200 {
				t.Fatal(path, w.Code, w.Body.String())
			}
		}
		_, code, _ := p.action(context.Background(), "DELETE", path, nil)
		if code != 405 {
			t.Fatal(path, code)
		}
	}
}

func TestHistoryOnlyDecidedHooksAndKeepsOriginalCoordinates(t *testing.T) {
	p := newTestPlugin(t, &testResolver{})
	p.mu.Lock()
	p.state.Config.Enabled = true
	p.mu.Unlock()
	_, code, err := p.action(context.Background(), "POST", "/preview", []byte(`{"tmdb_id":123,"season":1,"episodes":[13]}`))
	if code != 200 || err != nil {
		t.Fatal(code, err)
	}
	p.catalog()
	if len(p.historyView()["entries"].([]historyEntry)) != 0 {
		t.Fatal("preview or catalog recorded as hook")
	}
	item := pluginsdk.EpisodeRemapItem{TMDBID: 123, BeginSeason: intp(1), EpisodeList: []int{13, 14}, Title: "fixture"}
	out, err := p.OnEpisodeRemap(context.Background(), pluginsdk.EpisodeRemapRequest{Scene: "organize", Items: []pluginsdk.EpisodeRemapItem{item}})
	if err != nil || len(out.Results) != 1 {
		t.Fatal(out, err)
	}
	item.EpisodeList[0] = 999
	entries := p.historyView()["entries"].([]historyEntry)
	if len(entries) != 1 || !entries[0].Updated || entries[0].Scene != "organize" || entries[0].Original.Season != 1 || !reflect.DeepEqual(entries[0].Original.Episodes, []int{13, 14}) || entries[0].Segments[0].Season != 2 {
		t.Fatalf("%+v", entries)
	}
	if _, err := time.Parse(time.RFC3339Nano, entries[0].Time); err != nil {
		t.Fatal(err)
	}
	entries[0].Original.Episodes[0] = 999
	entries[0].Segments[0].Episodes[0] = 999
	again := p.historyView()["entries"].([]historyEntry)[0]
	if again.Original.Episodes[0] != 13 || again.Segments[0].Episodes[0] != 1 {
		t.Fatal("history aliases caller slices")
	}
	// Unchanged decisions are real calls too, but must remain updated:false.
	_, err = p.OnEpisodeRemap(context.Background(), pluginsdk.EpisodeRemapRequest{Items: []pluginsdk.EpisodeRemapItem{{TMDBID: 123, BeginSeason: intp(1), BeginEpisode: intp(1)}}})
	if err != nil {
		t.Fatal(err)
	}
	if p.historyView()["entries"].([]historyEntry)[0].Updated {
		t.Fatal("unchanged call claimed a change")
	}
}

func TestHistoryBoundedConcurrentAndInputRecovery(t *testing.T) {
	p := newTestPlugin(t, &testResolver{})
	p.mu.Lock()
	p.state.Config.Enabled = true
	p.mu.Unlock()
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 30; j++ {
				_, err := p.OnEpisodeRemap(context.Background(), pluginsdk.EpisodeRemapRequest{Scene: "search", Items: []pluginsdk.EpisodeRemapItem{{TMDBID: 123, BeginSeason: intp(1), BeginEpisode: intp(13), EndEpisode: intp(14)}}})
				if err != nil {
					t.Error(err)
				}
				p.historyView()
				p.catalog()
			}
		}()
	}
	wg.Wait()
	if n := len(p.historyView()["entries"].([]historyEntry)); n != historyLimit {
		t.Fatal(n)
	}
	_, err := p.OnEpisodeRemap(context.Background(), pluginsdk.EpisodeRemapRequest{Scene: "organize", Items: []pluginsdk.EpisodeRemapItem{{TMDBID: 123, BeginSeason: intp(2), EpisodeList: []int{1}, Title: "Original.S01E13"}}})
	if err != nil {
		t.Fatal(err)
	}
	latest := p.historyView()["entries"].([]historyEntry)[0]
	if latest.Original.Season != 2 || !reflect.DeepEqual(latest.Original.Episodes, []int{1}) || latest.Scene != "organize" {
		t.Fatalf("%+v", latest)
	}
}

func TestPendingFailedMappingsAndEmptyJSON(t *testing.T) {
	block := make(chan struct{})
	p := newTestPlugin(t, &testResolver{wait: block})
	p.mu.Lock()
	p.state.Config.Enabled = true
	p.mu.Unlock()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, code, err := p.mappingView(ctx, 123)
	if code != 504 || err == nil {
		t.Fatal(code, err)
	}
	_, err = p.OnEpisodeRemap(ctx, pluginsdk.EpisodeRemapRequest{Items: []pluginsdk.EpisodeRemapItem{{TMDBID: 123}}})
	if err != nil {
		t.Fatal(err)
	}
	rows := p.catalog()["series"].([]seriesView)
	if len(rows) != 1 || rows[0].Ready || rows[0].Error != "" {
		t.Fatalf("%+v", rows)
	}
	if len(p.historyView()["entries"].([]historyEntry)) != 0 {
		t.Fatal("pending mapping recorded")
	}
	e := &cacheEntry{ready: make(chan struct{}), err: errors.New("fixture resolver failed"), expires: time.Now().Add(time.Hour)}
	close(e.ready)
	p.current.mu.Lock()
	p.current.cache[456] = e
	p.current.mu.Unlock()
	data, code, err := p.mappingView(context.Background(), 456)
	if code != 200 || err != nil || data.(seriesView).Ready || data.(seriesView).Error == "" {
		t.Fatal(data, code, err)
	}
	_, err = p.OnEpisodeRemap(context.Background(), pluginsdk.EpisodeRemapRequest{Items: []pluginsdk.EpisodeRemapItem{{TMDBID: 456}}})
	if err != nil || len(p.historyView()["entries"].([]historyEntry)) != 0 {
		t.Fatal("failed mapping recorded", err)
	}
	b, _ := json.Marshal(emptySeries(123))
	if strings.Contains(string(b), "null") {
		t.Fatal(string(b))
	}
	b, _ = json.Marshal(p.historyView())
	if strings.Contains(string(b), "null") {
		t.Fatal(string(b))
	}
	close(block)
}

func TestCatalogSupportsEmptyRuleDocuments(t *testing.T) {
	for _, local := range []json.RawMessage{nil, json.RawMessage("[]"), json.RawMessage("{}")} {
		p := newTestPlugin(t, &testResolver{})
		p.mu.RLock()
		s := cloneState(p.state)
		p.mu.RUnlock()
		s.Rules = local
		s.Config.Sources = []Source{{ID: "empty", Enabled: true}}
		s.Sources = map[string]sourceState{"empty": {Rules: json.RawMessage("[]")}}
		if err := p.commit(s); err != nil {
			t.Fatal(err)
		}
		encoded, err := json.Marshal(p.catalog())
		if err != nil || string(encoded) != "{\"series\":[]}" {
			t.Fatal(string(encoded), err)
		}
	}
}

func TestHistoryEvictsOldestDecisions(t *testing.T) {
	p := newTestPlugin(t, &testResolver{})
	p.mu.Lock()
	p.state.Config.Enabled = true
	p.mu.Unlock()
	for i := 0; i < historyLimit+3; i++ {
		_, err := p.OnEpisodeRemap(context.Background(), pluginsdk.EpisodeRemapRequest{
			Scene: "transfer", Items: []pluginsdk.EpisodeRemapItem{{
				TMDBID: 123, Title: strings.Repeat("x", i+1), BeginSeason: intp(1), BeginEpisode: intp(13),
			}},
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	rows := p.historyView()["entries"].([]historyEntry)
	if len(rows) != historyLimit || len(rows[0].Title) != historyLimit+3 || len(rows[historyLimit-1].Title) != 4 {
		t.Fatal("history did not retain the latest 200 decisions")
	}
}
