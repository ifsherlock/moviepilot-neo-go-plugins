package hyrule

import (
	"context"
	"fmt"
	"strings"

	"github.com/4Nest/moviepilot-neo-go/pkg/pluginsdk"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/host"
)

func (s *Service) refreshWrites(ctx context.Context, records []host.WriteRecord) []string {
	if !s.config().AutoRefresh {
		return nil
	}
	changed := false
	for _, rec := range records {
		if rec.State == "written" || rec.State == "restored" {
			changed = true
			break
		}
	}
	if !changed {
		return nil
	}
	servers, err := s.host.ListEmbyServers(ctx)
	if err != nil {
		return []string{"字幕已写入，读取媒体服务器失败: " + err.Error()}
	}
	if len(servers) == 0 {
		return []string{"字幕已写入；宿主尚未配置Emby服务器"}
	}
	var warnings []string
	for _, server := range servers {
		if err := s.refreshServer(ctx, server.Name); err != nil {
			warnings = append(warnings, fmt.Sprintf("%s刷新失败: %s", server.Name, err))
		}
	}
	return warnings
}

func (s *Service) refreshServer(ctx context.Context, server string) error {
	for _, task := range []string{"ScanExternalTrackTask", "ScanExternalSubtitleTask"} {
		res, err := s.host.RefreshMediaServer(ctx, pluginsdk.MediaServerRefreshRequest{Server: server, Mode: pluginsdk.RefreshModeScheduledTask, TaskName: task})
		if err == nil && res.Success {
			return nil
		}
		message := ""
		if err != nil {
			message = err.Error()
		} else {
			message = res.Message
		}
		if !missingTask(message) {
			return fmt.Errorf("%s", message)
		}
	}
	res, err := s.host.RefreshMediaServer(ctx, pluginsdk.MediaServerRefreshRequest{Server: server, Mode: pluginsdk.RefreshModeLibrary})
	if err != nil {
		return err
	}
	if !res.Success {
		return fmt.Errorf("%s", res.Message)
	}
	return nil
}

func missingTask(message string) bool {
	m := strings.ToLower(message)
	return (strings.Contains(m, "task") || strings.Contains(m, "任务")) && (strings.Contains(m, "not found") || strings.Contains(m, "不存在") || strings.Contains(m, "未找到"))
}
