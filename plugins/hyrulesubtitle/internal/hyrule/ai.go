package hyrule

import (
	"context"
	"crypto/rand"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/contract"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/httpapi"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/state"
)

func (s *Service) submitAI(ctx context.Context, req contract.GenerateRequest) (contract.Receipt, error) {
	cfg := s.config()
	if !cfg.Enabled || !cfg.AI.Enabled {
		return contract.Receipt{}, fmt.Errorf("请先启用海拉鲁AI字幕")
	}
	if err := contract.ValidateMedia(req.Media); err != nil {
		return contract.Receipt{}, err
	}
	if strings.EqualFold(filepath.Ext(req.Media.Path), ".strm") {
		return contract.Receipt{}, fmt.Errorf("STRM请使用在线字幕，AI任务需要实际视频")
	}
	req.Version, req.Callback = contract.Version, true
	req.CallbackPlugin = ""
	if req.RequestID == "" {
		req.RequestID = rand.Text()
	}
	if !safeID(req.RequestID) {
		return contract.Receipt{}, fmt.Errorf("请求ID无效")
	}
	if req.TargetLanguage == "" {
		req.TargetLanguage = cfg.AI.TargetLanguage
	}
	if req.ProfileID == "" {
		req.ProfileID = cfg.AI.DefaultProfile
	}
	s.requestMu.Lock()
	defer s.requestMu.Unlock()
	file := filepath.Join(s.dir, "ai_requests", req.RequestID+".json")
	var original contract.GenerateRequest
	found, err := state.Read(file, &original)
	if err != nil {
		return contract.Receipt{}, err
	}
	if found {
		if original.Media.Path != req.Media.Path || original.Media.Storage != req.Media.Storage {
			return contract.Receipt{}, fmt.Errorf("请求ID已用于其他媒体")
		}
		return s.ai.Submit(ctx, original)
	}
	// Persist immutable correlation before workers can publish their result.
	if err := state.Write(file, req); err != nil {
		return contract.Receipt{}, err
	}
	return s.ai.Submit(ctx, req)
}

func (s *Service) generateAI(w http.ResponseWriter, r *http.Request) {
	cfg := s.config().AI
	req := contract.GenerateRequest{Version: contract.Version, Translate: cfg.Translate, Bilingual: cfg.Bilingual}
	if err := httpapi.Decode(w, r, &req, 12<<20); err != nil {
		httpapi.Error(w, 400, err)
		return
	}
	receipt, err := s.submitAI(r.Context(), req)
	if err != nil {
		httpapi.Error(w, 409, err)
		return
	}
	httpapi.OK(w, receipt)
}

func (s *Service) aiRoutes() {
	s.mux.HandleFunc("POST /ai", s.generateAI)
	s.mux.HandleFunc("GET /ai/status", func(w http.ResponseWriter, r *http.Request) { httpapi.OK(w, s.ai.Status()) })
	handler := http.StripPrefix("/ai", s.ai)
	for _, route := range []string{
		"GET /ai/jobs", "GET /ai/jobs/{id}", "POST /ai/jobs/{id}/{operation}",
		"GET /ai/models", "GET /ai/models/local", "POST /ai/models/download", "POST /ai/test_model",
	} {
		s.mux.Handle(route, handler)
	}
}

// acceptAICompletion only acknowledges durable acceptance; the root queue owns writes.
func (s *Service) acceptAICompletion(ctx context.Context, done contract.Completion) (contract.Receipt, error) {
	if err := ctx.Err(); err != nil {
		return contract.Receipt{}, err
	}
	if done.Version != contract.Version || !safeID(done.RequestID) {
		return contract.Receipt{}, fmt.Errorf("完成协议或请求ID无效")
	}
	var original contract.GenerateRequest
	found, err := state.Read(filepath.Join(s.dir, "ai_requests", done.RequestID+".json"), &original)
	if err != nil {
		return contract.Receipt{}, err
	}
	if !found || original.Media.Path != done.Media.Path || original.Media.Storage != done.Media.Storage {
		return contract.Receipt{}, fmt.Errorf("完成结果与已提交的媒体任务不一致")
	}
	resultKey := "success"
	if done.Error != "" {
		resultKey = "failure"
	}
	job, err := s.queue.Submit("ai_completed", "ai:"+done.RequestID+":"+resultKey, done)
	if err != nil {
		return contract.Receipt{}, err
	}
	return contract.Receipt{JobID: job.ID, RequestID: done.RequestID, State: job.State}, nil
}

func safeID(value string) bool {
	if len(value) < 1 || len(value) > 128 {
		return false
	}
	for _, r := range value {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return false
		}
	}
	return true
}
