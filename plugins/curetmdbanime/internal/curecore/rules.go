package curecore

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"strconv"

	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/curetmdbanime/internal/curecore/internal/model"
)

// ValidateRules validates the same snapshot that New and UpdateRules accept.
func ValidateRules(raw json.RawMessage) error { _, err := parseRules(raw); return err }

// CountRules returns the number of shows, or zero for an invalid document.
func CountRules(raw json.RawMessage) int { rules, _ := parseRules(raw); return len(rules) }

// MergeRules replaces whole shows in input order, preserving extra upstream fields.
func MergeRules(documents []json.RawMessage) (json.RawMessage, error) {
	merged := make(map[string]json.RawMessage)
	for i, raw := range documents {
		_, entries, err := decodeDocument(raw)
		if err != nil {
			return nil, fmt.Errorf("规则源 %d: %w", i+1, err)
		}
		maps.Copy(merged, entries)
	}
	if len(merged) == 0 {
		return json.RawMessage("{}"), nil
	}
	return json.Marshal(merged)
}

func parseRules(raw json.RawMessage) (map[int]*model.SeriesEntry, error) {
	rules, _, err := decodeDocument(raw)
	return rules, err
}

func decodeDocument(raw json.RawMessage) (map[int]*model.SeriesEntry, map[string]json.RawMessage, error) {
	if raw == nil {
		return nil, nil, nil
	}
	raw = bytes.TrimSpace(raw)
	if len(raw) > 0 && raw[0] == '[' {
		if bytes.Equal(bytes.TrimSpace(raw[1:]), []byte("]")) {
			return nil, nil, nil
		}
	}
	if len(raw) == 0 || raw[0] != '{' {
		return nil, nil, fmt.Errorf("tv.json 必须是以 TMDB ID 为键的对象或空数组 []")
	}
	var entries map[string]json.RawMessage
	if err := json.Unmarshal(raw, &entries); err != nil {
		return nil, nil, err
	}
	rules := make(map[int]*model.SeriesEntry, len(entries))
	for key, value := range entries {
		id, err := strconv.Atoi(key)
		if err != nil || id <= 0 || strconv.Itoa(id) != key {
			return nil, nil, fmt.Errorf("无效的 TMDB ID %q", key)
		}
		var rule model.SeriesEntry
		if err := json.Unmarshal(value, &rule); err != nil {
			return nil, nil, fmt.Errorf("TMDB %d: %w", id, err)
		}
		if err := validateSeries(id, &rule); err != nil {
			return nil, nil, fmt.Errorf("TMDB %d: %w", id, err)
		}
		rules[id] = &rule
	}
	return rules, entries, nil
}

func validateSeries(id int, rule *model.SeriesEntry) error {
	if len(rule.Seasons) == 0 {
		return fmt.Errorf("seasons 不能为空")
	}
	seen := map[int]bool{}
	sources := map[[3]int]bool{}
	remaining := model.MaxEpisodes
	for _, s := range rule.Seasons {
		if s == nil || s.SeasonNumber < 0 || s.SeasonNumber > model.MaxEpisodes || seen[s.SeasonNumber] {
			return fmt.Errorf("季号缺失、重复或超出范围")
		}
		seen[s.SeasonNumber] = true
		if s.EpisodeCount <= 0 || s.EpisodeCount > remaining {
			return fmt.Errorf("S%d: episode_count 无效或全剧超过 %d 集", s.SeasonNumber, model.MaxEpisodes)
		}
		remaining -= s.EpisodeCount
		targets := map[int]bool{}
		for _, item := range s.Include {
			if item == nil {
				return fmt.Errorf("S%d: include 不能为 null", s.SeasonNumber)
			}
			item.ApplyDefaults()
			if err := validateInclude(item, s.EpisodeCount-len(targets)); err != nil {
				return fmt.Errorf("S%d 第 %d 集: %w", s.SeasonNumber, item.Order, err)
			}
			sourceID := id
			if item.TMDBID != nil {
				sourceID = *item.TMDBID
			}
			for i := range item.Count {
				target := item.Order + i
				if targets[target] {
					return fmt.Errorf("S%dE%d 目标重复", s.SeasonNumber, target)
				}
				targets[target] = true
				source := [3]int{sourceID, -1, sourceID}
				if item.Type == "tv" {
					source = [3]int{sourceID, *item.SeasonNumber, *item.EpisodeNumber + i}
				}
				if sources[source] {
					return fmt.Errorf("S%dE%d 来源重复", s.SeasonNumber, target)
				}
				sources[source] = true
			}
		}
	}
	return nil
}

func validateInclude(item *model.IncludeEntry, available int) error {
	if item.Order < 1 || item.Order > model.MaxEpisodes || item.Count < 1 || item.Count > available || item.Count-1 > model.MaxEpisodes-item.Order {
		return fmt.Errorf("include 的 order 或 count 无效")
	}
	if item.TMDBID != nil && *item.TMDBID <= 0 {
		return fmt.Errorf("tmdbid 必须大于零")
	}
	switch item.Type {
	case "movie":
		if item.TMDBID == nil || item.Count != 1 || item.SeasonNumber != nil || item.EpisodeNumber != nil {
			return fmt.Errorf("电影引用需单个 tmdbid，不填季集号")
		}
	case "tv":
		if item.SeasonNumber == nil || *item.SeasonNumber < 0 || item.EpisodeNumber == nil || *item.EpisodeNumber < 1 || *item.EpisodeNumber > model.MaxEpisodes-item.Count+1 {
			return fmt.Errorf("缺少有效来源季集号")
		}
	default:
		return fmt.Errorf("未知引用类型 %q", item.Type)
	}
	return nil
}
