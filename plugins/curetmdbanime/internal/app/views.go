package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"time"

	"github.com/4Nest/moviepilot-neo-go/pkg/pluginsdk"
)

type seasonView struct {
	SeasonNumber int `json:"season_number"`
	EpisodeCount int `json:"episode_count"`
}
type seriesView struct {
	TMDBID     int          `json:"tmdb_id"`
	Title      string       `json:"title"`
	Source     string       `json:"source"`
	RuleSource string       `json:"rule_source"`
	Seasons    []seasonView `json:"seasons"`
	Mappings   []Episode    `json:"mappings"`
	Warnings   []string     `json:"warnings"`
	Error      string       `json:"error"`
	Ready      bool         `json:"ready"`
}

func emptySeries(id int) seriesView {
	return seriesView{TMDBID: id, Seasons: []seasonView{}, Mappings: []Episode{}, Warnings: []string{}}
}

// ruleViews projects the engine's merged document. Input documents only label
// provenance; the codec remains the single authority for merging works.
func ruleViews(merged json.RawMessage, parts []json.RawMessage, labels []string) (map[int]seriesView, error) {
	var rules map[string]json.RawMessage
	if err := json.Unmarshal(merged, &rules); err != nil {
		return nil, err
	}
	origins := map[string]string{}
	for i, raw := range parts {
		if len(raw) == 0 {
			continue
		}
		var entries map[string]json.RawMessage
		if err := json.Unmarshal(raw, &entries); err != nil {
			var empty []json.RawMessage
			if arrayErr := json.Unmarshal(raw, &empty); arrayErr != nil || len(empty) != 0 {
				return nil, fmt.Errorf("读取规则来源: %w", err)
			}
			continue
		}
		for key := range entries {
			origins[key] = labels[i]
		}
	}
	out := make(map[int]seriesView, len(rules))
	for key, raw := range rules {
		id, err := strconv.Atoi(key)
		if err != nil {
			return nil, err
		}
		var rule struct {
			Title   any          `json:"title"`
			Name    any          `json:"name"`
			Seasons []seasonView `json:"seasons"`
		}
		if err := json.Unmarshal(raw, &rule); err != nil {
			return nil, err
		}
		v := emptySeries(id)
		// Extension fields may contain structured names; only string labels display.
		v.Title, _ = rule.Title.(string)
		if v.Title == "" {
			v.Title, _ = rule.Name.(string)
		}
		v.RuleSource = origins[key]
		v.Seasons = append([]seasonView{}, rule.Seasons...)
		sort.Slice(v.Seasons, func(i, j int) bool { return v.Seasons[i].SeasonNumber < v.Seasons[j].SeasonNumber })
		out[id] = v
	}
	return out, nil
}
func (rt *runtime) series(id int, entry *cacheEntry) seriesView {
	v, ok := rt.rules[id]
	if !ok {
		v = emptySeries(id)
	}
	v.Seasons = append([]seasonView{}, v.Seasons...)
	if entry == nil {
		return v
	}
	select {
	case <-entry.ready:
		if entry.err != nil {
			v.Error = entry.err.Error()
			return v
		}
		m := entry.mapping
		v.Ready = true
		v.Source = m.Source
		v.Mappings = append([]Episode{}, m.Episodes...)
		if m.Reason != "" {
			v.Warnings = []string{m.Reason}
		}
		if len(m.SeasonCounts) > 0 {
			v.Seasons = make([]seasonView, 0, len(m.SeasonCounts))
			for season, count := range m.SeasonCounts {
				v.Seasons = append(v.Seasons, seasonView{season, count})
			}
		}
	default:
	}
	v.Seasons = append([]seasonView{}, v.Seasons...)
	sort.Slice(v.Seasons, func(i, j int) bool { return v.Seasons[i].SeasonNumber < v.Seasons[j].SeasonNumber })
	sort.Slice(v.Mappings, func(i, j int) bool {
		a, b := v.Mappings[i], v.Mappings[j]
		if a.SourceSeason != b.SourceSeason {
			return a.SourceSeason < b.SourceSeason
		}
		return a.SourceEpisode < b.SourceEpisode
	})
	return v
}
func (p *Plugin) catalog() map[string]any {
	p.mu.RLock()
	rt := p.current
	p.mu.RUnlock()
	series := []seriesView{}
	if rt != nil {
		rt.mu.Lock()
		entries := make(map[int]*cacheEntry, len(rt.cache)+len(rt.rules))
		for id := range rt.rules {
			entries[id] = nil
		}
		for id, e := range rt.cache {
			entries[id] = e
		}
		rt.mu.Unlock()
		ids := make([]int, 0, len(entries))
		for id := range entries {
			ids = append(ids, id)
		}
		sort.Ints(ids)
		for _, id := range ids {
			series = append(series, rt.series(id, entries[id]))
		}
	}
	return map[string]any{"series": series}
}
func (p *Plugin) mappingView(ctx context.Context, id int) (any, int, error) {
	p.mu.RLock()
	rt := p.current
	p.mu.RUnlock()
	if rt == nil {
		return nil, http.StatusServiceUnavailable, fmt.Errorf("插件未初始化")
	}
	entry := rt.start(id)
	select {
	case <-entry.ready:
		return rt.series(id, entry), http.StatusOK, nil
	case <-ctx.Done():
		return nil, http.StatusGatewayTimeout, fmt.Errorf("映射仍在构建，请稍后重试")
	}
}

