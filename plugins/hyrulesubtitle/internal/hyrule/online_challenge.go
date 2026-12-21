package hyrule

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/contract"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/httpapi"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/jobqueue"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/online"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/state"
)

var (
	errOnlineChanged = errors.New("字幕源配置已更新或插件已关闭，请重新搜索下载")
	errChallengeBusy = errors.New("验证正在恢复，请稍后查询状态")
)

type challengeTarget struct {
	Storage string `json:"storage"`
	Path    string `json:"path"`
	Season  int    `json:"season"`
	Episode int    `json:"episode"`
}

// OnlineChallengeResult is a business outcome, separate from queue execution.
// A completed queue attempt with waiting_verification has handed control to UI.
type OnlineChallengeResult struct {
	GrantExpiresAt    time.Time        `json:"grant_expires_at,omitzero"`
	Status            string           `json:"status"`
	ChallengeID       string           `json:"challenge_id"`
	JobID             string           `json:"job_id"`
	ContinuationJobID string           `json:"continuation_job_id,omitempty"`
	Target            challengeTarget  `json:"target"`
	Challenge         online.Challenge `json:"challenge"`
}

type boundOnlineRequest struct {
	OnlineRequest
	ChallengeID string `json:"online_challenge_id,omitempty"`
}

// Fields are protected by Service.mu. Source challenge state lives in Client;
// queue state lives in Queue. Only the handoff and cached download live here.
type boundOnlineChallenge struct {
	client                  *online.Client
	lifetime                context.Context
	request                 OnlineRequest
	jobID, continuationID   string
	busy, cancelled, cached bool
	unpersisted             *online.DownloadResult
}

// Only a download challenge has a queue job and an immutable write target.
func (b *boundOnlineChallenge) verificationOnly() bool { return b.jobID == "" }

type onlineRunKey struct{}
type onlineRun struct {
	client  *online.Client
	request boundOnlineRequest
}

