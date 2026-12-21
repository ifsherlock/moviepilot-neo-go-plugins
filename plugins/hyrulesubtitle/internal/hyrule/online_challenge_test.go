package hyrule

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/4Nest/moviepilot-neo-go/pkg/pluginsdk"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/contract"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/jobqueue"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/online"
)

const challengeSubtitle = "1\n00:00:01,000 --> 00:00:03,000\n你好，人工验证字幕。\n"

type challengeBridge struct {
	*testBridge
	send       func(pluginsdk.NotifyMessageRequest) bool
	failWrites atomic.Bool
}

func (b *challengeBridge) ConfigSave(context.Context, map[string]any) error { return nil }
func (b *challengeBridge) WriteStorageFile(ctx context.Context, target, storage, file string, data []byte, overwrite bool) (*pluginsdk.StorageWriteResponse, error) {
	if b.failWrites.Load() {
		return nil, errors.New("mock storage unavailable")
	}
	return b.testBridge.WriteStorageFile(ctx, target, storage, file, data, overwrite)
}

type challengeSite struct {
	server       *httptest.Server
	posts, files atomic.Int32
	released     atomic.Bool
	entered      chan struct{}
}

func newChallengeSite(t *testing.T, kind string) *challengeSite {
	t.Helper()
	site := &challengeSite{}
	blocked := kind == "blocked" || kind == "direct-blocked"
	if blocked {
		site.entered = make(chan struct{})
	}
	if kind == "blocked" {
		kind = "captcha"
	}
	write := func(w http.ResponseWriter, ct, body string) {
		w.Header().Set("Content-Type", ct)
		if _, err := io.WriteString(w, body); err != nil {
			t.Error(err)
		}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/wechat-gate/status", func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewEncoder(w).Encode(map[string]bool{"verified": site.released.Load()}); err != nil {
			t.Error(err)
		}
	})
	mux.HandleFunc("/search/", func(w http.ResponseWriter, r *http.Request) {
		write(w, "text/html", "<a href='/a/id'>Film 中文.srt</a>")
	})
	mux.HandleFunc("/a/id", func(w http.ResponseWriter, r *http.Request) {
		if kind == "browser" {
			cookie, err := r.Cookie("verified-session")
			if err != nil || cookie.Value != "test-session-secret" {
				w.WriteHeader(403)
				write(w, "text/html", "<html><title>Just a moment</title><div class='cf-chl-widget'></div></html>")
				return
			}
		}
		write(w, "text/html", "<a href='/down/sid'>Download</a>")
	})
	mux.HandleFunc("/down/sid", func(w http.ResponseWriter, r *http.Request) {
		page := "<button class='download-submit'>Download</button>"
		if kind == "wechat" {
			page += "<div class='download-wechat'><span class='download-wechat-code'>123456</span></div>"
		}
		write(w, "text/html", page)
	})
	mux.HandleFunc("/api/sub/down", func(w http.ResponseWriter, r *http.Request) {
		site.posts.Add(1)
		var req map[string]string
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			w.WriteHeader(400)
			return
		}
		if req["sid"] != "sid" {
			t.Error("lost source sid")
		}
		if kind == "captcha" && req["cap"] != "valid-code" {
			write(w, "application/json", `{"success":false,"pass":false,"msg":"<svg><text>Captcha</text></svg>"}`)
			return
		}
		if kind == "wechat" && !site.released.Load() {
			write(w, "application/json", `{"success":false}`)
			return
		}
		write(w, "application/json", `{"success":true,"url":"/Film.zh.srt"}`)
	})
	mux.HandleFunc("/Film.zh.srt", func(w http.ResponseWriter, r *http.Request) {
		site.files.Add(1)
		if blocked {
			close(site.entered)
			<-r.Context().Done()
			return
		}
		write(w, "application/x-subrip", challengeSubtitle)
	})
	site.server = httptest.NewServer(mux)
	t.Cleanup(site.server.Close)
	return site
}

func newChallengeService(t *testing.T, site *challengeSite) (*Service, *challengeBridge, map[string]any) {
	t.Helper()
	b := &challengeBridge{testBridge: &testBridge{files: map[string][]byte{"/media/Film.mkv": []byte("media")}, kv: map[string]json.RawMessage{}}}
	cfg := map[string]any{"auto_refresh": false, "ai_link_enabled": false, "providers": map[string]any{"subhd": map[string]any{"enabled": true, "base_url": site.server.URL}}}
	s, err := NewService(b, pluginsdk.InitRequest{DataDir: t.TempDir(), Config: cfg})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(context.Background()); err != nil {
			t.Error(err)
		}
	})
	return s, b, cfg
}

func challengeRequest(t *testing.T, s *Service, method, path string, body any, status int) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, httptest.NewRequest(method, path, bytes.NewReader(raw)))
	if w.Code != status {
		t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "test-session-secret") || strings.Contains(w.Body.String(), "test-api-secret") || strings.Contains(w.Body.String(), "你好，人工验证字幕") {
		t.Fatalf("private source material leaked in API response: %s", w.Body.String())
	}
	var envelope struct {
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	return envelope.Data
}

