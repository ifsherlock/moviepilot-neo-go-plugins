package online

import (
	"context"
	"net/http"
	"time"
)

const subhdGrantName = "wxg"

// A renewal uses a separate in-memory session until the user confirms in WeChat.
func (c *Client) RenewSubHD(ctx context.Context) error {
	if ctx == nil {
		return ErrProtocol
	}
	cfg := c.cfg
	cfg.SessionFile = ""
	renewal, err := New(cfg)
	if err != nil {
		return err
	}
	_, err = c.startSubHD(ctx, subhdStep{verifyOnly: true, renewal: renewal})
	return err
}

func (step *subhdStep) actor(c *Client) *Client {
	if step.renewal != nil {
		return step.renewal
	}
	return c
}

// CookieJar.Cookies omits expiry. Keep the server's actual deadline, including
// across restarts, instead of guessing a new 30-day interval on each check.
func (c *Client) subhdGrant() sessionCookie {
	jar := c.http.Jar.(*privateJar)
	jar.mu.Lock()
	defer jar.mu.Unlock()
	return jar.grant
}

func (c *Client) SubHDExpiry() time.Time {
	return c.subhdGrant().Expires
}

func (c *Client) confirmRenewal(renewal *Client) error {
	grant := renewal.subhdGrant()
	if grant.Value == "" || !grant.Expires.After(time.Now()) {
		return sourceError(SubHD, "未收到有效的新授权，请重新续期", ErrProtocol)
	}
	root, _ := parseHTTP(c.cfg.SubHD.BaseURL)
	c.http.Jar.SetCookies(root, []*http.Cookie{grant.cookie()})
	return c.persistSession()
}
