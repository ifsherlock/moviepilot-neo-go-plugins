package online

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

var subhdPath = regexp.MustCompile(`^/(a|down)/([A-Za-z0-9_-]+)$`)
var subhdDetail = regexp.MustCompile(`^/d/\d+$`)
var subhdID = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
var wechatCode = regexp.MustCompile(`^\d{6}$`)

func (c *Client) searchSubHD(ctx context.Context, q Query) ([]Candidate, error) {
	if err := identityQuery(q); err != nil {
		return nil, sourceError(SubHD, "query identifiers", err)
	}
	base := c.cfg.SubHD.BaseURL
	var raw string
	switch {
	case strings.TrimSpace(q.Keyword) != "":
		raw = base + "/search/" + url.PathEscape(q.Keyword)
	case q.DoubanID != "":
		raw = base + "/d/" + q.DoubanID
	case q.IMDBID != "":
		raw = base + "/search/tt" + strings.TrimPrefix(q.IMDBID, "tt")
	default:
		return nil, sourceError(SubHD, "query identity", ErrProtocol)
	}
	page, pending, err := c.subhdPage(ctx, raw, base)
	if err != nil {
		return nil, err
	}
	if pending != nil {
		return nil, sourceError(SubHD, "search page requires browser verification", ErrVerificationRequired)
	}
	results, details, err := c.parseSubHD(page, q)
	if err != nil {
		return nil, err
	}
	if len(results) > 0 {
		return results, nil
	}
	if len(details) == 0 && q.DoubanID != "" && raw != base+"/d/"+q.DoubanID {
		details = append(details, "/d/"+q.DoubanID)
	}
	for _, detail := range details[:min(4, len(details))] {
		page, pending, err = c.subhdPage(ctx, base+detail, raw)
		if err != nil {
			return nil, err
		}
		if pending != nil {
			return nil, sourceError(SubHD, "detail page requires browser verification", ErrVerificationRequired)
		}
		results, _, err = c.parseSubHD(page, q)
		if err != nil {
			return nil, err
		}
		if len(results) > 0 {
			return results, nil
		}
	}
	return []Candidate{}, nil
}

func (c *Client) parseSubHD(page string, q Query) ([]Candidate, []string, error) {
	root, err := parseHTML(page)
	if err != nil {
		return nil, nil, sourceError(SubHD, "search HTML", err)
	}
	results := make([]Candidate, 0)
	details := []string{}
	seen := map[string]bool{}
	for _, node := range root.find("a") {
		href := node.attrs["href"]
		if subhdDetail.MatchString(href) && !seen[href] {
			details = append(details, href)
			seen[href] = true
		}
		match := subhdPath.FindStringSubmatch(href)
		if len(match) == 0 || match[1] != "a" || seen[href] {
			continue
		}
		seen[href] = true
		title := node.content()
		if title == "" {
			continue
		}
		season, episode := seasonEpisode(title)
		if (q.Season > 0 && season > 0 && q.Season != season) || (q.Episode > 0 && episode > 0 && q.Episode != episode) {
			continue
		}
		raw := c.cfg.SubHD.BaseURL + href
		results = append(results, Candidate{Provider: SubHD, ID: match[2], Title: title, Language: guessLanguage(title), Format: guessFormat(title), DownloadURL: "subhd-page:" + raw, PageURL: raw, Season: season, Episode: episode})
		if len(results) >= 40 {
			break
		}
	}
	return results, details, nil
}

type subhdStep struct {
	item                  Candidate
	pageURL, downURL, sid string
	wechatCode            string
	awaitingWechat        bool
	verifyOnly            bool
	renewal               *Client
	codeExpiresAt         time.Time
}
type verificationPending struct{ kind, pageURL, message, content, contentType, code string }

func (step *subhdStep) currentPage() string { return first(step.downURL, step.pageURL) }

func (c *Client) downloadSubHD(ctx context.Context, item Candidate) (DownloadResult, error) {
	if !subhdID.MatchString(item.ID) {
		return DownloadResult{}, sourceError(SubHD, "subtitle ID", ErrProtocol)
	}
	raw := first(item.PageURL, strings.TrimPrefix(item.DownloadURL, "subhd-page:"))
	if raw == "" {
		raw = c.cfg.SubHD.BaseURL + "/a/" + item.ID
	}
	u, err := parseHTTP(raw)
	if err != nil || !sameOrigin(raw, c.cfg.SubHD.BaseURL) || !subhdPath.MatchString(u.Path) || u.RawQuery != "" || u.Fragment != "" {
		return DownloadResult{}, sourceError(SubHD, "subtitle page URL", ErrProtocol)
	}
	return c.startSubHD(ctx, subhdStep{item: item, pageURL: raw})
}

func (c *Client) startSubHD(ctx context.Context, step subhdStep) (DownloadResult, error) {
	if err := c.enterSubHD(ctx); err != nil {
		return DownloadResult{}, err
	}
	defer func() { <-c.subhdGate }()
	actor := step.actor(c)
	if step.verifyOnly {
		if step.renewal == nil {
			verified, err := c.subhdWechatStatus(ctx, c.cfg.SubHD.BaseURL+"/")
			if err != nil || verified {
				return DownloadResult{}, err
			}
		}
		active, settingsOnly := c.activeWechat(step.renewal != nil)
		if settingsOnly {
			return DownloadResult{}, &ChallengeError{Challenge: active}
		}
		if active.ID != "" {
			step.codeExpiresAt = active.ExpiresAt
			return DownloadResult{}, c.waitSubHD(ctx, step, verificationPending{kind: active.Kind, pageURL: active.PageURL, code: active.Code})
		}
		var err error
		step.pageURL, err = actor.subhdVerificationPage(ctx)
		if err != nil {
			return DownloadResult{}, err
		}
	}
	result, pending, err := actor.runSubHDLocked(ctx, &step, Verification{})
	if err != nil {
		return DownloadResult{}, err
	}
	if pending != nil {
		return DownloadResult{}, c.waitSubHD(ctx, step, *pending)
	}
	if step.renewal != nil {
		return DownloadResult{}, sourceError(SubHD, "站点未提供续期验证数字", ErrProtocol)
	}
	return result, nil
}

