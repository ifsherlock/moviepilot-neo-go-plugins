package model

type LogicSeries struct {
	Source  string
	Seasons []*LogicSeason
}

type LogicSeason struct {
	SeasonNumber int
	EpisodesMap  map[int]*EpisodeMap
}

// 剧集映射信息
type EpisodeMap struct {
	AirDate string

	Order         int    `json:"order"`                    // 剧集顺序
	EpisodeNumber *int   `json:"episode_number,omitempty"` // 原始集号
	SeasonNumber  *int   `json:"season_number,omitempty"`  // 原始季号
	Type          string `json:"type"`                     // 类型
	TMDBID        *int   `json:"tmdbid,omitempty"`         // TMDB ID
}

// KeyPart1 返回映射的第一部分键 (通常是季号)
func (em *EpisodeMap) SeasonNum() int {
	if em.SeasonNumber != nil {
		return *em.SeasonNumber
	}
	return -1
}

// KeyPart2 返回映射的第二部分键（通常是集号或 TMDB ID）
func (em *EpisodeMap) EpisodeNum() int {
	if em == nil {
		return 0
	}
	if em.EpisodeNumber != nil && (em.Type == "tv" || *em.EpisodeNumber > 0) {
		return *em.EpisodeNumber
	}
	if em.TMDBID != nil {
		return *em.TMDBID
	}
	return 0 // 默认值
}

// 返回 EpisodeMap 的唯一映射键
func (em *EpisodeMap) MappingKey() IntPair {
	return IntPair{em.SeasonNum(), em.EpisodeNum()}
}
