package aisubtitle

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/4Nest/moviepilot-neo-go/pkg/pluginsdk"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/contract"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/jobqueue"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/pluginapp"
)

func TestSegmentedPipelineAsyncReceiptAndCallback(t *testing.T) {
	var transcriptions atomic.Int32
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture-key" {
			t.Error("missing configured authorization")
		}
		switch r.URL.Path {
		case "/v1/audio/transcriptions":
			if err := r.ParseMultipartForm(2 << 20); err != nil {
				t.Error(err)
				w.WriteHeader(400)
				return
			}
			defer r.MultipartForm.RemoveAll()
			if r.FormValue("response_format") != "verbose_json" || r.FormValue("timestamp_granularities[]") != "segment" {
				t.Error("timestamps not requested")
			}
			transcriptions.Add(1)
			io.WriteString(w, `{"language":"en","segments":[{"start":0.1,"end":0.4,"text":"Hello"}]}`)
		case "/v1/chat/completions":
			var input struct {
				Messages []map[string]string `json:"messages"`
			}
			if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
				t.Error(err)
				return
			}
			var cues []map[string]any
			if err := json.Unmarshal([]byte(input.Messages[1]["content"]), &cues); err != nil {
				t.Error(err)
				return
			}
			for _, c := range cues {
				c["text"] = "你好"
			}
			out, _ := json.Marshal(cues)
			json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": string(out)}}}})
		default:
			t.Error("unexpected AI route")
			w.WriteHeader(404)
		}
	}))
	defer api.Close()
	h := &fakeHost{files: map[string][]byte{"/movies/movie.mkv": []byte("authorized media")}}
	release := make(chan struct{})
	callbackStarted := make(chan struct{})
	var once sync.Once
	h.call = func(ctx context.Context, _ contract.Completion) error {
		once.Do(func() { close(callbackStarted) })
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-release:
			return nil
		}
	}
	var mu sync.Mutex
	var starts []string
	run := func(ctx context.Context, name string, args ...string) ([]byte, error) {
		if name == "ffprobe" {
			return []byte(`{"format":{"duration":"2.5"},"streams":[{"codec_type":"audio"}]}`), nil
		}
		mediaURL := ""
		for i, v := range args {
			if v == "-ss" {
				mu.Lock()
				starts = append(starts, args[i+1])
				mu.Unlock()
			}
			if v == "-i" {
				mediaURL = args[i+1]
			}
		}
		if !strings.HasPrefix(mediaURL, "http://127.0.0.1:") {
			return nil, fmt.Errorf("tool did not receive private media URL")
		}
		req, _ := http.NewRequestWithContext(ctx, "GET", mediaURL, nil)
		req.Header.Set("Range", "bytes=0-3")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return nil, err
		}
		resp.Body.Close()
		if resp.StatusCode != 206 {
			return nil, fmt.Errorf("Range forwarding failed: %d", resp.StatusCode)
		}
		return nil, os.WriteFile(args[len(args)-1], silenceWAV(), 0600)
	}
	initCtx, cancelInit := context.WithCancel(context.Background())
	raw := configMap(t, api.URL+"/v1")
	req := pluginsdk.InitRequest{Config: raw, DataDir: t.TempDir(), TempDir: t.TempDir()}
	var service *Service
	app, err := pluginapp.New(testAIManifest, func(_ context.Context, _ *pluginsdk.HostClient, r pluginsdk.InitRequest) (pluginapp.Service, error) {
		var err error
		service, err = NewService(h, r, Options{Run: run, CompletionSink: h.complete})
		return service, err
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = app.Init(initCtx, nil, req); err != nil {
		t.Fatal(err)
	}
	cancelInit()
	t.Cleanup(func() {
		if err := app.Stop(context.Background()); err != nil {
			t.Error(err)
		}
	})
	payload := contract.GenerateRequest{Version: contract.Version, RequestID: "request-preserved", Media: contract.Media{Storage: "local", Path: "/movies/movie.mkv"}, Translate: true, Bilingual: true, Callback: true}
	body, _ := json.Marshal(payload)
	actionCtx, cancelAction := context.WithCancel(context.Background())
	response := app.HandleAction(actionCtx, &pluginsdk.ActionRequest{Action: "/generate_subtitle", CallerPlugin: contract.HyrulePlugin, Body: body})
	cancelAction()
	var accepted struct {
		Success bool             `json:"success"`
		Data    contract.Receipt `json:"data"`
	}
	if err = json.Unmarshal(response.Body, &accepted); err != nil {
		t.Fatal(err)
	}
	if !accepted.Success || accepted.Data.RequestID != payload.RequestID || accepted.Data.JobID == "" {
		t.Fatalf("invalid async receipt: %s", response.Body)
	}
	job := awaitJob(t, service.jobs, accepted.Data.JobID, jobqueue.Completed)
	select {
	case <-callbackStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("callback was not started")
	}
	var done contract.Completion
	if err = json.Unmarshal(job.Result, &done); err != nil {
		t.Fatal(err)
	}
	text := string(done.Subtitles[0].Content)
	if done.RequestID != payload.RequestID || !strings.Contains(text, "00:00:02,100 --> 00:00:02,400") || !strings.Contains(text, "你好\nHello") {
		t.Fatalf("invalid bilingual timeline: %s", text)
	}
	h.mu.Lock()
	writes := h.writes
	h.mu.Unlock()
	if writes != 0 {
		t.Fatal("callback generation wrote output itself")
	}
	mu.Lock()
	actual := strings.Join(starts, ",")
	mu.Unlock()
	if actual != "0.000,1.000,2.000" || transcriptions.Load() != 3 {
		t.Fatalf("unexpected segment offsets %s", actual)
	}
	close(release)
	delivered := awaitCallback(t, service, jobqueue.Completed)
	if !strings.Contains(string(delivered.Result), "hyrule-job") {
		t.Fatal("callback envelope receipt not parsed")
	}
	duplicate, err := service.Submit(context.Background(), payload)
	if err != nil || duplicate.JobID != accepted.Data.JobID {
		t.Fatal("request_id deduplication failed", err)
	}
	if err = app.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	recovered, err := NewService(h, req, Options{Run: run, CompletionSink: h.complete})
	if err != nil {
		t.Fatal(err)
	}
	defer recovered.Close(context.Background())
	if j, ok := recovered.jobs.Get(job.ID); !ok || j.State != jobqueue.Completed {
		t.Fatal("generation history not restored")
	}
	if transcriptions.Load() != 3 {
		t.Fatal("completed generation reran after restart")
	}
	if err = filepath.WalkDir(req.DataDir, func(name string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		data, err := os.ReadFile(name)
		if err == nil && bytes.Contains(data, []byte("fixture-key")) {
			return errors.New("profile key persisted in task data")
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func TestDirectWriterAndCallbackRetryDoNotRegenerate(t *testing.T) {
	h := &fakeHost{files: map[string][]byte{}}
	s, init := openService(t, h, configMap(t, "http://127.0.0.1:1/v1"), nil)
	direct := sourceRequest("direct")
	r, err := s.Submit(context.Background(), direct)
	if err != nil {
		t.Fatal(err)
	}
	j := awaitJob(t, s.jobs, r.JobID, jobqueue.Completed)
	h.mu.Lock()
	written := string(h.files["/movies/movie.eng.ai.srt"])
	n := h.writes
	h.mu.Unlock()
	if n != 1 || !strings.Contains(written, "Hello") {
		t.Fatal("direct output not written through host Writer")
	}
	var done contract.Completion
	json.Unmarshal(j.Result, &done)
	if done.Subtitles[0].Path != "/movies/movie.eng.ai.srt" {
		t.Fatal("direct output path not reported")
	}
	var failing atomic.Bool
	failing.Store(true)
	h.call = func(context.Context, contract.Completion) error {
		if failing.Load() {
			return fmt.Errorf("provider rejected fixture-key")
		}
		return nil
	}
	s.completionSink = h.complete
	callback := sourceRequest("callback-retry")
	callback.Callback = true
	r, err = s.Submit(context.Background(), callback)
	if err != nil {
		t.Fatal(err)
	}
	awaitJob(t, s.jobs, r.JobID, jobqueue.Completed)
	failed := awaitCallback(t, s, jobqueue.Failed)
	if strings.Contains(failed.Error, "fixture-key") {
		t.Fatal("callback error leaked profile key")
	}
	if err = s.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	failing.Store(false)
	restarted, err := NewService(h, init, Options{CompletionSink: h.complete})
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close(context.Background())
	if _, err = restarted.control("retry", "callbacks", failed.ID); err != nil {
		t.Fatal(err)
	}
	awaitJob(t, restarted.callbacks, failed.ID, jobqueue.Completed)
	if job, _ := restarted.jobs.Get(r.JobID); job.Attempt != 1 {
		t.Fatal("callback retry regenerated subtitle")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.writes != 1 {
		t.Fatal("callback mode wrote a duplicate subtitle")
	}
}

func TestCancelAndRetryKeepRequestID(t *testing.T) {
	h := &fakeHost{files: map[string][]byte{"/movies/movie.mkv": []byte("media")}}
	started := make(chan struct{})
	var first atomic.Bool
	run := func(ctx context.Context, name string, args ...string) ([]byte, error) {
		if !first.Swap(true) {
			close(started)
			<-ctx.Done()
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("broken fixture media")
	}
	s, _ := openService(t, h, configMap(t, "http://127.0.0.1:1/v1"), run)
	req := contract.GenerateRequest{Version: contract.Version, RequestID: "cancel-request", Media: contract.Media{Storage: "local", Path: "/movies/movie.mkv"}, Callback: true}
	receipt, err := s.Submit(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("runner did not start")
	}
	if _, err = s.control("cancel", "", receipt.JobID); err != nil {
		t.Fatal(err)
	}
	awaitJob(t, s.jobs, receipt.JobID, jobqueue.Cancelled)
	deadline := time.Now().Add(3 * time.Second)
	for {
		_, err = s.control("retry", "", receipt.JobID)
		if err == nil {
			break
		}
		if !errors.Is(err, jobqueue.ErrNotRetryable) || time.Now().After(deadline) {
			t.Fatal(err)
		}
		time.Sleep(5 * time.Millisecond)
	}
	failed := awaitJob(t, s.jobs, receipt.JobID, jobqueue.Failed)
	var payload contract.GenerateRequest
	json.Unmarshal(failed.Payload, &payload)
	if failed.Attempt != 2 || payload.RequestID != req.RequestID || !strings.Contains(failed.Error, "broken fixture") {
		t.Fatal("retry lost request identity or failure reason")
	}
	if len(s.callbacks.List()) != 0 {
		t.Fatal("failed callback would occupy Hyrule success deduplication key")
	}
}
