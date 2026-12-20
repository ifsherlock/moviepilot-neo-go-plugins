package online

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestInjectedTransportAndPrivateCookieJar(t *testing.T) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	root, _ := url.Parse("https://api.assrt.net")
	jar.SetCookies(root, []*http.Cookie{{Name: "host-credential", Value: "never-import", Path: "/"}})
	var calls atomic.Int32
	transport := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		if r.Header.Get("Cookie") != "" {
			t.Error("host cookies were imported")
		}
		if r.Header.Get("User-Agent") != "Plugin Agent 1" {
			t.Error("user agent injection")
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Set-Cookie": {"private-session=value; Path=/"}}, Body: io.NopCloser(strings.NewReader(`{"status":0,"subs":[]}`)), Request: r}, nil
	})
	injected := &http.Client{Transport: transport, Jar: jar}
	c, err := New(Config{HTTPClient: injected, UserAgent: "Plugin Agent 1", ASSRT: APIConfig{APIKey: testKey}})
	if err != nil {
		t.Fatal(err)
	}
	items, err := c.Search(context.Background(), ASSRT, Query{Keyword: "movie"})
	if err != nil || len(items) != 0 || calls.Load() != 1 {
		t.Fatalf("transport: %+v %v calls=%d", items, err, calls.Load())
	}
	if injected.Jar != jar {
		t.Fatal("original client modified")
	}
	for _, cookie := range jar.Cookies(root) {
		if cookie.Name == "private-session" {
			t.Fatal("plugin cookie written to host jar")
		}
	}
}

func TestCredentialsCannotFollowCrossOriginRedirect(t *testing.T) {
	var leaked atomic.Int32
	foreign := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { leaked.Add(1); jsonReply(t, w, `{"status":0,"subs":[]}`) }))
	defer foreign.Close()
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/sub/search", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, foreign.URL+"/steal", http.StatusFound)
	})
	c, _ := mockClient(t, mux, nil)
	_, err := c.Search(context.Background(), ASSRT, Query{Keyword: "x"})
	if !errors.Is(err, ErrProtocol) || !errors.Is(err, ErrHTTP) {
		t.Fatalf("redirect error: %v", err)
	}
	if leaked.Load() != 0 {
		t.Fatal("foreign request was sent")
	}
}

func TestDownloadLimitsAndPayloadValidation(t *testing.T) {
	for _, test := range []struct {
		name, body, ctype string
		limit             int64
		want              error
	}{
		{"oversize", strings.Repeat("x", 33), "application/octet-stream", 32, ErrTooLarge},
		{"empty", "", "application/octet-stream", 0, ErrEmptyDownload},
		{"html", "\uFEFF  <html>challenge</html>", "application/octet-stream", 0, ErrInvalidDownload},
		{"html type", subtitleBytes, "text/html", 0, ErrInvalidDownload},
		{"JSON", `{"error":"quota"}`, "application/json", 0, ErrInvalidDownload},
		{"error XML", "<error>denied</error>", "text/xml", 0, ErrInvalidDownload},
		{"ASS", "[Script Info]\nTitle: subtitle\n[V4+ Styles]\n", "application/octet-stream", 0, nil},
		{"TTML", `<?xml version="1.0"?><tt><body><p>字幕</p></body></tt>`, "application/ttml+xml", 0, nil},
		{"SAMI", "<SAMI><BODY>字幕</BODY></SAMI>", "text/plain", 0, nil},
		{"MicroDVD", "{1}{100}字幕", "text/plain", 0, nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			mux := http.NewServeMux()
			mux.HandleFunc("/file", func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", test.ctype)
				w.Header().Set("Content-Disposition", `attachment; filename="../../test.srt"`)
				if _, err := io.WriteString(w, test.body); err != nil {
					t.Error(err)
				}
			})
			c, server := mockClient(t, mux, func(cfg *Config) { cfg.MaxDownloadBytes = test.limit })
			got, err := c.Download(context.Background(), Candidate{Provider: SubDL, ID: "id", DownloadURL: server.URL + "/file"})
			if test.want != nil {
				if !errors.Is(err, test.want) {
					t.Fatalf("want %v, got %v", test.want, err)
				}
				return
			}
			if err != nil || string(got.Content) != test.body || got.Filename != "test.srt" {
				t.Fatalf("valid subtitle: %+v %v", got, err)
			}
		})
	}
}

