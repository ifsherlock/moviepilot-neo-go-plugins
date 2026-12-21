package online_test

import (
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

	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/online"
)

const verifiedSubtitle = "1\n00:00:01,000 --> 00:00:02,000\nVerified subtitle\n"

func writeVerificationResponse(t *testing.T, w http.ResponseWriter, contentType, body string) {
	t.Helper()
	w.Header().Set("Content-Type", contentType)
	if _, err := io.WriteString(w, body); err != nil {
		t.Error(err)
	}
}

func waitingVerification(t *testing.T, err error) online.Challenge {
	t.Helper()
	var waiting *online.ChallengeError
	if !errors.Is(err, online.ErrVerificationRequired) || !errors.As(err, &waiting) {
		t.Fatalf("expected a real waiting challenge, got %v", err)
	}
	if waiting.Challenge.State != online.ChallengeWaiting || waiting.Challenge.ID == "" {
		t.Fatalf("invalid waiting snapshot: %+v", waiting.Challenge)
	}
	return waiting.Challenge
}

// Exercise the API exactly as a task consumer does, without using package internals.
func TestHumanVerificationPublicLifecycle(t *testing.T) {
	for _, kind := range []string{"captcha", "browser", "wechat"} {
		t.Run(kind, func(t *testing.T) {
			var released atomic.Bool
			var files atomic.Int32
			mux := http.NewServeMux()
			mux.HandleFunc("/api/wechat-gate/status", func(w http.ResponseWriter, r *http.Request) {
				if err := json.NewEncoder(w).Encode(map[string]bool{"verified": released.Load()}); err != nil {
					t.Error(err)
				}
			})
			mux.HandleFunc("/a/id", func(w http.ResponseWriter, r *http.Request) {
				if kind == "browser" {
					cookie, err := r.Cookie("human-session")
					if err != nil || cookie.Value != "verified" {
						w.WriteHeader(http.StatusForbidden)
						writeVerificationResponse(t, w, "text/html", "<html><title>Just a moment</title><div class='cf-chl-widget'></div></html>")
						return
					}
				}
				writeVerificationResponse(t, w, "text/html", "<a href='/down/sid'>Download</a>")
			})
			mux.HandleFunc("/down/sid", func(w http.ResponseWriter, r *http.Request) {
				page := "<button class='download-submit'>Download</button>"
				if kind == "wechat" {
					page += "<div class='download-wechat'><span class='download-wechat-code'>123456</span></div>"
				}
				writeVerificationResponse(t, w, "text/html", page)
			})
			mux.HandleFunc("/api/sub/down", func(w http.ResponseWriter, r *http.Request) {
				var input map[string]string
				if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
					t.Error(err)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				if r.Method != http.MethodPost || input["sid"] != "sid" {
					t.Error("resume changed the download protocol")
				}
				if kind == "captcha" && input["cap"] != "human-code" {
					writeVerificationResponse(t, w, "application/json", `{"success":false,"pass":false,"msg":"<svg><text>Captcha</text></svg>"}`)
					return
				}
				if kind == "wechat" && !released.Load() {
					writeVerificationResponse(t, w, "application/json", `{"success":false}`)
					return
				}
				writeVerificationResponse(t, w, "application/json", `{"success":true,"url":"/file.srt"}`)
			})
			mux.HandleFunc("/file.srt", func(w http.ResponseWriter, r *http.Request) {
				files.Add(1)
				writeVerificationResponse(t, w, "application/x-subrip", verifiedSubtitle)
			})
			server := httptest.NewServer(mux)
			t.Cleanup(server.Close)
			client, err := online.New(online.Config{HTTPClient: server.Client(), SubHD: online.SubHDConfig{BaseURL: server.URL}})
			if err != nil {
				t.Fatal(err)
			}
			downloadCtx, cancelDownload := context.WithCancel(context.Background())
			t.Cleanup(cancelDownload)
			_, err = client.Download(downloadCtx, online.Candidate{Provider: online.SubHD, ID: "id"})
			first := waitingVerification(t, err)
			if first.Kind != kind || first.PageURL == "" || !first.ExpiresAt.After(first.CreatedAt) {
				t.Fatalf("challenge metadata: %+v", first)
			}
			if kind == "captcha" && (first.ContentType != "image/svg+xml" || !strings.Contains(first.Content, "<svg>")) {
				t.Fatalf("missing captcha content: %+v", first)
			}
			if kind == "wechat" && first.Code != "123456" {
				t.Fatalf("missing server verification code: %+v", first)
			}
			// Ending the short download request must not end the human wait.
			cancelDownload()
			_, err = client.Resume(context.Background(), first.ID, online.Verification{})
			again := waitingVerification(t, err)
			if again.ID != first.ID || !again.ExpiresAt.Equal(first.ExpiresAt) || files.Load() != 0 {
				t.Fatalf("unverified resume changed identity/deadline or fetched a file: %+v", again)
			}
			input := online.Verification{}
			switch kind {
			case "captcha":
				input.CaptchaCode = "human-code"
			case "browser":
				input.Cookies = []*http.Cookie{{Name: "human-session", Value: "verified", Path: "/"}}
			case "wechat":
				released.Store(true) // Only the server can release this gate.
			}
			result, err := client.Resume(context.Background(), first.ID, input)
			if err != nil || string(result.Content) != verifiedSubtitle || result.Filename != "file.srt" || files.Load() != 1 {
				t.Fatalf("verified download: %+v, files=%d, err=%v", result, files.Load(), err)
			}
			state, found := client.Challenge(first.ID)
			if !found || state.State != online.ChallengeCompleted || state.Content != "" || state.Code != "" {
				t.Fatalf("completed snapshot: %+v", state)
			}
			if _, err := client.Resume(context.Background(), first.ID, input); !errors.Is(err, online.ErrChallengeState) {
				t.Fatalf("completed challenge resumed twice: %v", err)
			}
		})
	}
}

