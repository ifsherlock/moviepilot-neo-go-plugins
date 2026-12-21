// Package curecore embeds wikrin/CureTMDbAnime at
// 3af5bef66f40003c3c79c44f60f245bf486ab332. See LICENSE and NOTICE.
//
// Adapter contract:
//
//	New(Options) (*Engine, error)
//	(*Engine).Resolve(context.Context, int) (Mapping, error)
//	(*Engine).FetchTMDB(context.Context, string, url.Values) (json.RawMessage, error)
//	(*Engine).UpdateRules(json.RawMessage) error
//	(*Engine).Stop()
//	(*Engine).Close() error
//	ValidateRules(json.RawMessage) error
//	MergeRules([]json.RawMessage) (json.RawMessage, error)
//	CountRules(json.RawMessage) int
//
// Options accepts TMDBAPIKey, TVDBAPIKey, DataDir (strings), ReferencePriority
// ([]string, nil defaults to tvdb then bangumi), and Rules (json.RawMessage).
// No host settings or credentials are read. To disable online lookups, pass
// an empty TMDBAPIKey. Replace the engine to change options.
//
// FetchTMDB accepts a path such as tv/123 or /3/tv/123 and a separate query.
// It returns raw JSON from https://api.themoviedb.org/3/ without remapping.
// TMDBAPIKey is a v3 API key, not a Bearer token. Caller credentials are
// discarded. Without a key FetchTMDB returns ErrTMDBKeyRequired.
//
// Mapping.Episodes contains only this show's TV episodes, ordered by logical
// Season and Episode. Map each (SourceSeason, SourceEpisode) to (Season, Episode).
// AirDate is the source air date (YYYY-MM-DD) or empty when unknown. Do not
// mix Mapping.References (movies and foreign shows) into the lookup by season
// and episode. Mapping.Source is curetmdb, tvdb, bangumi or tmdb (unchanged).
// Mapping.SeasonCounts maps target season to count. Reason explains the result.
//
// tv.json example: source S01E13-24 becomes S02E01-12. Without a TMDB key, only
// explicit includes are returned; SeasonCounts still describes the whole rule.
// Missing and count-only rules return ErrTMDBKeyRequired. With a key every rule
// uses the upstream algorithm. Later documents replace whole shows.
// Both {} and [] mean no rules.
//
//	{"123456":{"seasons":[{"season_number":1,"episode_count":12},{"season_number":2,"episode_count":12,"include":[{"order":1,"season_number":1,"episode_number":13,"count":12}]}]}}
//
// Upstream runtime dependencies: github.com/mitchellh/mapstructure v1.5.0
// and github.com/patrickmn/go-cache v2.1.0+incompatible. No server or CLI.
package curecore
