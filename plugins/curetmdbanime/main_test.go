package main

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/4Nest/moviepilot-neo-go/pkg/pluginsdk"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/curetmdbanime/internal/app"
)

func TestRealAdapterAppliesRulesAcrossScenesAndRestart(t *testing.T) {
	dir := t.TempDir()
	start := func() *app.Plugin {
		p, err := newPlugin()
		if err != nil {
			t.Fatal(err)
		}
		_, err = p.Init(t.Context(), nil, pluginsdk.InitRequest{DataDir: dir, HostFeatures: []string{pluginsdk.HostFeatureEpisodeRemapHook}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = p.Stop(context.Background()) })
		return p
	}
	p := start()
	action := func(path, body string) {
		r := p.HandleAction(t.Context(), &pluginsdk.ActionRequest{Role: "admin", Method: http.MethodPut, Action: path, Body: json.RawMessage(body)})
		if r.StatusCode != http.StatusOK {
			t.Fatalf("%s: %+v", path, r)
		}
	}
	action("/config", `{"enabled":true,"auto_enabled":false,"sources":[],"numbering_mode":"source"}`)
	action("/rules", `{"rules":{"42":{"seasons":[{"season_number":1,"episode_count":12,"include":[{"order":1,"season_number":1,"episode_number":1,"count":12}]},{"season_number":2,"episode_count":12,"include":[{"order":1,"season_number":1,"episode_number":13,"count":12}]}]}}}`)
	season, ep := 1, 13
	check := func(p *app.Plugin) {
		for _, scene := range []string{"search", "rss", "subscribe", "download", "transfer", "recognize"} {
			out, err := p.OnEpisodeRemap(t.Context(), pluginsdk.EpisodeRemapRequest{Scene: scene, Items: []pluginsdk.EpisodeRemapItem{{Index: 8, TMDBID: 42, Title: "Series S01E13", BeginSeason: &season, BeginEpisode: &ep}}})
			if err != nil || len(out.Results) != 1 || len(out.Results[0].Segments) != 1 {
				t.Fatalf("%s: %+v %v", scene, out, err)
			}
			seg := out.Results[0].Segments[0]
			if out.Results[0].Index != 8 || seg.Season != 2 || len(seg.Episodes) != 1 || seg.Episodes[0] != 1 {
				t.Fatal(scene, out)
			}
		}
	}
	check(p)
	if err := p.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	check(start())
}

func TestPanelManifestRequiresAdmin(t *testing.T) {
	p, err := newPlugin()
	if err != nil {
		t.Fatal(err)
	}
	// Inspect the embedded manifest, the actual host authorization boundary.
	encoded, err := json.Marshal(p.Manifest())
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &raw); err != nil {
		t.Fatal(err)
	}
	var proxy struct {
		Routes []struct {
			Prefix  string
			MinRole string `json:"min_role"`
		} `json:"routes"`
	}
	if err := json.Unmarshal(raw["http_proxy"], &proxy); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/catalog", "/mapping", "/history"} {
		found := false
		for _, route := range proxy.Routes {
			if route.Prefix == path {
				found = true
				if route.MinRole != "admin" {
					t.Fatalf("%s has role %q", path, route.MinRole)
				}
			}
		}
		if !found {
			t.Fatalf("missing route %s", path)
		}
	}
}
