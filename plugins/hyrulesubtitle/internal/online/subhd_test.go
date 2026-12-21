package online

import (
	"context"
	"errors"
	"net/http"
	"sync/atomic"
	"testing"
)

func TestSubHDSearchDetailAndPrepareDownload(t *testing.T) {
	mux := http.NewServeMux()
	var prepares, downloads atomic.Int32
	mux.HandleFunc("/search/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/search/Series & Friends" {
			t.Error("search path escaping")
		}
		htmlReply(t, w, `<a href='/d/123'>Series &amp; Friends</a>`)
	})
	mux.HandleFunc("/d/123", func(w http.ResponseWriter, r *http.Request) {
		htmlReply(t, w, `<a href='/a/abc_123'><span>Series &amp; Friends S01E02 中文.srt</span></a>`)
	})
	mux.HandleFunc("/a/abc_123", func(w http.ResponseWriter, r *http.Request) {
		htmlReply(t, w, `<button class='subtitle-prepare-download' data-sid='abc_123'>下载</button>`)
	})
	mux.HandleFunc("/api/sub/prepare-download", func(w http.ResponseWriter, r *http.Request) {
		prepares.Add(1)
		var input map[string]string
		decodeBody(t, r, &input)
		if r.Method != "POST" || input["sid"] != "abc_123" || r.Header.Get("Referer") == "" {
			t.Error("prepare contract")
		}
		http.SetCookie(w, &http.Cookie{Name: "subhd-session", Value: "plugin-session", Path: "/"})
		jsonReply(t, w, `{"success":true,"data":{"url":"/down/real_sid"}}`)
	})
	mux.HandleFunc("/down/real_sid", func(w http.ResponseWriter, r *http.Request) {
		htmlReply(t, w, `<button class='download-submit'>下载</button><div class='download-turnstile'><div class='cf-turnstile'></div></div>`)
	})
	mux.HandleFunc("/api/sub/down", func(w http.ResponseWriter, r *http.Request) {
		downloads.Add(1)
		var input map[string]string
		decodeBody(t, r, &input)
		if r.Method != "POST" || input["sid"] != "real_sid" || input["cap"] != "" {
			t.Error("download protocol")
		}
		cookie, err := r.Cookie("subhd-session")
		if err != nil || cookie.Value != "plugin-session" {
			t.Error("private session not retained")
		}
		jsonReply(t, w, `{"success":true,"url":"/file.srt"}`)
	})
	mux.HandleFunc("/file.srt", func(w http.ResponseWriter, r *http.Request) { fileReply(t, w) })
	client, _ := mockClient(t, mux, nil)
	item := searchOne(t, client, SubHD, Query{Keyword: "Series & Friends", Season: 1, Episode: 2})
	if item.ID != "abc_123" || item.Season != 1 || item.Episode != 2 || item.Format != "SRT" || item.Language != "简体中文" {
		t.Fatalf("candidate: %+v", item)
	}
	assertDownload(t, client, item)
	if prepares.Load() != 1 || downloads.Load() != 1 {
		t.Fatalf("prepares=%d downloads=%d", prepares.Load(), downloads.Load())
	}
}

func TestSubHDCaptchaWaitResumeAndNoFalseSuccess(t *testing.T) {
	mux := http.NewServeMux()
	var posts atomic.Int32
	mux.HandleFunc("/a/id", func(w http.ResponseWriter, r *http.Request) { htmlReply(t, w, `<a href='/down/sid'>下载</a>`) })
	mux.HandleFunc("/down/sid", func(w http.ResponseWriter, r *http.Request) {
		htmlReply(t, w, `<button class='download-submit'>下载</button>`)
	})
	mux.HandleFunc("/api/sub/down", func(w http.ResponseWriter, r *http.Request) {
		posts.Add(1)
		var input map[string]string
		decodeBody(t, r, &input)
		if input["sid"] != "sid" {
			t.Error("sid changed")
		}
		if input["cap"] != "human-code" {
			jsonReply(t, w, `{"success":false,"pass":false,"msg":"<svg><text>Human challenge</text></svg>"}`)
			return
		}
		jsonReply(t, w, `{"success":true,"data":{"downloadUrl":"/file.srt"}}`)
	})
	mux.HandleFunc("/file.srt", func(w http.ResponseWriter, r *http.Request) { fileReply(t, w) })
	client, server := mockClient(t, mux, nil)
	item := Candidate{Provider: SubHD, ID: "id", PageURL: server.URL + "/a/id"}
	_, err := client.Download(context.Background(), item)
	var challenge *ChallengeError
	if !errors.As(err, &challenge) || !errors.Is(err, ErrVerificationRequired) {
		t.Fatal(err)
	}
	id := challenge.Challenge.ID
	if challenge.Challenge.Kind != "captcha" || challenge.Challenge.State != ChallengeWaiting || challenge.Challenge.ContentType != "image/svg+xml" {
		t.Fatalf("challenge: %+v", challenge)
	}
	_, err = client.Resume(context.Background(), id, Verification{CaptchaCode: "wrong"})
	var repeated *ChallengeError
	if !errors.As(err, &repeated) || repeated.Challenge.ID != id || repeated.Challenge.State != ChallengeWaiting {
		t.Fatalf("wrong captcha should wait: %v", err)
	}
	got, err := client.Resume(context.Background(), id, Verification{CaptchaCode: "human-code"})
	if err != nil || string(got.Content) != subtitleBytes {
		t.Fatalf("resume: %+v %v", got, err)
	}
	state, ok := client.Challenge(id)
	if !ok || state.State != ChallengeCompleted || state.Content != "" {
		t.Fatalf("completion: %+v", state)
	}
	if _, err := client.Resume(context.Background(), id, Verification{}); !errors.Is(err, ErrChallengeState) {
		t.Fatal(err)
	}
	if posts.Load() != 3 {
		t.Fatalf("unexpected extra attempts: %d", posts.Load())
	}
}

