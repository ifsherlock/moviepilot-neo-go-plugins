package online

import (
	"context"
	"encoding/json"
	"net/http"
)

func subhdFlag(payload map[string]json.RawMessage, key string) bool {
	return string(payload[key]) == "true"
}

func subhdWechatPrompt(step *subhdStep) *verificationPending {
	return &verificationPending{
		kind: "wechat", pageURL: step.downURL, code: step.wechatCode,
		message: "请在微信公众号「火星研究社」发送下方六位数字，收到验证成功后点击「检查并继续」。数字有效期 5 分钟。",
	}
}

func (c *Client) startSubHDWechat(ctx context.Context, step *subhdStep) (*verificationPending, error) {
	var payload struct {
		Code string `json:"code"`
	}
	// This endpoint expects an empty POST without a form Content-Type.
	headers := http.Header{"Referer": {step.downURL}}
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
