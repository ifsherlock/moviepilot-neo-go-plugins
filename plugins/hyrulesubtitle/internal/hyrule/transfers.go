package hyrule

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"path"
	"strconv"
	"time"

	"github.com/4Nest/moviepilot-neo-go/pkg/pluginsdk"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/contract"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/httpapi"
)

const transferCursor = "subtitle_transfer_cursor"

func (s *Service) catchup(ctx context.Context) (int, error) {
	s.transferMu.Lock()
	defer s.transferMu.Unlock()
	var cursor int64
	if _, err := s.host.KVGet(ctx, transferCursor, &cursor); err != nil {
		return 0, err
	}
	count := 0
	for {
		page, err := s.host.ListTransferHistorySince(ctx, cursor, 100)
		if err != nil {
			return count, err
		}
		for _, entry := range page.Items {
			if entry.ID <= cursor {
				continue
			}
			if entry.Status && s.Enabled() && s.config().AutoSearchOnTransfer {
				media := transferMedia(entry)
				if contract.ValidateMedia(media) == nil {
					if _, err := s.queue.Submit("auto", fmt.Sprintf("transfer:%d", entry.ID), media); err != nil {
						return count, err
					}
					count++
				}
			}
			if err := s.host.KVSet(ctx, transferCursor, entry.ID); err != nil {
				return count, err
			}
			cursor = entry.ID
		}
		if !page.HasMore {
			return count, nil
		}
		if len(page.Items) == 0 {
			return count, fmt.Errorf("整理历史分页没有推进游标")
		}
	}
}

func transferMedia(e pluginsdk.TransferHistoryEntry) contract.Media {
	m := contract.Media{Path: e.DestPath, Storage: e.DestStorage, Title: e.Title, Year: e.Year, Type: e.Type, TMDBID: e.TMDBID, TransferID: e.ID}
	if m.Storage == "" {
		m.Storage = "local"
	}
	if m.Path == "" && e.CloudPath != "" {
		m.Path = e.CloudPath
	}
	if e.StrmPath != "" {
		m.Path = e.StrmPath
		m.Storage = "local"
	}
	m.Season, _ = strconv.Atoi(e.Season)
	m.Episode, _ = strconv.Atoi(e.Episode)
	return m
}

func (s *Service) OnEvent(_ context.Context, event pluginsdk.PluginEvent) error {
	if event.Type != pluginsdk.EventTransferComplete || !s.Enabled() || !s.config().AutoSearchOnTransfer {
		return nil
	}
	key := "event:" + event.PrimaryKey
	if event.PrimaryKey == "" {
		key = ""
	}
	_, err := s.queue.Submit("catchup", key, map[string]any{})
	return err
}
func (s *Service) OnCron(ctx context.Context, id string) error {
	if id == "subhd_renewal" {
		return s.remindSubHD(ctx, time.Now(), 5*time.Second)
	}
	if id != "catchup_transfers" {
		return fmt.Errorf("未知定时任务: %s", id)
	}
	if err := s.cleanSessions(); err != nil {
		return err
	}
	_, err := s.queue.Submit("catchup", "", map[string]any{})
	return err
}
func (s *Service) catchupHTTP(w http.ResponseWriter, r *http.Request) {
	job, err := s.queue.Submit("catchup", "", map[string]any{})
	if err != nil {
		httpapi.Error(w, 409, err)
		return
	}
	httpapi.OK(w, job)
}

func (s *Service) hasChinese(ctx context.Context, media contract.Media) (bool, error) {
	files, err := s.host.ListStorageFiles(ctx, media.Storage, path.Dir(media.Path))
	if err != nil {
		return false, err
	}
	base := path.Base(media.Path)
	base = base[:len(base)-len(path.Ext(base))]
	for _, file := range files {
		if file.IsDir || !subtitleCandidateName(base, file.Name) {
			continue
		}
		if language := detectNameLanguage(file.Name); language {
			return true, nil
		}
	}
	return false, nil
}

func (s *Service) catchupResult(ctx context.Context) (json.RawMessage, error) {
	count, err := s.catchup(ctx)
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]int{"added": count})
}
