// Package app adapts CTMDbA mappings to the public Neo-Go plugin protocol.
package app

import (
	"context"
	"encoding/json"
	"net/url"
	"time"
)

// Config contains only settings owned by this plugin.
type Config struct {
	Enabled              bool     `json:"enabled"`
	AutoEnabled          bool     `json:"auto_enabled"`
	TMDBAPIKey           string   `json:"tmdb_api_key,omitempty"`
	TVDBAPIKey           string   `json:"tvdb_api_key,omitempty"`
	ReferencePriority    []string `json:"reference_priority"`
	RespectEpisodeGroup  bool     `json:"respect_episode_group"`
	NumberingMode        string   `json:"numbering_mode"`
	Sources              []Source `json:"sources"`
	MetadataProxyEnabled bool     `json:"metadata_proxy_enabled"`
	MetadataProxyPort    int      `json:"metadata_proxy_port"`
}

// Source is an explicitly configured remote CureTMDb JSON subscription.
type Source struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	URL     string `json:"url"`
	Enabled bool   `json:"enabled"`
}

type sourceState struct {
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	LastSync  string          `json:"last_sync,omitempty"`
	LastError string          `json:"last_error,omitempty"`
	RuleCount int             `json:"rule_count"`
	Rules     json.RawMessage `json:"rules,omitempty"`
}

type diskState struct {
	Config  Config                 `json:"config"`
	Rules   json.RawMessage        `json:"rules"`
	Sources map[string]sourceState `json:"source_state"`
}

// Episode records the direction of an upstream-to-logical episode mapping.
type Episode struct {
	SourceSeason  int    `json:"source_season"`
	SourceEpisode int    `json:"source_episode"`
	Season        int    `json:"season"`
	Episode       int    `json:"episode"`
	AirDate       string `json:"air_date,omitempty"`
}

// Mapping is an immutable, complete mapping for one TMDB series.
type Mapping struct {
	Episodes     []Episode
	Source       string
	Reason       string
	SeasonCounts map[int]int
}

// MetadataFetcher reads TMDB through the plugin own credentials only.
type MetadataFetcher interface {
	FetchTMDB(context.Context, string, url.Values) (json.RawMessage, error)
}

// Resolver is the boundary between the plugin protocol and the CTMDbA algorithm.
type Resolver interface {
	Resolve(context.Context, int) (Mapping, error)
	Close() error
}

// Factory builds an isolated resolver using a consistent settings/rules snapshot.
type Factory func(Config, json.RawMessage) (Resolver, error)

type cacheEntry struct {
	ready   chan struct{}
	mapping Mapping
	err     error
	expires time.Time
}

// RuleCodec keeps upstream JSON validation/merging in the algorithm adapter.
type RuleCodec interface {
	Validate(json.RawMessage) error
	Merge([]json.RawMessage) (json.RawMessage, error)
	Count(json.RawMessage) int
}
