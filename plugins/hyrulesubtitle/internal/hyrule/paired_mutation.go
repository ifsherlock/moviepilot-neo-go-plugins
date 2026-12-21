package hyrule

import (
	"context"
	"fmt"
	"os"
	"path"
	"sort"
	"strings"

	"github.com/4Nest/moviepilot-neo-go/pkg/pluginsdk"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/contract"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/host"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/subtitle"
)

type subtitleRename struct{ from, to string }

// mutationGroup reads both halves before changing anything. A text .sub is a
// standalone subtitle even when an unrelated .idx with the same stem exists.
func (s *Service) mutationGroup(ctx context.Context, media contract.Media, file string, entries []pluginsdk.StorageEntry) ([]string, error) {
	var selected *pluginsdk.StorageEntry
	for i := range entries {
		if entries[i].Path == file && !entries[i].IsDir {
			selected = &entries[i]
			break
		}
	}
	if selected == nil {
		return nil, fmt.Errorf("%w: 字幕文件不存在", os.ErrNotExist)
	}
	ext := strings.ToLower(path.Ext(file))
	if ext != ".idx" && ext != ".sub" {
		return []string{file}, nil
	}
	read := func(entry pluginsdk.StorageEntry) (subtitle.Asset, error) {
		data, err := host.Read(ctx, s.host, media.Storage, entry.Path, entry.PickCode, host.MaxSubtitleBytes)
		if err != nil {
			return subtitle.Asset{}, err
		}
		info, err := subtitle.Classify(entry.Path, data)
		if err != nil {
			return subtitle.Asset{}, err
		}
		return subtitle.Asset{Name: entry.Name, OriginalName: entry.Path, Format: info.Format, Content: data, Bitmap: info.Bitmap}, nil
	}
	asset, err := read(*selected)
	if err != nil {
		return nil, err
	}
	if asset.Format != subtitle.VobSubIndex && asset.Format != subtitle.VobSub {
		return []string{file}, nil
	}
	companionExt := ".idx"
	if asset.Format == subtitle.VobSubIndex {
		companionExt = ".sub"
	}
	stem := strings.TrimSuffix(file, path.Ext(file))
	var companions []pluginsdk.StorageEntry
	for _, entry := range entries {
		if !entry.IsDir && strings.EqualFold(path.Ext(entry.Path), companionExt) && strings.EqualFold(strings.TrimSuffix(entry.Path, path.Ext(entry.Path)), stem) {
			companions = append(companions, entry)
		}
	}
	if len(companions) != 1 {
		return nil, fmt.Errorf("%w: %s", subtitle.ErrMissingCompanion, path.Base(file))
	}
	other, err := read(companions[0])
	if err != nil {
		return nil, err
	}
	pair, err := subtitle.PairVobSub([]subtitle.Asset{asset, other})
	if err != nil {
		return nil, err
	}
	if len(pair) != 1 {
		return nil, subtitle.ErrMissingCompanion
	}
	assets := []subtitle.Asset{asset, other}
	return []string{assets[pair[0].Index].OriginalName, assets[pair[0].Data].OriginalName}, nil
}

func defaultSubtitlePath(media contract.Media, file string, enabled bool) string {
	base := strings.TrimSuffix(path.Base(media.Path), path.Ext(media.Path))
	name := path.Base(file)
	ext := path.Ext(name)
	suffix := strings.TrimPrefix(strings.TrimSuffix(name, ext), base)
	var parts []string
	for _, part := range strings.Split(suffix, ".") {
		if part != "" && !strings.EqualFold(part, "default") {
			parts = append(parts, part)
		}
	}
	if enabled {
		parts = append(parts, "default")
	}
	stem := base
	if len(parts) > 0 {
		stem += "." + strings.Join(parts, ".")
	}
	return path.Join(path.Dir(file), stem+ext)
}

func (s *Service) defaultRenamePlan(ctx context.Context, req mutationRequest, entries []pluginsdk.StorageEntry) ([]subtitleRename, error) {
	selected, err := s.mutationGroup(ctx, req.Media, req.Path, entries)
	if err != nil {
		return nil, err
	}
	selection := map[string]bool{}
	for _, file := range selected {
		selection[file] = true
	}
	base := strings.TrimSuffix(path.Base(req.Media.Path), path.Ext(req.Media.Path))
	changes := map[string]string{}
	checked := map[string]bool{}
	for _, file := range selected {
		checked[file] = true
	}
	for _, entry := range entries {
		if entry.IsDir || !subtitleCandidateName(base, entry.Name) {
			continue
		}
		chosen := selection[entry.Path]
		if !chosen && !req.Default {
			continue
		}
		dest := defaultSubtitlePath(req.Media, entry.Path, chosen && req.Default)
		if dest == entry.Path {
			continue
		}
		if !checked[entry.Path] {
			group, e := s.mutationGroup(ctx, req.Media, entry.Path, entries)
			if e != nil {
				return nil, e
			}
			for _, file := range group {
				checked[file] = true
			}
		}
		changes[entry.Path] = dest
	}
	occupied := map[string]bool{}
	for _, entry := range entries {
		occupied[strings.ToLower(path.Clean(entry.Path))] = true
	}
	targets := map[string]bool{}
	plan := make([]subtitleRename, 0, len(changes))
	for from, to := range changes {
		normalized := strings.ToLower(to)
		if occupied[normalized] || targets[normalized] {
			return nil, fmt.Errorf("目标字幕重名，未执行改名: %s", path.Base(to))
		}
		targets[normalized] = true
		plan = append(plan, subtitleRename{from, to})
	}
	sort.Slice(plan, func(i, j int) bool { return plan[i].from < plan[j].from })
	return plan, nil
}
