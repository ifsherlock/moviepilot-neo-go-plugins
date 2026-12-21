package hyrule

import (
	"context"
	"net/url"
	"strings"

	"github.com/4Nest/moviepilot-neo-go/pkg/pluginsdk"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/httpapi"
)

func (s *Service) catalogAction(ctx context.Context, req *pluginsdk.ActionRequest) *pluginsdk.ActionResponse {
	args := make(map[string]string)
	if len(req.Body) > 0 {
		if err := decodeAction(req, &args); err != nil {
			return pluginsdk.JSON(400, httpapi.Response{Message: "媒体查询参数无效"})
		}
	}
	switch strings.Trim(req.Action, "/") {
	case "catalog_list":
		query := make(url.Values, len(args))
		for key, value := range args {
			query.Set(key, value)
		}
		page, err := s.catalogProvider.List(ctx, query)
		if err != nil {
			return pluginsdk.JSON(catalogErrorStatus(err), httpapi.Response{Message: err.Error()})
		}
		return pluginsdk.OK(page)
	case "catalog_targets":
		if args["id"] == "" {
			return pluginsdk.JSON(400, httpapi.Response{Message: "缺少媒体 id"})
		}
		targets, found, err := s.catalogProvider.Targets(ctx, args["id"])
		if err != nil {
			return pluginsdk.JSON(catalogErrorStatus(err), httpapi.Response{Message: err.Error()})
		}
		if !found {
			return pluginsdk.JSON(404, httpapi.Response{Message: "媒体不存在或已移出媒体库"})
		}
		return pluginsdk.OK(targets)
	case "catalog_refresh":
		status, err := s.catalogProvider.Refresh(ctx)
		if err != nil {
			return pluginsdk.JSON(catalogErrorStatus(err), httpapi.Response{Message: err.Error()})
		}
		return pluginsdk.OK(status)
	default:
		return pluginsdk.JSON(404, httpapi.Response{Message: "动作不存在"})
	}
}
