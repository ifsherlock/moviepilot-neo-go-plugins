package model

import (
	"encoding/json"
	"fmt"
	"sort"

	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/curetmdbanime/internal/curecore/internal/collection"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/curetmdbanime/internal/curecore/internal/logger"
)

// MaxEpisodes bounds range expansion for both local and online references.
const MaxEpisodes = 100000

// 表示一个包含条目
type IncludeEntry struct {
	Order         int    `json:"order"`                    // 集
	EpisodeNumber *int   `json:"episode_number,omitempty"` // 原集号
	SeasonNumber  *int   `json:"season_number,omitempty"`  // 原季号
	Count         int    `json:"count"`                    // 数量
	Type          string `json:"type"`                     // 类型
	TMDBID        *int   `json:"tmdbid,omitempty"`         // TMDB ID
}

func (ie *IncludeEntry) ApplyDefaults() {
	// 默认为 1
	if ie.Count == 0 {
		ie.Count = 1
	}
	// 确定类型
	if ie.Type == "" {
		if ie.EpisodeNumber == nil && ie.SeasonNumber == nil && ie.TMDBID != nil {
			ie.Type = "movie"
		} else {
			ie.Type = "tv"
		}
	}
}

func (ie *IncludeEntry) IsSpecialSeason() bool {
	if ie.Type == "tv" && ie.EpisodeNumber != nil && ie.SeasonNumber != nil && *ie.SeasonNumber == 0 {
		return true
	}
	return false
}

// 季的条目信息
type SeasonEntry struct {
	Name                  *string         `json:"name,omitempty"`    // 季名称
	EpisodeCount          int             `json:"episode_count"`     // 剧集总数
	EpisodeCountEstimated bool            `json:"-"`                 // 是否使用了 Bangumi 默认集数估计
	FirstAirDate          string          `json:"-"`                 // TVDB 第 1 集的播出日期
	HasFirstEpisode       bool            `json:"-"`                 // TVDB 是否有第 1 集记录
	SeasonNumber          int             `json:"season_number"`     // 季编号
	Include               []*IncludeEntry `json:"include,omitempty"` // 包含的剧集范围
}

// An omitted season must not silently become an explicit S00.
func (s *SeasonEntry) UnmarshalJSON(data []byte) error {
	type fields SeasonEntry
	v := struct {
		*fields
		Number *int `json:"season_number"`
	}{fields: (*fields)(s)}
	if err := json.Unmarshal(data, &v); err != nil {
		return err
	}
	if v.Number == nil {
		return fmt.Errorf("缺少 season_number")
	}
	s.SeasonNumber = *v.Number
	return nil
}

// 检查该季条目的 Include 列表中是否包含特殊季（第0季）的条目
func (se *SeasonEntry) HasSpecialSeason() bool {
	if se.Include == nil {
		return false
	}

	for _, include := range se.Include {
		if include.IsSpecialSeason() {
			return true
		}
	}

	return false
}

// 检查实际剧集数量是否有效
// 参数 seasonEpisodeCounts: 一个 map, 键为季编号, 值为该季集数
// 返回值: 如果实际剧集数量小于或等于 SeasonEntry 中定义的剧集总数, 则返回 true；
// 如果没有找到该季的剧集, 也视为有效（true）
func (se *SeasonEntry) EpisodeCountValid(seasonEpisodeCounts map[int]int) bool {
	if actual, ok := seasonEpisodeCounts[se.SeasonNumber]; ok {
		return actual <= se.EpisodeCount
	}
	return true // 未找到该季的剧集, 认为是有效的
}

// 返回一个包含剧集信息的映射
// 返回值: 一个 map, 键为剧集顺序, 值为 EpisodeMap 指针, 表示包含的剧集
func (se *SeasonEntry) IncludedEpisodes() map[int]*EpisodeMap {
	result := make(map[int]*EpisodeMap)
	if se.Include == nil {
		return result
	}
	for _, item := range se.Include {
		for e := range item.Count {
			order := e + item.Order
			epNum := e
			if item.EpisodeNumber != nil {
				epNum += *item.EpisodeNumber
			}
			result[order] = &EpisodeMap{
				Order:         order,
				EpisodeNumber: &epNum,
				SeasonNumber:  item.SeasonNumber,
				Type:          item.Type,
				TMDBID:        item.TMDBID,
			}
		}
	}
	return result
}

