package processor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/curetmdbanime/internal/curecore/internal/collection"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/curetmdbanime/internal/curecore/internal/net"
)

type UpstreamTMDB struct {
	client *net.APIClient
	key    string
}

var tmdbPath = regexp.MustCompile("^[a-zA-Z0-9_-]+(/[a-zA-Z0-9_-]+)*$")

// FetchTMDB shares the same client, cancellation and rate limit as Resolve.
func (ss *SeasonSplitter) FetchTMDB(ctx context.Context, path string, params url.Values) (json.RawMessage, error) {
	path = strings.TrimPrefix(path, "/")
	path = strings.TrimPrefix(path, "3/")
	if !tmdbPath.MatchString(path) {
		return nil, errors.New("invalid TMDB v3 path")
	}
	data, err := ss.upstreamTMDB.raw(net.WithMetadataBudget(ctx), path, params)
	if err != nil {
		return nil, err
	}
	if !json.Valid(data) {
		return nil, errors.New("invalid TMDB JSON response")
	}
	return data, nil
}

func (u *UpstreamTMDB) raw(ctx context.Context, path string, params url.Values) ([]byte, error) {
	query := make(url.Values, len(params)+1)
	for name, values := range params {
		switch strings.ToLower(strings.TrimSpace(name)) {
		case "api_key", "apikey", "api-key", "authorization", "access_token", "session_id", "guest_session_id", "request_token", "token", "bearer":
			continue
		}
		query[name] = slices.Clone(values)
	}
	query.Set("api_key", u.key)
	data, err := u.client.DoRequest(ctx, http.MethodGet, "https://api.themoviedb.org/3/", path, nil, query, nil)
	// A transport or body reader can itself include the full URL in an error.
	if err != nil && (strings.Contains(err.Error(), u.key) || strings.Contains(err.Error(), url.QueryEscape(u.key))) {
		return nil, errors.New("TMDB request failed")
	}
	return data, err
}

func (u *UpstreamTMDB) fetch(ctx context.Context, path string, params url.Values) (map[string]any, error) {
	data, err := u.raw(ctx, path, params)
	if err != nil {
		return nil, err
	}
	return net.UnmarshalResponse[map[string]any](data)
}

func (u *UpstreamTMDB) GetTVDetail(ctx context.Context, id int, params url.Values) (map[string]any, error) {
	params.Set("append_to_response", "external_ids")
	return u.fetch(ctx, fmt.Sprintf("tv/%d", id), params)
}

func (u *UpstreamTMDB) GetSeasonDetail(ctx context.Context, id, season int) (map[string]any, error) {
	data, err := u.fetch(ctx, fmt.Sprintf("tv/%d/season/%d", id, season), url.Values{})
	if err != nil {
		return nil, err
	}
	if collection.GetInt(data, "season_number") != season {
		return nil, fmt.Errorf("TMDB %d season %d: missing or mismatched season", id, season)
	}
	items, ok := data["episodes"].([]any)
	if !ok {
		return nil, fmt.Errorf("TMDB %d season %d: missing episode data", id, season)
	}
	seen := make(map[int]bool, len(items))
	for _, item := range items {
		ep, _ := item.(map[string]any)
		n := collection.GetInt(ep, "episode_number")
		if given, exists := ep["season_number"]; exists && given != float64(season) {
			return nil, fmt.Errorf("TMDB %d season %d: mismatched episode season", id, season)
		}
		if n <= 0 || seen[n] {
			return nil, fmt.Errorf("TMDB %d season %d: invalid or duplicate episode %d", id, season, n)
		}
		seen[n] = true
		ep["season_number"] = season
	}
	return data, nil
}
