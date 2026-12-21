// CureTMDbAnime Neo-Go adapter, distributed under AGPL-3.0-or-later.
package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"log"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/4Nest/moviepilot-neo-go/pkg/pluginsdk"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/curetmdbanime/internal/app"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/curetmdbanime/internal/curecore"
)

//go:embed manifest.yaml
var manifestYAML []byte

type ruleCodec struct{}

func (ruleCodec) Validate(b json.RawMessage) error { return curecore.ValidateRules(b) }
func (ruleCodec) Merge(parts []json.RawMessage) (json.RawMessage, error) {
	return curecore.MergeRules(parts)
}
func (ruleCodec) Count(b json.RawMessage) int { return curecore.CountRules(b) }

type resolver struct {
	engine    *curecore.Engine
	secrets   []string
	automatic bool
	manualIDs map[int]bool
}

func (r resolver) Resolve(ctx context.Context, id int) (app.Mapping, error) {
	if !r.automatic && !r.manualIDs[id] {
		return app.Mapping{Source: "tmdb", Reason: "自动生成分季映射已关闭"}, nil
	}
	m, err := r.engine.Resolve(ctx, id)
	if err != nil {
		message := err.Error()
		for _, secret := range r.secrets {
			if secret != "" {
				message = strings.ReplaceAll(message, secret, "[已隐藏]")
			}
		}
		return app.Mapping{}, fmt.Errorf("%s", message)
	}
	out := app.Mapping{Source: m.Source, Reason: m.Reason, SeasonCounts: m.SeasonCounts}
	for _, e := range m.Episodes {
		out.Episodes = append(out.Episodes, app.Episode{SourceSeason: e.SourceSeason, SourceEpisode: e.SourceEpisode, Season: e.Season, Episode: e.Episode, AirDate: e.AirDate})
	}
	return out, nil
}
func (r resolver) Close() error { return r.engine.Close() }

func (r resolver) FetchTMDB(ctx context.Context, path string, params url.Values) (json.RawMessage, error) {
	return r.engine.FetchTMDB(ctx, path, params)
}

func newPlugin() (*app.Plugin, error) {
	m, err := pluginsdk.ParseManifest(manifestYAML)
	if err != nil {
		return nil, err
	}
	factory := func(cfg app.Config, rules json.RawMessage) (app.Resolver, error) {
		priority := cfg.ReferencePriority
		if !cfg.AutoEnabled {
			priority = []string{}
		}
		var entries map[string]json.RawMessage
		if err := json.Unmarshal(rules, &entries); err != nil {
			return nil, err
		}
		manualIDs := make(map[int]bool, len(entries))
		for key := range entries {
			id, err := strconv.Atoi(key)
			if err != nil {
				return nil, err
			}
			manualIDs[id] = true
		}
		e, err := curecore.New(curecore.Options{TMDBAPIKey: cfg.TMDBAPIKey, TVDBAPIKey: cfg.TVDBAPIKey, ReferencePriority: priority, Rules: rules, DataDir: os.Getenv(pluginsdk.EnvPluginDataDir)})
		if err != nil {
			return nil, err
		}
		return resolver{engine: e, secrets: []string{cfg.TMDBAPIKey, cfg.TVDBAPIKey}, automatic: cfg.AutoEnabled, manualIDs: manualIDs}, nil
	}
	return app.New(*m, factory, ruleCodec{}), nil
}

func main() {
	p, err := newPlugin()
	if err != nil {
		log.Fatal(err)
	}
	if err = pluginsdk.Serve(p); err != nil {
		log.Fatal(err)
	}
}