func waitChallengeJob(t *testing.T, s *Service, id, state string) jobqueue.Job {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		job, found := s.queue.Get(id)
		if found && job.State == state {
			return job
		}
		time.Sleep(time.Millisecond)
	}
	job, _ := s.queue.Get(id)
	t.Fatalf("job did not reach %s: %+v", state, job)
	return jobqueue.Job{}
}

func startChallengeJob(t *testing.T, s *Service) (jobqueue.Job, OnlineChallengeResult) {
	t.Helper()
	raw := challengeRequest(t, s, "POST", "/online/search", SearchRequest{Query: "Film", Providers: []string{online.SubHD}}, 200)
	var result SearchResult
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Candidates) != 1 {
		t.Fatalf("search: %s", raw)
	}
	req := OnlineRequest{Candidate: result.Candidates[0], Media: contract.Media{Storage: "local", Path: "/media/Film.mkv"}}
	raw = challengeRequest(t, s, "POST", "/online/apply", req, 200)
	var job jobqueue.Job
	if err := json.Unmarshal(raw, &job); err != nil {
		t.Fatal(err)
	}
	job = waitChallengeJob(t, s, job.ID, jobqueue.Completed)
	var waiting OnlineChallengeResult
	if err := json.Unmarshal(job.Result, &waiting); err != nil {
		t.Fatal(err)
	}
	if waiting.Status != "waiting_verification" || waiting.JobID != job.ID || waiting.Target.Path != req.Media.Path || waiting.ChallengeID == "" || job.Progress.Stage != "waiting_verification" {
		t.Fatalf("waiting handoff: %+v job=%+v", waiting, job)
	}
	return job, waiting
}

func decodeChallenge(t *testing.T, raw json.RawMessage) OnlineChallengeResult {
	t.Helper()
	var view OnlineChallengeResult
	if err := json.Unmarshal(raw, &view); err != nil {
		t.Fatal(err)
	}
	return view
}

func TestOnlineChallengeHTTPEndToEnd(t *testing.T) {
	for _, kind := range []string{"captcha", "browser", "wechat"} {
		t.Run(kind, func(t *testing.T) {
			site := newChallengeSite(t, kind)
			s, bridge, _ := newChallengeService(t, site)
			_, first := startChallengeJob(t, s)
			base := "/online/challenges/" + first.ChallengeID
			view := decodeChallenge(t, challengeRequest(t, s, "GET", base, nil, 200))
			if view.Challenge.Kind != kind {
				t.Fatalf("challenge type: %+v", view)
			}
			view = decodeChallenge(t, challengeRequest(t, s, "POST", base+"/resume", map[string]any{}, 200))
			if view.Status != "waiting_verification" || view.ChallengeID != first.ChallengeID || site.files.Load() != 0 {
				t.Fatalf("unverified handoff: %+v", view)
			}
			if kind == "wechat" && site.posts.Load() != 1 {
				t.Fatal("polling repeated the download before confirmation")
			}
			site.released.Store(true)
			body := map[string]any{"captcha_code": "valid-code"}
			if kind == "browser" {
				body["cookies"] = []any{map[string]any{"name": "verified-session", "value": "test-session-secret", "path": "/"}}
			}
			view = decodeChallenge(t, challengeRequest(t, s, "POST", base+"/resume", body, 202))
			if view.ContinuationJobID == "" || view.Target != first.Target {
				t.Fatalf("continuation: %+v", view)
			}
			waitChallengeJob(t, s, view.ContinuationJobID, jobqueue.Completed)
			view = decodeChallenge(t, challengeRequest(t, s, "GET", base, nil, 200))
			if view.Status != jobqueue.Completed || site.files.Load() != 1 {
				t.Fatalf("completion: %+v files=%d", view, site.files.Load())
			}
			// Repeated resume is idempotent and must not re-enter the provider.
			challengeRequest(t, s, "POST", base+"/resume", body, 202)
			bridge.mu.Lock()
			writes := bridge.writes
			bridge.mu.Unlock()
			if writes != 1 || site.files.Load() != 1 {
				t.Fatalf("duplicate application: writes=%d files=%d", writes, site.files.Load())
			}
		})
	}
}

func TestOnlineChallengeRetryUsesResumedFile(t *testing.T) {
	site := newChallengeSite(t, "captcha")
	s, bridge, _ := newChallengeService(t, site)
	_, waiting := startChallengeJob(t, s)
	bridge.failWrites.Store(true)
	view := decodeChallenge(t, challengeRequest(t, s, "POST", "/online/challenges/"+waiting.ChallengeID+"/resume", map[string]string{"captcha_code": "valid-code"}, 202))
	failed := waitChallengeJob(t, s, view.ContinuationJobID, jobqueue.Failed)
	if !strings.Contains(failed.Error, "mock storage unavailable") {
		t.Fatalf("wrong failure: %+v", failed)
	}
	posts := site.posts.Load()
	bridge.failWrites.Store(false)
	challengeRequest(t, s, "POST", "/jobs/"+failed.ID+"/retry", nil, 200)
	finished := waitChallengeJob(t, s, failed.ID, jobqueue.Completed)
	if finished.Attempt != 2 || site.posts.Load() != posts || site.files.Load() != 1 {
		t.Fatalf("retry redownloaded: %+v posts=%d files=%d", finished, site.posts.Load(), site.files.Load())
	}
}
