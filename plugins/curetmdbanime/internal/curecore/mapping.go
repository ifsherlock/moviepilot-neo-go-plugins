package curecore

import (
	"context"
	"sort"

	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/curetmdbanime/internal/curecore/internal/model"
)

func offlineMapping(ctx context.Context, id int, rule *model.SeriesEntry) (Mapping, error) {
	if rule == nil {
		return Mapping{}, ErrTMDBKeyRequired
	}
	m := Mapping{TMDBID: id, Source: "curetmdb", Reason: "仅应用人工规则明确指定的来源季集", SeasonCounts: make(map[int]int)}
	for _, s := range rule.Seasons {
		if err := ctx.Err(); err != nil {
			return Mapping{}, err
		}
		m.SeasonCounts[s.SeasonNumber] = s.EpisodeCount
		m.addSeason(s.SeasonNumber, s.IncludedEpisodes())
	}
	if len(m.Episodes)+len(m.References) == 0 {
		return Mapping{}, ErrTMDBKeyRequired
	}
	m.sortEpisodes()
	return m, nil
}

func logicalMapping(id int, logic *model.LogicSeries) Mapping {
	m := Mapping{TMDBID: id, Source: logic.Source, Reason: "按 " + logic.Source + " 参照和 TMDB 原始剧集分季", SeasonCounts: make(map[int]int)}
	for _, s := range logic.Seasons {
		m.SeasonCounts[s.SeasonNumber] = len(s.EpisodesMap)
		m.addSeason(s.SeasonNumber, s.EpisodesMap)
	}
	m.sortEpisodes()
	return m
}

func (m *Mapping) addSeason(season int, entries map[int]*model.EpisodeMap) {
	for order, raw := range entries {
		ep := Episode{SourceTMDBID: m.TMDBID, SourceType: raw.Type, SourceSeason: raw.SeasonNum(), SourceEpisode: raw.EpisodeNum(), Season: season, Episode: order, AirDate: raw.AirDate}
		if raw.TMDBID != nil {
			ep.SourceTMDBID = *raw.TMDBID
		}
		if ep.SourceType == "tv" && ep.SourceTMDBID == m.TMDBID {
			m.Episodes = append(m.Episodes, ep)
		} else {
			m.References = append(m.References, ep)
		}
	}
}

func (m *Mapping) sortEpisodes() {
	for _, list := range [][]Episode{m.Episodes, m.References} {
		sort.Slice(list, func(i, j int) bool {
			a, b := list[i], list[j]
			if a.Season != b.Season {
				return a.Season < b.Season
			}
			return a.Episode < b.Episode
		})
	}
}
