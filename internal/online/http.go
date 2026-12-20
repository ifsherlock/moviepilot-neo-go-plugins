package online

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"
)

type originKey struct{}
type response struct {
	body    []byte
	headers http.Header
	url     string
}

func parseHTTP(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u == nil || u.Hostname() == "" || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, ErrProtocol
	}
	return u, nil
}

func sameOrigin(a, b string) bool {
	x, err := parseHTTP(a)
	if err != nil {
		return false
	}
	y, err := parseHTTP(b)
	if err != nil {
		return false
	}
	port := func(u *url.URL) string {
		if u.Port() != "" {
			return u.Port()
		}
		if u.Scheme == "https" {
			return "443"
		}
		return "80"
	}
	return x.Scheme == y.Scheme && strings.EqualFold(x.Hostname(), y.Hostname()) && port(x) == port(y)
}

func resolve(base, href string) (string, error) {
	root, err := parseHTTP(base)
	if err != nil {
		return "", err
	}
	ref, err := url.Parse(strings.TrimSpace(href))
	if err != nil {
		return "", ErrProtocol
	}
	if strings.TrimSpace(href) == "" {
		return "", ErrProtocol
	}
	result := root.ResolveReference(ref).String()
	_, err = parseHTTP(result)
	return result, err
}

func queryURL(base string, values url.Values) string { return base + "?" + values.Encode() }

