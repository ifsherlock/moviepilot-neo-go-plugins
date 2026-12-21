package hyrule

import (
	"context"
	"fmt"
	"path"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/4Nest/moviepilot-neo-go/pkg/pluginsdk"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/contract"
)

type catalogBuilder struct {
	host        catalogBridge
	roots       []catalogRoot
	history     map[string]contract.Media
	latest      map[string]int64
	records     map[string]catalogRecord
	directories map[string][]pluginsdk.StorageEntry
	nfos        map[string]catalogNFO
	shows       map[string]catalogNFO
	visited     map[string]bool
	entryCount  int
}

func rebuildCatalog(ctx context.Context, bridge catalogBridge, file string) (catalogSnapshot, error) {
	mappings, err := bridge.ListDirectories(ctx)
	if err != nil {
		return catalogSnapshot{}, fmt.Errorf("读取媒体库目录: %w", err)
	}
	roots, err := catalogRoots(mappings)
	if err != nil {
		return catalogSnapshot{}, err
	}
	previous, err := readCatalog(file)
	if err != nil {
		return catalogSnapshot{}, err
	}
	b := &catalogBuilder{host: bridge, roots: roots, history: make(map[string]contract.Media), latest: make(map[string]int64),
		records: make(map[string]catalogRecord), directories: make(map[string][]pluginsdk.StorageEntry), nfos: make(map[string]catalogNFO), shows: make(map[string]catalogNFO), visited: make(map[string]bool)}
	cursor := previous.Cursor
	if !slices.Equal(previous.Roots, roots) {
		cursor = 0
	}
	for _, record := range previous.Records {
		if _, ok := catalogFindRoot(roots, record.Storage, record.Path); ok && record.TransferID > 0 {
			key := catalogPathKey(record.Storage, record.Path)
			b.history[key], b.latest[key] = record.Media, record.Latest
		}
	}
	if len(roots) > 0 {
		cursor, err = b.historySince(ctx, cursor)
		if err != nil {
			return catalogSnapshot{}, err
		}
		if err := b.visitHistory(ctx); err != nil {
			return catalogSnapshot{}, err
		}
	}
	for _, root := range roots {
		if err := b.walk(ctx, root); err != nil {
			return catalogSnapshot{}, err
		}
	}
	records := make([]catalogRecord, 0, len(b.records))
	for _, record := range b.records {
		records = append(records, record)
	}
	sort.Slice(records, func(i, j int) bool {
		return catalogPathKey(records[i].Storage, records[i].Path) < catalogPathKey(records[j].Storage, records[j].Path)
	})
	snapshot := catalogSnapshot{Version: 1, SubtitleVersion: 1, Roots: roots, Cursor: cursor, UpdatedAt: time.Now().UTC(), Records: records}
	if err := writeCatalog(ctx, file, snapshot); err != nil {
		return catalogSnapshot{}, fmt.Errorf("保存媒体索引: %w", err)
	}
	return snapshot, nil
}

func catalogParent(file string) string { return path.Dir(file) }

func (b *catalogBuilder) readDir(ctx context.Context, root catalogRoot, dir string) ([]pluginsdk.StorageEntry, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	key := catalogPathKey(root.Storage, dir)
	if dir != root.Path && catalogRelativeDepth(root.Path, dir) > catalogMaxDepth {
		return nil, fmt.Errorf("媒体目录超过 %d 层", catalogMaxDepth)
	}
	if entries, ok := b.directories[key]; ok {
		return entries, nil
	}
	if len(b.directories) >= catalogMaxDirectories {
		return nil, fmt.Errorf("媒体目录超过 %d", catalogMaxDirectories)
	}
	entries, err := b.host.ListStorageFiles(ctx, root.Storage, dir)
	if err != nil {
		return nil, fmt.Errorf("读取媒体目录 %s: %w", dir, err)
	}
	b.entryCount += len(entries)
	if b.entryCount > catalogMaxEntries {
		return nil, fmt.Errorf("媒体目录成员超过 %d", catalogMaxEntries)
	}
	for i := range entries {
		entry := &entries[i]
		raw := entry.Path
		if raw == "" && entry.Name != "" && path.Base(entry.Name) == entry.Name {
			raw = path.Join(dir, entry.Name)
		}
		clean, err := catalogPath(raw)
		if err != nil || !catalogWithin(clean, root.Path) || path.Dir(clean) != dir || entry.Storage != "" && entry.Storage != root.Storage {
			return nil, fmt.Errorf("媒体目录返回了根目录外或非直接成员: %s", raw)
		}
		entry.Path, entry.Storage, entry.Name = clean, root.Storage, path.Base(clean)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name < entries[j].Name })
	b.directories[key] = entries
	return entries, nil
}

