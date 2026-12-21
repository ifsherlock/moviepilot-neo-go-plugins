package aisubtitle

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/4Nest/moviepilot-neo-go/pkg/pluginsdk"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/jobqueue"
)

func TestActualEmbeddedSubtitleThroughMediaURL(t *testing.T) {
	for _, tool := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not installed", tool)
		}
	}
	dir := t.TempDir()
	source := filepath.Join(dir, "source.srt")
	if err := os.WriteFile(source, []byte("1\n00:00:00,100 --> 00:00:00,900\nNative embedded\n\n"), 0600); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "movie.mkv")
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if _, err := runCommand(ctx, "ffmpeg", "-nostdin", "-hide_banner", "-loglevel", "error", "-f", "lavfi", "-i", "sine=frequency=440:duration=1.2", "-i", source, "-c:a", "pcm_s16le", "-c:s", "srt", "-metadata:s:s:0", "language=eng", file); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	h := &fakeHost{files: map[string][]byte{"/movies/movie.mkv": data}}
	s, _ := openService(t, h, localConfig(t, filepath.Join(t.TempDir(), "absent-model.bin")), nil)
	req := sourceRequest("actual-embedded")
	req.SourceSubtitle = nil
	req.SourcePolicy = "embedded"
	req.SourceLanguage = ""
	req.LanguagePreference = "english_only"
	r, err := s.Submit(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	job := awaitJob(t, s.jobs, r.JobID, jobqueue.Completed)
	if !strings.Contains(string(job.Result), "embedded") {
		t.Fatal("actual embedded source was not recorded")
	}
	h.mu.Lock()
	text := string(h.files["/movies/movie.eng.ai.srt"])
	h.mu.Unlock()
	if !strings.Contains(text, "Native embedded") {
		t.Fatal("native embedded extraction did not reach the Writer")
	}
}

func TestModelDownloadTimeoutAndChecksumFailureCleanUp(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/timeout" {
			w.Write([]byte("lmgg"))
			w.(http.Flusher).Flush()
			<-r.Context().Done()
			return
		}
		w.Write([]byte("lmggfixture"))
	}))
	defer server.Close()
	raw := localConfig(t, "")
	raw["model_timeout_seconds"] = 1
	s, _ := openService(t, &fakeHost{files: map[string][]byte{}}, raw, nil)
	job, err := s.submitModel(context.Background(), ModelDownloadRequest{Model: "base", URL: server.URL + "/timeout"})
	if err != nil {
		t.Fatal(err)
	}
	failed := awaitJob(t, s.jobs, job.ID, jobqueue.Failed)
	if !strings.Contains(failed.Error, "deadline exceeded") {
		t.Fatal("download timeout did not preserve its cause")
	}
	job, err = s.submitModel(context.Background(), ModelDownloadRequest{Model: "small", URL: server.URL + "/model", SHA256: strings.Repeat("0", 64)})
	if err != nil {
		t.Fatal(err)
	}
	failed = awaitJob(t, s.jobs, job.ID, jobqueue.Failed)
	if !strings.Contains(failed.Error, "SHA256") {
		t.Fatal("model checksum failure was not rejected")
	}
	files, err := os.ReadDir(s.modelDir)
	if err != nil || len(files) != 0 {
		t.Fatal("failed model download left partial or published files", err)
	}
}

type historyHost struct {
	*fakeHost
	pages []pluginsdk.TransferHistoryEntry
	calls int
}

func (h *historyHost) ListTransferHistorySince(_ context.Context, since int64, _ int) (*pluginsdk.TransferHistoryPage, error) {
	h.calls++
	page := &pluginsdk.TransferHistoryPage{LastID: since}
	for _, item := range h.pages {
		if item.ID > since {
			page.Items = append(page.Items, item)
			page.LastID = max(page.LastID, item.ID)
		}
	}
	return page, nil
}
func TestTransferEventCatchupIdempotency(t *testing.T) {
	raw := configMap(t, "http://127.0.0.1:1/v1")
	raw["auto_on_transfer"] = true
	raw["translate"] = false
	files := map[string][]byte{"/movies/movie.mkv": []byte("media"), "/movies/movie.eng.srt": []byte("1\n00:00:00,100 --> 00:00:00,900\nHello\n\n")}
	h := &historyHost{fakeHost: &fakeHost{files: files}, pages: []pluginsdk.TransferHistoryEntry{{ID: 42, DestStorage: "local", DestPath: "/movies/movie.mkv", Status: true}}}
	run := func(context.Context, string, ...string) ([]byte, error) {
		return []byte(`{"format":{"duration":"1"},"streams":[{"codec_type":"audio","index":0}]}`), nil
	}
	req := pluginsdk.InitRequest{Config: raw, DataDir: t.TempDir(), TempDir: t.TempDir()}
	s, err := NewService(h, req, Options{Run: run})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close(context.Background())
	event := pluginsdk.PluginEvent{Type: "transfer.complete", Payload: map[string]any{"transfer_id": 42, "dest_storage": "local", "dest_path": "/movies/movie.mkv", "success": true}}
	if err = s.OnEvent(context.Background(), event); err != nil {
		t.Fatal(err)
	}
	jobs := s.jobs.List()
	if len(jobs) != 1 {
		t.Fatal("transfer did not enqueue one job")
	}
	awaitJob(t, s.jobs, jobs[0].ID, jobqueue.Completed)
	for i := 0; i < 2; i++ {
		if err = s.OnCron(context.Background(), "catchup_transfers"); err != nil {
			t.Fatal(err)
		}
	}
	if err = s.OnEvent(context.Background(), event); err != nil {
		t.Fatal(err)
	}
	if len(s.jobs.List()) != 1 || h.calls != 2 {
		t.Fatal("event/catchup created duplicate generation")
	}
	job := s.jobs.List()[0]
	if !strings.Contains(string(job.Payload), "transfer-42") {
		t.Fatal(fmt.Sprintf("transfer request id lost: %s", job.ID))
	}
}
