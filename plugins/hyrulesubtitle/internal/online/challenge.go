package online

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"time"
)

// Human-verification states are independent of the caller's job lifecycle.
const (
	ChallengeWaiting   = "waiting"
	ChallengeResuming  = "resuming"
	ChallengeCompleted = "completed"
	ChallengeFailed    = "failed"
	ChallengeCancelled = "cancelled"
	ChallengeExpired   = "expired"
)

// Challenge describes a real server gate. Content is untrusted source content,
// not HTML to inject into a page; render SVG in a sandbox or show PageURL.
// Completed requires valid file bytes for downloads or a confirmed WeChat
// status for settings. Neither flow exposes the private session.
type Challenge struct {
	ID          string    `json:"id"`
	Provider    string    `json:"provider"`
	Candidate   Candidate `json:"candidate"`
	State       string    `json:"state"`
	Kind        string    `json:"kind"`
	PageURL     string    `json:"page_url"`
	Message     string    `json:"message"`
	Content     string    `json:"content,omitempty"`
	ContentType string    `json:"content_type,omitempty"`
	Code        string    `json:"code,omitempty"`
	Error       string    `json:"error,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
	ExpiresAt   time.Time `json:"expires_at"`
}

// Verification contains actual user input/session material from an external
// browser integration. There is intentionally no "passed" flag. Cookies may
// target only the configured SubHD hostname; the host's jar is never imported.
type Verification struct {
	CaptchaCode string         `json:"captcha_code,omitempty"`
	Cookies     []*http.Cookie `json:"-"`
}

// ChallengeError returns a waiting snapshot through errors.As.
type ChallengeError struct{ Challenge Challenge }

func (e *ChallengeError) Error() string {
	return "SubHD requires human verification: " + e.Challenge.ID
}

// Unwrap lets callers use errors.Is(err, ErrVerificationRequired).
func (e *ChallengeError) Unwrap() error { return ErrVerificationRequired }

type challengeRun struct {
	view   Challenge
	step   subhdStep
	cancel context.CancelFunc
}

func updateChallenge(view *Challenge, p verificationPending) {
	view.Kind, view.PageURL, view.Message = p.kind, p.pageURL, p.message
	view.Content, view.ContentType, view.Code = p.content, p.contentType, p.code
	view.UpdatedAt = time.Now().UTC()
}

func (c *Client) addChallenge(step subhdStep, p verificationPending) (Challenge, error) {
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return Challenge{}, err
	}
	now := time.Now().UTC()
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, run := range c.challenges {
		c.expireChallenge(run, now)
	}
	if len(c.challenges) >= 64 {
		oldest := ""
		for id, run := range c.challenges {
			if run.view.State == ChallengeWaiting || run.view.State == ChallengeResuming {
				continue
			}
			if oldest == "" || run.view.UpdatedAt.Before(c.challenges[oldest].view.UpdatedAt) {
				oldest = id
			}
		}
		if oldest == "" {
			return Challenge{}, ErrChallengeCapacity
		}
		delete(c.challenges, oldest)
	}
	view := Challenge{ID: hex.EncodeToString(id[:]), Provider: SubHD, Candidate: step.item, State: ChallengeWaiting, CreatedAt: now, ExpiresAt: now.Add(c.cfg.ChallengeTTL)}
	if !step.codeExpiresAt.IsZero() && step.codeExpiresAt.Before(view.ExpiresAt) {
		view.ExpiresAt = step.codeExpiresAt
	}
	updateChallenge(&view, p)
	c.challenges[view.ID] = &challengeRun{view: view, step: step}
	return view, nil
}

func (c *Client) expireChallenge(run *challengeRun, now time.Time) {
	if (run.view.State == ChallengeWaiting || run.view.State == ChallengeResuming) && !now.Before(run.view.ExpiresAt) {
		run.view.State, run.view.Error, run.view.UpdatedAt = ChallengeExpired, ErrChallengeExpired.Error(), now
		run.view.Code = ""
		run.step = subhdStep{}
		if run.cancel != nil {
			run.cancel()
		}
	}
}

// Challenge returns a snapshot and lazily expires overdue waits. Challenges live
// in memory only, are bounded to 64 entries, and are not an execution queue.
// After a process restart, call Download again to obtain a fresh server challenge.
func (c *Client) Challenge(id string) (Challenge, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	run, ok := c.challenges[id]
	if !ok {
		return Challenge{}, false
	}
	c.expireChallenge(run, time.Now().UTC())
	return run.view, true
}

// CancelChallenge cancels waiting or resuming work. It signals any in-flight
// HTTP request and prevents late successful responses from publishing completion.
func (c *Client) CancelChallenge(id string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	run, ok := c.challenges[id]
	if !ok {
		return ErrChallengeNotFound
	}
	c.expireChallenge(run, time.Now().UTC())
	switch run.view.State {
	case ChallengeCancelled:
		return nil
	case ChallengeExpired:
		return ErrChallengeExpired
	case ChallengeWaiting, ChallengeResuming:
	default:
		return ErrChallengeState
	}
	run.view.State, run.view.UpdatedAt = ChallengeCancelled, time.Now().UTC()
	run.view.Code, run.step = "", subhdStep{}
	if run.cancel != nil {
		run.cancel()
	}
	return nil
}

// Resume retries the same real protocol with user-provided captcha/session data.
// A repeated ChallengeError keeps the same ID waiting. Completion requires a
// confirmed WeChat status or a valid bounded download. Caller cancellation
// cancels the challenge. A failed status poll is retryable before download.
func (c *Client) Resume(ctx context.Context, id string, v Verification) (DownloadResult, error) {
	if ctx == nil {
		return DownloadResult{}, ErrProtocol
	}
	if err := ctx.Err(); err != nil {
		return DownloadResult{}, err
	}
	c.mu.Lock()
	run, ok := c.challenges[id]
	if !ok {
		c.mu.Unlock()
		return DownloadResult{}, ErrChallengeNotFound
	}
	c.expireChallenge(run, time.Now().UTC())
	switch run.view.State {
	case ChallengeExpired:
		c.mu.Unlock()
		return DownloadResult{}, ErrChallengeExpired
	case ChallengeCancelled:
		c.mu.Unlock()
		return DownloadResult{}, ErrChallengeCancelled
	case ChallengeWaiting:
	default:
		c.mu.Unlock()
		return DownloadResult{}, ErrChallengeState
	}
	if run.step.verifyOnly && (len(v.Cookies) != 0 || v.CaptchaCode != "") {
		c.mu.Unlock()
		return DownloadResult{}, ErrProtocol
	}
	if err := c.verifyInput(v); err != nil {
		c.mu.Unlock()
		return DownloadResult{}, err
	}
	runCtx, cancel := context.WithDeadline(ctx, run.view.ExpiresAt)
	run.cancel = cancel
	run.view.State, run.view.UpdatedAt = ChallengeResuming, time.Now().UTC()
	step := run.step
	c.mu.Unlock()
	defer cancel()
	var result DownloadResult
	var pending *verificationPending
	err := c.enterSubHD(runCtx)
	if err == nil {
		defer func() { <-c.subhdGate }()
		result, pending, err = step.actor(c).runSubHDLocked(runCtx, &step, v)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	run.cancel = nil
	c.expireChallenge(run, time.Now().UTC())
	if run.view.State == ChallengeCancelled {
		return DownloadResult{}, ErrChallengeCancelled
	}
	if run.view.State == ChallengeExpired {
		return DownloadResult{}, ErrChallengeExpired
	}
	run.step = step
	run.view.UpdatedAt = time.Now().UTC()
	if ctx.Err() != nil {
		run.view.State, run.view.Error = ChallengeCancelled, ctx.Err().Error()
		run.view.Code, run.step = "", subhdStep{}
		return DownloadResult{}, ctx.Err()
	}
	if err == nil && pending == nil && step.renewal != nil {
		err = c.confirmRenewal(step.renewal)
	}
	if err != nil {
		if step.awaitingWechat && errors.Is(err, ErrHTTP) {
			run.view.State = ChallengeWaiting
			return DownloadResult{}, err
		}
		run.view.Code, run.step = "", subhdStep{}
		run.view.State, run.view.Error = ChallengeFailed, err.Error()
		return DownloadResult{}, err
	}
	if pending != nil {
		run.view.State = ChallengeWaiting
		updateChallenge(&run.view, *pending)
		return DownloadResult{}, &ChallengeError{Challenge: run.view}
	}
	run.view.State = ChallengeCompleted
	run.step = subhdStep{}
	run.view.Content, run.view.ContentType, run.view.Code, run.view.Error = "", "", "", ""
	return result, nil
}

func (c *Client) verifyInput(v Verification) error {
	if len(v.CaptchaCode) > 256 || strings.ContainsAny(v.CaptchaCode, "\r\n") {
		return ErrProtocol
	}
	if len(v.Cookies) > 64 {
		return ErrProtocol
	}
	root, _ := parseHTTP(c.cfg.SubHD.BaseURL)
	for _, cookie := range v.Cookies {
		if cookie == nil || cookie.Valid() != nil {
			return ErrProtocol
		}
		if cookie.Domain != "" && !strings.EqualFold(strings.TrimPrefix(cookie.Domain, "."), root.Hostname()) {
			return ErrProtocol
		}
	}
	for _, cookie := range v.Cookies {
		local := *cookie
		local.Domain = ""
		if local.Path == "" {
			local.Path = "/"
		}
		c.http.Jar.SetCookies(root, []*http.Cookie{&local})
	}
	return c.persistSession()
}
