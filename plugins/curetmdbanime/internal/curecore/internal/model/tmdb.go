package model

import (
	"sort"
	"strings"

	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/curetmdbanime/internal/curecore/internal/logger"
)

type Season struct {
	Name         *string `mapstructure:"name"`
	SeasonNumber int     `mapstructure:"season_number"`
	AirDate      *string `mapstructure:"air_date"`
	EpisodeCount *int    `mapstructure:"episode_count"`
}

type TVShow struct {
	ID              int              `mapstructure:"id"`
	Name            *string          `mapstructure:"name"`
	OriginalName    *string          `mapstructure:"original_name"`
	Seasons         []Season         `mapstructure:"seasons"`
	NumberOfSeasons int              `mapstructure:"number_of_seasons"`
	FirstAirDate    *string          `mapstructure:"first_air_date"`
	Genres          []map[string]any `mapstructure:"genres"`
	OriginCountry   []string         `mapstructure:"origin_country"`
	ExternalIDs     map[string]any   `mapstructure:"external_ids"`
}

// 返回各季集数（episode_count）的映射，键为季编号，值为该季集数
func (t *TVShow) SeasonEpisodeCounts() map[int]int {
	counts := make(map[int]int, len(t.Seasons))
	for _, item := range t.Seasons {
		if item.EpisodeCount != nil {
			counts[item.SeasonNumber] = *item.EpisodeCount
		}
	}
	return counts
}

// 返回指定季的 air_date
func (t *TVShow) FindAirdateBySeasonNumber(seasonNumber int) *string {
	for _, item := range t.Seasons {
		if item.SeasonNumber == seasonNumber {
			return item.AirDate
		}
	}
	return nil
}

// 返回通过有效性与时间顺序规则筛选后的季列表
func (t *TVShow) ValidSeasons() []Season {
	seasons := make([]Season, 0, len(t.Seasons))
	for _, season := range t.Seasons {
		if season.SeasonNumber <= 0 {
			logger.Debug("Ignoring season %d due to invalid season number", season.SeasonNumber)
			continue
		}
		if season.EpisodeCount == nil || *season.EpisodeCount <= 0 {
			logger.Debug("Ignoring season %d due to missing episode count", season.SeasonNumber)
			continue
		}
		if season.AirDate == nil || strings.TrimSpace(*season.AirDate) == "" {
			logger.Debug("Ignoring season %d due to missing air date", season.SeasonNumber)
			continue
		}
		seasons = append(seasons, season)
	}

	sort.Slice(seasons, func(i, j int) bool {
		return seasons[i].SeasonNumber < seasons[j].SeasonNumber
	})

	valid := seasons[:0]
	prevAirDate := ""
	for _, season := range seasons {
		airDate := strings.TrimSpace(*season.AirDate)
		if prevAirDate != "" && airDate <= prevAirDate {
			logger.Debug("Ignoring season %d due to invalid air date", season.SeasonNumber)
			continue
		}
		valid = append(valid, season)
		prevAirDate = airDate
	}

	return valid
}

// 返回有效季数量
func (t *TVShow) ValidSeasonCount() int {
	return len(t.ValidSeasons())
}

// 按有效季顺序返回指定位置的 air_date（从 1 开始）
func (t *TVShow) AirdateByValidOrder(order int) *string {
	if order <= 0 {
		return nil
	}

	meaningful := t.ValidSeasons()
	if len(meaningful) < order {
		return nil
	}

	return meaningful[order-1].AirDate
}

func (t *TVShow) GenreIds() []int {
	ids := make([]int, len(t.Genres))
	for i, item := range t.Genres {
		if id, idOk := item["id"].(float64); idOk {
			ids[i] = int(id)
		}
	}
	return ids
}

func (t *TVShow) Decode(data map[string]any) error {
	err := decodeWithMapstructure(data, t)
	if err != nil {
		return err
	}
	return nil
}
