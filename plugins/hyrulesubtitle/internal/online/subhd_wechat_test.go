package online

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
)

func TestSubHDWechatAPIChallengeLifecycle(t *testing.T) {
	for _, tc := range []struct {
		stage, page, code string
	}{
		{"down", "/down/prepared_1", "001234"},
		{"prepare-download", "/a/id", "007891"},
	} {
		t.Run(tc.stage, func(t *testing.T) {
			testSubHDWechatAPIChallengeLifecycle(t, tc.stage, tc.page, tc.code)
		})
	}
}

func testSubHDWechatAPIChallengeLifecycle(t *testing.T, stage, page, code string) {
	t.Helper()
	wechatForbidden := func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		jsonReply(t, w, `{"success":false,"msg":"请先在公众号发送页面上的数字，再点击下载。","pass":false,"url":null,"wechatRequired":true}`)
	}
	mux := http.NewServeMux()
	var verified atomic.Bool
	var mu sync.Mutex
	var requests []string
	prepares := 0
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		requests = append(requests, r.Method+" "+r.URL.Path)
		requireCookie := func(name, value string) {
			cookie, err := r.Cookie(name)
			if err != nil || cookie.Value != value {
				t.Errorf("%s: expected updated %s cookie", r.URL.Path, name)
			}
		}
		switch r.URL.Path {
		case "/a/id":
			if verified.Load() {
				requireCookie("wechat-verified", "human-confirmed")
			}
			htmlReply(t, w, `<button data-sid='id'>Download</button>`)
		case "/api/sub/prepare-download":
			prepares++
			var input map[string]string
			decodeBody(t, r, &input)
			if r.Method != http.MethodPost || input["sid"] != "id" {
				t.Error("prepare must POST the original subtitle ID")
			}
			if prepares > 1 {
				requireCookie("wechat-verified", "human-confirmed")
			}
			if stage == "prepare-download" && !verified.Load() {
				wechatForbidden(w)
				return
			}
			http.SetCookie(w, &http.Cookie{Name: "prepared", Value: fmt.Sprint(prepares), Path: "/"})
			jsonReply(t, w, fmt.Sprintf(`{"success":true,"data":{"url":"/down/prepared_%d"}}`, prepares))
		case "/down/prepared_1", "/down/prepared_2":
			htmlReply(t, w, `<button class='download-submit'>Download</button>`)
		case "/api/sub/down":
			var input map[string]string
			decodeBody(t, r, &input)
			if r.Method != http.MethodPost || input["sid"] != fmt.Sprintf("prepared_%d", prepares) || input["cap"] != "" {
				t.Error("download must use the current prepared ID without a captcha")
			}
			requireCookie("prepared", fmt.Sprint(prepares))
			if !verified.Load() {
				wechatForbidden(w)
				return
			}
			if prepares != 2 {
				t.Error("verified resume reused the expired prepared page")
			}
			requireCookie("wechat-verified", "human-confirmed")
			jsonReply(t, w, `{"success":true,"url":"/file.srt"}`)
		case "/api/wechat-gate/code":
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Errorf("read code request: %v", err)
			}
			_, hasContentType := r.Header["Content-Type"]
			if r.Method != http.MethodPost || len(body) != 0 || r.ContentLength != 0 || hasContentType {
				t.Errorf("code requires an empty POST without Content-Type: method=%s bytes=%d length=%d content-type-present=%t", r.Method, len(body), r.ContentLength, hasContentType)
			}
			if r.Header.Get("Referer") != "http://"+r.Host+page {
				t.Error("code request lost the referring page")
			}
			jsonReply(t, w, fmt.Sprintf(`{"code":%q}`, code))
		case "/api/wechat-gate/status":
			if r.Method != http.MethodGet || r.Header.Get("Cache-Control") != "no-store" {
				t.Error("status must be a non-cached GET")
			}
			if verified.Load() {
				http.SetCookie(w, &http.Cookie{Name: "wechat-verified", Value: "human-confirmed", Path: "/"})
			}
			jsonReply(t, w, fmt.Sprintf(`{"verified":%t}`, verified.Load()))
		case "/file.srt":
			requireCookie("wechat-verified", "human-confirmed")
			if r.Header.Get("Referer") != "http://"+r.Host+"/down/prepared_2" {
				t.Error("file download reused the old prepared-page referer")
			}
			fileReply(t, w)
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	})
	client, server := mockClient(t, mux, nil)
	item := Candidate{Provider: SubHD, ID: "id", PageURL: server.URL + "/a/id"}
	assertRequests := func(want []string) {
		t.Helper()
		mu.Lock()
		defer mu.Unlock()
		if !slices.Equal(requests, want) {
			t.Fatalf("request sequence:\n got %v\nwant %v", requests, want)
		}
	}
	ctx := context.Background()
	result, err := client.Download(ctx, item)
	first := requireSubHDWechatAPIChallenge(t, err)
	if len(result.Content) != 0 || first.ID == "" || first.Code != code || first.PageURL != server.URL+page {
		t.Fatalf("initial WeChat challenge: %+v", first)
	}
	want := []string{"GET /a/id", "POST /api/sub/prepare-download"}
	if stage == "down" {
		want = append(want, "GET /down/prepared_1", "POST /api/sub/down")
	}
	want = append(want, "POST /api/wechat-gate/code")
	assertRequests(want)
	for attempt := 0; attempt < 2; attempt++ {
		result, err = client.Resume(ctx, first.ID, Verification{})
		repeated := requireSubHDWechatAPIChallenge(t, err)
		if len(result.Content) != 0 || repeated.ID != first.ID || repeated.Code != first.Code || !repeated.ExpiresAt.Equal(first.ExpiresAt) {
			t.Fatalf("unverified check replaced the challenge/code: %+v", repeated)
		}
		state, ok := client.Challenge(first.ID)
		if !ok || state.State != ChallengeWaiting || state.Code != first.Code {
			t.Fatalf("unverified check did not retain waiting state: %+v", state)
		}
		want = append(want, "GET /api/wechat-gate/status")
		assertRequests(want)
	}
	verified.Store(true)
	result, err = client.Resume(ctx, first.ID, Verification{})
	if err != nil || string(result.Content) != subtitleBytes || result.Filename != "test.srt" || result.Candidate.ID != item.ID {
		t.Fatalf("verified download: filename=%q bytes=%d err=%v", result.Filename, len(result.Content), err)
	}
	want = append(want, "GET /api/wechat-gate/status", "GET /a/id", "POST /api/sub/prepare-download", "GET /down/prepared_2", "POST /api/sub/down", "GET /file.srt")
	assertRequests(want)
	state, ok := client.Challenge(first.ID)
	if !ok || state.State != ChallengeCompleted || state.Code != "" {
		t.Fatalf("successful download did not complete the original challenge: %+v", state)
	}
}

