package tmdbproxy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"
)

func (o object) setSeason(n, count int, language string) {
	if o.integer("season_number") != n || o["name"] == nil {
		name := fmt.Sprintf("Season %d", n)
		if strings.HasPrefix(language, "zh") {
			name = fmt.Sprintf("第 %d 季", n)
		}
		o["name"] = json.RawMessage(fmt.Sprintf("%q", name))
	}
	o["season_number"] = number(n)
	o["episode_count"] = number(count)
}

func rebuildShow(raw json.RawMessage, m Mapping, language string) (json.RawMessage, error) {
	var show object
	var original []object
	if json.Unmarshal(raw, &show) != nil || json.Unmarshal(show["seasons"], &original) != nil {
		return nil, errors.New("TMDB 缺少分季表")
	}
	sources := make(map[int]object, len(original))
	for _, s := range original {
		sources[s.integer("season_number")] = s
	}
	first := make(map[int]Episode)
	counts := make(map[int]int)
	for _, e := range m.Episodes {
		if e.Season == 0 {
			continue
		}
		if prev, ok := first[e.Season]; !ok || e.Episode < prev.Episode {
			first[e.Season] = e
		}
		counts[e.Season]++
	}
	if len(counts) == 0 {
		return raw, nil
	}
	for s, c := range m.SeasonCounts {
		if s > 0 && c > 0 {
			counts[s] = c
		}
	}
	seasons := make([]object, 0, len(counts)+1)
	if specials := sources[0]; specials != nil {
		seasons = append(seasons, specials)
	}
	total := 0
	for _, n := range slices.Sorted(maps.Keys(counts)) {
		count := counts[n]
		total += count
		source := n
		if e, ok := first[n]; ok {
			source = e.SourceSeason
		}
		row := maps.Clone(sources[source])
		if row == nil {
			row = object{}
		}
		row.setSeason(n, count, language)
		seasons = append(seasons, row)
	}
	data, err := json.Marshal(seasons)
	if err != nil {
		return nil, err
	}
	show["seasons"] = data
	show["number_of_episodes"] = number(total)
	show["number_of_seasons"] = number(len(counts))
	for _, key := range []string{"last_episode_to_air", "next_episode_to_air"} {
		if err := remapSummary(show, key, m.Episodes); err != nil {
			return nil, err
		}
	}
	return json.Marshal(show)
}

func (h *Handler) season(ctx context.Context, id int, links []Episode, q url.Values) (json.RawMessage, error) {
	// Group by source season while retaining the target order, even for interleaved includes.
	bySource := make(map[int][]int)
	for i, e := range links {
		if i > 0 && e.Episode == links[i-1].Episode {
			return nil, fmt.Errorf("S%dE%d 源集映射重复", e.Season, e.Episode)
		}
		bySource[e.SourceSeason] = append(bySource[e.SourceSeason], i)
	}
	var result object
	episodes := make([]object, len(links))
	for _, source := range slices.Sorted(maps.Keys(bySource)) {
		positions := bySource[source]
		path := fmt.Sprintf("tv/%d/season/%d", id, source)
		raw, err := h.fetch(ctx, path, q)
		var data object
		var list []object
		if err != nil || json.Unmarshal(raw, &data) != nil || data["season_number"] != nil && data.integer("season_number") != source || json.Unmarshal(data["episodes"], &list) != nil {
			return nil, missing(links[positions[0]])
		}
		if positions[0] == 0 {
			result = data
		}
		index := make(map[int]object, len(list))
		for _, item := range list {
			index[item.integer("episode_number")] = item
		}
		for _, pos := range positions {
			e := links[pos]
			item := index[e.SourceEpisode]
			if item == nil || !item.matches(e) {
				return nil, missing(e)
			}
			episodes[pos] = maps.Clone(item)
			episodes[pos].renumber(e)
		}
	}
	result.setSeason(links[0].Season, len(episodes), q.Get("language"))
	if date := episodes[0]["air_date"]; date != nil {
		result["air_date"] = date
	}
	data, err := json.Marshal(episodes)
	if err != nil {
		return nil, err
	}
	result["episodes"] = data
	return json.Marshal(result)
}
