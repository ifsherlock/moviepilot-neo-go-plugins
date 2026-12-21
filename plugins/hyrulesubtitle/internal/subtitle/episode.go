package subtitle

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// EpisodeInfo uses zero for unknown; episode ranges are expanded in Episodes.
type EpisodeInfo struct {
	Season, Episode int
	Episodes        []int
}

var seasonEpisodeRE = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])s([0-9]{1,3})[ ._-]*e([0-9]{1,4})((?:[ ._]*e[0-9]{1,4})*)`)
var episodeTailRE = regexp.MustCompile(`(?i)e([0-9]{1,4})`)
var crossEpisodeRE = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])([0-9]{1,3})x([0-9]{1,4})(?:$|[^0-9])`)
var seasonOnlyRE = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])(?:season[ ._-]*|s)([0-9]{1,3})(?:$|[^0-9a-z])`)
var episodeOnlyRE = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])(?:episode[ ._-]*|ep?[ ._-]*)([0-9]{1,4})(?:$|[^0-9a-z])`)
var chineseSeasonRE = regexp.MustCompile(`第([0-9零〇一二两兩三四五六七八九十百千]+)季`)
var chineseEpisodeRE = regexp.MustCompile(`第([0-9零〇一二两兩三四五六七八九十百千]+)[集话話]`)
var episodeRangeRE = regexp.MustCompile(`(?i)^[-~至](?:e)?([0-9]{1,4})(?:$|[^0-9])`)

// DetectEpisode recognizes S01E02E03, S01E02-E04, 1x02, Episode02 and 第十二集.
// It also sees parent folders, so Season 2/Episode 03 is recognized.
func DetectEpisode(name string) EpisodeInfo {
	name = strings.ReplaceAll(name, "\\", "/")
	out := EpisodeInfo{}
	if m := seasonEpisodeRE.FindStringSubmatchIndex(name); m != nil {
		out.Season, _ = strconv.Atoi(name[m[2]:m[3]])
		out.Episode, _ = strconv.Atoi(name[m[4]:m[5]])
		out.Episodes = []int{out.Episode}
		for _, e := range episodeTailRE.FindAllStringSubmatch(name[m[6]:m[7]], -1) {
			v, _ := strconv.Atoi(e[1])
			out.Episodes = appendUnique(out.Episodes, v)
		}
		if r := episodeRangeRE.FindStringSubmatch(name[m[1]:]); r != nil {
			last, _ := strconv.Atoi(r[1])
			if last >= out.Episode && last-out.Episode <= 100 {
				for n := out.Episode + 1; n <= last; n++ {
					out.Episodes = appendUnique(out.Episodes, n)
				}
			}
		}
		return out
	}
	if m := crossEpisodeRE.FindStringSubmatch(name); m != nil {
		out.Season, _ = strconv.Atoi(m[1])
		out.Episode, _ = strconv.Atoi(m[2])
		out.Episodes = []int{out.Episode}
		return out
	}
	if m := seasonOnlyRE.FindAllStringSubmatch(name, -1); len(m) > 0 {
		out.Season, _ = strconv.Atoi(m[len(m)-1][1])
	}
	if m := chineseSeasonRE.FindAllStringSubmatch(name, -1); len(m) > 0 {
		out.Season = chineseNumber(m[len(m)-1][1])
	}
	if m := episodeOnlyRE.FindAllStringSubmatch(name, -1); len(m) > 0 {
		out.Episode, _ = strconv.Atoi(m[len(m)-1][1])
	}
	if m := chineseEpisodeRE.FindAllStringSubmatch(name, -1); len(m) > 0 {
		out.Episode = chineseNumber(m[len(m)-1][1])
	}
	if out.Episode > 0 {
		out.Episodes = []int{out.Episode}
	}
	return out
}

func appendUnique(list []int, n int) []int {
	for _, v := range list {
		if v == n {
			return list
		}
	}
	return append(list, n)
}
func chineseNumber(s string) int {
	if n, e := strconv.Atoi(s); e == nil {
		return n
	}
	digits := map[rune]int{'零': 0, '〇': 0, '一': 1, '二': 2, '两': 2, '兩': 2, '三': 3, '四': 4, '五': 5, '六': 6, '七': 7, '八': 8, '九': 9}
	total, current := 0, 0
	for _, r := range s {
		if d, ok := digits[r]; ok {
			current = d
			continue
		}
		unit := map[rune]int{'十': 10, '百': 100, '千': 1000}[r]
		if current == 0 {
			current = 1
		}
		total += current * unit
		current = 0
	}
	return total + current
}

// Target identifies host media without depending on the host's media type.
// Explicit Season/Episode values take precedence over filename inference.
type Target struct {
	Key, Name       string
	Season, Episode int
}

// MatchTarget returns a unique compatible target. Explicit episode conflicts
// are rejected even when there is only one target; it never falls back to order.
func MatchTarget(asset Asset, targets []Target) (Target, error) {
	candidates := make([]Target, 0, 1)
	for _, t := range targets {
		detected := DetectEpisode(t.Name)
		season, episode := t.Season, t.Episode
		if season == 0 {
			season = detected.Season
		}
		if episode == 0 {
			episode = detected.Episode
		}
		if asset.Season != 0 && season != 0 && asset.Season != season {
			continue
		}
		wanted := asset.Episodes
		if len(wanted) == 0 && asset.Episode > 0 {
			wanted = []int{asset.Episode}
		}
		if len(wanted) > 0 {
			found := false
			for _, e := range wanted {
				if e == episode {
					found = true
				}
			}
			if !found {
				continue
			}
		}
		candidates = append(candidates, t)
	}
	switch len(candidates) {
	case 0:
		return Target{}, ErrNoMatch
	case 1:
		return candidates[0], nil
	default:
		return Target{}, fmt.Errorf("%w: %d compatible targets", ErrAmbiguousMatch, len(candidates))
	}
}
