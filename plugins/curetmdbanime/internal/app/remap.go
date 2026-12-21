package app

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/4Nest/moviepilot-neo-go/pkg/pluginsdk"
)

type coordinate struct{ season, episode int }

// Decision explains the same mapping used by both preview and the live hook.
type Decision struct {
	Updated  bool                            `json:"updated"`
	Segments []pluginsdk.EpisodeRemapSegment `json:"segments"`
	Source   string                          `json:"source"`
	Reason   string                          `json:"reason"`
	Warnings []string                        `json:"warnings"`
}

var explicitEpisode = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])S([0-9]{1,3})[ ._-]*E([0-9]{1,4})(?:[ ._-]*-[ ._-]*(?:E)?([0-9]{1,4}))?`)

func decide(it pluginsdk.EpisodeRemapItem, m Mapping, cfg Config) Decision {
	d := Decision{Source: m.Source, Segments: []pluginsdk.EpisodeRemapSegment{}, Warnings: []string{}}
	if cfg.RespectEpisodeGroup && it.EpisodeGroup != "" {
		d.Reason = "保留用户选择的剧集组"
		return d
	}
	if cfg.NumberingMode == "logical" {
		d.Reason = "资源已使用修正后的编号"
		return d
	}
	season := 1
	if it.BeginSeason != nil {
		season = *it.BeginSeason
	}
	if it.EndSeason != nil && *it.EndSeason != season || len(it.SeasonList) > 1 {
		d.Reason = "源资源包含多个季，需逐文件识别后修正"
		return d
	}
	episodes := append([]int(nil), it.EpisodeList...)
	if len(episodes) == 0 && it.BeginEpisode != nil {
		end := *it.BeginEpisode
		if it.EndEpisode != nil {
			end = *it.EndEpisode
		}
		if end < *it.BeginEpisode || end-*it.BeginEpisode > 5000 {
			d.Reason = "源集数范围无效"
			return d
		}
		for e := *it.BeginEpisode; e <= end; e++ {
			episodes = append(episodes, e)
		}
	}
	// Reconstruct an unchanged, explicit original token on repeated host calls.
	// This avoids treating an already remapped S02E01 as a new source coordinate.
	if raw := explicitEpisode.FindStringSubmatch(it.Title); raw != nil {
		rs, _ := strconv.Atoi(raw[1])
		re, _ := strconv.Atoi(raw[2])
		if len(episodes) > 0 && (rs != season || re != episodes[0]) {
			end := re
			if raw[3] != "" {
				end, _ = strconv.Atoi(raw[3])
			}
			if end >= re && end-re <= 5000 {
				season = rs
				episodes = nil
				for e := re; e <= end; e++ {
					episodes = append(episodes, e)
				}
			}
		}
	}
	if len(episodes) == 0 {
		d.Reason = "资源没有明确集号，等待种子内逐文件识别"
		return d
	}
	forward := make(map[coordinate]Episode, len(m.Episodes))
	reverse := make(map[coordinate][]Episode)
	for _, e := range m.Episodes {
		forward[coordinate{e.SourceSeason, e.SourceEpisode}] = e
		key := coordinate{e.Season, e.Episode}
		reverse[key] = append(reverse[key], e)
	}
	groups := map[int][]int{}
	changed := false
	for _, ep := range episodes {
		key := coordinate{season, ep}
		to, ok := forward[key]
		if !ok {
			d.Reason = "源集号未完整包含在映射内"
			d.Warnings = append(d.Warnings, fmt.Sprintf("S%02dE%02d 没有映射；整条资源保持原样", season, ep))
			return d
		}
		if cfg.NumberingMode == "auto" {
			for _, other := range reverse[key] {
				if (other.SourceSeason != season || other.SourceEpisode != ep) && (to.Season != season || to.Episode != ep) && !publicationSupports(it.PublishTime, to.AirDate, other.AirDate) {
					d.Reason = "默认编号与逻辑编号重叠，保留当前编号"
					d.Warnings = append(d.Warnings, "可在编号方式中明确选择资源使用默认编号")
					return d
				}
			}
		}
		if to.Season != season || to.Episode != ep {
			changed = true
		}
		groups[to.Season] = append(groups[to.Season], to.Episode)
	}
	seasons := make([]int, 0, len(groups))
	for s := range groups {
		seasons = append(seasons, s)
	}
	sort.Ints(seasons)
	for _, s := range seasons {
		es := groups[s]
		sort.Ints(es)
		es = unique(es)
		d.Segments = append(d.Segments, pluginsdk.EpisodeRemapSegment{Season: s, Episodes: es})
	}
	d.Updated = changed
	d.Reason = "按逐集映射修正"
	if !changed {
		d.Reason = "原编号已经与映射一致"
	}
	return d
}

func publicationSupports(published, sourceDate, logicalDate string) bool {
	var pub time.Time
	for _, layout := range []string{time.RFC3339, "2006-01-02 15:04:05", "2006-01-02"} {
		if t, e := time.Parse(layout, published); e == nil {
			pub = t
			break
		}
	}
	if pub.IsZero() {
		return false
	}
	a, ea := time.Parse("2006-01-02", sourceDate)
	b, eb := time.Parse("2006-01-02", logicalDate)
	if ea != nil || eb != nil {
		return false
	}
	da := pub.Sub(a).Abs()
	db := pub.Sub(b).Abs()
	return !pub.Before(a.Add(-24*time.Hour)) && da <= 14*24*time.Hour && da+7*24*time.Hour < db
}

func unique(sorted []int) []int {
	out := sorted[:0]
	for _, n := range sorted {
		if len(out) == 0 || out[len(out)-1] != n {
			out = append(out, n)
		}
	}
	return out
}

func isTV(kind string) bool {
	return kind == "" || strings.EqualFold(kind, "tv") || kind == "电视剧" || kind == "动漫"
}