func (b *catalogBuilder) visit(ctx context.Context, root catalogRoot, dir string) error {
	key := catalogPathKey(root.Storage, dir)
	if b.visited[key] {
		return nil
	}
	entries, err := b.readDir(ctx, root, dir)
	if err != nil {
		return err
	}
	show, err := b.showMetadata(ctx, root, dir)
	if err != nil {
		return err
	}
	subtitles := catalogSubtitleGroups(entries)
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		m := inferCatalogMedia(entry, root)
		if entry.IsDir || contract.ValidateMedia(m) != nil {
			continue
		}
		key := catalogPathKey(root.Storage, entry.Path)
		m = mergeCatalogHistory(m, b.history[key])
		poster, err := b.enrich(ctx, root, entries, &m, show, b.history[key].Title == "")
		if err != nil {
			return err
		}
		latest := b.latest[key]
		if entry.ModTime > latest {
			latest = entry.ModTime
		}
		b.records[key] = catalogRecord{CatalogTarget: CatalogTarget{Media: m, Name: entry.Name, Size: entry.Size}, Poster: poster, Latest: latest, Subtitles: subtitles[entry.Path]}
		if len(b.records) > catalogMaxTargets {
			return fmt.Errorf("媒体目标超过 %d", catalogMaxTargets)
		}
	}
	b.visited[catalogPathKey(root.Storage, dir)] = true
	return nil
}

func mergeCatalogHistory(media, history contract.Media) contract.Media {
	if history.TransferID == 0 {
		return media
	}
	media.TransferID = history.TransferID
	if history.Title != "" {
		media.Title = history.Title
	}
	if history.Year != "" {
		media.Year = history.Year
	}
	if history.Type != "" {
		media.Type = history.Type
	}
	if history.TMDBID > 0 {
		media.TMDBID = history.TMDBID
	}
	if history.Season > 0 {
		media.Season = history.Season
	}
	if history.Episode > 0 {
		media.Episode = history.Episode
	}
	return media
}

func (b *catalogBuilder) walk(ctx context.Context, root catalogRoot) error {
	type frame struct {
		dir     string
		entries []pluginsdk.StorageEntry
		next    int
	}
	// Depth-first frames bound pending work by path depth, even for a library
	// root with tens of thousands of children. No recursive calls or goroutines.
	stack := []frame{{dir: root.Path}}
	walked := make(map[string]bool)
	for len(stack) > 0 {
		current := &stack[len(stack)-1]
		if current.entries == nil {
			if err := b.visit(ctx, root, current.dir); err != nil {
				return err
			}
			entries, err := b.readDir(ctx, root, current.dir)
			if err != nil {
				return err
			}
			current.entries = entries
			walked[current.dir] = true
		}
		if current.next >= len(current.entries) {
			stack = stack[:len(stack)-1]
			continue
		}
		entry := current.entries[current.next]
		current.next++
		if !entry.IsDir || walked[entry.Path] {
			continue
		}
		if len(stack) >= catalogMaxDepth+1 {
			return fmt.Errorf("媒体目录超过 %d 层", catalogMaxDepth)
		}
		// A more specific root supplies its own type and boundary.
		childRoot, _ := catalogFindRoot(b.roots, root.Storage, entry.Path)
		if childRoot.Path != root.Path {
			continue
		}
		stack = append(stack, frame{dir: entry.Path})
	}
	return nil
}

func catalogRelativeDepth(root, file string) int {
	return len(strings.Split(strings.TrimPrefix(strings.TrimPrefix(file, root), "/"), "/"))
}