type verificationTransport func(*http.Request) (*http.Response, error)

func (f verificationTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestHumanVerificationCancellationWinsLateDownload(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})
	mux := http.NewServeMux()
	mux.HandleFunc("/a/id", func(w http.ResponseWriter, r *http.Request) {
		writeVerificationResponse(t, w, "text/html", "<a href='/down/sid'>Download</a>")
	})
	mux.HandleFunc("/down/sid", func(w http.ResponseWriter, r *http.Request) {
		writeVerificationResponse(t, w, "text/html", "<button class='download-submit'>Download</button>")
	})
	var allowed atomic.Bool
	mux.HandleFunc("/api/sub/down", func(w http.ResponseWriter, r *http.Request) {
		body := `{"success":false,"pass":false,"msg":"Enter captcha"}`
		if allowed.Load() {
			body = `{"success":true,"url":"/file.srt"}`
		}
		writeVerificationResponse(t, w, "application/json", body)
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	httpClient := server.Client()
	transport := httpClient.Transport
	httpClient.Transport = verificationTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/file.srt" {
			return transport.RoundTrip(r)
		}
		close(entered)
		<-release // Simulate a transport returning success after cancellation.
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/x-subrip"}}, Body: io.NopCloser(strings.NewReader(verifiedSubtitle)), Request: r}, nil
	})
	client, err := online.New(online.Config{HTTPClient: httpClient, SubHD: online.SubHDConfig{BaseURL: server.URL}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.Download(context.Background(), online.Candidate{Provider: online.SubHD, ID: "id"})
	waiting := waitingVerification(t, err)
	allowed.Store(true)
	result := make(chan error, 1)
	go func() {
		file, err := client.Resume(context.Background(), waiting.ID, online.Verification{CaptchaCode: "human-code"})
		if len(file.Content) != 0 {
			t.Error("cancelled verification published a file")
		}
		result <- err
	}()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("resume did not reach file download")
	}
	state, _ := client.Challenge(waiting.ID)
	if state.State != online.ChallengeResuming {
		t.Fatalf("in-flight state: %+v", state)
	}
	if err := client.CancelChallenge(waiting.ID); err != nil {
		t.Fatal(err)
	}
	close(release)
	select {
	case err := <-result:
		if !errors.Is(err, online.ErrChallengeCancelled) {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("resume did not return")
	}
	state, _ = client.Challenge(waiting.ID)
	if state.State != online.ChallengeCancelled {
		t.Fatalf("late result overwrote cancellation: %+v", state)
	}
}
