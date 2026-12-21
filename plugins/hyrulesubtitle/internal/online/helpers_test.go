package online

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

const subtitleBytes = "1\n00:00:01,000 --> 00:00:02,000\n字幕测试\n"
const testKey = "plugin-only-test-key"

func mockClient(t *testing.T, mux *http.ServeMux, configure func(*Config)) (*Client, *httptest.Server) {
	t.Helper()
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	cfg := Config{HTTPClient: server.Client(), SubHD: SubHDConfig{BaseURL: server.URL}, ASSRT: APIConfig{server.URL, testKey}, OpenSubtitles: OpenSubtitlesConfig{APIConfig{server.URL + "/os", testKey}, "plugin-user", "plugin-pass"}, SubtitleCat: SubtitleCatConfig{BaseURL: server.URL}, SubDL: SubDLConfig{APIConfig{server.URL + "/subdl", testKey}, server.URL}}
	if configure != nil {
		configure(&cfg)
	}
	client, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return client, server
}

func jsonReply(t *testing.T, w http.ResponseWriter, body string) {
	t.Helper()
	w.Header().Set("Content-Type", "application/json")
	if _, err := io.WriteString(w, body); err != nil {
		t.Error(err)
	}
}

func htmlReply(t *testing.T, w http.ResponseWriter, body string) {
	t.Helper()
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if _, err := io.WriteString(w, body); err != nil {
		t.Error(err)
	}
}

func fileReply(t *testing.T, w http.ResponseWriter) {
	t.Helper()
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="test.srt"`)
	if _, err := io.WriteString(w, subtitleBytes); err != nil {
		t.Error(err)
	}
}

func decodeBody(t *testing.T, r *http.Request, target any) {
	t.Helper()
	defer r.Body.Close()
	if err := json.NewDecoder(r.Body).Decode(target); err != nil {
		t.Errorf("request JSON: %v", err)
	}
}

func searchOne(t *testing.T, c *Client, p string, q Query) Candidate {
	t.Helper()
	items, err := c.Search(context.Background(), p, q)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 {
		t.Fatalf("want one candidate, got %+v", items)
	}
	return items[0]
}

func assertDownload(t *testing.T, c *Client, item Candidate) {
	t.Helper()
	got, err := c.Download(context.Background(), item)
	if err != nil {
		t.Error(err)
		return
	}
	if string(got.Content) != subtitleBytes || got.Filename != "test.srt" || got.Candidate.ID != item.ID {
		t.Errorf("download: %+v", got)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
