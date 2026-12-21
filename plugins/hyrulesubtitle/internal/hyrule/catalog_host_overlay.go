package hyrule

import (
	"context"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"sync"

	"github.com/4Nest/moviepilot-neo-go/pkg/pluginsdk"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/contract"
)

// This store contains subtitle observations only. Its paths never supply catalog
// works, targets or authorization; those are always read from the host SDK.
type catalogSubtitleFile struct {
	Storage     string   `json:"storage"`
	Path        string   `json:"path"`
	MediaID     string   `json:"media_id,omitempty"`
	LegacyAlias string   `json:"legacy_alias,omitempty"`
	Subtitles   []string `json:"subtitles,omitempty"`
	Problem     string   `json:"problem,omitempty"`
}

type catalogSubtitleState struct {
	Version int                            `json:"version"`
	Files   map[string]catalogSubtitleFile `json:"files"`
}

type catalogSubtitleOverlay struct {
	mu      sync.Mutex
	gate    chan struct{}
	file    string
	files   map[string]catalogSubtitleFile
	problem string
}

func (o *catalogSubtitleOverlay) withGate(ctx context.Context, work func() error) error {
	select {
	case o.gate <- struct{}{}:
		defer func() { <-o.gate }()
	case <-ctx.Done():
		return ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return work()
}

func (o *catalogSubtitleOverlay) edit(ctx context.Context, change func(map[string]catalogSubtitleFile)) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	next := make(map[string]catalogSubtitleFile, len(o.files))
	for key, file := range o.files {
		next[key] = file
	}
	change(next)
	if err := saveCatalogSubtitleState(ctx, o.file, catalogSubtitleState{Version: 1, Files: next}); err != nil {
		o.problem = "字幕标记持久化失败: " + err.Error()
		return err
	}
	o.files, o.problem = next, ""
	return nil
}

func (o *catalogSubtitleOverlay) counts(items []pluginsdk.LibraryMediaItem) (map[string]int, string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	byID, aliases := make(map[string]bool), make(map[string]string)
	for _, item := range items {
		byID[item.MediaID] = true
		if item.TMDBID == 0 {
			aliases[catalogAlias(contract.Media{Type: item.Type, Title: item.Title, Year: item.Year})] = item.MediaID
		}
	}
	seen := make(map[string]map[string]bool)
	problems := make(map[string]bool)
	if o.problem != "" {
		problems[o.problem] = true
	}
	for _, file := range o.files {
		id := file.MediaID
		if id == "" {
			id = aliases[file.LegacyAlias]
		}
		if !byID[id] {
			continue
		}
		if file.Problem != "" {
			problems[file.Problem] = true
		}
		if seen[id] == nil {
			seen[id] = make(map[string]bool)
		}
		for _, subtitle := range file.Subtitles {
			seen[id][catalogPathKey(file.Storage, path.Join(path.Dir(file.Path), subtitle))] = true
		}
	}
	counts := make(map[string]int, len(items))
	for id, names := range seen {
		counts[id] = len(names)
	}
	messages := make([]string, 0, len(problems))
	for problem := range problems {
		messages = append(messages, problem)
	}
	slices.Sort(messages)
	return counts, strings.Join(messages, "; ")
}

func (o *catalogSubtitleOverlay) replaceTargets(ctx context.Context, id string, targets []CatalogTarget, groups map[string]map[string][]string) error {
	return o.edit(ctx, func(files map[string]catalogSubtitleFile) {
		wanted := make(map[string]bool, len(targets))
		for _, target := range targets {
			key := catalogPathKey(target.Storage, target.Path)
			wanted[key] = true
			files[key] = catalogSubtitleFile{Storage: catalogStorage(target.Storage), Path: target.Path, MediaID: id}
		}
		for key, file := range files {
			if file.MediaID == id && !wanted[key] {
				delete(files, key)
				continue
			}
			if directory, ok := groups[catalogPathKey(file.Storage, path.Dir(file.Path))]; ok {
				file.Subtitles, file.Problem = slices.Clone(directory[file.Path]), ""
				files[key] = file
			}
		}
	})
}

func overlayMediaFile(media contract.Media) catalogSubtitleFile {
	file := catalogSubtitleFile{Storage: catalogStorage(media.Storage), Path: media.Path}
	if media.TMDBID > 0 && (media.Type == "movie" || media.Type == "tv") {
		file.MediaID = fmt.Sprintf("tmdb:%s:%d", media.Type, media.TMDBID)
	}
	return file
}

func (o *catalogSubtitleOverlay) replaceDirectory(ctx context.Context, media contract.Media, groups map[string][]string) error {
	return o.edit(ctx, func(files map[string]catalogSubtitleFile) {
		key := catalogPathKey(media.Storage, media.Path)
		if _, ok := files[key]; !ok {
			files[key] = overlayMediaFile(media)
		}
		for key, file := range files {
			if file.Storage == catalogStorage(media.Storage) && path.Dir(file.Path) == path.Dir(media.Path) {
				file.Subtitles, file.Problem = slices.Clone(groups[file.Path]), ""
				files[key] = file
			}
		}
	})
}

func (o *catalogSubtitleOverlay) directoryFailed(ctx context.Context, media contract.Media, problem error) error {
	err := o.edit(ctx, func(files map[string]catalogSubtitleFile) {
		key := catalogPathKey(media.Storage, media.Path)
		if _, ok := files[key]; !ok {
			files[key] = overlayMediaFile(media)
		}
		for key, file := range files {
			if file.Storage == catalogStorage(media.Storage) && path.Dir(file.Path) == path.Dir(media.Path) {
				file.Problem = problem.Error()
				files[key] = file
			}
		}
	})
	return errors.Join(problem, err)
}
