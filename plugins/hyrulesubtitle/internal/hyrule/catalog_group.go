package hyrule

import (
	"crypto/sha256"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/4Nest/moviepilot-neo-go/pkg/pluginsdk"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/contract"
)

var (
	catalogEpisode = regexp.MustCompile(`(?i)s(\d{1,3})[ ._-]*e(\d{1,4})`)
	catalogSeason  = regexp.MustCompile(`(?i)^(?:season[ ._-]*|s|第)(\d{1,3})(?:季)?$`)
	catalogYear    = regexp.MustCompile(`(?:^|[ ._(\[-])((?:19|20)\d{2})(?:[ ._)\]-]|$)`)
	catalogTMDB    = regexp.MustCompile(`(?i)[{\[]tmdb(?:id)?[=-](\d+)[}\]]`)
	catalogRelease = regexp.MustCompile(`(?i)(?:^|[ ._-])(?:2160p|1080p|720p|bluray|web[ ._-]?dl|remux|x26[45]|h[ .]?26[45]|hevc)(?:[ ._-]|$)`)
)

func catalogMediaType(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "tv", "电视剧", "剧集", "series", "tvshow":
		return "tv"
	case "movie", "电影":
		return "movie"
	}
	return ""
}

func catalogNumber(raw string) int {
	raw = strings.TrimLeft(strings.TrimSpace(raw), "sSeE")
	n, _ := strconv.Atoi(raw)
	return n
}

func catalogIdentity(raw string) (title, year string, tmdb int) {
	if match := catalogTMDB.FindStringSubmatch(raw); match != nil {
		tmdb = catalogNumber(match[1])
		raw = catalogTMDB.ReplaceAllString(raw, "")
	}
	if at := catalogYear.FindStringSubmatchIndex(raw); at != nil {
		year = raw[at[2]:at[3]]
		if at[0] > 0 {
			raw = raw[:at[0]]
		}
	}
	if at := catalogRelease.FindStringIndex(raw); at != nil && at[0] > 0 {
		raw = raw[:at[0]]
	}
	raw = strings.NewReplacer(".", " ", "_", " ").Replace(raw)
	title = strings.Join(strings.Fields(strings.Trim(raw, " -_.()[]{}")), " ")
	return title, year, tmdb
}

func inferCatalogMedia(entry pluginsdk.StorageEntry, root catalogRoot) contract.Media {
	stem := strings.TrimSuffix(path.Base(entry.Path), path.Ext(entry.Path))
	m := contract.Media{Path: entry.Path, Storage: root.Storage, PickCode: entry.PickCode, Type: root.Kind}
	titleSource := stem
	if match := catalogEpisode.FindStringSubmatchIndex(stem); match != nil {
		m.Type = "tv"
		m.Season = catalogNumber(stem[match[2]:match[3]])
		m.Episode = catalogNumber(stem[match[4]:match[5]])
		titleSource = stem[:match[0]]
	}
	parent := path.Dir(entry.Path)
	if match := catalogSeason.FindStringSubmatch(path.Base(parent)); match != nil {
		m.Type, m.Season = "tv", catalogNumber(match[1])
		parent = path.Dir(parent)
	}
	if m.Type == "tv" && parent != root.Path && catalogWithin(parent, root.Path) {
		titleSource = path.Base(parent)
	}
	if m.Type == "" {
		m.Type = "movie"
	}
	m.Title, m.Year, m.TMDBID = catalogIdentity(titleSource)
	if m.Title == "" {
		m.Title, m.Year, m.TMDBID = catalogIdentity(stem)
	}
	return m
}

func catalogAlias(m contract.Media) string {
	return m.Type + ":" + strings.ToLower(strings.Join(strings.Fields(m.Title), " ")) + ":" + m.Year
}

func catalogID(m contract.Media) string {
	if m.TMDBID > 0 {
		return fmt.Sprintf("tmdb:%s:%d", m.Type, m.TMDBID)
	}
	sum := sha256.Sum256([]byte(catalogAlias(m)))
	return fmt.Sprintf("title:%s:%x", m.Type, sum[:12])
}

func groupCatalog(records []catalogRecord) []catalogGroup {
	// A unique title/year alias lets an untagged version join its known TMDB
	// group. Conflicting IDs keep their independent identities.
	aliases := make(map[string]string)
	for _, rec := range records {
		if rec.TMDBID <= 0 {
			continue
		}
		alias, id := catalogAlias(rec.Media), catalogID(rec.Media)
		if old, ok := aliases[alias]; !ok || old == id {
			aliases[alias] = id
		} else {
			aliases[alias] = ""
		}
	}
	byID := make(map[string]*catalogGroup)
	seasons := make(map[string]map[int]bool)
	subtitles := make(map[string]map[string]bool)
	for _, rec := range records {
		id := catalogID(rec.Media)
		if rec.TMDBID <= 0 && aliases[catalogAlias(rec.Media)] != "" {
			id = aliases[catalogAlias(rec.Media)]
		}
		group := byID[id]
		if group == nil {
			group = &catalogGroup{CatalogTargets: CatalogTargets{
				Media:   CatalogItem{ID: id, Title: rec.Title, Year: rec.Year, MediaType: rec.Type},
				Seasons: make([]int, 0), Targets: make([]CatalogTarget, 0),
			}}
			byID[id], seasons[id] = group, make(map[int]bool)
			subtitles[id] = make(map[string]bool)
		}
		rec.SubtitleCount = len(rec.Subtitles)
		group.Targets = append(group.Targets, rec.CatalogTarget)
		for _, name := range rec.Subtitles {
			subtitles[id][catalogPathKey(rec.Storage, path.Join(path.Dir(rec.Path), name))] = true
		}
		if rec.Latest > group.latest {
			group.latest = rec.Latest
		}
		if group.Media.Poster == "" {
			group.Media.Poster = rec.Poster
		}
		if rec.Type == "tv" {
			seasons[id][rec.Season] = true
		}
	}
	groups := make([]catalogGroup, 0, len(byID))
	for id, group := range byID {
		group.Media.SubtitleCount = len(subtitles[id])
		for season := range seasons[id] {
			group.Seasons = append(group.Seasons, season)
		}
		sort.Ints(group.Seasons)
		sort.Slice(group.Targets, func(i, j int) bool {
			a, b := group.Targets[i], group.Targets[j]
			if a.Season != b.Season {
				return a.Season < b.Season
			}
			if a.Episode != b.Episode {
				return a.Episode < b.Episode
			}
			return a.Name+"\x00"+a.Storage+"\x00"+a.Path < b.Name+"\x00"+b.Storage+"\x00"+b.Path
		})
		group.Media.TargetCount, group.Media.SeasonCount = len(group.Targets), len(group.Seasons)
		groups = append(groups, *group)
	}
	sort.Slice(groups, func(i, j int) bool {
		if groups[i].latest != groups[j].latest {
			return groups[i].latest > groups[j].latest
		}
		a, b := groups[i].Media, groups[j].Media
		return a.Title+"\x00"+a.Year+"\x00"+a.ID < b.Title+"\x00"+b.Year+"\x00"+b.ID
	})
	return groups
}
