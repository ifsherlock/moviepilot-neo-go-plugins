package hyrule

import (
	"context"
	"path"
	"sort"
	"strings"

	"github.com/4Nest/moviepilot-neo-go/pkg/pluginsdk"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/contract"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/subtitle"
)

// Match the longest complete media stem, so another episode or edition cannot
// borrow a shorter prefix's subtitles. This only uses the directory already read.
func catalogSubtitleOwner(name string, media map[string][]string) string {
	for stem := name; ; {
		at := strings.LastIndexByte(stem, '.')
		if at < 0 {
			return ""
		}
		stem = stem[:at]
		if len(media[stem]) > 0 && subtitleCandidateName(stem, name) {
			return stem
		}
	}
}

func catalogSubtitleGroups(entries []pluginsdk.StorageEntry) map[string][]string {
	media := make(map[string][]string)
	files := make(map[string]string)
	pairs := make(map[string]uint8)
	for _, entry := range entries {
		if entry.IsDir {
			continue
		}
		name := path.Base(entry.Path)
		if entry.Name != "" {
			name = entry.Name
		}
		if contract.ValidateMedia(contract.Media{Path: entry.Path, Storage: entry.Storage}) == nil {
			stem := strings.TrimSuffix(name, path.Ext(name))
			media[stem] = append(media[stem], entry.Path)
		}
		if subtitle.SupportedExtension(name) {
			files[name] = strings.ToLower(path.Ext(name))
			stem := strings.TrimSuffix(name, path.Ext(name))
			switch files[name] {
			case ".idx":
				pairs[stem] |= 1
			case ".sub":
				pairs[stem] |= 2
			}
		}
	}
	groups := make(map[string][]string)
	for name, ext := range files {
		stem := strings.TrimSuffix(name, path.Ext(name))
		if ext == ".idx" || ext == ".sub" {
			paired := pairs[stem] == 3
			if ext == ".idx" && !paired || ext == ".sub" && paired {
				continue
			}
		}
		for _, file := range media[catalogSubtitleOwner(name, media)] {
			groups[file] = append(groups[file], name)
		}
	}
	for file := range groups {
		sort.Strings(groups[file])
	}
	return groups
}

// inventory uses the same longest-stem association, while retaining both files
// of a bitmap pair so its existing mutation actions can operate on that pair.
func catalogInventory(media contract.Media, entries []pluginsdk.StorageEntry) []pluginsdk.StorageEntry {
	stems := map[string][]string{strings.TrimSuffix(path.Base(media.Path), path.Ext(media.Path)): {media.Path}}
	for _, entry := range entries {
		if !entry.IsDir && contract.ValidateMedia(contract.Media{Path: entry.Path, Storage: entry.Storage}) == nil {
			stem := strings.TrimSuffix(entry.Name, path.Ext(entry.Name))
			stems[stem] = append(stems[stem], entry.Path)
		}
	}
	wanted := strings.TrimSuffix(path.Base(media.Path), path.Ext(media.Path))
	matched := make([]pluginsdk.StorageEntry, 0)
	for _, entry := range entries {
		if !entry.IsDir && subtitle.SupportedExtension(entry.Name) && catalogSubtitleOwner(entry.Name, stems) == wanted {
			matched = append(matched, entry)
		}
	}
	return matched
}

func (s *Service) catalogSubtitlesChanged(media contract.Media) error {
	if provider, ok := s.catalogProvider.(interface {
		SubtitlesChanged(context.Context, contract.Media) error
	}); ok && media.Path != "" {
		return provider.SubtitlesChanged(s.onlineCtx, media)
	}
	if s.catalog == nil || media.Path == "" {
		return nil
	}
	return s.catalog.invalidateDirectory(media.Storage, path.Dir(media.Path))
}
