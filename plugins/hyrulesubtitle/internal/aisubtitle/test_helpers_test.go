package aisubtitle

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path"
	"sync"
	"testing"
	"time"

	"github.com/4Nest/moviepilot-neo-go/pkg/pluginsdk"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/contract"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/jobqueue"
)

type fakeHost struct {
	directories  []pluginsdk.DirectoryMapping
	directoryErr error
	mu           sync.Mutex
	files        map[string][]byte
	writes       int
	calls        []contract.Completion
	ranges       []string
	call         func(context.Context, contract.Completion) error
}

func (h *fakeHost) ReadStorageStream(ctx context.Context, storage, file, pickCode, byteRange string) (*http.Response, error) {
	h.mu.Lock()
	data, ok := h.files[file]
	h.ranges = append(h.ranges, byteRange)
	h.mu.Unlock()
	if !ok {
		return nil, fmt.Errorf("missing storage file")
	}
	req := httptest.NewRequest("GET", "http://host/file", nil).WithContext(ctx)
	if byteRange != "" {
		req.Header.Set("Range", byteRange)
	}
	w := httptest.NewRecorder()
	http.ServeContent(w, req, path.Base(file), time.Time{}, bytes.NewReader(data))
	return w.Result(), nil
}
func (h *fakeHost) ListDirectories(context.Context) ([]pluginsdk.DirectoryMapping, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]pluginsdk.DirectoryMapping{}, h.directories...), h.directoryErr
}

func (h *fakeHost) ListStorageFiles(_ context.Context, _ string, dir string) ([]pluginsdk.StorageEntry, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := []pluginsdk.StorageEntry{}
	for name := range h.files {
		if path.Dir(name) == dir {
			out = append(out, pluginsdk.StorageEntry{Path: name})
		}
	}
	return out, nil
}
func (h *fakeHost) WriteStorageFile(_ context.Context, _, _, dest string, data []byte, _ bool) (*pluginsdk.StorageWriteResponse, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.files[dest] = append([]byte(nil), data...)
	h.writes++
	return &pluginsdk.StorageWriteResponse{Success: true}, nil
}
func (h *fakeHost) CallPlugin(ctx context.Context, target, action string, body, out any) error {
	if target != contract.HyrulePlugin || action != contract.ActionCompleted {
		return fmt.Errorf("unexpected RPC target")
	}
	done, ok := body.(contract.Completion)
	if !ok {
		return fmt.Errorf("unexpected callback body")
	}
	h.mu.Lock()
	h.calls = append(h.calls, done)
	fn := h.call
	h.mu.Unlock()
	if fn != nil {
		if err := fn(ctx, done); err != nil {
			return err
		}
	}
	data, _ := json.Marshal(map[string]any{"success": true, "data": contract.Receipt{JobID: "hyrule-job", RequestID: done.RequestID, State: jobqueue.Queued}})
	return json.Unmarshal(data, out)
}
func configMap(t *testing.T, url string) map[string]any {
	t.Helper()
	cfg := DefaultConfig()
	cfg.Enabled = true
	cfg.MaxRetries = 0
	cfg.RetryDelayMS = 1
	cfg.SegmentSeconds = 1
	cfg.Profiles = []Profile{{ID: "p", Transcription: Endpoint{BaseURL: url, Model: "whisper", APIKey: "fixture-key"}, Translation: Endpoint{BaseURL: url, Model: "translator", APIKey: "fixture-key"}}}
	cfg.DefaultProfile = "p"
	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err = json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	return raw
}
func openService(t *testing.T, h *fakeHost, raw map[string]any, run CommandRunner) (*Service, pluginsdk.InitRequest) {
	t.Helper()
	req := pluginsdk.InitRequest{Config: raw, DataDir: t.TempDir(), TempDir: t.TempDir()}
	s, err := NewService(h, req, Options{Run: run})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := s.Close(ctx); err != nil {
			t.Error(err)
		}
	})
	return s, req
}
func awaitJob(t *testing.T, q *jobqueue.Queue, id, state string) jobqueue.Job {
	t.Helper()
	deadline := time.NewTimer(8 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		j, ok := q.Get(id)
		if ok && j.State == state {
			return j
		}
		if ok && j.State == jobqueue.Failed && state != jobqueue.Failed {
			t.Fatalf("job failed: %s", j.Error)
		}
		select {
		case <-deadline.C:
			t.Fatalf("waiting %s; got %+v", state, viewJob(j, false))
		case <-ticker.C:
		}
	}
}
func awaitCallback(t *testing.T, s *Service, state string) jobqueue.Job {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		jobs := s.callbacks.List()
		if len(jobs) > 0 {
			return awaitJob(t, s.callbacks, jobs[0].ID, state)
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("callback was not enqueued")
	return jobqueue.Job{}
}
func sourceRequest(id string) contract.GenerateRequest {
	return contract.GenerateRequest{Version: contract.Version, RequestID: id, Media: contract.Media{Storage: "local", Path: "/movies/movie.mkv"}, SourceLanguage: "en", SourceSubtitle: &contract.Subtitle{Format: "srt", Content: []byte("1\n00:00:00,100 --> 00:00:00,900\nHello\n\n")}}
}

// complete is a typed in-process sink; tests exercise no plugin RPC transport.
func (h *fakeHost) complete(ctx context.Context, done contract.Completion) (contract.Receipt, error) {
	h.mu.Lock()
	h.calls = append(h.calls, done)
	fn := h.call
	h.mu.Unlock()
	if fn != nil {
		if err := fn(ctx, done); err != nil {
			return contract.Receipt{}, err
		}
	}
	return contract.Receipt{JobID: "hyrule-job", RequestID: done.RequestID, State: jobqueue.Queued}, nil
}