func TestMetadataLimitAndHTTPFailures(t *testing.T) {
	for _, test := range []struct {
		status int
		body   string
		limit  int64
		want   error
	}{
		{200, strings.Repeat("x", 100), 32, ErrTooLarge},
		{401, "key=" + testKey, 0, ErrAuthentication},
		{429, "key=" + testKey, 0, ErrRateLimited},
		{503, "key=" + testKey, 0, ErrHTTP},
		{206, subtitleBytes, 0, ErrHTTP},
	} {
		t.Run(http.StatusText(test.status), func(t *testing.T) {
			mux := http.NewServeMux()
			var calls atomic.Int32
			mux.HandleFunc("/v1/sub/search", func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				w.WriteHeader(test.status)
				jsonReply(t, w, test.body)
			})
			c, _ := mockClient(t, mux, func(cfg *Config) { cfg.MaxResponseBytes = test.limit })
			_, err := c.Search(context.Background(), ASSRT, Query{Keyword: "x"})
			if !errors.Is(err, test.want) || strings.Contains(err.Error(), testKey) {
				t.Fatalf("error: %v", err)
			}
			if calls.Load() != 1 {
				t.Fatal("unexpected retries")
			}
		})
	}
}

func TestHTTPContextCancellationAndTimeout(t *testing.T) {
	for _, mode := range []string{"cancel", "timeout"} {
		t.Run(mode, func(t *testing.T) {
			entered := make(chan struct{}, 1)
			mux := http.NewServeMux()
			mux.HandleFunc("/file", func(w http.ResponseWriter, r *http.Request) { entered <- struct{}{}; <-r.Context().Done() })
			c, server := mockClient(t, mux, func(cfg *Config) {
				if mode == "timeout" {
					cfg.Timeout = 50 * time.Millisecond
				}
			})
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			result := make(chan error, 1)
			go func() {
				_, err := c.Download(ctx, Candidate{Provider: SubDL, ID: "id", DownloadURL: server.URL + "/file"})
				result <- err
			}()
			select {
			case <-entered:
			case <-time.After(3 * time.Second):
				t.Fatal("HTTP did not start")
			}
			want := context.DeadlineExceeded
			if mode == "cancel" {
				cancel()
				want = context.Canceled
			}
			select {
			case err := <-result:
				if !errors.Is(err, want) {
					t.Fatal(err)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("HTTP ignored context")
			}
		})
	}
}

func TestErrorsRedactURLButRetainCause(t *testing.T) {
	original := errors.New("network failure containing " + testKey)
	c, err := New(Config{HTTPClient: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) { return nil, original })}, SubDL: SubDLConfig{APIConfig: APIConfig{APIKey: testKey}}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.Search(context.Background(), SubDL, Query{Keyword: "x"})
	if !errors.Is(err, original) || !errors.Is(err, ErrHTTP) || strings.Contains(err.Error(), testKey) || strings.Contains(err.Error(), "api_key=") {
		t.Fatal(err)
	}
}

func TestConfigurationAndSourceErrors(t *testing.T) {
	for _, cfg := range []Config{
		{Timeout: -1}, {MaxDownloadBytes: -1}, {MaxResponseBytes: -1}, {ChallengeTTL: -1},
		{UserAgent: "bad\r\nheader"}, {SubHD: SubHDConfig{BaseURL: "file:///unsafe"}},
		{ASSRT: APIConfig{APIURL: "https://user:password@example.invalid"}},
		{SubDL: SubDLConfig{APIConfig: APIConfig{APIURL: "https://example.invalid?key=bad"}}},
	} {
		if _, err := New(cfg); !errors.Is(err, ErrConfiguration) {
			t.Fatalf("accepted invalid config: %v", err)
		}
	}
	c, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{ASSRT, OpenSubtitles, SubDL} {
		if _, err := c.Search(context.Background(), p, Query{Keyword: "x"}); !errors.Is(err, ErrConfiguration) {
			t.Fatalf("missing source key: %s %v", p, err)
		}
	}
	if _, err := c.Search(context.Background(), "unknown", Query{}); !errors.Is(err, ErrProvider) {
		t.Fatal(err)
	}
	if _, err := c.Search(nil, SubHD, Query{}); !errors.Is(err, ErrProtocol) {
		t.Fatal(err)
	}
	if _, err := c.Search(context.Background(), SubHD, Query{Keyword: "x", Season: -1}); !errors.Is(err, ErrProtocol) {
		t.Fatal(err)
	}
	if _, err := c.Download(context.Background(), Candidate{Provider: "unknown", ID: "x"}); !errors.Is(err, ErrProvider) {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.Download(ctx, Candidate{Provider: ASSRT, ID: "1"}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(Candidate{Provider: ASSRT, ID: "1"})
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(encoded, &fields); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"provider", "id", "title", "language", "format", "download_url", "season", "episode"} {
		if _, ok := fields[field]; !ok {
			t.Fatalf("missing JSON field %s", field)
		}
	}
}