func (s *Service) runOnlineJob(ctx context.Context, job jobqueue.Job, report jobqueue.Reporter) (json.RawMessage, error) {
	select {
	case <-s.ready:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if job.Kind != "online" {
		return s.runJob(ctx, job, report)
	}
	var req boundOnlineRequest
	if err := json.Unmarshal(job.Payload, &req); err != nil {
		return nil, err
	}
	if err := contract.ValidateMedia(req.Media); err != nil {
		return nil, err
	}
	s.mu.RLock()
	client, lifetime, closed := s.online, s.onlineCtx, s.onlineClosed
	s.mu.RUnlock()
	if closed {
		return nil, errOnlineChanged
	}
	ctx, cancel := onlineLifetime(ctx, lifetime)
	defer cancel()
	ctx = context.WithValue(ctx, onlineRunKey{}, onlineRun{client: client, request: req})
	result, err := s.runJob(ctx, job, report)
	var waiting *online.ChallengeError
	if !errors.As(err, &waiting) {
		return result, err
	}
	s.mu.Lock()
	if s.online != client || s.onlineClosed {
		s.mu.Unlock()
		return nil, errOnlineChanged
	}
	id := waiting.Challenge.ID
	view, err := s.bindChallengeLocked(id, &boundOnlineChallenge{client: client, lifetime: lifetime, request: req.OnlineRequest, jobID: job.ID})
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if err := report(jobqueue.Progress{Percent: 5, Stage: "waiting_verification", Message: id}); err != nil {
		return nil, err
	}
	return json.Marshal(view)
}

func (s *Service) bindChallengeLocked(id string, binding *boundOnlineChallenge) (OnlineChallengeResult, error) {
	if s.challenges[id] == nil {
		if err := s.makeChallengeRoomLocked(); err != nil {
			return OnlineChallengeResult{}, err
		}
		s.challenges[id] = binding
	}
	return s.challengeViewLocked(id)
}

func (s *Service) challengeLocked(id string) (*boundOnlineChallenge, error) {
	b := s.challenges[id]
	if b == nil {
		return nil, online.ErrChallengeNotFound
	}
	if b.client != s.online || s.onlineClosed {
		return nil, errOnlineChanged
	}
	return b, nil
}

func (s *Service) challengeViewLocked(id string) (OnlineChallengeResult, error) {
	b, err := s.challengeLocked(id)
	if err != nil {
		return OnlineChallengeResult{}, err
	}
	challenge, found := b.client.Challenge(id)
	if !found {
		return OnlineChallengeResult{}, online.ErrChallengeNotFound
	}
	status := challenge.State
	var grantExpiresAt time.Time
	if status == online.ChallengeWaiting {
		status = "waiting_verification"
	}
	if status == online.ChallengeCompleted && b.verificationOnly() {
		status = "verified"
		grantExpiresAt = b.client.SubHDExpiry()
	} else if status == online.ChallengeCompleted {
		status = "ready"
		if b.continuationID != "" {
			job, ok := s.queue.Get(b.continuationID)
			if !ok {
				return OnlineChallengeResult{}, jobqueue.ErrNotFound
			}
			status = job.State
		}
	}
	if b.cancelled {
		status = online.ChallengeCancelled
	}
	m := b.request.Media
	return OnlineChallengeResult{Status: status, GrantExpiresAt: grantExpiresAt, ChallengeID: id, JobID: b.jobID, ContinuationJobID: b.continuationID, Target: challengeTarget{m.Storage, m.Path, m.Season, m.Episode}, Challenge: challenge}, nil
}

type resumeChallengeRequest struct {
	CaptchaCode string `json:"captcha_code"`
	Cookies     []struct {
		Name     string    `json:"name"`
		Value    string    `json:"value"`
		Domain   string    `json:"domain"`
		Path     string    `json:"path"`
		Secure   bool      `json:"secure"`
		HTTPOnly bool      `json:"http_only"`
		Expires  time.Time `json:"expires,omitempty"`
	} `json:"cookies"`
}

func challengeHTTPError(w http.ResponseWriter, err error) {
	status := http.StatusBadGateway
	var pathErr *os.PathError
	var linkErr *os.LinkError
	switch {
	case errors.As(err, &pathErr), errors.As(err, &linkErr):
		status = http.StatusInternalServerError
	case errors.Is(err, online.ErrChallengeNotFound):
		status = http.StatusNotFound
	case errors.Is(err, online.ErrChallengeExpired), errors.Is(err, errOnlineChanged):
		status = http.StatusGone
	case errors.Is(err, online.ErrProtocol):
		status = http.StatusBadRequest
	case errors.Is(err, errChallengeBusy), errors.Is(err, online.ErrChallengeState), errors.Is(err, online.ErrChallengeCancelled), errors.Is(err, jobqueue.ErrQueueFull), errors.Is(err, jobqueue.ErrClosed):
		status = http.StatusConflict
	}
	httpapi.Error(w, status, err)
}

func (s *Service) getOnlineChallenge(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	s.mu.RLock()
	view, err := s.challengeViewLocked(r.PathValue("id"))
	s.mu.RUnlock()
	if err != nil {
		challengeHTTPError(w, err)
		return
	}
	httpapi.OK(w, view)
}

func (s *Service) resumeOnlineChallenge(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var req resumeChallengeRequest
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		httpapi.Error(w, 400, fmt.Errorf("验证参数格式无效"))
		return
	}
	if err := dec.Decode(new(any)); !errors.Is(err, io.EOF) {
		httpapi.Error(w, 400, fmt.Errorf("验证请求只能包含一个对象"))
		return
	}
	v := online.Verification{CaptchaCode: req.CaptchaCode}
	for _, cookie := range req.Cookies {
		v.Cookies = append(v.Cookies, &http.Cookie{Name: cookie.Name, Value: cookie.Value, Domain: cookie.Domain, Path: cookie.Path, Secure: cookie.Secure, HttpOnly: cookie.HTTPOnly, Expires: cookie.Expires})
	}
	view, err := s.resumeChallenge(r.Context(), r.PathValue("id"), v)
	if err != nil {
		challengeHTTPError(w, err)
		return
	}
	status := http.StatusAccepted
	if view.Status == "waiting_verification" || view.Status == "verified" {
		status = http.StatusOK
	}
	httpapi.JSON(w, status, httpapi.Response{Success: true, Data: view})
}

