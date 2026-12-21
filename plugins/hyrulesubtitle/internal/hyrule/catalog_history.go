package hyrule

import (
	"context"
	"fmt"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/4Nest/moviepilot-neo-go/pkg/pluginsdk"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/contract"
)

func (b *catalogBuilder) historySince(ctx context.Context, cursor int64) (int64, error) {
	const pageSize, maxPages = 200, 1000
	for pageNumber := 0; pageNumber < maxPages; pageNumber++ {
		if err := ctx.Err(); err != nil {
			return cursor, err
		}
		page, err := b.host.ListTransferHistorySince(ctx, cursor, pageSize)
		if err != nil {
			return cursor, fmt.Errorf("读取整理历史: %w", err)
		}
		if page == nil {
			return cursor, fmt.Errorf("整理历史响应为空")
		}
		next := cursor
		for _, entry := range page.Items {
			if entry.ID <= cursor {
				continue
			}
			if entry.ID > next {
				next = entry.ID
			}
			media, ok := b.historyMedia(entry)
			if !ok {
				continue
			}
			key := catalogPathKey(media.Storage, media.Path)
			if media.TransferID > b.history[key].TransferID {
				b.history[key] = media
				b.latest[key] = catalogHistoryDate(entry)
			}
			if len(b.history) > catalogMaxTargets {
				return cursor, fmt.Errorf("整理历史目标超过 %d", catalogMaxTargets)
			}
		}
		if page.HasMore && next <= cursor {
			return cursor, fmt.Errorf("整理历史分页没有推进游标")
		}
		cursor = next
		if !page.HasMore {
			return cursor, nil
		}
	}
	return cursor, fmt.Errorf("整理历史超过 %d 页，已停止刷新并保留原索引", maxPages)
}

func (b *catalogBuilder) historyMedia(entry pluginsdk.TransferHistoryEntry) (contract.Media, bool) {
	if !entry.Status {
		return contract.Media{}, false
	}
	media := transferMedia(entry)
	candidates := []struct{ storage, file string }{
		{"local", entry.StrmPath}, {entry.DestStorage, entry.DestPath}, {entry.DestStorage, entry.CloudPath},
	}
	for _, candidate := range candidates {
		root, ok := catalogFindRoot(b.roots, candidate.storage, candidate.file)
		if !ok {
			continue
		}
		media.Path, media.Storage = path.Clean(candidate.file), root.Storage
		media.Type = catalogMediaType(media.Type)
		media.Season, media.Episode = catalogNumber(entry.Season), catalogNumber(entry.Episode)
		if err := contract.ValidateMedia(media); err == nil {
			return media, true
		}
	}
	return contract.Media{}, false
}

func catalogHistoryDate(entry pluginsdk.TransferHistoryEntry) int64 {
	for _, layout := range []string{time.RFC3339, time.DateTime, time.DateOnly} {
		if parsed, err := time.Parse(layout, entry.Date); err == nil {
			return parsed.Unix()
		}
	}
	return entry.ID
}

func (b *catalogBuilder) visitHistory(ctx context.Context) error {
	items := make([]contract.Media, 0, len(b.history))
	for _, media := range b.history {
		items = append(items, media)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].TransferID > items[j].TransferID })
	for _, media := range items {
		root, ok := catalogFindRoot(b.roots, media.Storage, media.Path)
		if !ok {
			continue
		}
		exists, err := b.directoryExists(ctx, root, catalogParent(media.Path))
		if err != nil {
			return err
		}
		if !exists {
			continue
		}
		if err := b.visit(ctx, root, catalogParent(media.Path)); err != nil {
			return err
		}
	}
	return nil
}

func (b *catalogBuilder) directoryExists(ctx context.Context, root catalogRoot, dir string) (bool, error) {
	if dir == root.Path {
		return true, nil
	}
	relative := strings.TrimPrefix(strings.TrimPrefix(dir, root.Path), "/")
	parts := strings.Split(relative, "/")
	if len(parts) > catalogMaxDepth {
		return false, fmt.Errorf("整理历史目录超过 %d 层", catalogMaxDepth)
	}
	current := root.Path
	for _, part := range parts {
		entries, err := b.readDir(ctx, root, current)
		if err != nil {
			return false, err
		}
		child := path.Join(current, part)
		found := false
		for _, entry := range entries {
			if entry.IsDir && entry.Path == child {
				found = true
				break
			}
		}
		if !found {
			return false, nil
		}
		current = child
	}
	return true, nil
}
