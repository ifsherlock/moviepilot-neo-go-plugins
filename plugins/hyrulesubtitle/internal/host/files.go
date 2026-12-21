// Package host adapts the official host bridge to subtitle operations.
package host

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"path"
	"strings"

	"github.com/4Nest/moviepilot-neo-go/pkg/pluginsdk"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/contract"
)

const MaxSubtitleBytes int64 = 50 << 20

type Storage interface {
	ReadStorageStream(context.Context, string, string, string, string) (*http.Response, error)
	ListStorageFiles(context.Context, string, string) ([]pluginsdk.StorageEntry, error)
	WriteStorageFile(context.Context, string, string, string, []byte, bool) (*pluginsdk.StorageWriteResponse, error)
}

func Read(ctx context.Context, storage Storage, kind, file, pickCode string, limit int64) ([]byte, error) {
	resp, err := storage.ReadStorageStream(ctx, kind, file, pickCode, "")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, fmt.Errorf("读取文件 HTTP %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, fmt.Errorf("文件超过大小限制 %d MiB", limit>>20)
	}
	return b, nil
}

func Write(ctx context.Context, client Storage, m contract.Media, dest string, data []byte, overwrite bool) error {
	target := pluginsdk.StorageWriteTargetLibraryLocal
	if strings.EqualFold(path.Ext(m.Path), ".strm") {
		target = pluginsdk.StorageWriteTargetStrmDir
	} else if m.Storage != "" && m.Storage != "local" {
		target = pluginsdk.StorageWriteTargetCloud
	}
	result, err := client.WriteStorageFile(ctx, target, m.Storage, dest, data, overwrite)
	if err != nil {
		return err
	}
	if !result.Success {
		return fmt.Errorf("字幕写入失败: %s", result.Message)
	}
	return nil
}

func Find(ctx context.Context, storage Storage, kind, file string) (*pluginsdk.StorageEntry, error) {
	entries, err := storage.ListStorageFiles(ctx, kind, path.Dir(file))
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		if !entry.IsDir && path.Clean(entry.Path) == path.Clean(file) {
			return &entry, nil
		}
	}
	return nil, nil
}
