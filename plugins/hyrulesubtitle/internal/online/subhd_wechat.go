package online

import (
	"context"
	"encoding/json"
	"net/http"
	"time"
)

// VerifySubHD checks the saved session. An unverified session follows the
// download gate up to the WeChat prompt, without fetching a subtitle file.
func (c *Client) VerifySubHD(ctx context.Context) error {
	if ctx == nil {
		return ErrProtocol
	}
	_, err := c.startSubHD(ctx, subhdStep{verifyOnly: true})
	return err
}

func (c *Client) subhdVerificationPage(ctx context.Context) (string, error) {
	base := c.cfg.SubHD.BaseURL
	page, pending, err := c.subhdPage(ctx, base+"/", base)
	if err != nil {
		return "", err
	}
	if pending != nil {
		return "", sourceError(SubHD, "首页需要浏览器验证", ErrProtocol)
	}
	root, err := parseHTML(page)
	if err != nil {
		return "", sourceError(SubHD, "无法解析首页", err)
	}
	for _, link := range root.find("a") {
		href := link.attrs["href"]
		if match := subhdPath.FindStringSubmatch(href); len(match) > 0 && match[1] == "a" {
			return base + href, nil
		}
	}
	return "", sourceError(SubHD, "首页没有可用的字幕验证入口", ErrProtocol)
}

// A code belongs to the session. Share its deadline, but keep each download's
// target and the settings-only continuation independent.
func (c *Client) activeWechat(renewal bool) (active Challenge, settingsOnly bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now().UTC()
	for _, run := range c.challenges {
		c.expireChallenge(run, now)
		if (run.step.renewal != nil) != renewal || !run.step.awaitingWechat || (run.view.State != ChallengeWaiting && run.view.State != ChallengeResuming) {
			continue
		}
		if run.step.verifyOnly {
			return run.view, true
		}
		active = run.view
	}
	return active, false
}

func subhdFlag(payload map[string]json.RawMessage, key string) bool {
	return string(payload[key]) == "true"
}

func subhdWechatPrompt(step *subhdStep) *verificationPending {
	return &verificationPending{
		kind: "wechat", pageURL: step.currentPage(), code: step.wechatCode,
		message: "把六位数字发给微信公众号「火星研究社」，等待微信确认。",
	}
}

func (c *Client) startSubHDWechat(ctx context.Context, step *subhdStep) (*verificationPending, error) {
	if active, _ := c.activeWechat(false); active.ID != "" {
		step.wechatCode, step.awaitingWechat, step.codeExpiresAt = active.Code, true, active.ExpiresAt
		return subhdWechatPrompt(step), nil
	}
	var payload struct {
		Code string `json:"code"`
	}
	// This endpoint expects an empty POST without a form Content-Type.
	headers := http.Header{"Referer": {step.currentPage()}}
	if err := c.json(ctx, SubHD, http.MethodPost, c.cfg.SubHD.BaseURL+"/api/wechat-gate/code", headers, nil, &payload); err != nil {
		return nil, err
	}
	if !wechatCode.MatchString(payload.Code) {
		return nil, sourceError(SubHD, "公众号验证码响应无效", ErrProtocol)
	}
	step.wechatCode, step.awaitingWechat = payload.Code, true
	return subhdWechatPrompt(step), nil
}

func (c *Client) subhdWechatStatus(ctx context.Context, referer string) (bool, error) {
	var payload struct {
		Verified *bool `json:"verified"`
	}
	headers := http.Header{"Referer": {referer}, "Cache-Control": {"no-store"}}
	if err := c.json(ctx, SubHD, http.MethodGet, c.cfg.SubHD.BaseURL+"/api/wechat-gate/status", headers, nil, &payload); err != nil {
		return false, err
	}
	if payload.Verified == nil {
		return false, sourceError(SubHD, "公众号授权状态响应无效", ErrProtocol)
	}
	return *payload.Verified, nil
}
