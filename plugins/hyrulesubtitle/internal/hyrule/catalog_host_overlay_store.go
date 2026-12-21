package hyrule

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/contract"
)

func openCatalogSubtitleOverlay(ctx context.Context, dir string) (*catalogSubtitleOverlay, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	o := &catalogSubtitleOverlay{file: filepath.Join(dir, "catalog-subtitles.json"), gate: make(chan struct{}, 1)}
	f, err := os.Open(o.file)
	if err == nil {
		defer f.Close()
		var state catalogSubtitleState
		decoder := json.NewDecoder(io.LimitReader(f, catalogMaxJSONBytes+1))
		if err := decoder.Decode(&state); err != nil {
			return nil, fmt.Errorf("读取字幕标记: %w", err)
		}
		if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("字幕标记包含多余或超长数据")
		}
		if state.Version != 1 || len(state.Files) > catalogMaxTargets {
			return nil, fmt.Errorf("字幕标记版本或条目数无效")
		}
		o.files = state.Files
		for key, file := range o.files {
			if err := contract.ValidateMedia(contract.Media{Path: file.Path, Storage: file.Storage}); err != nil {
				return nil, fmt.Errorf("字幕标记路径无效: %w", err)
			}
			if key != catalogPathKey(file.Storage, file.Path) {
				return nil, fmt.Errorf("字幕标记文件键无效")
			}
		}
		return o, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("打开字幕标记: %w", err)
	}
	// One-time projection only. Legacy titles/targets never populate host responses.
	legacy, err := readCatalog(filepath.Join(dir, "catalog.json"))
	if err != nil {
		return nil, fmt.Errorf("迁移旧字幕标记: %w", err)
	}
	o.files = make(map[string]catalogSubtitleFile)
	for _, record := range legacy.Records {
		file := overlayMediaFile(record.Media)
		file.Subtitles = record.Subtitles
		if file.MediaID == "" {
			file.LegacyAlias = catalogAlias(record.Media)
		}
		o.files[catalogPathKey(file.Storage, file.Path)] = file
	}
	if err := saveCatalogSubtitleState(ctx, o.file, catalogSubtitleState{Version: 1, Files: o.files}); err != nil {
		return nil, err
	}
	return o, nil
}

func saveCatalogSubtitleState(ctx context.Context, file string, state catalogSubtitleState) (err error) {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(file), ".catalog-subtitles-*.json")
	if err != nil {
		return err
	}
	defer func() {
		if removeErr := os.Remove(f.Name()); removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
			err = errors.Join(err, removeErr)
		}
	}()
	encodeErr := json.NewEncoder(f).Encode(state)
	if err := errors.Join(encodeErr, f.Sync(), f.Close()); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return os.Rename(f.Name(), file)
}
