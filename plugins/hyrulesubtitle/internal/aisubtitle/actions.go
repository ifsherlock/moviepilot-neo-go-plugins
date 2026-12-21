package aisubtitle

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/4Nest/moviepilot-neo-go/pkg/pluginsdk"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/contract"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/httpapi"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/jobqueue"
)

// Action exports the same job state and receipt envelope used by the HTTP API.
func (s *Service) Action(ctx context.Context, req *pluginsdk.ActionRequest) *pluginsdk.ActionResponse {
	fail := func(err error) *pluginsdk.ActionResponse {
		return pluginsdk.JSON(errorStatus(err), httpapi.Response{Message: s.sanitize(err.Error())})
	}
	if req == nil {
		return fail(fmt.Errorf("动作请求不能为空"))
	}
	switch strings.Trim(req.Action, "/") {
	case contract.ActionGenerate:
		var payload contract.GenerateRequest
		if err := decodeAction(req, &payload); err != nil {
			return fail(err)
		}
		receipt, err := s.Submit(ctx, payload)
		if err != nil {
			return fail(err)
		}
		return pluginsdk.OK(receipt)
	case "status":
		return pluginsdk.OK(s.status())
	case "jobs":
		var payload struct {
			Queue string `json:"queue"`
			Limit int    `json:"limit"`
			ID    string `json:"id"`
		}
		if len(req.Body) > 0 {
			if err := decodeAction(req, &payload); err != nil {
				return fail(err)
			}
		}
		if payload.Queue == "" {
			payload.Queue = req.Query["queue"]
		}
		if payload.ID != "" {
			q, err := s.queue(payload.Queue)
			if err != nil {
				return fail(err)
			}
			j, ok := q.Get(payload.ID)
			if !ok {
				return fail(jobqueue.ErrNotFound)
			}
			return pluginsdk.OK(viewJob(j, true))
		}
		jobs, err := s.listJobs(payload.Queue, payload.Limit)
		if err != nil {
			return fail(err)
		}
		return pluginsdk.OK(jobs)
	case "cancel", "retry":
		var payload struct {
			ID    string `json:"id"`
			Queue string `json:"queue"`
		}
		if err := decodeAction(req, &payload); err != nil {
			return fail(err)
		}
		result, err := s.control(strings.Trim(req.Action, "/"), payload.Queue, payload.ID)
		if err != nil {
			return fail(err)
		}
		return pluginsdk.OK(result)
	default:
		return pluginsdk.JSON(404, httpapi.Response{Message: "动作不存在"})
	}
}
func decodeAction(req *pluginsdk.ActionRequest, dest any) error {
	if len(req.Body) > 12<<20 {
		return fmt.Errorf("动作请求超过12MiB")
	}
	if err := json.Unmarshal(req.Body, dest); err != nil {
		return fmt.Errorf("无效动作JSON: %w", err)
	}
	return nil
}
