package hyrule

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/httpapi"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/online"
)

func (s *Service) verifySubHD(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var params map[string]json.RawMessage
	if err := httpapi.Decode(w, r, &params, 1024); err != nil || len(params) != 0 {
		httpapi.Error(w, http.StatusBadRequest, errors.New("SubHD 验证只使用已保存的配置，请提交空对象"))
		return
	}
	s.mu.RLock()
	client, lifetime, closed := s.online, s.onlineCtx, s.onlineClosed
	enabled := s.cfg.Providers[online.SubHD]["enabled"] == true
	s.mu.RUnlock()
	if closed {
		challengeHTTPError(w, errOnlineChanged)
		return
	}
	if !enabled {
		httpapi.Error(w, http.StatusBadRequest, errors.New("请先启用 SubHD 并保存配置，再发起验证。"))
		return
	}
	view, err := s.startSubHDVerification(r.Context(), client, lifetime, r.URL.Path == "/online/subhd/renew")
	if err != nil {
		challengeHTTPError(w, err)
		return
	}
	if view.Status == "verified" {
		reply := map[string]any{"status": view.Status}
		if expiry := client.SubHDExpiry(); !expiry.IsZero() {
			reply["grant_expires_at"] = expiry
		}
		httpapi.OK(w, reply)
		return
	}
	httpapi.OK(w, view)
}

func (s *Service) startSubHDVerification(parent context.Context, client *online.Client, lifetime context.Context, renew bool) (OnlineChallengeResult, error) {
	ctx, cancel := onlineLifetime(parent, lifetime)
	defer cancel()
	start := client.VerifySubHD
	if renew {
		start = client.RenewSubHD
	}
	err := start(ctx)
	s.mu.Lock()
	defer s.mu.Unlock()
	if client != s.online || s.onlineClosed {
		return OnlineChallengeResult{}, errOnlineChanged
	}
	if err == nil {
		return OnlineChallengeResult{Status: "verified"}, nil
	}
	var waiting *online.ChallengeError
	if !errors.As(err, &waiting) {
		return OnlineChallengeResult{}, err
	}
	return s.bindChallengeLocked(waiting.Challenge.ID, &boundOnlineChallenge{client: client, lifetime: lifetime})
}
