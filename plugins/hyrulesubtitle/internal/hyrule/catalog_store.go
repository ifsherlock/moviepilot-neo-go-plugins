package hyrule

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/contract"
)

type catalogSnapshot struct {
	Version         int             `json:"version"`
	SubtitleVersion int             `json:"subtitle_version,omitempty"`
	Roots           []catalogRoot   `json:"roots"`
	Cursor          int64           `json:"cursor"`
	UpdatedAt       time.Time       `json:"updated_at"`
	Records         []catalogRecord `json:"records"`
}

func readCatalog(file string) (catalogSnapshot, error) {
	empty := catalogSnapshot{Version: 1, Records: make([]catalogRecord, 0)}
	f, err := os.Open(file) // Only the plugin's own index in its assigned DataDir.
	if errors.Is(err, os.ErrNotExist) {
		return empty, nil
	}
	if err != nil {
		return empty, fmt.Errorf("读取媒体索引: %w", err)
	}
	defer f.Close()
	stat, err := f.Stat()
	if err != nil {
		return empty, err
	}
	if stat.Size() > catalogMaxJSONBytes {
		return empty, fmt.Errorf("媒体索引超过 128MiB")
	}
	var snapshot catalogSnapshot
	decoder := json.NewDecoder(io.LimitReader(f, catalogMaxJSONBytes+1))
	if err := decoder.Decode(&snapshot); err != nil {
		return empty, fmt.Errorf("媒体索引 JSON 损坏: %w", err)
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		return empty, fmt.Errorf("媒体索引包含多余数据")
	}
	if snapshot.Version != 1 || len(snapshot.Records) > catalogMaxTargets {
		return empty, fmt.Errorf("媒体索引版本或条目数无效")
	}
	for i := range snapshot.Records {
		record := &snapshot.Records[i]
		if _, ok := catalogFindRoot(snapshot.Roots, record.Storage, record.Path); !ok {
			return empty, fmt.Errorf("媒体索引目标超出已记录的媒体库根目录")
		}
		if err := contract.ValidateMedia(record.Media); err != nil {
			return empty, err
		}
		record.Poster = catalogPoster(record.Poster)
	}
	return snapshot, nil
}

func writeCatalog(ctx context.Context, file string, snapshot catalogSnapshot) (err error) {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(file), ".catalog-*.json")
	if err != nil {
		return err
	}
	temporary := f.Name()
	defer func() {
		// A failed write must never replace the previous complete index.
		if removeErr := os.Remove(temporary); removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
			err = errors.Join(err, removeErr)
		}
	}()
	encodeErr := json.NewEncoder(f).Encode(snapshot)
	err = errors.Join(encodeErr, f.Sync(), f.Close())
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return os.Rename(temporary, file)
}
