package aisubtitle

import (
	"context"
	"encoding/json"
	"fmt"
	"path"
	"strconv"
	"strings"

	"github.com/4Nest/moviepilot-neo-go/pkg/pluginsdk"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/contract"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/state"
)

func (s *Service) enqueueTransfer(ctx context.Context, data pluginsdk.TransferCompleteEventData) error {
	cfg := s.config()
	if !cfg.Enabled || !cfg.AutoOnTransfer || !data.Success {
		return nil
	}
	file := data.DestPath
	storage := data.DestStorage
	if storage == "" {
		storage = "local"
	}
	if data.CloudPath != "" && storage != "local" {
		file = data.CloudPath
	}
	if file == "" || strings.EqualFold(path.Ext(file), ".strm") {
		return nil
	}
	media := contract.Media{Path: file, Storage: storage, Title: data.Title, Year: data.Year, Type: data.MediaType, TMDBID: data.TMDBID, TransferID: data.TransferID}
	if data.Season != nil {
		media.Season = *data.Season
	}
	if data.Episode != nil {
		media.Episode = *data.Episode
	}
	if err := contract.ValidateMedia(media); err != nil {
		return fmt.Errorf("自动AI媒体输入无效: %w", err)
	}
	if data.TransferID < 1 {
		return fmt.Errorf("自动AI缺少整理记录ID")
	}
	_, err := s.Submit(ctx, contract.GenerateRequest{Version: contract.Version, RequestID: "transfer-" + strconv.FormatInt(data.TransferID, 10), Media: media, ProfileID: cfg.DefaultProfile, SourcePolicy: cfg.SourcePolicy, LanguagePreference: cfg.LanguagePreference, TargetLanguage: cfg.TargetLanguage, Translate: cfg.Translate, Bilingual: cfg.Bilingual})
	return err
}
func (s *Service) OnEvent(ctx context.Context, event pluginsdk.PluginEvent) error {
	if event.Type != "transfer.complete" || !s.Enabled() || !s.config().AutoOnTransfer {
		return nil
	}
	data, err := json.Marshal(event.Payload)
	if err != nil {
		return err
	}
	var transfer pluginsdk.TransferCompleteEventData
	if err = json.Unmarshal(data, &transfer); err != nil {
		return err
	}
	return s.enqueueTransfer(ctx, transfer)
}
func (s *Service) OnCron(ctx context.Context, id string) error {
	if id != "catchup_transfers" || !s.Enabled() || !s.config().AutoOnTransfer {
		return nil
	}
	reader, ok := s.host.(interface {
		ListTransferHistorySince(context.Context, int64, int) (*pluginsdk.TransferHistoryPage, error)
	})
	if !ok {
		return fmt.Errorf("宿主不支持整理历史补拉")
	}
	s.transferMu.Lock()
	defer s.transferMu.Unlock()
	var cursor struct {
		SinceID int64 `json:"since_id"`
	}
	if _, err := state.Read(s.transferCursor, &cursor); err != nil {
		return err
	}
	for pageIndex := 0; pageIndex < 10; pageIndex++ {
		page, err := reader.ListTransferHistorySince(ctx, cursor.SinceID, 100)
		if err != nil {
			return err
		}
		if page == nil {
			return fmt.Errorf("整理历史分页为空")
		}
		for _, item := range page.Items {
			season, _ := strconv.Atoi(item.Season)
			episode, _ := strconv.Atoi(item.Episode)
			if err = s.enqueueTransfer(ctx, pluginsdk.TransferCompleteEventData{TransferID: item.ID, DestPath: item.DestPath, DestStorage: item.DestStorage, CloudPath: item.CloudPath, StrmPath: item.StrmPath, Title: item.Title, Year: item.Year, MediaType: item.Type, TMDBID: item.TMDBID, Season: &season, Episode: &episode, Success: item.Status}); err != nil {
				return err
			}
		}
		if page.LastID < cursor.SinceID || page.HasMore && page.LastID <= cursor.SinceID {
			return fmt.Errorf("整理历史分页游标未递增")
		}
		cursor.SinceID = page.LastID
		if err = state.Write(s.transferCursor, cursor); err != nil {
			return err
		}
		if !page.HasMore {
			return nil
		}
	}
	return nil
}
