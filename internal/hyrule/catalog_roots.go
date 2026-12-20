package hyrule

import (
	"fmt"
	"path"
	"sort"
	"strings"

	"github.com/4Nest/moviepilot-neo-go/pkg/pluginsdk"
)

const (
	catalogMaxDepth       = 16
	catalogMaxDirectories = 20000
	catalogMaxEntries     = 200000
	catalogMaxTargets     = 100000
	catalogMaxNFOBytes    = 1 << 20
	catalogMaxJSONBytes   = 128 << 20
)

type catalogRoot struct {
	Storage string `json:"storage"`
	Path    string `json:"path"`
	Kind    string `json:"kind,omitempty"`
}

func catalogStorage(storage string) string {
	if storage == "" {
		return "local"
	}
	return storage
}

func catalogPath(raw string) (string, error) {
	if !strings.HasPrefix(raw, "/") || strings.ContainsAny(raw, "\\\x00\r\n") {
		return "", fmt.Errorf("媒体索引路径必须是存储内绝对路径")
	}
	for _, part := range strings.Split(raw, "/") {
		if part == ".." {
			return "", fmt.Errorf("媒体索引路径包含上级目录")
		}
	}
	return path.Clean(raw), nil
}

func catalogWithin(file, root string) bool {
	return file == root || strings.HasPrefix(file, strings.TrimSuffix(root, "/")+"/")
}

func catalogPathKey(storage, file string) string { return catalogStorage(storage) + "\x00" + file }

func catalogRoots(mappings []pluginsdk.DirectoryMapping) ([]catalogRoot, error) {
	var roots []catalogRoot
	seen := make(map[string]bool)
	add := func(storage, raw, kind string) error {
		if raw == "" {
			return nil
		}
		clean, err := catalogPath(raw)
		if err != nil {
			return fmt.Errorf("媒体库根目录无效: %w", err)
		}
		storage = catalogStorage(storage)
		key := catalogPathKey(storage, clean)
		if !seen[key] {
			roots = append(roots, catalogRoot{Storage: storage, Path: clean, Kind: catalogMediaType(kind)})
			seen[key] = true
		}
		return nil
	}
	for _, mapping := range mappings {
		storage := mapping.LibraryStorage
		if storage == "" {
			storage = mapping.Storage
		}
		if err := add(storage, mapping.LibraryPath, mapping.MediaType); err != nil {
			return nil, err
		}
		if err := add("local", mapping.StrmPath, mapping.MediaType); err != nil {
			return nil, err
		}
	}
	// More specific mappings supply the type when library roots overlap.
	sort.Slice(roots, func(i, j int) bool {
		if len(roots[i].Path) != len(roots[j].Path) {
			return len(roots[i].Path) > len(roots[j].Path)
		}
		return catalogPathKey(roots[i].Storage, roots[i].Path) < catalogPathKey(roots[j].Storage, roots[j].Path)
	})
	return roots, nil
}

func catalogFindRoot(roots []catalogRoot, storage, file string) (catalogRoot, bool) {
	clean, err := catalogPath(file)
	if err != nil {
		return catalogRoot{}, false
	}
	for _, root := range roots {
		if root.Storage == catalogStorage(storage) && catalogWithin(clean, root.Path) {
			return root, true
		}
	}
	return catalogRoot{}, false
}