const historyLimit = 200

type historyCoordinate struct {
	Season   int   `json:"season"`
	Episodes []int `json:"episodes"`
}
type historyEntry struct {
	Time     string                          `json:"time"`
	TMDBID   int                             `json:"tmdb_id"`
	Title    string                          `json:"title"`
	Scene    string                          `json:"scene"`
	Original historyCoordinate               `json:"original"`
	Segments []pluginsdk.EpisodeRemapSegment `json:"segments"`
	Updated  bool                            `json:"updated"`
	Source   string                          `json:"source"`
	Reason   string                          `json:"reason"`
	Warnings []string                        `json:"warnings"`
}

func cloneHistory(e historyEntry) historyEntry {
	e.Original.Episodes = append([]int{}, e.Original.Episodes...)
	e.Segments = append([]pluginsdk.EpisodeRemapSegment{}, e.Segments...)
	for i := range e.Segments {
		e.Segments[i].Episodes = append([]int{}, e.Segments[i].Episodes...)
	}
	e.Warnings = append([]string{}, e.Warnings...)
	return e
}
func (p *Plugin) recordDecision(scene string, it pluginsdk.EpisodeRemapItem, d Decision) {
	// Keep the input coordinates before title recovery or remapping.
	season := 1
	if it.BeginSeason != nil {
		season = *it.BeginSeason
	}
	episodes := append([]int{}, it.EpisodeList...)
	if len(episodes) == 0 && it.BeginEpisode != nil {
		end := *it.BeginEpisode
		if it.EndEpisode != nil {
			end = *it.EndEpisode
		}
		if end >= *it.BeginEpisode && end-*it.BeginEpisode <= 5000 {
			for ep := *it.BeginEpisode; ep <= end; ep++ {
				episodes = append(episodes, ep)
			}
		}
	}
	e := cloneHistory(historyEntry{Time: time.Now().UTC().Format(time.RFC3339Nano), TMDBID: it.TMDBID, Title: it.Title, Scene: scene,
		Original: historyCoordinate{season, episodes}, Segments: d.Segments, Updated: d.Updated, Source: d.Source, Reason: d.Reason, Warnings: d.Warnings})
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.history) == historyLimit {
		copy(p.history, p.history[1:])
		p.history[len(p.history)-1] = e
	} else {
		p.history = append(p.history, e)
	}
}
func (p *Plugin) historyView() map[string]any {
	p.mu.RLock()
	defer p.mu.RUnlock()
	entries := make([]historyEntry, 0, len(p.history))
	for i := len(p.history) - 1; i >= 0; i-- {
		entries = append(entries, cloneHistory(p.history[i]))
	}
	return map[string]any{"entries": entries}
}