func (c *Client) waitSubHD(ctx context.Context, step subhdStep, pending verificationPending) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if step.verifyOnly && (pending.kind != "wechat" || !wechatCode.MatchString(pending.code)) {
		return sourceError(SubHD, "站点要求其他人工验证，请从字幕下载页处理", ErrProtocol)
	}
	if pending.kind == "wechat" {
		step.awaitingWechat, step.wechatCode, step.downURL = true, pending.code, pending.pageURL
		pending = *subhdWechatPrompt(&step)
	}
	challenge, err := c.addChallenge(step, pending)
	if err != nil {
		return err
	}
	return &ChallengeError{Challenge: challenge}
}

func (c *Client) subhdPage(ctx context.Context, raw, referer string) (string, *verificationPending, error) {
	headers := http.Header{"Referer": {referer}}
	r, err := c.request(ctx, SubHD, http.MethodGet, raw, c.cfg.SubHD.BaseURL, headers, nil, c.cfg.MaxResponseBytes)
	if err != nil {
		var status *Error
		if errors.As(err, &status) && status.StatusCode == 403 {
			if pending := detectSubHDChallenge(string(r.body), raw); pending != nil {
				return "", pending, nil
			}
		}
		return "", nil, err
	}
	if pending := detectSubHDChallenge(string(r.body), raw); pending != nil && pending.kind == "browser" && !strings.Contains(string(r.body), "download-submit") && !strings.Contains(string(r.body), "data-sid") {
		return "", pending, nil
	}
	if len(strings.TrimSpace(string(r.body))) == 0 {
		return "", nil, sourceError(SubHD, "empty page", ErrProtocol)
	}
	return string(r.body), nil, nil
}

func (c *Client) subhdJSON(ctx context.Context, endpoint string, step *subhdStep, input any) (map[string]json.RawMessage, *verificationPending, error) {
	referer := step.currentPage()
	body, err := json.Marshal(input)
	if err != nil {
		return nil, nil, sourceError(SubHD, "encode JSON", ErrProtocol)
	}
	headers := http.Header{"Content-Type": {"application/json"}, "Accept": {"application/json"}, "Referer": {referer}}
	r, err := c.request(ctx, SubHD, http.MethodPost, c.cfg.SubHD.BaseURL+endpoint, c.cfg.SubHD.BaseURL, headers, body, c.cfg.MaxResponseBytes)
	var status *Error
	if err != nil && (!errors.As(err, &status) || status.StatusCode != http.StatusForbidden) {
		return nil, nil, err
	}
	var payload map[string]json.RawMessage
	if json.Unmarshal(r.body, &payload) != nil || payload == nil {
		if p := detectSubHDChallenge(string(r.body), referer); p != nil {
			return nil, p, nil
		}
		if err != nil {
			return nil, nil, err
		}
		return nil, nil, sourceError(SubHD, "decode JSON", ErrProtocol)
	}
	// Both prepare-download and down can return these gates with HTTP 200 or 403.
	switch {
	case subhdFlag(payload, "dailyLimitReached"):
		return nil, nil, sourceError(SubHD, "daily download limit", ErrRateLimited)
	case subhdFlag(payload, "wechatRequired"):
		pending, err := c.startSubHDWechat(ctx, step)
		return nil, pending, err
	case subhdFlag(payload, "turnstileRequired"):
		return nil, &verificationPending{kind: "browser", pageURL: referer, message: "SubHD 要求浏览器人机验证，请在官网完成该次下载。"}, nil
	case err != nil:
		return nil, nil, err
	}
	return payload, nil, nil
}

func truncatePrompt(value string) string {
	if len(value) > 16384 {
		return value[:16384]
	}
	return value
}

func detectSubHDChallenge(page, raw string) *verificationPending {
	lower := strings.ToLower(page)
	for _, marker := range []string{"cf-chl-", "cf-turnstile", "just a moment", "人机验证"} {
		if strings.Contains(lower, marker) {
			return &verificationPending{kind: "browser", pageURL: raw, message: "请在浏览器完成站点验证，再提供该站点会话 Cookie 恢复；不会自动点击或假定验证通过"}
		}
	}
	if strings.Contains(lower, "download-wechat") {
		root, err := parseHTML(page)
		if err != nil {
			return nil
		}
		var code string
		var visit func(*htmlNode)
		visit = func(n *htmlNode) {
			if n.hasClass("download-wechat-code") && wechatCode.MatchString(n.content()) {
				code = n.content()
			}
			for _, child := range n.children {
				visit(child)
			}
		}
		visit(root)
		if code != "" {
			return &verificationPending{kind: "wechat", pageURL: raw, code: code, message: "请按站点页面提示完成公众号验证，再恢复下载"}
		}
	}
	return nil
}
