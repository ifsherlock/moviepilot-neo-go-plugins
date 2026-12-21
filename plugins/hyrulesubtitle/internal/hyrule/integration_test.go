package hyrule

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/4Nest/moviepilot-neo-go/pkg/pluginsdk"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/contract"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/pluginapp"
)

type testBridge struct {
	*pluginsdk.HostClient
	id       string
	mu       sync.Mutex
	files    map[string][]byte
	kv       map[string]json.RawMessage
	services map[string]pluginapp.Service
	writes   int
}

func (b *testBridge) KVGet(_ context.Context, k string, dst any) (bool, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	v, ok := b.kv[k]
	if !ok {
		return false, nil
	}
	return true, json.Unmarshal(v, dst)
}
func (b *testBridge) KVSet(_ context.Context, k string, value any) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	b.kv[k] = raw
	return nil
}
func (b *testBridge) ListTransferHistorySince(context.Context, int64, int) (*pluginsdk.TransferHistoryPage, error) {
	return &pluginsdk.TransferHistoryPage{}, nil
}
func (b *testBridge) ListEmbyServers(context.Context) ([]pluginsdk.EmbyServerInfo, error) {
	return nil, nil
}
func (b *testBridge) ListDirectories(context.Context) ([]pluginsdk.DirectoryMapping, error) {
	return []pluginsdk.DirectoryMapping{{Name: "test", Storage: "local", LibraryPath: "/media"}}, nil
}
func (b *testBridge) ListStorageFiles(_ context.Context, _, dir string) ([]pluginsdk.StorageEntry, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	var entries []pluginsdk.StorageEntry
	for file, data := range b.files {
		if path.Dir(file) == dir {
			entries = append(entries, pluginsdk.StorageEntry{Name: path.Base(file), Path: file, Storage: "local", Size: int64(len(data))})
		}
	}
	return entries, nil
}
func (b *testBridge) ReadStorageStream(_ context.Context, _, file, _, _ string) (*http.Response, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	data, ok := b.files[file]
	if !ok {
		return nil, fmt.Errorf("file not found")
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(bytes.Clone(data)))}, nil
}
func (b *testBridge) WriteStorageFile(_ context.Context, _, _, file string, data []byte, overwrite bool) (*pluginsdk.StorageWriteResponse, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, ok := b.files[file]; ok && !overwrite {
		return nil, fmt.Errorf("exists")
	}
	b.files[file] = bytes.Clone(data)
	b.writes++
	return &pluginsdk.StorageWriteResponse{Success: true, Path: file}, nil
}
func (b *testBridge) CallPlugin(ctx context.Context, target, action string, value, out any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	service := b.services[target]
	if service == nil {
		return fmt.Errorf("plugin not installed")
	}
	response := service.Action(ctx, &pluginsdk.ActionRequest{Method: "POST", Action: "/" + action, Body: data, CallerPlugin: b.id, Role: "admin"})
	if response.StatusCode >= 400 {
		return fmt.Errorf("RPC %d: %s", response.StatusCode, response.Body)
	}
	return json.Unmarshal(response.Body, out)
}

func TestLocalTranslationCompletionWritesExactlyOnce(t *testing.T) {
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" {
			http.Error(w, "unexpected path", 404)
			return
		}
		var body struct {
			Messages []struct{ Role, Content string }
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			w.WriteHeader(400)
			return
		}
		// Actual HTTP and parser run; only the paid model boundary is replaced.
		text := `[{"id":1,"zh":"你好，世界。"}]`
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": text}}}})
	}))
	defer api.Close()
	h := &testBridge{id: contract.HyrulePlugin, files: map[string][]byte{"/media/Film.mkv": []byte("media")}, kv: map[string]json.RawMessage{}}
	hyrule, err := NewService(h, pluginsdk.InitRequest{DataDir: t.TempDir(), TempDir: t.TempDir(), Config: map[string]any{
		"auto_refresh": false,
		"ai":           map[string]any{"enabled": true, "max_retries": 0, "profiles": []any{map[string]any{"id": "test", "name": "test", "translation": map[string]any{"base_url": api.URL, "model": "test"}}}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer hyrule.Close(context.Background())
	request := contract.GenerateRequest{Media: contract.Media{Path: "/media/Film.mkv", Storage: "local"}, Translate: true, Bilingual: true, SourceLanguage: "en", SourceSubtitle: &contract.Subtitle{Name: "Film.eng.srt", Format: "srt", Language: "en", Content: []byte("1\n00:00:01,000 --> 00:00:03,000\nHello, world.\n")}}
	raw, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	response := httptest.NewRecorder()
	hyrule.ServeHTTP(response, httptest.NewRequest("POST", "/ai", bytes.NewReader(raw)))
	if response.Code != 200 {
		t.Fatalf("submit %d %s", response.Code, response.Body.String())
	}
	deadline := time.Now().Add(8 * time.Second)
	for len(hyrule.writer.History()) == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	history := hyrule.writer.History()
	if len(history) != 1 {
		t.Fatalf("no callback write; hyrule=%+v", hyrule.queue.List())
	}
	h.mu.Lock()
	written := string(h.files[history[0].Path])
	writes := h.writes
	h.mu.Unlock()
	if writes != 1 || !strings.Contains(written, "你好") || !strings.Contains(written, "Hello") {
		t.Fatalf("writes=%d content=%q", writes, written)
	}
	if !strings.HasSuffix(history[0].Path, ".ai.srt") {
		t.Fatalf("wrong output name %s", history[0].Path)
	}
}
