package aisubtitle

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/contract"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/jobqueue"
)

type callbackPayload struct {
	Plugin     string              `json:"plugin,omitempty"`
	Completion contract.Completion `json:"completion"`
}

func (s *Service) deliver(ctx context.Context, job jobqueue.Job, report jobqueue.Reporter) (json.RawMessage, error) {
	if err := s.waitReady(ctx); err != nil {
		return nil, err
	}
	if s.completionSink == nil {
		return nil, fmt.Errorf("AI完成处理器尚未配置")
	}
	var payload callbackPayload
	if err := json.Unmarshal(job.Payload, &payload); err != nil {
		return nil, err
	}
	cfg := s.config()
	var last error
	for attempt := 0; attempt <= cfg.MaxRetries; attempt++ {
		if err := report(jobqueue.Progress{Percent: 10, Stage: "callback", Message: "通知字幕匹配服务"}); err != nil {
			return nil, err
		}
		callCtx, cancel := context.WithTimeout(ctx, cfg.requestTimeout())
		var receipt contract.Receipt
		receipt, last = s.completionSink(callCtx, payload.Completion)
		cancel()
		if last == nil && (receipt.RequestID != payload.Completion.RequestID || receipt.JobID == "") {
			last = fmt.Errorf("subtitle_completed回执缺少任务ID或request_id不匹配")
		}
		if last == nil {
			return json.Marshal(receipt)
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if attempt < cfg.MaxRetries {
			if err := waitContext(ctx, time.Duration(cfg.RetryDelayMS)*time.Millisecond*time.Duration(1<<attempt)); err != nil {
				return nil, err
			}
		}
	}
	return nil, fmt.Errorf("完成回调失败: %s", s.sanitize(last.Error()))
}
