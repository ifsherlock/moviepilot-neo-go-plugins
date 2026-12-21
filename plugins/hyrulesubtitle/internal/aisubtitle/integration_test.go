package aisubtitle

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/4Nest/moviepilot-neo-go/pkg/pluginsdk"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/contract"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/jobqueue"
)

func TestActualFFmpegThroughHostMediaURL(t *testing.T) {
	for _, tool := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not installed", tool)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	fixture := filepath.Join(t.TempDir(), "fixture.mkv")
	if _, err := runCommand(ctx, "ffmpeg", "-nostdin", "-hide_banner", "-loglevel", "error", "-f", "lavfi", "-i", "sine=frequency=440:duration=1.6", "-c:a", "pcm_s16le", fixture); err != nil {
		t.Fatal(err)
	}
	media, err := os.ReadFile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	h := &fakeHost{files: map[string][]byte{"/movies/movie.mkv": media}}
	var count atomic.Int32
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Error(err)
			w.WriteHeader(400)
			return
		}
		defer r.MultipartForm.RemoveAll()
		f, _, err := r.FormFile("file")
		if err != nil {
			t.Error(err)
			return
		}
		data, err := io.ReadAll(f)
		f.Close()
		if err != nil || len(data) < 1000 || !bytes.Equal(data[:4], []byte("RIFF")) {
			t.Error("ffmpeg did not produce real PCM WAV")
		}
		count.Add(1)
		io.WriteString(w, `{"language":"en","segments":[{"start":0,"end":0.2,"text":"Tone"}]}`)
	}))
	defer api.Close()
	s, _ := openService(t, h, configMap(t, api.URL+"/v1"), nil)
	r, err := s.Submit(context.Background(), contract.GenerateRequest{Version: contract.Version, RequestID: "actual-tools", Media: contract.Media{Storage: "local", Path: "/movies/movie.mkv"}})
	if err != nil {
		t.Fatal(err)
	}
	awaitJob(t, s.jobs, r.JobID, jobqueue.Completed)
	if count.Load() != 2 {
		t.Fatalf("expected two real audio chunks; got %d", count.Load())
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.writes != 1 || len(h.ranges) == 0 {
		t.Fatal("media bridge or direct write was bypassed")
	}
}

func TestManifestRoutesActionsAndRedactedConfig(t *testing.T) {
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			if r.Method != "GET" {
				t.Error("models must use GET")
			}
			io.WriteString(w, `{"data":[{"id":"translator"},{"id":"whisper"}]}`)
		case "/v1/chat/completions":
			io.WriteString(w, `{"choices":[{"message":{"content":"OK"}}]}`)
		default:
			w.WriteHeader(404)
		}
	}))
	defer api.Close()
	s, _ := openService(t, &fakeHost{files: map[string][]byte{}}, configMap(t, api.URL+"/v1"), nil)
	manifest, err := pluginsdk.ParseManifest(testAIManifest)
	if err != nil {
		t.Fatal(err)
	}
	methods := map[string]string{"/config": "GET", "/generate": "POST", "/test_model": "POST"}
	for _, route := range manifest.HTTPProxy.Routes {
		method := methods[route.Prefix]
		if method == "" {
			method = "GET"
		}
		body := ""
		switch route.Prefix {
		case "/generate":
			body = `{"media":{}}`
		case "/test_model":
			body = `{"profile_id":"p","kind":"translation"}`
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest(method, route.Prefix, strings.NewReader(body)))
		if w.Code == 404 || w.Code == 405 {
			t.Errorf("manifest route %s not implemented: %d", route.Prefix, w.Code)
		}
		if bytes.Contains(w.Body.Bytes(), []byte("fixture-key")) {
			t.Fatalf("route %s exposed configured key", route.Prefix)
		}
	}
	for _, name := range manifest.Exports {
		body := []byte(`{"id":"missing"}`)
		if name == contract.ActionGenerate || name == "jobs" || name == "status" {
			body = []byte(`{}`)
		}
		response := s.Action(context.Background(), &pluginsdk.ActionRequest{Action: "/" + name, Body: body})
		if response.StatusCode == 404 && name != "cancel" && name != "retry" {
			t.Errorf("export %s not implemented", name)
		}
		var envelope struct {
			Success bool            `json:"success"`
			Data    json.RawMessage `json:"data"`
		}
		if err := json.Unmarshal(response.Body, &envelope); err != nil {
			t.Fatal(err)
		}
		if (name == "status" || name == "jobs") && (!envelope.Success || len(envelope.Data) == 0) {
			t.Errorf("export %s lacks success/data envelope", name)
		}
	}

}

