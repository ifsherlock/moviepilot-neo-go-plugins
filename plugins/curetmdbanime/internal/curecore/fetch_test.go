package curecore

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
)

func TestFetchTMDBUsesOnlyPluginCredentials(t *testing.T) {
	const body = `{ "id":123, "unknown":[2,1] }`
	params := url.Values{"language": {"zh-CN"}, "include_image_language": {"zh", "en"}, "api_key": {"host", "duplicate"}, "API_KEY": {"host"}, "Authorization": {"host"}, "session_id": {"host"}}
	before := params.Encode()
	e, err := newEngine(Options{TMDBAPIKey: "test-only"}, roundTrip(func(r *http.Request) (*http.Response, error) {
		want := url.Values{"language": {"zh-CN"}, "include_image_language": {"zh", "en"}, "api_key": {"test-only"}}
		if r.Method != http.MethodGet || r.URL.Scheme != "https" || r.URL.Host != "api.themoviedb.org" || r.URL.Path != "/3/tv/123" || r.Header.Get("Authorization") != "" || !reflect.DeepEqual(r.URL.Query(), want) {
			t.Error("unexpected destination, credentials or query")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	defer e.Stop()
	for _, path := range []string{"tv/123", "/tv/123", "/3/tv/123"} {
		raw, err := e.FetchTMDB(t.Context(), path, params)
		if err != nil || string(raw) != body || params.Encode() != before {
			t.Fatalf("%s: modified response or params: %v", path, err)
		}
	}
}

func TestFetchTMDBRejectsUnsafeInput(t *testing.T) {
	tr := roundTrip(func(*http.Request) (*http.Response, error) {
		t.Error("unexpected network request")
		return nil, errors.New("unexpected network request")
	})
	offline, err := newEngine(Options{}, tr)
	if err != nil {
		t.Fatal(err)
	}
	defer offline.Stop()
	if _, err := offline.FetchTMDB(t.Context(), "tv/123", url.Values{"api_key": {"host"}}); !errors.Is(err, ErrTMDBKeyRequired) {
		t.Fatal(err)
	}
	e, err := newEngine(Options{TMDBAPIKey: "test-only"}, tr)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Stop()
	for _, path := range []string{"", "https://example.org/tv/123", "//example.org", "/3/../4/list", "/3/%2e%2e/list", "tv/1?api_key=host", "tv/1#host", "tv/1\\other"} {
		if _, err := e.FetchTMDB(t.Context(), path, nil); err == nil || strings.Contains(err.Error(), "host") {
			t.Errorf("unsafe path accepted or echoed: %q", path)
		}
	}
	e.Stop()
	if _, err := e.FetchTMDB(t.Context(), "tv/123", nil); !errors.Is(err, ErrStopped) {
		t.Fatal(err)
	}
}

func TestFetchTMDBErrorsHideCredentials(t *testing.T) {
	e, err := newEngine(Options{TMDBAPIKey: "test-only"}, roundTrip(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/3/tv/1":
			return nil, fmt.Errorf("transport failed at %s", r.URL)
		case "/3/tv/2":
			return &http.Response{StatusCode: 302, Header: http.Header{"Location": {"https://example.org"}}, Body: http.NoBody}, nil
		case "/3/tv/3":
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("invalid test-only"))}, nil
		default:
			t.Error("followed a redirect")
			return nil, errors.New("unexpected request")
		}
	}))
	if err != nil {
		t.Fatal(err)
	}
	defer e.Stop()
	for _, path := range []string{"tv/1", "tv/2", "tv/3"} {
		raw, err := e.FetchTMDB(t.Context(), path, nil)
		if raw != nil || err == nil || strings.Contains(err.Error(), "test-only") {
			t.Errorf("%s: expected a sanitized error and no body", path)
		}
	}
}
