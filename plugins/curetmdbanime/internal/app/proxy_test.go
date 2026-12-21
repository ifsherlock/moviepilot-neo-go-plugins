package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/4Nest/moviepilot-neo-go/pkg/pluginsdk"
)

type metadataFixture struct {
	calls  *atomic.Int32
	marker string
}

func (f metadataFixture) Resolve(context.Context, int) (Mapping, error) {
	f.calls.Add(1)
	return fixtureMapping(), nil
}
func (metadataFixture) Close() error { return nil }
func (f metadataFixture) FetchTMDB(_ context.Context, path string, q url.Values) (json.RawMessage, error) {
	if q.Get("api_key") != "" {
		return nil, fmt.Errorf("host credential reached provider")
	}
	if path != "tv/42/season/1/episode/13" {
		return nil, fmt.Errorf("unexpected path %s", path)
	}
	return json.Marshal(map[string]any{"season_number": 1, "episode_number": 13, "name": f.marker})
}

func TestLoopbackSharesHookMappingAndReplacesRuntime(t *testing.T) {
	var calls atomic.Int32
	p := New(pluginsdk.Manifest{ID: "CureTMDbAnime"}, func(c Config, _ json.RawMessage) (Resolver, error) { return metadataFixture{&calls, c.TMDBAPIKey}, nil }, testCodec{})
	_, err := p.Init(t.Context(), nil, pluginsdk.InitRequest{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Stop(context.Background()) })
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	configure := func(body string) error {
		_, _, e := p.action(t.Context(), http.MethodPut, "/config", []byte(body))
		return e
	}
	if err := configure(fmt.Sprintf(`{"enabled":true,"sources":[],"metadata_proxy_enabled":true,"metadata_proxy_port":%d,"tmdb_api_key":"first-fixture"}`, port)); err != nil {
		t.Fatal(err)
	}
	address := p.configView()["metadata_proxy_url"].(string)
	if address != fmt.Sprintf("http://127.0.0.1:%d", port) {
		t.Fatal(address)
	}
	client := &http.Client{Timeout: time.Second, Transport: &http.Transport{}}
	t.Cleanup(func() { client.CloseIdleConnections() })
	read := func(want string) {
		resp, err := client.Get(address + "/3/tv/42/season/2/episode/1?api_key=host-secret")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		var got struct {
			Season  int `json:"season_number"`
			Episode int `json:"episode_number"`
			Name    string
		}
		if json.Unmarshal(body, &got) != nil || resp.StatusCode != 200 || got.Season != 2 || got.Episode != 1 || got.Name != want {
			t.Fatalf("%d %s", resp.StatusCode, body)
		}
	}
	read("first-fixture")
	_, err = p.OnEpisodeRemap(t.Context(), pluginsdk.EpisodeRemapRequest{Items: []pluginsdk.EpisodeRemapItem{{TMDBID: 42, BeginSeason: intp(1), BeginEpisode: intp(13)}}})
	if err != nil || calls.Load() != 1 {
		t.Fatalf("hook and metadata did not share mapping: %d %v", calls.Load(), err)
	}
	if err := configure(`{"tmdb_api_key":"second-fixture"}`); err != nil {
		t.Fatal(err)
	}
	read("second-fixture")
	if calls.Load() != 2 {
		t.Fatal("new runtime retained old mapping")
	}
	occupied, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer occupied.Close()
	busyPort := occupied.Addr().(*net.TCPAddr).Port
	if err := configure(fmt.Sprintf(`{"metadata_proxy_port":%d}`, busyPort)); err == nil {
		t.Fatal("busy port accepted")
	}
	saved, err := loadState(p.path)
	if err != nil || saved.Config.MetadataProxyPort != port {
		t.Fatal("failed config persisted", err)
	}
	read("second-fixture")
	if err := configure(`{"metadata_proxy_enabled":false}`); err != nil {
		t.Fatal(err)
	}
	if p.configView()["metadata_proxy_url"] != "" {
		t.Fatal("proxy still marked running")
	}
	if _, err = client.Get(address + "/3/configuration"); err == nil {
		t.Fatal("disabled listener still reachable")
	}
	if err := configure(`{"metadata_proxy_enabled":true,"clear_tmdb_key":true}`); err == nil || !strings.Contains(err.Error(), "Key") {
		t.Fatal("missing key accepted", err)
	}
}
