package online

import "net/http"

const maxSubHDUserAgentBytes = 1024

const subHDWebUserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 " +
	"(KHTML, like Gecko) Chrome/125.0 Safari/537.36"

func (c *Client) setSubHDHeaders(headers http.Header) {
	userAgent := c.cfg.SubHD.UserAgent
	if userAgent == "" {
		userAgent = c.cfg.UserAgent
	}
	if userAgent == "" {
		userAgent = subHDWebUserAgent
	}
	headers.Set("User-Agent", userAgent)
	// SubHD serves web pages as well as JSON; explicit per-request values win.
	for _, header := range []struct{ name, value string }{
		{"Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8"},
		{"Accept-Language", "zh-CN,zh;q=0.9,en;q=0.8"},
		{"Referer", c.cfg.SubHD.BaseURL},
	} {
		if headers.Get(header.name) == "" {
			headers.Set(header.name, header.value)
		}
	}
}
