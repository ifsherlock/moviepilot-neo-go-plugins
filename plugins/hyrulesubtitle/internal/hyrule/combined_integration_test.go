package hyrule

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/4Nest/moviepilot-neo-go/pkg/pluginsdk"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/aisubtitle"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/contract"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/jobqueue"
)

const combinedSRT = "1\n00:00:01,000 --> 00:00:03,000\nHello, world.\n"

type combinedBridge struct {
	*testBridge
	saveCalls, writeAttempts, rpcCalls int
	saved                              []byte
	saveErr, writeErr                  error
	history                            []pluginsdk.TransferHistoryEntry
}

func (b *combinedBridge) ConfigSave(_ context.Context, cfg map[string]any) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.saveCalls++
	if b.saveErr != nil {
		return b.saveErr
	}
	var err error
	b.saved, err = json.Marshal(cfg)
	return err
}
func (b *combinedBridge) WriteStorageFile(ctx context.Context, storage, dir, dest string, data []byte, overwrite bool) (*pluginsdk.StorageWriteResponse, error) {
	b.mu.Lock()
	b.writeAttempts++
	err := b.writeErr
	b.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return b.testBridge.WriteStorageFile(ctx, storage, dir, dest, data, overwrite)
}
func (b *combinedBridge) ListTransferHistorySince(_ context.Context, since int64, _ int) (*pluginsdk.TransferHistoryPage, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	page := &pluginsdk.TransferHistoryPage{}
	for _, entry := range b.history {
		if entry.ID > since {
			page.Items = append(page.Items, entry)
		}
	}
	return page, nil
}
func (b *combinedBridge) CallPlugin(context.Context, string, string, any, any) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.rpcCalls++
	return errors.New("combined service must use its internal completion sink")
}

func combinedFixture(t *testing.T, endpoint string) (*combinedBridge, map[string]any) {
	t.Helper()
	h := &combinedBridge{testBridge: &testBridge{files: map[string][]byte{"/media/Film.mkv": []byte("media")}, kv: map[string]json.RawMessage{}}}
	cfg, err := decodeConfig(nil)
	if err != nil {
		t.Fatal(err)
	}
	cfg.AutoRefresh = false
	cfg.AI.Enabled, cfg.AI.MaxRetries = true, 0
	cfg.AI.Profiles = []aisubtitle.Profile{{ID: "test", Name: "Fixture",
		Transcription: aisubtitle.Endpoint{BaseURL: endpoint, Model: "asr-test", APIKey: "fixture-asr-secret"},
		Translation:   aisubtitle.Endpoint{BaseURL: endpoint, Model: "translate-test", APIKey: "fixture-translation-secret"}}}
	cfg.Providers = map[string]map[string]any{"assrt": {"enabled": false, "token": "fixture-provider-secret"}}
	raw, err := configDictionary(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return h, raw
}
func combinedOpen(t *testing.T, h *combinedBridge, cfg map[string]any, opts aisubtitle.Options) *Service {
	t.Helper()
	s, err := NewServiceWithOptions(h, pluginsdk.InitRequest{PluginID: contract.HyrulePlugin, DataDir: t.TempDir(), TempDir: t.TempDir(), Config: cfg}, Options{AI: opts})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(context.Background()); err != nil {
			t.Error(err)
		}
	})
	return s
}
func combinedHTTP(t *testing.T, s *Service, method, url string, body any, status int, out any) *httptest.ResponseRecorder {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, httptest.NewRequest(method, url, bytes.NewReader(raw)))
	if w.Code != status {
		t.Fatalf("%s %s: status=%d want=%d body=%s", method, url, w.Code, status, w.Body.String())
	}
	var envelope struct {
		Success bool
		Data    json.RawMessage
	}
	if err := json.Unmarshal(w.Body.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	if envelope.Success != (status == http.StatusOK) {
		t.Fatalf("unexpected response envelope: %s", w.Body.String())
	}
	if out != nil {
		if err := json.Unmarshal(envelope.Data, out); err != nil {
			t.Fatal(err)
		}
	}
	return w
}
func combinedWait(t *testing.T, s *Service, check func() bool) {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		if check() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("combined workflow timed out: root=%+v ai=%+v", s.queue.List(), s.ai.Status())
}
func combinedAPI(t *testing.T) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	calls := &atomic.Int32{}
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != "/chat/completions" || r.Header.Get("Authorization") != "Bearer fixture-translation-secret" {
			t.Errorf("unexpected model request: %s", r.URL.Path)
			http.Error(w, "unexpected request", 400)
			return
		}
		var body struct{ Model string }
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Model != "translate-test" {
			t.Errorf("invalid translation request: model=%s err=%v", body.Model, err)
		}
		fmt.Fprint(w, `{"choices":[{"message":{"content":"[{\"id\":1,\"zh\":\"你好，世界。\"}]"}}]}`)
	}))
	t.Cleanup(api.Close)
	return api, calls
}

