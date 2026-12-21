package aisubtitle

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/contract"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/jobqueue"
)

func requestAI(t *testing.T, s *Service, method, target string, body, out any) {
	t.Helper()
	var data []byte
	if body != nil {
		var err error
		data, err = json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, httptest.NewRequest(method, target, bytes.NewReader(data)))
	var envelope struct {
		Success bool            `json:"success"`
		Data    json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("%s %s returned invalid JSON: %v", method, target, err)
	}
	if w.Code != http.StatusOK || !envelope.Success {
		t.Fatalf("%s %s: HTTP %d %s", method, target, w.Code, w.Body.String())
	}
	if out != nil {
		if err := json.Unmarshal(envelope.Data, out); err != nil {
			t.Fatal(err)
		}
	}
}

func TestLocalEngineDownloadAndGenerateHTTP(t *testing.T) {
	model := []byte("lmggfixture")
	download := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(model)
	}))
	defer download.Close()
	var nativeCalls atomic.Int32
	run := func(_ context.Context, name string, args ...string) ([]byte, error) {
		switch name {
		case "ffprobe":
			return []byte(`{"format":{"duration":"0.9"},"streams":[{"index":0,"codec_type":"audio","tags":{"language":"eng"}}]}`), nil
		case "ffmpeg":
			return nil, os.WriteFile(args[len(args)-1], silenceWAV(), 0600)
		case "fixture-whisper":
			var modelPath, output string
			for i, arg := range args {
				switch arg {
				case "-m":
					modelPath = args[i+1]
				case "-of":
					output = args[i+1]
				case "-sow", "-ml":
					return nil, fmt.Errorf("saved word_timestamps=false was ignored")
				}
			}
			data, err := os.ReadFile(modelPath)
			if err != nil || !bytes.Equal(data, model) {
				return nil, fmt.Errorf("native engine did not use the downloaded model")
			}
			nativeCalls.Add(1)
			return nil, os.WriteFile(output+".json", []byte(`{"result":{"language":"en"},"transcription":[{"offsets":{"from":100,"to":600},"text":"Downloaded native model"}]}`), 0600)
		default:
			return nil, fmt.Errorf("unexpected process %s", name)
		}
	}
	h := &fakeHost{files: map[string][]byte{}}
	s, _ := openService(t, h, configMap(t, "http://127.0.0.1:1/v1"), run)
	raw := localConfig(t, "")
	raw["profiles"].([]any)[0].(map[string]any)["transcription"].(map[string]any)["word_timestamps"] = false
	if err := s.Configure(context.Background(), raw); err != nil {
		t.Fatal(err)
	}
	e := s.config().Profiles[0].Transcription
	if e.Engine != "whisper_cpp" || e.Model != "base" || e.WordTimestamps || e.Threads != 1 {
		t.Fatal("module configuration did not preserve native engine configuration")
	}
	var catalog []string
	requestAI(t, s, "GET", "/models?profile_id=p&kind=transcription", nil, &catalog)
	if !strings.Contains(strings.Join(catalog, ","), "base") {
		t.Fatal("local model catalog was not routed")
	}
	var accepted jobView
	requestAI(t, s, "POST", "/models/download", ModelDownloadRequest{ProfileID: "p", URL: download.URL + "/model"}, &accepted)
	if accepted.ID == "" || accepted.Kind != downloadModelKind || accepted.Model != "base" || accepted.ProfileID != "p" {
		t.Fatal("HTTP model download receipt lost its routing fields")
	}
	awaitJob(t, s.jobs, accepted.ID, jobqueue.Completed)
	var detail jobView
	requestAI(t, s, "GET", "/jobs/"+accepted.ID, nil, &detail)
	var downloaded ModelDownloadResult
	if err := json.Unmarshal(detail.Result, &downloaded); err != nil {
		t.Fatal(err)
	}
	if downloaded.Path != filepath.Join(s.modelDir, "ggml-base.bin") || downloaded.Bytes != int64(len(model)) {
		t.Fatal("download did not publish the model to the inference path")
	}
	requestAI(t, s, "POST", "/test_model", map[string]string{"profile_id": "p", "kind": "transcription"}, nil)
	req := sourceRequest("http-local-engine")
	req.SourceSubtitle = nil
	req.SourcePolicy = "asr"
	var receipt contract.Receipt
	requestAI(t, s, "POST", "/generate", req, &receipt)
	awaitJob(t, s.jobs, receipt.JobID, jobqueue.Completed)
	requestAI(t, s, "GET", "/jobs/"+receipt.JobID, nil, &detail)
	var done contract.Completion
	if err := json.Unmarshal(detail.Result, &done); err != nil {
		t.Fatal(err)
	}
	if done.RequestID != req.RequestID || done.ResolvedSource != "asr" || done.SourceLanguage != "en" || nativeCalls.Load() != 2 {
		t.Fatal("downloaded native model did not complete the HTTP generation flow")
	}
	h.mu.Lock()
	written := string(h.files["/movies/movie.eng.ai.srt"])
	h.mu.Unlock()
	if !strings.Contains(written, "Downloaded native model") {
		t.Fatal("native HTTP generation did not reach the shared Writer")
	}
}

func TestSourcePolicyAndReuseHTTP(t *testing.T) {
	h := &fakeHost{files: map[string][]byte{
		"/movies/movie.eng.srt": []byte("1\n00:00:00,100 --> 00:00:00,900\nExternal source\n\n"),
	}}
	var probes atomic.Int32
	run := func(_ context.Context, name string, _ ...string) ([]byte, error) {
		if name != "ffprobe" {
			return nil, fmt.Errorf("text source unexpectedly invoked %s", name)
		}
		probes.Add(1)
		return []byte(`{"format":{"duration":"1"},"streams":[]}`), nil
	}
	s, _ := openService(t, h, localConfig(t, filepath.Join(t.TempDir(), "absent-model.bin")), run)
	req := sourceRequest("http-local-source")
	req.SourceSubtitle = nil
	req.SourceLanguage = ""
	req.SourcePolicy = "local_external"
	req.LanguagePreference = "english_only"
	var receipt contract.Receipt
	requestAI(t, s, "POST", "/generate", req, &receipt)
	job := awaitJob(t, s.jobs, receipt.JobID, jobqueue.Completed)
	var done contract.Completion
	if err := json.Unmarshal(job.Result, &done); err != nil {
		t.Fatal(err)
	}
	if done.ResolvedSource != "local_external" || done.SourceLanguage != "eng" {
		t.Fatal("HTTP source policy did not reach source selection")
	}
	h.mu.Lock()
	delete(h.files, "/movies/movie.eng.srt")
	h.mu.Unlock()
	req.RequestID = "http-reuse-source"
	req.SourcePolicy = "reuse"
	req.ReuseJobID = receipt.JobID
	requestAI(t, s, "POST", "/generate", req, &receipt)
	job = awaitJob(t, s.jobs, receipt.JobID, jobqueue.Completed)
	if err := json.Unmarshal(job.Result, &done); err != nil {
		t.Fatal(err)
	}
	if done.ResolvedSource != "local_external" || probes.Load() != 1 || !strings.Contains(string(done.Subtitles[0].Content), "External source") {
		t.Fatal("HTTP reuse did not retain the stable source snapshot")
	}
}