func TestConfigAndSRTBoundaries(t *testing.T) {
	for _, raw := range []map[string]any{{"segment_seconds": 0}, {"workers": 0}, {"max_retries": 9}, {"write_policy": "delete"}, {"profiles": []any{map[string]any{"id": "p", "transcription": map[string]any{"base_url": "http://user:pass@localhost/v1"}}}}} {
		if _, err := parseConfig(raw); err == nil {
			t.Fatal("accepted invalid configuration")
		}
	}
	for _, text := range []string{"", "1\n00:61:00,000 --> 00:62:00,000\nX\n", "1\n00:00:01,000 --> 00:00:00,000\nX\n", "1\n99999999999999999999:00:00,000 --> 99999999999999999999:00:01,000\nX\n"} {
		if _, err := parseSRT([]byte(text)); err == nil {
			t.Fatal("accepted invalid SRT")
		}
	}
	data := []byte("\xef\xbb\xbf1\r\n00:00:01,050 --> 00:00:02,999\r\n你好\r\nHello\r\n\r\n")
	cues, err := parseSRT(data)
	if err != nil {
		t.Fatal(err)
	}
	output, err := formatSRT(cues)
	if err != nil || !bytes.Contains(output, []byte("00:00:01,050 --> 00:00:02,999\n你好\nHello")) {
		t.Fatal("SRT round-trip changed timing or multiline content")
	}
	if languageSuffix("../../dest") != "und" {
		t.Fatal("language contaminated output path")
	}
	s, _ := openService(t, &fakeHost{files: map[string][]byte{}}, nil, nil)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, httptest.NewRequest("GET", "/config", nil))
	if w.Code != 200 || s.Enabled() {
		t.Fatal("default disabled configuration is unusable")
	}
	if _, err = s.Submit(context.Background(), sourceRequest("disabled")); err == nil {
		t.Fatal("disabled service accepted new work")
	}
}

func TestRequestRetriesAndTranslationStructureFallback(t *testing.T) {
	var requests atomic.Int32
	var mode atomic.Int32
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := requests.Add(1)
		if mode.Load() == 0 {
			if n == 1 {
				w.WriteHeader(429)
				io.WriteString(w, "busy fixture-key")
				return
			}
			io.WriteString(w, `{"choices":[{"message":{"content":"OK"}}]}`)
			return
		}
		if mode.Load() == 1 {
			w.WriteHeader(401)
			io.WriteString(w, "unauthorized fixture-key")
			return
		}
		var input struct {
			Messages []map[string]string `json:"messages"`
		}
		json.NewDecoder(r.Body).Decode(&input)
		if strings.HasPrefix(input.Messages[1]["content"], "[") {
			io.WriteString(w, `{"choices":[{"message":{"content":"invalid batch"}}]}`)
			return
		}
		io.WriteString(w, `{"choices":[{"message":{"content":"你好"}}]}`)
	}))
	defer api.Close()
	cfg := DefaultConfig()
	cfg.RetryDelayMS = 1
	cfg.MaxRetries = 1
	client := apiClient{http: api.Client(), cfg: cfg}
	p := Profile{Translation: Endpoint{BaseURL: api.URL, APIKey: "fixture-key", Model: "translator"}}
	if _, err := client.chat(context.Background(), p.Translation, []map[string]string{{"role": "user", "content": "test"}}); err != nil || requests.Load() != 2 {
		t.Fatal("transient retry failed", err)
	}
	mode.Store(1)
	requests.Store(0)
	_, err := client.translate(context.Background(), p, []Segment{{Start: 0, End: 1, Text: "Hello"}}, "zh", true, func(int) error { return nil })
	if err == nil || requests.Load() != 1 || strings.Contains(err.Error(), "fixture-key") {
		t.Fatal("authentication failure retried per line or leaked a key")
	}
	mode.Store(2)
	requests.Store(0)
	cues, err := client.translate(context.Background(), p, []Segment{{Start: 0, End: 1, Text: "Hello"}}, "zh", true, func(int) error { return nil })
	if err != nil || requests.Load() != 2 || cues[0].Text != "你好\nHello" {
		t.Fatal("malformed batch did not use bounded individual fallback", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err = client.chat(ctx, p.Translation, nil); err != context.Canceled {
		t.Fatal("cancelled request was not stopped")
	}
}

func TestToolDiagnosticRedactsMediaURL(t *testing.T) {
	message := toolURLRE.ReplaceAllString("403 reading http://127.0.0.1:1234/private?token=hidden end", "[media URL]")
	if strings.Contains(message, "hidden") || !strings.Contains(message, "403") {
		t.Fatal(fmt.Sprintf("incorrect tool diagnostic sanitization: %s", message))
	}
}
