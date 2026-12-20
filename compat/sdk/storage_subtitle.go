package pluginsdk

import (
	"context"
	"fmt"
	"net/http"
)

// StorageDeleteRequest 仅删除本地媒体库或 STRM 根内的单个字幕文件。
type StorageDeleteRequest struct {
	Target string `json:"target"` // library_local | strm_dir
	Path   string `json:"path"`
}

// StorageRenameRequest 仅在同一授权根内更改字幕文件名，不覆盖已有文件。
type StorageRenameRequest struct {
	Target  string `json:"target"` // library_local | strm_dir
	Path    string `json:"path"`
	NewPath string `json:"new_path"`
}

// StorageMutationResponse 返回字幕删除或改名的实际路径。
type StorageMutationResponse struct {
	Success bool   `json:"success"`
	Target  string `json:"target"`
	Path    string `json:"path"`
	NewPath string `json:"new_path,omitempty"`
	Message string `json:"message,omitempty"`
}

// DeleteStorageFile 使用 storage:write 删除字幕；媒体、目录与符号链接均被宿主拒绝。
func (c *HostClient) DeleteStorageFile(ctx context.Context, req StorageDeleteRequest) (*StorageMutationResponse, error) {
	return c.mutateStorageSubtitle(ctx, "delete", req)
}

// RenameStorageFile 使用 storage:write 更改字幕默认标记等文件名，目标必须不存在且保留字幕格式。
func (c *HostClient) RenameStorageFile(ctx context.Context, req StorageRenameRequest) (*StorageMutationResponse, error) {
	return c.mutateStorageSubtitle(ctx, "rename", req)
}

func (c *HostClient) mutateStorageSubtitle(ctx context.Context, action string, req any) (*StorageMutationResponse, error) {
	if c == nil {
		return nil, fmt.Errorf("宿主客户端未初始化")
	}
	var out StorageMutationResponse
	if err := c.doJSON(ctx, http.MethodPost, "/host/v1/storage/"+action, req, &out); err != nil {
		return nil, err
	}
	if !out.Success {
		return nil, fmt.Errorf("字幕 %s 失败: %s", action, out.Message)
	}
	return &out, nil
}