func (s *Service) resumeChallenge(ctx context.Context, id string, v online.Verification) (OnlineChallengeResult, error) {
	s.mu.Lock()
	b, err := s.challengeLocked(id)
	if err != nil {
		s.mu.Unlock()
		return OnlineChallengeResult{}, err
	}
	if b.verificationOnly() {
		view, err := s.challengeViewLocked(id)
		if err != nil || view.Status == "verified" || b.busy && !b.cancelled {
			s.mu.Unlock()
			return view, err
		}
	}
	if b.busy || b.cancelled {
		cancelled := b.cancelled
		s.mu.Unlock()
		if cancelled {
			return OnlineChallengeResult{}, online.ErrChallengeCancelled
		}
		return OnlineChallengeResult{}, errChallengeBusy
	}
	b.busy = true
	needsResume := !b.cached && b.unpersisted == nil
	s.mu.Unlock()
	defer func() { s.mu.Lock(); b.busy = false; s.mu.Unlock() }()
	var result online.DownloadResult
	if needsResume {
		runCtx, cancel := onlineLifetime(ctx, b.lifetime)
		result, err = b.client.Resume(runCtx, id, v)
		cancel()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, currentErr := s.challengeLocked(id); currentErr != nil {
		return OnlineChallengeResult{}, currentErr
	}
	if b.cancelled {
		return OnlineChallengeResult{}, online.ErrChallengeCancelled
	}
	if err != nil {
		if errors.Is(err, online.ErrVerificationRequired) {
			return s.challengeViewLocked(id)
		}
		return OnlineChallengeResult{}, err
	}
	if b.verificationOnly() {
		return s.challengeViewLocked(id)
	}
	if !b.cached {
		if needsResume {
			b.unpersisted = &result
		}
		if err := state.Write(s.challengeCachePath(id), b.unpersisted); err != nil {
			return OnlineChallengeResult{}, fmt.Errorf("保存验证下载失败: %w", err)
		}
		b.cached, b.unpersisted = true, nil
	}
	if err := s.continueChallengeLocked(id, b); err != nil {
		return OnlineChallengeResult{}, err
	}
	return s.challengeViewLocked(id)
}

func (s *Service) continueChallengeLocked(id string, b *boundOnlineChallenge) error {
	job, err := s.queue.Submit("online", "online-challenge:"+id, boundOnlineRequest{OnlineRequest: b.request, ChallengeID: id})
	if err != nil {
		return err
	}
	b.continuationID = job.ID
	if job.State == jobqueue.Failed || job.State == jobqueue.Cancelled {
		_, err = s.queue.Retry(job.ID)
	}
	return err
}

func (s *Service) cancelOnlineChallenge(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	view, err := s.cancelChallenge(r.PathValue("id"))
	if err != nil {
		challengeHTTPError(w, err)
		return
	}
	httpapi.OK(w, view)
}

func (s *Service) cancelChallenge(id string) (OnlineChallengeResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, err := s.challengeLocked(id)
	if err != nil {
		return OnlineChallengeResult{}, err
	}
	view, err := s.challengeViewLocked(id)
	if err != nil {
		return OnlineChallengeResult{}, err
	}
	if !b.cancelled {
		if view.Challenge.State == online.ChallengeCompleted {
			if b.verificationOnly() {
				return OnlineChallengeResult{}, online.ErrChallengeState
			}
			if b.continuationID != "" {
				job, found := s.queue.Get(b.continuationID)
				if !found {
					return OnlineChallengeResult{}, jobqueue.ErrNotFound
				}
				if job.State == jobqueue.Completed {
					return OnlineChallengeResult{}, online.ErrChallengeState
				}
				if job.State == jobqueue.Queued || job.State == jobqueue.Running {
					if err := s.queue.Cancel(job.ID); err != nil {
						return OnlineChallengeResult{}, err
					}
				}
			}
		} else if err := b.client.CancelChallenge(id); err != nil {
			return OnlineChallengeResult{}, err
		}
		b.cancelled, b.unpersisted = true, nil
	}
	if err := s.removeChallengeCache(id); err != nil {
		return OnlineChallengeResult{}, err
	}
	b.cached = false
	return s.challengeViewLocked(id)
}

func (s *Service) controlOnlineJob(w http.ResponseWriter, r *http.Request) {
	id := ""
	s.mu.RLock()
	for challengeID, b := range s.challenges {
		if b.jobID == r.PathValue("id") || b.continuationID == r.PathValue("id") {
			id = challengeID
			break
		}
	}
	s.mu.RUnlock()
	if id == "" {
		s.controlJob(w, r)
		return
	}
	var view OnlineChallengeResult
	var err error
	switch r.PathValue("operation") {
	case "cancel":
		view, err = s.cancelChallenge(id)
	case "retry":
		s.mu.RLock()
		b := s.challenges[id]
		ready := b != nil && (b.cached || b.unpersisted != nil)
		s.mu.RUnlock()
		if !ready {
			httpapi.Error(w, 409, online.ErrVerificationRequired)
			return
		}
		view, err = s.resumeChallenge(r.Context(), id, online.Verification{})
	default:
		s.controlJob(w, r)
		return
	}
	if err != nil {
		challengeHTTPError(w, err)
		return
	}
	httpapi.OK(w, view)
}