func TestSubHDExplicitBrowserChallengeUsesRealSession(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/a/id", func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie("user-verified")
		if err != nil || cookie.Value != "real-session" {
			w.WriteHeader(403)
			htmlReply(t, w, `<html><title>Just a moment</title><div class='cf-chl-widget'>verify</div></html>`)
			return
		}
		htmlReply(t, w, `<a href='/down/sid'>下载</a>`)
	})
	mux.HandleFunc("/down/sid", func(w http.ResponseWriter, r *http.Request) {
		htmlReply(t, w, `<button class='download-submit'>下载</button>`)
	})
	mux.HandleFunc("/api/sub/down", func(w http.ResponseWriter, r *http.Request) { jsonReply(t, w, `{"success":true,"url":"/file.srt"}`) })
	mux.HandleFunc("/file.srt", func(w http.ResponseWriter, r *http.Request) { fileReply(t, w) })
	client, server := mockClient(t, mux, nil)
	_, err := client.Download(context.Background(), Candidate{Provider: SubHD, ID: "id", PageURL: server.URL + "/a/id"})
	var challenge *ChallengeError
	if !errors.As(err, &challenge) {
		t.Fatal(err)
	}
	id := challenge.Challenge.ID
	if challenge.Challenge.Kind != "browser" {
		t.Fatalf("not browser challenge: %+v", challenge)
	}
	if _, err := client.Resume(context.Background(), id, Verification{}); !errors.Is(err, ErrVerificationRequired) {
		t.Fatal("confirmation alone must not pass", err)
	}
	if _, err := client.Resume(context.Background(), id, Verification{Cookies: []*http.Cookie{{Name: "user-verified", Value: "real-session", Domain: "other.invalid"}}}); !errors.Is(err, ErrProtocol) {
		t.Fatalf("foreign cookie accepted: %v", err)
	}
	got, err := client.Resume(context.Background(), id, Verification{Cookies: []*http.Cookie{{Name: "user-verified", Value: "real-session", Path: "/"}}})
	if err != nil || string(got.Content) != subtitleBytes {
		t.Fatalf("verified resume: %v", err)
	}
}

func TestSubHDWeChatWaitAndInvalidDownload(t *testing.T) {
	mux := http.NewServeMux()
	var verified atomic.Bool
	mux.HandleFunc("/api/wechat-gate/status", func(w http.ResponseWriter, r *http.Request) {
		if verified.Load() {
			jsonReply(t, w, `{"verified":true}`)
		} else {
			jsonReply(t, w, `{"verified":false}`)
		}
	})
	mux.HandleFunc("/a/id", func(w http.ResponseWriter, r *http.Request) { htmlReply(t, w, `<a href='/down/sid'>Download</a>`) })
	mux.HandleFunc("/down/sid", func(w http.ResponseWriter, r *http.Request) {
		htmlReply(t, w, `<div class='download-wechat'><span class='download-wechat-code'>123456</span></div><button class='download-submit'>Download</button>`)
	})
	mux.HandleFunc("/api/sub/down", func(w http.ResponseWriter, r *http.Request) {
		if !verified.Load() {
			jsonReply(t, w, `{"success":false}`)
			return
		}
		jsonReply(t, w, `{"success":true,"url":"/file.srt"}`)
	})
	mux.HandleFunc("/file.srt", func(w http.ResponseWriter, r *http.Request) { htmlReply(t, w, "<html>still a challenge</html>") })
	client, server := mockClient(t, mux, nil)
	_, err := client.Download(context.Background(), Candidate{Provider: SubHD, ID: "id", PageURL: server.URL + "/a/id"})
	var challenge *ChallengeError
	if !errors.As(err, &challenge) {
		t.Fatal(err)
	}
	if challenge.Challenge.Kind != "wechat" || challenge.Challenge.Code != "123456" {
		t.Fatalf("wechat: %+v", challenge)
	}
	verified.Store(true)
	if _, err := client.Resume(context.Background(), challenge.Challenge.ID, Verification{}); !errors.Is(err, ErrInvalidDownload) {
		t.Fatal(err)
	}
	state, _ := client.Challenge(challenge.Challenge.ID)
	if state.State != ChallengeFailed {
		t.Fatalf("HTML file marked successful: %+v", state)
	}
}