func (c *Client) request(ctx context.Context, p, method, raw, pin string, headers http.Header, body []byte, limit int64) (response, error) {
	if _, err := parseHTTP(raw); err != nil {
		return response{}, sourceError(p, "URL", err)
	}
	if pin != "" && !sameOrigin(raw, pin) {
		return response{}, sourceError(p, "request origin", ErrProtocol)
	}
	ctx, cancel := context.WithTimeout(ctx, c.cfg.Timeout)
	defer cancel()
	ctx = context.WithValue(ctx, originKey{}, pin)
	req, err := http.NewRequestWithContext(ctx, method, raw, bytes.NewReader(body))
	if err != nil {
		return response{}, sourceError(p, "request", ErrProtocol)
	}
	req.Header = headers.Clone()
	if req.Header == nil {
		req.Header = make(http.Header)
	}
	userAgent := c.cfg.UserAgent
	if userAgent == "" {
		userAgent = "MoviePilot-Neo-Subtitle/1.0"
	}
	if p == SubHD {
		c.setSubHDHeaders(req.Header)
	} else {
		req.Header.Set("User-Agent", userAgent)
	}
	resp, err := c.http.Do(req)
	if sessionErr := c.persistSession(); sessionErr != nil {
		if resp != nil && resp.Body != nil {
			err = errors.Join(err, resp.Body.Close())
		}
		return response{}, &Error{Provider: p, Operation: "persist session", Reason: sessionErr, cause: err}
	}
	if err != nil {
		return response{}, &Error{Provider: p, Operation: "request", Reason: ErrHTTP, cause: err}
	}
	data, readErr := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	closeErr := resp.Body.Close()
	if err := errors.Join(readErr, closeErr); err != nil {
		return response{}, &Error{Provider: p, Operation: "read response", Reason: ErrHTTP, cause: err}
	}
	if int64(len(data)) > limit {
		return response{}, sourceError(p, "response size", ErrTooLarge)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 || resp.StatusCode == 206 {
		reason := ErrHTTP
		if resp.StatusCode == http.StatusUnauthorized || (resp.StatusCode == http.StatusForbidden && p != SubHD) {
			reason = ErrAuthentication
		}
		if resp.StatusCode == http.StatusForbidden && p == SubHD {
			reason = fmt.Errorf("%w: access denied", ErrHTTP)
		}
		if resp.StatusCode == 429 {
			reason = ErrRateLimited
		}
		retry := retryAfter(resp.Header.Get("Retry-After"))
		if p == SubDL && reason == ErrRateLimited {
			retry = c.tripSubDL(data, retry)
		}
		return response{data, resp.Header.Clone(), resp.Request.URL.String()}, &Error{Provider: p, Operation: "response", StatusCode: resp.StatusCode, Reason: reason, RetryAfter: retry}
	}
	return response{data, resp.Header.Clone(), resp.Request.URL.String()}, nil
}

func retryAfter(value string) time.Duration {
	if n, err := strconv.Atoi(value); err == nil && n > 0 && n <= 86400 {
		return time.Duration(n) * time.Second
	}
	if at, err := http.ParseTime(value); err == nil {
		d := time.Until(at)
		if d > 0 && d <= 24*time.Hour {
			return d
		}
	}
	return 0
}

func (c *Client) json(ctx context.Context, p, method, raw string, headers http.Header, input, output any) error {
	var data []byte
	if input != nil {
		var err error
		data, err = json.Marshal(input)
		if err != nil {
			return sourceError(p, "encode JSON", ErrProtocol)
		}
	}
	if headers == nil {
		headers = make(http.Header)
	} else {
		headers = headers.Clone()
	}
	headers.Set("Accept", "application/json")
	if input != nil {
		headers.Set("Content-Type", "application/json")
	}
	r, err := c.request(ctx, p, method, raw, raw, headers, data, c.cfg.MaxResponseBytes)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(r.body, output); err != nil {
		return sourceError(p, "decode JSON", ErrProtocol)
	}
	return nil
}

func (c *Client) page(ctx context.Context, p, raw, pin string) (string, error) {
	r, err := c.request(ctx, p, http.MethodGet, raw, pin, nil, nil, c.cfg.MaxResponseBytes)
	if err != nil {
		return "", err
	}
	if len(bytes.TrimSpace(r.body)) == 0 {
		return "", sourceError(p, "empty page", ErrProtocol)
	}
	return string(r.body), nil
}

func (c *Client) file(ctx context.Context, item Candidate, raw, referer, name, pin string) (DownloadResult, error) {
	headers := make(http.Header)
	if referer != "" {
		headers.Set("Referer", referer)
	}
	r, err := c.request(ctx, item.Provider, http.MethodGet, raw, pin, headers, nil, c.cfg.MaxDownloadBytes)
	if err != nil {
		return DownloadResult{}, err
	}
	if len(r.body) == 0 {
		return DownloadResult{}, sourceError(item.Provider, "download", ErrEmptyDownload)
	}
	head := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(string(r.body[:min(len(r.body), 1024)]), "\uFEFF")))
	contentType := strings.ToLower(r.headers.Get("Content-Type"))
	if strings.Contains(contentType, "text/html") || strings.Contains(contentType, "application/json") ||
		strings.HasPrefix(head, "<!doctype html") || strings.HasPrefix(head, "<html") ||
		strings.Contains(head, "<title>") || strings.HasPrefix(head, "<error") || json.Valid(r.body) {
		return DownloadResult{}, sourceError(item.Provider, "download", ErrInvalidDownload)
	}
	if name == "" {
		if _, params, err := mime.ParseMediaType(r.headers.Get("Content-Disposition")); err == nil {
			name = params["filename"]
		}
	}
	if name == "" {
		u, _ := parseHTTP(r.url)
		name = path.Base(u.Path)
	}
	name = safeFilename(name)
	if name == "" {
		name = item.Provider + "-" + item.ID + ".zip"
	}
	return DownloadResult{Candidate: item, Filename: name, Content: r.body}, nil
}

func safeFilename(name string) string {
	name = path.Base(strings.ReplaceAll(name, "\\", "/"))
	name = strings.Map(func(r rune) rune {
		if r < 32 || strings.ContainsRune(":*?\"<>|", r) {
			return -1
		}
		return r
	}, name)
	name = strings.Trim(name, " .")
	if len(name) > 240 {
		name = "subtitle" + path.Ext(name)
	}
	return name
}
