package hyrule

import (
	"context"
	"fmt"
	"path"
	"slices"
	"sort"
	"time"

	"github.com/4Nest/moviepilot-neo-go/pkg/pluginsdk"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/contract"
)

func (p *hostCatalogProvider) allTargets(ctx context.Context, id string) ([]pluginsdk.LibraryTargetItem, error) {
	items := make([]pluginsdk.LibraryTargetItem, 0)
	seen := make(map[string]bool)
	for page := 1; ; page++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		res, err := p.host.ListLibraryTargets(ctx, pluginsdk.LibraryTargetQuery{MediaID: id, Page: page, PageSize: 200})
		if err != nil {
			return nil, fmt.Errorf("读取宿主文件目标: %w", err)
		}
		if res == nil || res.HasMore && len(res.Items) == 0 {
			return nil, fmt.Errorf("宿主文件目标分页无效")
		}
		added := 0
		for _, item := range res.Items {
			if item.FileID == "" {
				return nil, fmt.Errorf("宿主文件目标缺少 file_id")
			}
			if !seen[item.FileID] {
				seen[item.FileID] = true
				items = append(items, item)
				added++
			}
		}
		if !res.HasMore {
			return items, nil
		}
		if added == 0 {
			return nil, fmt.Errorf("宿主文件目标分页未前进")
		}
	}
}

func (p *hostCatalogProvider) Targets(ctx context.Context, id string) (CatalogTargets, bool, error) {
	items, err := p.allTargets(ctx, id)
	if err != nil || len(items) == 0 {
		return CatalogTargets{}, false, err
	}
	summary, found, err := p.findSummary(ctx, id)
	if err != nil || !found {
		return CatalogTargets{}, false, err
	}
	result := CatalogTargets{Targets: make([]CatalogTarget, 0, len(items)), Seasons: make([]int, 0)}
	seasons := make(map[int]bool)
	for _, item := range items {
		media := contract.Media{Path: item.Path, Storage: item.Storage, PickCode: item.PickCode,
			Title: summary.Title, Year: summary.Year, Type: summary.Type, TMDBID: summary.TMDBID, TransferID: item.TransferID}
		if item.Season != nil {
			media.Season = *item.Season
			seasons[*item.Season] = true
		}
		if item.Episode != nil {
			media.Episode = *item.Episode
		}
		if err := contract.ValidateMedia(media); err != nil {
			return CatalogTargets{}, false, fmt.Errorf("宿主文件目标无效: %w", err)
		}
		result.Targets = append(result.Targets, CatalogTarget{Media: media, Size: item.Size, Name: item.FileName})
	}
	for season := range seasons {
		result.Seasons = append(result.Seasons, season)
	}
	sort.Ints(result.Seasons)
	if err := p.syncTargetSubtitles(ctx, id, result.Targets); err != nil {
		return CatalogTargets{}, false, err
	}
	poster, err := p.resolvePoster(ctx, summary)
	if err != nil {
		return CatalogTargets{}, false, err
	}
	counts, _ := p.overlay.counts([]pluginsdk.LibraryMediaItem{summary})
	result.Media = hostCatalogItem(summary, poster, counts[id])
	result.Media.TargetCount, result.Media.SeasonCount = len(result.Targets), len(result.Seasons)
	return result, true, nil
}

func (p *hostCatalogProvider) syncTargetSubtitles(ctx context.Context, id string, targets []CatalogTarget) error {
	return p.overlay.withGate(ctx, func() error {
		dirs := make(map[string]catalogDirectory)
		for _, target := range targets {
			dir := catalogDirectory{Storage: catalogStorage(target.Storage), Path: path.Dir(target.Path)}
			dirs[catalogPathKey(dir.Storage, dir.Path)] = dir
		}
		keys := make([]string, 0, len(dirs))
		for key := range dirs {
			keys = append(keys, key)
		}
		slices.Sort(keys)
		groups := make(map[string]map[string][]string)
		for _, key := range keys {
			dir := dirs[key]
			entries, err := p.host.ListStorageFiles(ctx, dir.Storage, dir.Path)
			if err != nil {
				return fmt.Errorf("读取目标目录字幕: %w", err)
			}
			groups[key] = catalogSubtitleGroups(entries)
		}
		for i, target := range targets {
			directory := groups[catalogPathKey(target.Storage, path.Dir(target.Path))]
			targets[i].SubtitleCount = len(directory[target.Path])
		}
		return p.overlay.replaceTargets(ctx, id, targets, groups)
	})
}

// SubtitlesChanged is called by the existing writer/delete/restore/rename boundary.
// A single authorized directory read updates badges without scheduling a library scan.
func (p *hostCatalogProvider) SubtitlesChanged(ctx context.Context, media contract.Media) error {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	return p.overlay.withGate(ctx, func() error {
		entries, err := p.host.ListStorageFiles(ctx, catalogStorage(media.Storage), path.Dir(media.Path))
		if err != nil {
			problem := fmt.Errorf("字幕已变更，读取目录更新标记失败: %w", err)
			return p.overlay.directoryFailed(ctx, media, problem)
		}
		return p.overlay.replaceDirectory(ctx, media, catalogSubtitleGroups(entries))
	})
}
