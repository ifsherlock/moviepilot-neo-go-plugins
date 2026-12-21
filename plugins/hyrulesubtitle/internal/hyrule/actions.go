package hyrule

import (
	"context"
	"strings"

	"github.com/4Nest/moviepilot-neo-go/pkg/pluginsdk"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/contract"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/httpapi"
)

func (s *Service) Action(ctx context.Context, req *pluginsdk.ActionRequest) *pluginsdk.ActionResponse {
	if req == nil {
		return pluginsdk.Fail("动作请求不能为空")
	}
	switch strings.Trim(req.Action, "/") {
	case "catalog_list", "catalog_targets", "catalog_refresh":
		return s.catalogAction(ctx, req)
	case contract.ActionGenerate:
		cfg := s.config().AI
		payload := contract.GenerateRequest{Version: contract.Version, Translate: cfg.Translate, Bilingual: cfg.Bilingual}
		if err := decodeAction(req, &payload); err != nil {
			return pluginsdk.Fail(err.Error())
		}
		receipt, err := s.submitAI(ctx, payload)
		if err != nil {
			return pluginsdk.Fail(err.Error())
		}
		return pluginsdk.OK(receipt)
	case "status":
		cfg := s.config()
		return pluginsdk.OK(map[string]any{"enabled": cfg.Enabled, "auto_search_on_transfer": cfg.AutoSearchOnTransfer, "auto_strategy": cfg.AutoStrategy, "ai": s.ai.Status()})
	case "lookup_subtitles":
		return pluginsdk.OK(map[string]any{"jobs": s.queue.List(), "history": s.writer.History()})
	case "scan_subtitles":
		var payload struct{ Media contract.Media }
		if err := decodeAction(req, &payload); err != nil {
			return pluginsdk.Fail(err.Error())
		}
		if err := contract.ValidateMedia(payload.Media); err != nil {
			return pluginsdk.Fail(err.Error())
		}
		job, err := s.queue.Submit("auto", "", payload.Media)
		if err != nil {
			return pluginsdk.Fail(err.Error())
		}
		return pluginsdk.OK(job)
	default:
		return pluginsdk.JSON(404, httpapi.Response{Message: "动作不存在"})
	}
}