func TestCombinedConfigSingleSavePreservesSecrets(t *testing.T) {
	h, cfg := combinedFixture(t, "http://127.0.0.1:1")
	s := combinedOpen(t, h, cfg, aisubtitle.Options{})
	var edit map[string]any
	view := combinedHTTP(t, s, "GET", "/config", nil, 200, &edit)
	if bytes.Contains(view.Body.Bytes(), []byte("fixture-")) {
		t.Fatal("configuration exposed credentials")
	}
	edit["language"], edit["show_sidebar"] = "eng", false
	ai := edit["ai"].(map[string]any)
	ai["target_language"], ai["translate"] = "ja", false
	view = combinedHTTP(t, s, "POST", "/config", edit, 200, nil)
	if bytes.Contains(view.Body.Bytes(), []byte("fixture-")) {
		t.Fatal("save response exposed credentials")
	}
	var saved Config
	if err := json.Unmarshal(h.saved, &saved); err != nil {
		t.Fatal(err)
	}
	if h.saveCalls != 1 || !reflect.DeepEqual(saved, s.config()) || saved.Language != "eng" || saved.ShowSidebar || saved.AI.TargetLanguage != "ja" || saved.AI.Translate {
		t.Fatalf("root and AI configuration were not committed together: saves=%d", h.saveCalls)
	}
	p := saved.AI.Profiles[0]
	if p.Transcription.APIKey != "fixture-asr-secret" || p.Translation.APIKey != "fixture-translation-secret" || saved.Providers["assrt"]["token"] != "fixture-provider-secret" {
		t.Fatal("redacted edit lost saved credentials")
	}
	var status struct{ Translate bool }
	combinedHTTP(t, s, "GET", "/ai/status", nil, 200, &status)
	if status.Translate || s.config().Language != "eng" {
		t.Fatal("saved configuration was not published to both runtimes")
	}
}

func TestCombinedConfigFailureIsAtomic(t *testing.T) {
	for _, failure := range []string{"root validation", "AI validation", "restart required", "host save"} {
		t.Run(failure, func(t *testing.T) {
			h, cfg := combinedFixture(t, "http://127.0.0.1:1")
			s := combinedOpen(t, h, cfg, aisubtitle.Options{})
			var edit map[string]any
			before := combinedHTTP(t, s, "GET", "/config", nil, 200, &edit).Body.String()
			edit["language"], edit["enabled"] = "eng", false
			ai := edit["ai"].(map[string]any)
			ai["target_language"], ai["translate"] = "ja", false
			want, saves := 400, 0
			switch failure {
			case "root validation":
				edit["auto_strategy"] = "invalid"
			case "AI validation":
				ai["segment_seconds"] = 0
			case "restart required":
				ai["workers"] = 2
			case "host save":
				h.saveErr = errors.New("fixture disk full")
				want, saves = 502, 1
			}
			combinedHTTP(t, s, "POST", "/config", edit, want, nil)
			after := combinedHTTP(t, s, "GET", "/config", nil, 200, nil).Body.String()
			var status struct{ Enabled, Translate bool }
			combinedHTTP(t, s, "GET", "/ai/status", nil, 200, &status)
			if before != after || !status.Enabled || !status.Translate || h.saveCalls != saves || len(h.saved) != 0 {
				t.Fatalf("failed update partially committed: rootEqual=%t ai=%+v saves=%d", before == after, status, h.saveCalls)
			}
		})
	}
}

