package hyrule

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"

	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/online"
)

func TestSubHDSettingsVerification(t *testing.T) {
	site := &challengeSite{}
	var codes atomic.Int32
	site.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reply := func(body string) {
			if _, err := io.WriteString(w, body); err != nil {
				t.Error(err)
			}
		}
		cookie, err := r.Cookie("wechat-session")
		authorized := err == nil && cookie.Value == "test-session-secret"
		switch r.Method + " " + r.URL.Path {
		case "GET /api/wechat-gate/status":
			if authorized {
				reply(`{"verified":true}`)
			} else if site.released.Load() {
				http.SetCookie(w, &http.Cookie{Name: "wechat-session", Value: "test-session-secret", Path: "/", MaxAge: 30 * 24 * 3600, HttpOnly: true})
				reply(`{"verified":true}`)
			} else {
				reply(`{"verified":false}`)
			}
		case "GET /":
			reply(`<a href="https://example.invalid/a/wrong"></a><a href="/a/id"></a>`)
		case "GET /a/id":
			reply(`<button data-sid="id">下载</button>`)
		case "POST /api/sub/prepare-download":
			reply(`{"success":true,"url":"/down/prepared"}`)
		case "GET /down/prepared":
			reply(`<button class="download-submit">下载</button>`)
		case "POST /api/sub/down":
			site.posts.Add(1)
			if authorized {
				reply(`{"success":true,"url":"/file.srt"}`)
				return
			}
			w.WriteHeader(http.StatusForbidden)
			reply(`{"wechatRequired":true}`)
		case "POST /api/wechat-gate/code":
			codes.Add(1)
			if r.Referer() != "http://"+r.Host+"/down/prepared" {
				t.Error("not a prepared download")
			}
			reply(`{"code":"001234"}`)
		case "GET /file.srt":
			site.files.Add(1)
			reply(challengeSubtitle)
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(site.server.Close)
	s, bridge, cfg := newChallengeService(t, site)
	initialJobs := s.queue.List() // Service startup already scheduled a catchup.
	const start = "/online/subhd/verify"
	post := func(path string) OnlineChallengeResult {
		return decodeChallenge(t, challengeRequest(t, s, "POST", path, struct{}{}, 200))
	}
	challengeRequest(t, s, "POST", start, map[string]string{"cookie": "test-api-secret"}, 400)
	first := post(start)
	if first.Status != "waiting_verification" || first.Challenge.Code != "001234" || first.JobID != "" || first.ChallengeID == "" {
		t.Fatalf("unexpected prompt %+v", first)
	}
	base := "/online/challenges/" + first.ChallengeID
	if post(start).ChallengeID != first.ChallengeID || post(base+"/resume").Status != "waiting_verification" {
		t.Fatal("lost outstanding verification")
	}
	challengeRequest(t, s, "POST", base+"/resume", map[string]any{"cookies": []any{map[string]string{"name": "fake", "value": "test-api-secret"}}}, 400)
	site.released.Store(true)
	done := post(base + "/resume")
	if done.Status != "verified" || done.ContinuationJobID != "" || done.Challenge.Code != "" {
		t.Fatalf("verification result %+v", done)
	}
	site.released.Store(false)
	if post(start).Status != "verified" || codes.Load() != 1 || site.posts.Load() != 1 {
		t.Fatal("existing authorization was replaced")
	}
	if jobs := s.queue.List(); len(jobs) != len(initialJobs) {
		t.Fatalf("settings changed task count from %d to %d", len(initialJobs), len(jobs))
	}
	bridge.mu.Lock()
	writes := bridge.writes
	bridge.mu.Unlock()
	if files := site.files.Load(); files != 0 || writes != 0 {
		t.Fatalf("settings fetched %d files and wrote %d subtitles", files, writes)
	}
	if _, err := os.Stat(s.challengeCachePath(first.ChallengeID)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("settings wrote a download cache")
	}
	// A fresh client reads the persisted grant and uses it on a real download.
	fresh, err := newOnline(s.config(), s.dir)
	if err != nil {
		t.Fatal(err)
	}
	file, err := fresh.Download(context.Background(), online.Candidate{Provider: online.SubHD, ID: "id"})
	if err != nil || string(file.Content) != challengeSubtitle || site.files.Load() != 1 {
		t.Fatalf("download after restart: %v", err)
	}
	cfg["providers"].(map[string]any)["subhd"].(map[string]any)["enabled"] = false
	challengeRequest(t, s, "POST", "/config", cfg, 200)
	challengeRequest(t, s, "POST", start, struct{}{}, 400)
	challengeRequest(t, s, "GET", base, nil, 410)
}