func requireSubHDWechatAPIChallenge(t *testing.T, err error) Challenge {
	t.Helper()
	var challenge *ChallengeError
	if !errors.As(err, &challenge) || !errors.Is(err, ErrVerificationRequired) {
		t.Fatalf("expected a WeChat challenge, not a generic 403: %v", err)
	}
	if challenge.Challenge.Kind != "wechat" || challenge.Challenge.State != ChallengeWaiting || errors.Is(err, ErrHTTP) || errors.Is(err, ErrAuthentication) {
		t.Fatalf("wrong WeChat gate classification: %+v", challenge.Challenge)
	}
	return challenge.Challenge
}

func TestSubHDDownloadAPIGate403Classification(t *testing.T) {
	for _, test := range []struct {
		name, stage, body, kind string
		want                    error
	}{
		{"dailyLimitReached", "down", `{"success":false,"dailyLimitReached":true,"pass":false,"msg":"not a captcha"}`, "", ErrRateLimited},
		{"turnstileRequired", "down", `{"success":false,"turnstileRequired":true,"pass":false,"msg":"not a captcha"}`, "browser", ErrVerificationRequired},
		{"ordinaryForbidden", "down", `{"success":false,"message":"Forbidden"}`, "", ErrHTTP},
		{"ordinaryForbiddenOnPrepare", "prepare-download", `{"success":false,"message":"Forbidden"}`, "", ErrHTTP},
	} {
		t.Run(test.name, func(t *testing.T) {
			mux := http.NewServeMux()
			var posts atomic.Int32
			mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/a/id":
					if test.stage == "prepare-download" {
						htmlReply(t, w, `<button data-sid='id'>Download</button>`)
						return
					}
					htmlReply(t, w, `<a href='/down/sid'>Download</a>`)
				case "/down/sid":
					htmlReply(t, w, `<button class='download-submit'>Download</button>`)
				case "/api/sub/" + test.stage:
					posts.Add(1)
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(http.StatusForbidden)
					jsonReply(t, w, test.body)
				default:
					t.Errorf("gate unexpectedly requested %s", r.URL.Path)
					http.NotFound(w, r)
				}
			})
			client, server := mockClient(t, mux, nil)
			result, err := client.Download(context.Background(), Candidate{Provider: SubHD, ID: "id", PageURL: server.URL + "/a/id"})
			if !errors.Is(err, test.want) || len(result.Content) != 0 || posts.Load() != 1 {
				t.Fatalf("gate classification: posts=%d bytes=%d err=%v", posts.Load(), len(result.Content), err)
			}
			var challenge *ChallengeError
			if test.kind != "" {
				if !errors.As(err, &challenge) || challenge.Challenge.Kind != test.kind || challenge.Challenge.State != ChallengeWaiting || challenge.Challenge.Code != "" || errors.Is(err, ErrHTTP) {
					t.Fatalf("turnstile must require a browser, not captcha: %v", err)
				}
				return
			}
			if errors.As(err, &challenge) || errors.Is(err, ErrVerificationRequired) {
				t.Fatalf("non-verification 403 created a captcha challenge: %v", err)
			}
			if test.want == ErrRateLimited && errors.Is(err, ErrHTTP) {
				t.Fatalf("daily limit treated as a generic 403: %v", err)
			}
			if test.want == ErrHTTP {
				var source *Error
				if !errors.As(err, &source) || source.StatusCode != http.StatusForbidden {
					t.Fatalf("ordinary 403 lost its HTTP status: %v", err)
				}
			}
		})
	}
}