func TestCombinedAIWriteRetryAndDuplicateCompletion(t *testing.T) {
	api, calls := combinedAPI(t)
	h, cfg := combinedFixture(t, api.URL)
	h.writeErr = errors.New("fixture storage temporarily unavailable")
	s := combinedOpen(t, h, cfg, aisubtitle.Options{HTTPClient: api.Client()})
	req := contract.GenerateRequest{RequestID: "combined-request", Media: contract.Media{Path: "/media/Film.mkv", Storage: "local"}, Translate: true, Bilingual: true, SourcePolicy: "matched_external", SourceLanguage: "en",
		SourceSubtitle: &contract.Subtitle{Name: "Film.eng.srt", Format: "srt", Language: "en", Content: []byte(combinedSRT)}}
	var receipt contract.Receipt
	combinedHTTP(t, s, "POST", "/ai", req, 200, &receipt)
	var failed jobqueue.Job
	combinedWait(t, s, func() bool {
		for _, j := range s.queue.List() {
			if j.Kind == "ai_completed" && j.State == jobqueue.Failed {
				failed = j
				return true
			}
		}
		return false
	})
	if !strings.Contains(failed.Error, "fixture storage temporarily unavailable") {
		t.Fatalf("wrong write failure: %s", failed.Error)
	}
	h.mu.Lock()
	h.writeErr = nil
	h.mu.Unlock()
	combinedWait(t, s, func() bool {
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest("POST", "/jobs/"+failed.ID+"/retry", nil))
		if w.Code != 200 && w.Code != 409 {
			t.Fatalf("retry %d: %s", w.Code, w.Body.String())
		}
		return w.Code == 200
	})
	combinedWait(t, s, func() bool { j, _ := s.queue.Get(failed.ID); return j.State == jobqueue.Completed })
	var detail struct {
		State  string
		Result contract.Completion
	}
	combinedWait(t, s, func() bool {
		combinedHTTP(t, s, "GET", "/ai/jobs/"+receipt.JobID, nil, 200, &detail)
		return detail.State == jobqueue.Completed
	})
	duplicate, err := s.acceptAICompletion(context.Background(), detail.Result)
	if err != nil || duplicate.JobID != failed.ID {
		t.Fatalf("duplicate completion not deduplicated: %+v %v", duplicate, err)
	}
	var resubmitted contract.Receipt
	combinedHTTP(t, s, "POST", "/ai", req, 200, &resubmitted)
	if resubmitted.JobID != receipt.JobID {
		t.Fatal("duplicate generation created another job")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if calls.Load() != 1 || h.writeAttempts != 2 || h.writes != 1 || h.rpcCalls != 0 {
		t.Fatalf("model=%d attempts=%d writes=%d RPC=%d", calls.Load(), h.writeAttempts, h.writes, h.rpcCalls)
	}
	for name, content := range h.files {
		if strings.HasSuffix(name, ".ai.srt") && strings.Contains(string(content), "你好，世界。") && strings.Contains(string(content), "Hello, world.") {
			return
		}
	}
	t.Fatal("bilingual AI subtitle was not written")
}

func TestCombinedStartupAndDuplicateTransferUseOneAIJob(t *testing.T) {
	api, calls := combinedAPI(t)
	h, cfg := combinedFixture(t, api.URL)
	h.history = []pluginsdk.TransferHistoryEntry{{ID: 42, Status: true, DestPath: "/media/Film.mkv", DestStorage: "local", Title: "Film"}}
	cfg["auto_search_on_transfer"], cfg["auto_strategy"] = true, "ai_source_only"
	cfg["ai"].(map[string]any)["auto_on_transfer"] = true
	var probes atomic.Int32
	run := func(_ context.Context, name string, args ...string) ([]byte, error) {
		if name == "ffprobe" {
			probes.Add(1)
			return []byte(`{"format":{"duration":"4"},"streams":[{"index":1,"codec_type":"subtitle","codec_name":"subrip","tags":{"language":"eng"}}]}`), nil
		}
		if name != "ffmpeg" || args[len(args)-1] != "pipe:1" {
			return nil, fmt.Errorf("unexpected media command %s", name)
		}
		return []byte(combinedSRT), nil
	}
	s := combinedOpen(t, h, cfg, aisubtitle.Options{HTTPClient: api.Client(), Run: run})
	for i := 0; i < 2; i++ {
		if err := s.OnEvent(context.Background(), pluginsdk.PluginEvent{Type: pluginsdk.EventTransferComplete, PrimaryKey: "42"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.OnCron(context.Background(), "catchup_transfers"); err != nil {
		t.Fatal(err)
	}
	combinedWait(t, s, func() bool {
		counts := map[string]int{}
		for _, j := range s.queue.List() {
			if j.State != jobqueue.Completed {
				return false
			}
			counts[j.Kind]++
		}
		return counts["auto"] == 1 && counts["ai_completed"] == 1 && counts["catchup"] == 3
	})
	var jobs []struct{ ID string }
	combinedHTTP(t, s, "GET", "/ai/jobs", nil, 200, &jobs)
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(jobs) != 1 || calls.Load() != 1 || probes.Load() != 1 || h.writes != 1 || h.rpcCalls != 0 || !reflect.DeepEqual(h.kv[transferCursor], json.RawMessage("42")) {
		t.Fatalf("transfer duplicated: AI=%d model=%d probes=%d writes=%d RPC=%d cursor=%s", len(jobs), calls.Load(), probes.Load(), h.writes, h.rpcCalls, h.kv[transferCursor])
	}
}
