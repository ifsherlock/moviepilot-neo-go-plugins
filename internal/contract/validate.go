package contract

import (
	"fmt"
	"path"
	"strings"
)

// ValidateMedia rejects ambiguous input before the host applies its root policy.
func ValidateMedia(m Media) error {
	if !strings.HasPrefix(m.Path, "/") || strings.ContainsAny(m.Path, "\\\x00\r\n") {
		return fmt.Errorf("媒体路径必须是存储内的绝对路径")
	}
	for _, part := range strings.Split(m.Path, "/") {
		if part == ".." {
			return fmt.Errorf("媒体路径不能包含上级目录")
		}
	}
	switch strings.ToLower(path.Ext(m.Path)) {
	case ".mkv", ".mp4", ".avi", ".mov", ".m4v", ".ts", ".m2ts", ".wmv", ".webm", ".flv", ".strm":
		return nil
	default:
		return fmt.Errorf("不支持的媒体文件类型: %s", path.Ext(m.Path))
	}
}
