package tmdbproxy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

type object map[string]json.RawMessage

func (h *Handler) fetch(ctx context.Context, path string, q url.Values) (json.RawMessage, error) {
	// Each call owns its parameters, including when the provider adds its own key.
	params := make(url.Values, len(q))
	for k, v := range q {
		params[k] = slices.Clone(v)
	}
	raw, err := h.provider.Fetch(ctx, path, params)
	if err != nil {
		return nil, errors.New("TMDB 获取元数据失败")
	}
	var result struct{ Success *bool }
	if len(raw) == 0 || json.Unmarshal(raw, &result) != nil || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) || result.Success != nil && !*result.Success {
		return nil, errors.New("TMDB 未返回有效的元数据")
	}
	return bytes.Clone(raw), nil
}

func (h *Handler) resolve(ctx context.Context, path string, q url.Values) (json.RawMessage, error) {
	p := strings.Split(path, "/")
	if p[0] != "tv" || !(len(p) == 2 || len(p) == 4 && p[2] == "season" || len(p) == 6 && p[2] == "season" && p[4] == "episode") {
		return h.fetch(ctx, path, q)
	}
	id, err := strconv.Atoi(p[1])
	if err != nil || id <= 0 {
		return h.fetch(ctx, path, q)
	}
	var season, episode int
	if len(p) >= 4 {
		season, err = strconv.Atoi(p[3])
		if err != nil || season < 0 {
			return h.fetch(ctx, path, q)
		}
	}
	if len(p) == 6 {
		episode, err = strconv.Atoi(p[5])
		if err != nil || episode < 1 {
			return h.fetch(ctx, path, q)
		}
	}
	m, err := h.provider.Mapping(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("TMDB %d 分季映射读取失败", id)
	}
	if len(m.Episodes) == 0 {
		return h.fetch(ctx, path, q)
	}
	if len(p) == 2 {
		raw, err := h.fetch(ctx, path, q)
		if err != nil {
			return nil, err
		}
		return rebuildShow(raw, m, q.Get("language"))
	}
	var links []Episode
	for _, e := range m.Episodes {
		if e.Season == season {
			links = append(links, e)
		}
	}
	if season == 0 && len(links) == 0 {
		return h.fetch(ctx, path, q)
	}
	if episode > 0 {
		for _, e := range links {
			if e.Episode == episode {
				return h.episode(ctx, id, e, q)
			}
		}
		return nil, fmt.Errorf("S%dE%d 缺少源集映射", season, episode)
	}
	if len(links) == 0 || m.SeasonCounts[season] > len(links) {
		return nil, fmt.Errorf("S%d 源集映射不完整", season)
	}
	slices.SortFunc(links, func(a, b Episode) int { return a.Episode - b.Episode })
	return h.season(ctx, id, links, q)
}

func number(n int) json.RawMessage { return json.RawMessage(strconv.Itoa(n)) }

func (o object) integer(key string) int {
	n, err := strconv.Atoi(string(o[key]))
	if err != nil {
		return -1
	}
	return n
}

func (o object) renumber(e Episode) {
	o["season_number"] = number(e.Season)
	o["episode_number"] = number(e.Episode)
}

func (o object) matches(e Episode) bool {
	return o.integer("episode_number") == e.SourceEpisode && (o["season_number"] == nil || o.integer("season_number") == e.SourceSeason)
}

func missing(e Episode) error {
	return fmt.Errorf("S%dE%d 缺少 TMDB 源集 S%dE%d", e.Season, e.Episode, e.SourceSeason, e.SourceEpisode)
}

func (h *Handler) episode(ctx context.Context, id int, e Episode, q url.Values) (json.RawMessage, error) {
	path := fmt.Sprintf("tv/%d/season/%d/episode/%d", id, e.SourceSeason, e.SourceEpisode)
	raw, err := h.fetch(ctx, path, q)
	var item object
	if err != nil || json.Unmarshal(raw, &item) != nil || !item.matches(e) {
		return nil, missing(e)
	}
	item.renumber(e)
	return json.Marshal(item)
}
