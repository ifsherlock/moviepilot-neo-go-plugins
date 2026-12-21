package online

import (
	"context"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func headerTestClient(t *testing.T, agent string, status int, body string, configure ...func(*Config)) (*Client, *http.Header, *int) {
	t.Helper()
	var received http.Header
	calls := 0
	cfg := Config{
		UserAgent: agent,
		SubHD:     SubHDConfig{BaseURL: "https://subhd.invalid"},
		HTTPClient: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			calls++
			received = r.Header.Clone()
			return &http.Response{StatusCode: status, Header: make(http.Header),
				Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
		})},
	}
	for _, apply := range configure {
		apply(&cfg)
	}
	client, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return client, &received, &calls
}

func TestSubHDDefaultHeadersIsolatedByProvider(t *testing.T) {
	for _, provider := range []string{SubHD, ASSRT, OpenSubtitles, SubtitleCat, SubDL} {
		t.Run(provider, func(t *testing.T) {
			client, received, calls := headerTestClient(t, "", http.StatusOK, "ok")
			root := client.cfg.SubHD.BaseURL
			_, err := client.request(context.Background(), provider, http.MethodGet, root+"/search/Film", root, nil, nil, 1024)
			if err != nil {
				t.Fatal(err)
			}
			want := http.Header{"User-Agent": {"MoviePilot-Neo-Subtitle/1.0"}}
			if provider == SubHD {
				want = http.Header{
					"User-Agent":      {"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/125.0 Safari/537.36"},
					"Accept":          {"text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8"},
					"Accept-Language": {"zh-CN,zh;q=0.9,en;q=0.8"},
					"Referer":         {root},
				}
			}
			if !reflect.DeepEqual(*received, want) || *calls != 1 {
				t.Fatalf("headers=%v want=%v calls=%d", *received, want, *calls)
			}
		})
	}
}

func TestSubHDExplicitUserAgentPreserved(t *testing.T) {
	for _, provider := range []string{SubHD, ASSRT, OpenSubtitles, SubtitleCat, SubDL} {
		for _, agent := range []string{"Explicit-Agent/2.0", "MoviePilot-Neo-Subtitle/1.0"} {
			t.Run(provider+"/"+agent, func(t *testing.T) {
				client, received, calls := headerTestClient(t, agent, http.StatusOK, "ok")
				root := client.cfg.SubHD.BaseURL
				headers := http.Header{"User-Agent": {"request-agent"}, "Accept": {"application/json"}}
				before := headers.Clone()
				_, err := client.request(context.Background(), provider, http.MethodGet, root+"/api", root, headers, nil, 1024)
				if err != nil {
					t.Fatal(err)
				}
				if received.Get("User-Agent") != agent || received.Get("Accept") != "application/json" || *calls != 1 {
					t.Fatalf("headers=%v calls=%d", *received, *calls)
				}
				if provider != SubHD && (received.Get("Accept-Language") != "" || received.Get("Referer") != "") {
					t.Fatalf("SubHD defaults leaked to %s: %v", provider, *received)
				}
				if !reflect.DeepEqual(headers, before) {
					t.Fatal("caller headers were mutated")
				}
			})
		}
	}
}

func TestSubHDHeaderOverrides(t *testing.T) {
	for _, test := range []struct {
		name    string
		headers http.Header
	}{
		{"JSON", http.Header{"Accept": {"application/json"}, "Content-Type": {"application/json"}, "Referer": {"https://subhd.invalid/down/id"}}},
		{"custom", http.Header{"Accept": {"application/octet-stream"}, "Accept-Language": {"en-US,en;q=0.8"}, "Referer": {"https://subhd.invalid/a/id"}, "X-Request-Id": {"fixture"}}},
	} {
		t.Run(test.name, func(t *testing.T) {
			client, received, calls := headerTestClient(t, "", http.StatusOK, "ok")
			root := client.cfg.SubHD.BaseURL
			before := test.headers.Clone()
			_, err := client.request(context.Background(), SubHD, http.MethodPost, root+"/api", root, test.headers, []byte(`{}`), 1024)
			if err != nil {
				t.Fatal(err)
			}
			for key, values := range test.headers {
				if !reflect.DeepEqual(received.Values(key), values) {
					t.Errorf("%s=%v want=%v", key, received.Values(key), values)
				}
			}
			if received.Get("Accept-Language") == "" || !strings.HasPrefix(received.Get("User-Agent"), "Mozilla/5.0") || *calls != 1 {
				t.Fatalf("missing SubHD defaults: %v calls=%d", *received, *calls)
			}
			if !reflect.DeepEqual(test.headers, before) {
				t.Fatal("caller headers were mutated")
			}
		})
	}
}

func TestSubHDSearchUsesWebHeaders(t *testing.T) {
	client, received, calls := headerTestClient(t, "", http.StatusOK, `<a href="/a/id">Film 简体.srt</a>`)
	items, err := client.Search(context.Background(), SubHD, Query{Keyword: "Film"})
	if err != nil || len(items) != 1 || *calls != 1 {
		t.Fatalf("search=%+v err=%v calls=%d", items, err, *calls)
	}
	if !strings.HasPrefix(received.Get("User-Agent"), "Mozilla/5.0") ||
		!strings.Contains(received.Get("Accept"), "text/html") ||
		received.Get("Accept-Language") == "" || received.Get("Referer") != client.cfg.SubHD.BaseURL {
		t.Fatalf("search headers=%v", *received)
	}
}

func TestSubHDForbiddenClassification(t *testing.T) {
	for _, test := range []struct {
		provider string
		status   int
		want     error
	}{
		{SubHD, http.StatusForbidden, ErrHTTP},
		{SubHD, http.StatusUnauthorized, ErrAuthentication},
		{SubHD, http.StatusTooManyRequests, ErrRateLimited},
		{ASSRT, http.StatusForbidden, ErrAuthentication},
		{OpenSubtitles, http.StatusForbidden, ErrAuthentication},
		{SubtitleCat, http.StatusForbidden, ErrAuthentication},
		{SubDL, http.StatusForbidden, ErrAuthentication},
	} {
		t.Run(test.provider+"/"+http.StatusText(test.status), func(t *testing.T) {
			const privateBody = "private-response-body"
			client, _, calls := headerTestClient(t, "", test.status, privateBody)
			root := client.cfg.SubHD.BaseURL
			result, err := client.request(context.Background(), test.provider, http.MethodGet, root+"/search/Film", root, nil, nil, 1024)
			var source *Error
			if !errors.Is(err, test.want) || !errors.As(err, &source) || source.StatusCode != test.status {
				t.Fatalf("error=%v want=%v status=%d", err, test.want, test.status)
			}
			if string(result.body) != privateBody || strings.Contains(err.Error(), privateBody) || *calls != 1 {
				t.Fatalf("response/error handling or request count changed: err=%v calls=%d", err, *calls)
			}
			if test.provider == SubHD && test.status == http.StatusForbidden &&
				(errors.Is(err, ErrAuthentication) || !strings.Contains(err.Error(), "access denied") || !strings.Contains(err.Error(), "HTTP 403")) {
				t.Fatalf("SubHD denial misclassified: %v", err)
			}
		})
	}
}
