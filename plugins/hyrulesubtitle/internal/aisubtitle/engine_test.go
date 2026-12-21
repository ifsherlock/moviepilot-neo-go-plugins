package aisubtitle

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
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

	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/contract"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/jobqueue"
)

func TestSourcePoliciesAndLanguagePriority(t *testing.T) {
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"language":"en","segments":[{"start":0,"end":0.4,"text":"Recognized"}]}`)
	}))
	defer api.Close()
	for _, tc := range []struct {
		name, policy, preference, expected string
		noEnglish, forced                  bool
		wantError                          bool
	}{
		{name: "english embedded beats Japanese external", policy: "auto", preference: "english_first", expected: "embedded"},
		{name: "origin Japanese external", policy: "auto", preference: "origin_first", expected: "local_external"},
		{name: "explicit local stays local", policy: "local_external", preference: "english_first", expected: "local_external"},
		{name: "english only excludes Japanese local", policy: "local_external", preference: "english_only", wantError: true},
		{name: "embedded never uses external", policy: "embedded", preference: "origin_first", expected: "embedded"},
		{name: "forced English excluded", policy: "auto", preference: "english_only", forced: true, expected: "asr"},
		{name: "missing explicit embedded fails", policy: "embedded", preference: "english_only", noEnglish: true, wantError: true},
		{name: "asr ignores supplied source", policy: "asr", preference: "english_first", expected: "asr"},
		{name: "new reuse behaves as auto", policy: "reuse", preference: "english_first", expected: "matched_external"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := &fakeHost{files: map[string][]byte{"/movies/movie.mkv": []byte("media"), "/movies/movie.jpn.srt": []byte("1\n00:00:00,000 --> 00:00:00,900\nこんにちは\n\n")}}
			run := func(_ context.Context, name string, args ...string) ([]byte, error) {
				if name == "ffprobe" {
					streams := []map[string]any{{"index": 0, "codec_type": "audio", "tags": map[string]string{"language": "jpn"}, "disposition": map[string]int{"default": 1}}, {"index": 4, "codec_type": "subtitle", "codec_name": "hdmv_pgs_subtitle", "tags": map[string]string{"language": "eng"}}}
					if !tc.noEnglish {
						forced := 0
						if tc.forced {
							forced = 1
						}
						streams = append(streams, map[string]any{"index": 3, "codec_type": "subtitle", "codec_name": "subrip", "tags": map[string]string{"language": "eng"}, "disposition": map[string]int{"forced": forced}})
					}
					return json.Marshal(map[string]any{"format": map[string]string{"duration": "0.9"}, "streams": streams})
				}
				if args[len(args)-1] == "pipe:1" {
					if !strings.Contains(strings.Join(args, " "), "-map 0:3") {
						return nil, fmt.Errorf("wrong embedded stream")
					}
					return []byte("1\n00:00:00,000 --> 00:00:00,700\nEmbedded English\n\n"), nil
				}
				return nil, os.WriteFile(args[len(args)-1], silenceWAV(), 0600)
			}
			s, _ := openService(t, h, configMap(t, api.URL), run)
			req := sourceRequest("source-policy")
			req.SourcePolicy = tc.policy
			req.LanguagePreference = tc.preference
			req.SourceLanguage = ""
			if tc.policy != "asr" && tc.policy != "reuse" {
				req.SourceSubtitle = nil
			}
			cfg := s.config()
			asset, err := s.resolveSource(context.Background(), "policy-test", req, cfg, cfg.Profiles[0], func(jobqueue.Progress) error { return nil })
			if tc.wantError {
				if err == nil {
					t.Fatal("explicit source policy silently fell back")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if asset.Kind != tc.expected {
				t.Fatalf("source=%s; want=%s", asset.Kind, tc.expected)
			}
		})
	}
}

func TestStableSourceReuseAndMatchedWithoutAudio(t *testing.T) {
	h := &fakeHost{files: map[string][]byte{"/movies/source.ass": []byte("[Script Info]\nScriptType: v4.00+\n[Events]\nFormat: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text\nDialogue: 0,0:00:00.10,0:00:00.90,Default,,0,0,0,,Hello\\Nworld\n")}}
	var tools atomic.Int32
	run := func(context.Context, string, ...string) ([]byte, error) {
		tools.Add(1)
		return nil, fmt.Errorf("media has no audio")
	}
	s, _ := openService(t, h, configMap(t, "http://127.0.0.1:1/v1"), run)
	req := sourceRequest("matched-stable")
	req.SourcePolicy = "matched_external"
	req.SourceSubtitle = &contract.Subtitle{Name: "source.ass", Path: "/movies/source.ass", Format: "ass", Language: "eng"}
	receipt, err := s.Submit(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	awaitJob(t, s.jobs, receipt.JobID, jobqueue.Completed)
	h.mu.Lock()
	delete(h.files, "/movies/source.ass")
	h.mu.Unlock()
	reuse := req
	reuse.RequestID = "reuse-stable"
	reuse.SourcePolicy = "reuse"
	reuse.ReuseJobID = receipt.JobID
	reuse.SourceSubtitle = nil
	r, err := s.Submit(context.Background(), reuse)
	if err != nil {
		t.Fatal(err)
	}
	job := awaitJob(t, s.jobs, r.JobID, jobqueue.Completed)
	var done contract.Completion
	if err = json.Unmarshal(job.Result, &done); err != nil {
		t.Fatal(err)
	}
	if done.ResolvedSource != "matched_external" || !strings.Contains(string(done.Subtitles[0].Content), "Hello\nworld") || tools.Load() != 0 {
		t.Fatal("reuse lost its stable source or re-probed media")
	}
	reuse.Media.Path = "/movies/other.mkv"
	reuse.RequestID = "reuse-wrong-media"
	r, err = s.Submit(context.Background(), reuse)
	if err != nil {
		t.Fatal(err)
	}
	failed := awaitJob(t, s.jobs, r.JobID, jobqueue.Failed)
	if !strings.Contains(failed.Error, "不一致") {
		t.Fatal("cross-media source reuse was accepted")
	}
}

func localConfig(t *testing.T, model string) map[string]any {
	raw := configMap(t, "http://127.0.0.1:1/v1")
	p := raw["profiles"].([]any)[0].(map[string]any)
	p["transcription"] = map[string]any{"engine": "whisper_cpp", "model": "base", "model_path": model, "binary": "fixture-whisper", "threads": 1, "word_timestamps": true}
	return raw
}
func writeFixtureModel(t *testing.T) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "ggml-base.bin")
	if err := os.WriteFile(file, []byte("lmggfixture"), 0600); err != nil {
		t.Fatal(err)
	}
	return file
}
func TestWhisperNativePipelineAndWordTimestamps(t *testing.T) {
	var invocations atomic.Int32
	run := func(_ context.Context, name string, args ...string) ([]byte, error) {
		if name == "ffprobe" {
			return []byte(`{"format":{"duration":"1.6"},"streams":[{"index":0,"codec_type":"audio","tags":{"language":"eng"}}]}`), nil
		}
		if name == "ffmpeg" {
			return nil, os.WriteFile(args[len(args)-1], silenceWAV(), 0600)
		}
		if name != "fixture-whisper" {
			return nil, fmt.Errorf("unexpected process")
		}
		invocations.Add(1)
		joined := strings.Join(args, " ")
		for _, flag := range []string{"-t 1", "-p 1", "-ojf", "-sow", "-ml 1", "-l auto"} {
			if !strings.Contains(joined, flag) {
				return nil, fmt.Errorf("native flag missing: %s", flag)
			}
		}
		output := ""
		for i, arg := range args {
			if arg == "-of" {
				output = args[i+1]
			}
		}
		return nil, os.WriteFile(output+".json", []byte(`{"result":{"language":"en"},"transcription":[{"offsets":{"from":0,"to":400},"text":" Hello world.","tokens":[{"id":1,"text":" Hello","offsets":{"from":0,"to":200}},{"id":2,"text":" world","offsets":{"from":200,"to":350}},{"id":3,"text":".","offsets":{"from":350,"to":400}}]}]}`), 0600)
	}
	s, _ := openService(t, &fakeHost{files: map[string][]byte{}}, localConfig(t, writeFixtureModel(t)), run)
	req := sourceRequest("native-pipeline")
	req.SourceSubtitle = nil
	req.SourceLanguage = ""
	req.SourcePolicy = "asr"
	r, err := s.Submit(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	job := awaitJob(t, s.jobs, r.JobID, jobqueue.Completed)
	var done contract.Completion
	json.Unmarshal(job.Result, &done)
	if invocations.Load() != 2 || done.ResolvedSource != "asr" || done.SourceLanguage != "en" || !strings.Contains(string(done.Subtitles[0].Content), "00:00:01,000 --> 00:00:01,400\nHello world.") {
		t.Fatal("native ASR did not preserve word timing and segment offsets")
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, httptest.NewRequest("GET", "/models?kind=transcription", nil))
	if w.Code != 200 || !strings.Contains(w.Body.String(), "large-v3-turbo") {
		t.Fatal("native model catalog not available")
	}
	w = httptest.NewRecorder()
	s.ServeHTTP(w, httptest.NewRequest("POST", "/test_model", strings.NewReader(`{"kind":"transcription"}`)))
	if w.Code != 200 {
		t.Fatalf("native model test: %s", w.Body.String())
	}
}

func TestWhisperCPUWaitCancellationAndSegmentFallback(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	run := func(ctx context.Context, _ string, args ...string) ([]byte, error) {
		once.Do(func() { close(started) })
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-release:
		}
		output := ""
		for i, arg := range args {
			if arg == "-of" {
				output = args[i+1]
			}
		}
		return nil, os.WriteFile(output+".json", []byte(`{"result":{"language":"en"},"transcription":[{"offsets":{"from":100,"to":400},"text":"Segment fallback"}]}`), 0600)
	}
	raw := localConfig(t, writeFixtureModel(t))
	raw["max_cpu_threads"] = 1
	s, _ := openService(t, &fakeHost{files: map[string][]byte{}}, raw, run)
	e := s.config().Profiles[0].Transcription
	first := make(chan error, 1)
	go func() {
		_, _, err := s.transcribeCLI(context.Background(), s.config(), e, "unused.wav", "", 1)
		first <- err
	}()
	<-started
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, _, err := s.transcribeCLI(ctx, s.config(), e, "unused.wav", "", 1); err != context.DeadlineExceeded {
		t.Fatal("waiting for CPU ignored cancellation")
	}
	close(release)
	if err := <-first; err != nil {
		t.Fatal(err)
	}
	cues, _, err := parseWhisperJSON([]byte(`{"result":{"language":"en"},"transcription":[{"offsets":{"from":100,"to":400},"text":"Segment fallback"}]}`), 1, true)
	if err != nil || len(cues) != 1 || cues[0].Start != 0.1 {
		t.Fatal("missing words must preserve segment timestamps", err)
	}
	if _, _, err = parseWhisperJSON([]byte(`{"transcription":[{"offsets":{"from":900,"to":100},"text":"bad"}]}`), 1, true); err == nil {
		t.Fatal("native timestamp regression was accepted")
	}
}

func TestNativeModelDownloadCompleteCancelledAndInvalid(t *testing.T) {
	content := append([]byte("lmgg"), bytes.Repeat([]byte{1}, 4096)...)
	digest := sha256.Sum256(content)
	started := make(chan struct{})
	var once sync.Once
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/slow" {
			w.Header().Set("Content-Type", "application/octet-stream")
			io.WriteString(w, "lmgg")
			w.(http.Flusher).Flush()
			once.Do(func() { close(started) })
			<-r.Context().Done()
			return
		}
		if r.URL.Path == "/bad" {
			io.WriteString(w, "not a model")
			return
		}
		w.Write(content)
	}))
	defer server.Close()
	raw := localConfig(t, "")
	s, _ := openService(t, &fakeHost{files: map[string][]byte{}}, raw, nil)
	job, err := s.submitModel(context.Background(), ModelDownloadRequest{Model: "base", URL: server.URL + "/model", SHA256: hex.EncodeToString(digest[:])})
	if err != nil {
		t.Fatal(err)
	}
	complete := awaitJob(t, s.jobs, job.ID, jobqueue.Completed)
	var downloaded ModelDownloadResult
	if err = json.Unmarshal(complete.Result, &downloaded); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(downloaded.Path)
	if err != nil || !bytes.Equal(data, content) {
		t.Fatal("downloaded model was not atomically published")
	}
	job, err = s.submitModel(context.Background(), ModelDownloadRequest{Model: "tiny", URL: server.URL + "/slow"})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("download did not start")
	}
	if _, err = s.control("cancel", "", job.ID); err != nil {
		t.Fatal(err)
	}
	awaitJob(t, s.jobs, job.ID, jobqueue.Cancelled)
	bad, err := s.submitModel(context.Background(), ModelDownloadRequest{Model: "small", URL: server.URL + "/bad"})
	if err != nil {
		t.Fatal(err)
	}
	failed := awaitJob(t, s.jobs, bad.ID, jobqueue.Failed)
	if !strings.Contains(failed.Error, "GGML") {
		t.Fatal("HTML/invalid model was accepted")
	}
	files, err := os.ReadDir(s.modelDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if f.Name() != "ggml-base.bin" {
			t.Fatalf("cancelled/failed model left an artifact: %s", f.Name())
		}
	}
}

func TestAudioTrackPreferenceKeepsIndexZero(t *testing.T) {
	payload := []byte(`{"format":{"duration":"1"},"streams":[{"index":2,"codec_type":"audio","tags":{"language":"jpn"}},{"index":5,"codec_type":"audio","tags":{"language":"eng"},"disposition":{"default":1}}]}`)
	run := func(context.Context, string, ...string) ([]byte, error) { return payload, nil }
	for _, test := range []struct {
		language string
		index    int
	}{{"", 1}, {"eng", 1}, {"jpn", 0}} {
		info, err := probeMedia(context.Background(), DefaultConfig(), run, "http://127.0.0.1/media", test.language)
		if err != nil || info.audioIndex != test.index {
			t.Fatalf("language=%s, audio=%d, error=%v", test.language, info.audioIndex, err)
		}
	}
}
