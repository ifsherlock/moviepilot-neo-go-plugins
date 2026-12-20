package online

import (
	"context"
	"errors"
	"net/http"
	"sync/atomic"
	"testing"
)

func TestSubHDVerificationRejectsUnconfirmedGate(t *testing.T) {
	for _, tc := range []struct {
		name, status, home, down string
		want                     error
	}{
		{"invalid status", `{"success":true}`, "", "", ErrProtocol},
		{"no candidate", `{"verified":false}`, `<a href="/search/film">搜索</a>`, "", ErrProtocol},
		{"unconfirmed file link", `{"verified":false}`, `<a href="/a/id">字幕</a>`, `{"success":true,"url":"/file.srt"}`, ErrProtocol},
		{"daily limit", `{"verified":false}`, `<a href="/a/id">字幕</a>`, `{"dailyLimitReached":true}`, ErrRateLimited},
		{"browser gate", `{"verified":false}`, `<a href="/a/id">字幕</a>`, `{"turnstileRequired":true}`, ErrProtocol},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mux := http.NewServeMux()
			mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/wechat-gate/status":
					jsonReply(t, w, tc.status)
				case "/":
					htmlReply(t, w, tc.home)
				case "/a/id":
					htmlReply(t, w, `<a href="/down/id">下载</a>`)
				case "/down/id":
					htmlReply(t, w, `<button class="download-submit">下载</button>`)
				case "/api/sub/down":
					jsonReply(t, w, tc.down)
				default:
					t.Errorf("unexpected request: %s", r.URL.Path)
				}
			})
			client, _ := mockClient(t, mux, nil)
			if err := client.VerifySubHD(context.Background()); !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
		})
	}
}

func TestSubHDVerificationReusesPendingDownloadCode(t *testing.T) {
	var codes atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/wechat-gate/status":
			jsonReply(t, w, `{"verified":false}`)
		case "/a/id":
			htmlReply(t, w, `<a href="/down/id">下载</a>`)
		case "/down/id":
			htmlReply(t, w, `<button class="download-submit">下载</button>`)
		case "/api/sub/down":
			jsonReply(t, w, `{"wechatRequired":true}`)
		case "/api/wechat-gate/code":
			codes.Add(1)
			jsonReply(t, w, `{"code":"001234"}`)
		default:
			t.Errorf("unexpected request: %s", r.URL.Path)
		}
	})
	client, _ := mockClient(t, mux, nil)
	ctx := context.Background()
	_, err := client.Download(ctx, Candidate{Provider: SubHD, ID: "id"})
	download := requireSubHDWechatAPIChallenge(t, err)
	settings := requireSubHDWechatAPIChallenge(t, client.VerifySubHD(ctx))
	if settings.ID == download.ID || settings.Code != download.Code || !settings.ExpiresAt.Equal(download.ExpiresAt) || codes.Load() != 1 {
		t.Fatal("settings must share the code and expiry, but not the download target")
	}
	if err := client.CancelChallenge(settings.ID); err != nil {
		t.Fatal(err)
	}
	if state, ok := client.Challenge(download.ID); !ok || state.State != ChallengeWaiting {
		t.Fatal("settings cancelled a download")
	}
}