// 返回一个已排序的缺失剧集编号列表
// 该函数通过比较 `Include` 中定义的剧集和 `EpisodeCount` 定义的总剧集数来找出缺失的剧集
// 返回值: 一个整数切片, 包含所有缺失的剧集编号
func (se *SeasonEntry) MissingEpisodes() []int {
	// current 存储 SeasonEntry 中 Include 字段包含的所有剧集顺序
	current := collection.NewSet[int]()
	for _, item := range se.Include {
		for order := item.Order; order < item.Order+item.Count; order++ {
			current.Add(order)
		}
	}

	// allExpected 存储所有期望的剧集顺序（从1到EpisodeCount）
	allExpected := collection.NewSet[int]()
	for i := 1; i <= se.EpisodeCount; i++ {
		allExpected.Add(i)
	}

	// extra 存储在 current 中存在但不在 allExpected 中的剧集（即多余的剧集）
	extra := current.Difference(allExpected)

	// missing 存储在 allExpected 中存在但不在 current 中的剧集（即缺失的剧集）
	missing := allExpected.Difference(current).ToSlice()
	sort.Ints(missing) // 对缺失剧集进行排序

	// 如果有多余的剧集
	if len(extra) > 0 {
		// 如果缺失的剧集数量多于多余的剧集数量, 则从缺失剧集列表中移除与多余剧集数量相同的部分
		if len(missing) > len(extra) {
			return missing[:len(missing)-len(extra)]
		}
		// 如果多余的剧集数量大于或等于缺失剧集数量, 则认为没有缺失剧集（经过调整后）
		return []int{} // 多余的剧集数量多于或等于缺失剧集数量, 因此调整后没有缺失剧集
	}
	return missing // 没有多余剧集, 直接返回缺失剧集列表
}

// 表示一个系列条目信息
type SeriesEntry struct {
	Name    *string        `json:"name,omitempty"` // 系列名称
	Seasons []*SeasonEntry `json:"seasons"`        // 包含的季列表
}

// 检查该系列中任意季的 Include 列表是否包含特殊季（第0季）的条目
func (se *SeriesEntry) HasAnySpecialSeason() bool {
	if se.Seasons == nil {
		return false
	}

	for _, season := range se.Seasons {
		if season.HasSpecialSeason() {
			return true
		}
	}

	return false
}

// 根据季编号返回特定的季条目
// 参数 num: 要查找的季编号
// 返回值: 对应的 SeasonEntry 指针；如果未找到, 则返回 nil
func (se *SeriesEntry) Season(num int) *SeasonEntry {
	for _, s := range se.Seasons {
		if s.SeasonNumber == num {
			return s
		}
	}
	return nil
}

// 检查是否有任何季的剧集数量不一致
// 参数 seasonEpisodeCounts: 一个 map, 键为季编号, 值为该季集数
// 返回值: 如果存在任何季的剧集数量不一致, 则返回 true；否则返回 false
func (se *SeriesEntry) HasInconsistent(seasonEpisodeCounts map[int]int) bool {
	for _, season := range se.Seasons {
		if !season.EpisodeCountValid(seasonEpisodeCounts) {
			actual := seasonEpisodeCounts[season.SeasonNumber]
			logger.Info(
				"季度集数不一致: 季=%d, 期望集数=%d, 实际集数=%d",
				season.SeasonNumber, season.EpisodeCount, actual,
			)
			return true
		}
	}
	return false
}

// 返回一个按季编号分类的缺失剧集映射
// 返回值: 一个 map, 键为季编号, 值为该季缺失剧集编号的切片
func (se *SeriesEntry) MissingEpisodesBySeason() map[int][]int {
	missing := make(map[int][]int)
	for _, season := range se.Seasons {
		missing[season.SeasonNumber] = season.MissingEpisodes()
	}
	return missing
}

// 返回一个从季编号到剧集映射的映射
// 返回值: 一个 map, 键为季编号, 值为该季的剧集映射 (map[int]*EpisodeMap)
func (se *SeriesEntry) EpisodeMapping() map[int]map[int]*EpisodeMap {
	mapping := make(map[int]map[int]*EpisodeMap)
	for _, season := range se.Seasons {
		if episodes := season.IncludedEpisodes(); len(episodes) > 0 {
			mapping[season.SeasonNumber] = episodes
		}
	}
	return mapping
}
