package online

import (
	"context"
	"encoding/json"
	"strings"
)

func (c *Client) enterSubHD(ctx context.Context) error {
	// Preparing a download sets short-lived, session-wide cookies on SubHD.
	// Hold this only for network work; a human wait releases the lane.
	select {
	case c.subhdGate <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (c *Client) runSubHDLocked(ctx context.Context, step *subhdStep, v Verification) (DownloadResult, *verificationPending, error) {
	if step.awaitingWechat {
		verified, err := c.subhdWechatStatus(ctx, step.downURL)
		if err != nil {
			return DownloadResult{}, nil, err
		}
		if !verified {
			return DownloadResult{}, subhdWechatPrompt(step), nil
		}
		if step.verifyOnly {
			return DownloadResult{}, nil, nil
		}
		step.awaitingWechat = false
		// Human confirmation may outlive the prepared page. The authorization
		// is reusable, but a fresh download must have a fresh prepared page.
		step.downURL = ""
		step.pageURL = c.cfg.SubHD.BaseURL + "/a/" + step.item.ID
	}
	if step.downURL == "" {
		page, pending, err := c.subhdPage(ctx, step.pageURL, c.cfg.SubHD.BaseURL)
		if err != nil || pending != nil {
			return DownloadResult{}, pending, err
		}
		u, _ := parseHTTP(step.pageURL)
		if strings.HasPrefix(u.Path, "/down/") {
			step.downURL = step.pageURL
		} else {
			root, err := parseHTML(page)
			if err != nil {
				return DownloadResult{}, nil, sourceError(SubHD, "detail HTML", err)
			}
			for _, node := range root.find("a") {
				href := node.attrs["href"]
				raw, err := resolve(step.pageURL, href)
				if err != nil {
					continue
				}
				link, _ := parseHTTP(raw)
				if match := subhdPath.FindStringSubmatch(link.Path); sameOrigin(raw, c.cfg.SubHD.BaseURL) && len(match) > 0 && match[1] == "down" && link.RawQuery == "" && link.Fragment == "" {
					step.downURL = raw
					break
				}
			}
			if step.downURL == "" {
				sid := ""
				var findSID func(*htmlNode)
				findSID = func(n *htmlNode) {
					if sid == "" {
						sid = n.attrs["data-sid"]
					}
					for _, child := range n.children {
						findSID(child)
					}
				}
				findSID(root)
				if !subhdID.MatchString(sid) {
					return DownloadResult{}, nil, sourceError(SubHD, "download button", ErrProtocol)
				}
				payload, pending, err := c.subhdJSON(ctx, "/api/sub/prepare-download", step.pageURL, map[string]string{"sid": sid})
				if err != nil || pending != nil {
					return DownloadResult{}, pending, err
				}
				if string(payload["success"]) != "true" {
					return DownloadResult{}, nil, sourceError(SubHD, "prepare-download rejected", ErrProtocol)
				}
				prepared, err := subhdDownloadLink(payload, 0)
				if err != nil {
					return DownloadResult{}, nil, err
				}
				raw, err := resolve(c.cfg.SubHD.BaseURL, prepared)
				if err != nil {
					return DownloadResult{}, nil, sourceError(SubHD, "prepared URL", ErrProtocol)
				}
				link, _ := parseHTTP(raw)
				match := subhdPath.FindStringSubmatch(link.Path)
				if !sameOrigin(raw, c.cfg.SubHD.BaseURL) || len(match) == 0 || match[1] != "down" || link.RawQuery != "" || link.Fragment != "" {
					return DownloadResult{}, nil, sourceError(SubHD, "prepared origin/path", ErrProtocol)
				}
				step.downURL = raw
			}
		}
	}
	link, _ := parseHTTP(step.downURL)
	match := subhdPath.FindStringSubmatch(link.Path)
	step.sid = match[2]
	page, pending, err := c.subhdPage(ctx, step.downURL, step.pageURL)
	if err != nil || pending != nil {
		return DownloadResult{}, pending, err
	}
	payload, pending, err := c.subhdJSON(ctx, "/api/sub/down", step.downURL, map[string]string{"sid": step.sid, "cap": v.CaptchaCode, "turnstileToken": "", "timeZone": "Asia/Shanghai"})
	if err != nil || pending != nil {
		return DownloadResult{}, pending, err
	}
	if string(payload["success"]) != "true" {
		if subhdFlag(payload, "dailyLimitReached") {
			return DownloadResult{}, nil, sourceError(SubHD, "daily download limit", ErrRateLimited)
		}
		if subhdFlag(payload, "wechatRequired") {
			pending, err := c.startSubHDWechat(ctx, step)
			return DownloadResult{}, pending, err
		}
		if subhdFlag(payload, "turnstileRequired") {
			return DownloadResult{}, &verificationPending{kind: "browser", pageURL: step.downURL, message: "SubHD 要求浏览器人机验证，请在官网完成该次下载。公众号授权已保留。"}, nil
		}
		if p := detectSubHDChallenge(page, step.downURL); p != nil && p.kind == "wechat" {
			return DownloadResult{}, p, nil
		}
		if string(payload["pass"]) == "false" {
			var message string
			if err := json.Unmarshal(payload["msg"], &message); err != nil {
				return DownloadResult{}, nil, sourceError(SubHD, "captcha prompt", ErrProtocol)
			}
			contentType := "text/plain"
			if strings.Contains(strings.ToLower(message), "<svg") {
				contentType = "image/svg+xml"
			}
			return DownloadResult{}, &verificationPending{kind: "captcha", pageURL: step.downURL, message: "请人工完成下载验证码后恢复", content: truncatePrompt(message), contentType: contentType}, nil
		}
		if p := detectSubHDChallenge(page, step.downURL); p != nil {
			return DownloadResult{}, p, nil
		}
		return DownloadResult{}, nil, sourceError(SubHD, "download rejected", ErrProtocol)
	}
	if step.verifyOnly {
		// A file link alone says nothing about the lifetime of the WeChat grant.
		verified, err := c.subhdWechatStatus(ctx, step.downURL)
		if err == nil && !verified {
			err = sourceError(SubHD, "站点未提供公众号验证，请稍后重试", ErrProtocol)
		}
		return DownloadResult{}, nil, err
	}
	value, err := subhdDownloadLink(payload, 0)
	if err != nil {
		return DownloadResult{}, nil, err
	}
	raw, err := resolve(c.cfg.SubHD.BaseURL, value)
	if err != nil {
		return DownloadResult{}, nil, sourceError(SubHD, "download URL", ErrProtocol)
	}
	result, err := c.file(ctx, step.item, raw, step.downURL, "", "")
	return result, nil, err
}
