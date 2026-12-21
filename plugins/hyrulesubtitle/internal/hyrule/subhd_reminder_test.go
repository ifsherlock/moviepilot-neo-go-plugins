package hyrule

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/4Nest/moviepilot-neo-go/pkg/pluginsdk"
)

func newRenewalSite(t *testing.T, oldExpiry, newExpiry time.Time) (*challengeSite, *atomic.Bool) {
	site := &challengeSite{}
	var seeded, temporaryError atomic.Bool
	site.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respond := func(body string) {
			if _, err := fmt.Fprint(w, body); err != nil {
				t.Error(err)
			}
		}
		grant, _ := r.Cookie("wxg")
		switch r.URL.Path {
		case "/api/wechat-gate/status":
			switch {
			case !seeded.Swap(true):
				http.SetCookie(w, &http.Cookie{Name: "wxg", Value: "initial", Path: "/", Expires: oldExpiry})
			case grant != nil:
				if site.released.Load() && grant.Value != "renewed" {
					t.Error("new authorization was not persisted")
				}
			case temporaryError.Swap(false):
				w.WriteHeader(503)
				return
			case !site.released.Load():
				respond(`{"verified":false}`)
				return
			default:
				http.SetCookie(w, &http.Cookie{Name: "wxg", Value: "renewed", Path: "/", Expires: newExpiry})
			}
			respond(`{"verified":true}`)
		case "/":
			if grant != nil {
				t.Error("renewal reused the old session")
			}
			respond(`<a href="/a/id">字幕</a>`)
		case "/a/id":
			respond(`<button data-sid="id">下载</button>`)
		case "/api/sub/prepare-download":
			w.WriteHeader(403)
			respond(`{"wechatRequired":true}`)
		case "/api/wechat-gate/code":
			site.posts.Add(1)
			respond(`{"code":"001234"}`)
		default:
			t.Errorf("unexpected download: %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(site.server.Close)
	return site, &temporaryError
}

func TestSubHDRenewalAndReminder(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	now := time.Now().Truncate(time.Second)
	oldExpiry := now.Add(48 * time.Hour)
	newExpiry := now.Add(29 * 24 * time.Hour)
	site, temporaryError := newRenewalSite(t, oldExpiry, newExpiry)
	s, bridge, cfg := newChallengeService(t, site)
	post := func(path string) OnlineChallengeResult {
		return decodeChallenge(t, challengeRequest(t, s, "POST", path, struct{}{}, 200))
	}
	const verify = "/online/subhd/verify"
	const renew = "/online/subhd/renew"
	const cron = "subhd_renewal"
	if err := s.OnCron(ctx, cron); err != nil {
		t.Fatal(err)
	}
	if !post(verify).GrantExpiresAt.Equal(oldExpiry) {
		t.Fatal("missing authorization expiry")
	}
	if err := s.OnCron(ctx, cron); err != nil || site.posts.Load() != 0 {
		t.Fatal("default must be opt in", err)
	}
	pending := post(renew)
	if pending.Challenge.Code != "001234" || post(renew).ChallengeID != pending.ChallengeID {
		t.Fatal("renewal did not reuse pending code")
	}
	if site.posts.Load() != 1 {
		t.Fatal("repeated request started another verification code")
	}
	base := "/online/challenges/" + pending.ChallengeID
	temporaryError.Store(true)
	challengeRequest(t, s, "POST", base+"/resume", struct{}{}, 502)
	if post(base+"/resume").Status != "waiting_verification" || !post(verify).GrantExpiresAt.Equal(oldExpiry) {
		t.Fatal("temporary error lost original grant or pending verification")
	}
	challengeRequest(t, s, "POST", base+"/cancel", struct{}{}, 200)
	if !post(verify).GrantExpiresAt.Equal(oldExpiry) {
		t.Fatal("cancellation changed authorization")
	}
	cfg["providers"].(map[string]any)["subhd"].(map[string]any)["auto_renew_notification"] = true
	challengeRequest(t, s, "POST", "/config", cfg, 200)
	count := 0
	bridge.send = func(msg pluginsdk.NotifyMessageRequest) bool {
		count++
		if msg.MType != "插件" || msg.Channel != "" || !strings.Contains(msg.Text, "001234") || !strings.Contains(msg.Text, "火星研究社") {
			t.Error("unexpected reminder")
		}
		if count == 1 {
			return false
		}
		site.released.Store(true)
		return true
	}
	for _, at := range []time.Time{oldExpiry.Add(-73 * time.Hour), oldExpiry, oldExpiry.Add(time.Second)} {
		if err := s.remindSubHD(ctx, at, time.Millisecond); err != nil || count != 0 {
			t.Fatal("outside reminder window", err)
		}
	}
	if err := s.OnCron(ctx, cron); err == nil || count != 1 {
		t.Fatal("failed notification not reported", err)
	}
	retry := post(renew)
	if err := s.remindSubHD(ctx, now, time.Millisecond); err != nil || count != 2 {
		t.Fatal("retry not delivered", err)
	}
	if view := post("/online/challenges/" + retry.ChallengeID + "/resume"); view.Status != "verified" || !view.GrantExpiresAt.Equal(newExpiry) {
		t.Fatal("settings did not see the same confirmed renewal as the reminder")
	}
	fresh, err := newOnline(s.config(), s.dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := fresh.VerifySubHD(ctx); err != nil || !fresh.SubHDExpiry().Equal(newExpiry) {
		t.Fatal("renewal not preserved on restart", err)
	}
	var sent string
	if ok, err := bridge.KVGet(ctx, subhdReminderDay, &sent); err != nil || !ok || sent != now.Format(time.DateOnly) {
		t.Fatal("successful reminder was not recorded", err)
	}
	if err := bridge.KVSet(ctx, subhdReminderDay, newExpiry.Add(-time.Hour).Format(time.DateOnly)); err != nil {
		t.Fatal(err)
	}
	if err := s.remindSubHD(ctx, newExpiry.Add(-time.Hour), time.Millisecond); err != nil || count != 2 || site.posts.Load() != 2 {
		t.Fatal("duplicate reminder", err)
	}
}

func (b *challengeBridge) SendMessage(_ context.Context, msg pluginsdk.NotifyMessageRequest) (*pluginsdk.NotifySendResponse, error) {
	return &pluginsdk.NotifySendResponse{Success: b.send(msg)}, nil
}
