package online

import (
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Every configured origin gets its own jar, so a source cannot plant a parent
// domain cookie for another source or a download redirect. External CDN files
// use no session cookies; credentialed sessions exist only for configured sites.
type privateJar struct {
	mu      sync.Mutex
	origins map[string]*cookiejar.Jar
	file    string
	origin  string
	grant   sessionCookie
	err     error
}

func originName(u *url.URL) string {
	port := u.Port()
	if port == "" {
		port = "80"
		if u.Scheme == "https" {
			port = "443"
		}
	}
	return u.Scheme + "://" + strings.ToLower(u.Hostname()) + ":" + port
}

func newPrivateJar(roots []string) (*privateJar, error) {
	private := &privateJar{origins: make(map[string]*cookiejar.Jar)}
	for _, raw := range roots {
		u, err := parseHTTP(raw)
		if err != nil {
			return nil, err
		}
		name := originName(u)
		if private.origins[name] != nil {
			continue
		}
		jar, err := cookiejar.New(nil)
		if err != nil {
			return nil, err
		}
		private.origins[name] = jar
	}
	return private, nil
}

func (j *privateJar) Cookies(u *url.URL) []*http.Cookie {
	j.mu.Lock()
	defer j.mu.Unlock()
	if u == nil || j.err != nil {
		return nil
	}
	jar := j.origins[originName(u)]
	if jar == nil {
		return nil
	}
	return jar.Cookies(u)
}

func (j *privateJar) SetCookies(u *url.URL, cookies []*http.Cookie) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if u == nil || j.err != nil {
		return
	}
	jar := j.origins[originName(u)]
	if jar == nil {
		return
	}
	jar.SetCookies(u, cookies)
	if originName(u) != j.origin || len(cookies) == 0 {
		return
	}
	now := time.Now()
	if j.file != "" {
		j.err = j.persist(u, cookies, now)
	}
	for _, cookie := range cookies {
		if cookie == nil || cookie.Name != subhdGrantName {
			continue
		}
		saved, remove, valid := normalizeSessionCookie(u, cookie, now)
		if valid && saved.Path == "/" {
			j.grant = saved
			if remove {
				j.grant = sessionCookie{}
			}
		}
	}
}

// Err reports the synchronous disk error that CookieJar.SetCookies cannot return.
func (j *privateJar) Err() error {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.err
}

// persistSession is the single error boundary for HTTP and manually added cookies.
// SetCookies already flushed synchronously; this check never retries a failed write.
func (c *Client) persistSession() error {
	if jar, ok := c.http.Jar.(*privateJar); ok {
		return jar.Err()
	}
	return nil
}
