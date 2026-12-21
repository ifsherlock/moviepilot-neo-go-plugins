package aisubtitle

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/jobqueue"
)

func inventoryFor(t *testing.T, s *Service, query string) localModelInventory {
	t.Helper()
	var result localModelInventory
	requestAI(t, s, "GET", "/models/local"+query, nil, &result)
	if len(result.Models) != len(modelNames) {
		t.Fatalf("inventory: %+v", result)
	}
	for i, item := range result.Models {
		if item.ID != modelNames[i] {
			t.Fatalf("model %d: got %q, want %q", i, item.ID, modelNames[i])
		}
	}
	return result
}

func TestLocalModelsFiles(t *testing.T) {
	s, _ := openService(t, &fakeHost{}, nil, nil)
	file := filepath.Join(s.modelDir, "ggml-tiny.bin")
	for _, tc := range []struct{ state, content string }{
		{"missing", ""}, {"downloaded", "lmggfixture"}, {"invalid", "bad header"}, {"invalid", "lm"},
	} {
		t.Run(tc.state, func(t *testing.T) {
			if tc.content != "" {
				if err := os.WriteFile(file, []byte(tc.content), 0600); err != nil {
					t.Fatal(err)
				}
			}
			item := inventoryFor(t, s, "").Models[0]
			if item.ID != "tiny" || item.State != tc.state || item.Bytes != int64(len(tc.content)) || (item.Error != "") != (tc.state == "invalid") || item.Download != nil {
				t.Fatalf("unexpected file status: %+v", item)
			}
		})
	}
	if err := os.Mkdir(filepath.Join(s.modelDir, "ggml-base.bin"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, item := range inventoryFor(t, s, "").Models {
		if item.ID == "base" && (item.State != "invalid" || item.Error == "") {
			t.Fatalf("directory reported as a model: %+v", item)
		}
	}
	if err := os.Rename(s.modelDir, s.modelDir+"-moved"); err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, httptest.NewRequest("GET", "/models/local", nil))
	if w.Code != 500 || !strings.Contains(w.Body.String(), "模型目录") {
		t.Fatalf("unreadable model directory: %d %s", w.Code, w.Body.String())
	}
}

func TestLocalModelsCustom(t *testing.T) {
	file := writeFixtureModel(t)
	s, _ := openService(t, &fakeHost{}, localConfig(t, file), nil)
	if inventoryFor(t, s, "").Custom != nil {
		t.Fatal("global inventory inspected the default profile")
	}
	const query = "?profile_id=p"
	custom := inventoryFor(t, s, query).Custom
	if custom == nil || custom.State != "downloaded" || custom.Bytes != int64(len("lmggfixture")) {
		t.Fatalf("saved custom file: %+v", custom)
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if custom = inventoryFor(t, s, query).Custom; custom == nil || custom.State != "missing" {
		t.Fatalf("removed custom file: %+v", custom)
	}
	if err := s.Configure(t.Context(), localConfig(t, "")); err != nil {
		t.Fatal(err)
	}
	if inventoryFor(t, s, query).Custom != nil {
		t.Fatal("managed profile returned a custom file")
	}
}

func TestLocalModelsDownloadProgress(t *testing.T) {
	finish := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/bad" {
			http.Error(w, "failed", 502)
			return
		}
		w.Header().Set("Content-Length", "8")
		_, _ = w.Write([]byte("lmgg"))
		w.(http.Flusher).Flush()
		select {
		case <-finish:
			_, _ = w.Write([]byte("data"))
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(server.Close)
	s, _ := openService(t, &fakeHost{}, nil, nil)
	var failed, active, queued jobView
	bad := map[string]string{"model": "tiny", "url": server.URL + "/bad"}
	requestAI(t, s, "POST", "/models/download", bad, &failed)
	awaitJob(t, s.jobs, failed.ID, jobqueue.Failed)
	if j := inventoryFor(t, s, "").Models[0].Download; j == nil || j.State != jobqueue.Failed || j.Error == "" {
		t.Fatalf("failed download: %+v", j)
	}
	req := map[string]string{"model": "tiny", "url": server.URL}
	requestAI(t, s, "POST", "/models/download", req, &active)
	deadline := time.Now().Add(5 * time.Second)
	for {
		item := inventoryFor(t, s, "").Models[0]
		j := item.Download
		if j != nil && j.ID == active.ID && j.State == jobqueue.Running && j.Progress.Stage == "model_download" && j.Progress.Percent > 0 && item.State == "missing" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("expected latest download progress before publication: %+v job=%+v", item, j)
		}
		time.Sleep(10 * time.Millisecond)
	}
	var duplicate jobView
	requestAI(t, s, "POST", "/models/download", req, &duplicate)
	if duplicate.ID != active.ID {
		t.Fatal("duplicate request started another download")
	}
	// The sole worker is busy, so the model-only requests cannot reach the network.
	for range 2 {
		requestAI(t, s, "POST", "/models/download", map[string]string{"model": "base"}, &queued)
		if queued.ProfileID != "" || queued.Model != "base" || queued.State != jobqueue.Queued {
			t.Fatalf("global request: %+v", queued)
		}
		if err := s.jobs.Cancel(queued.ID); err != nil {
			t.Fatal(err)
		}
	}
	close(finish)
	awaitJob(t, s.jobs, active.ID, jobqueue.Completed)
	item := inventoryFor(t, s, "").Models[0]
	if item.State != "downloaded" || item.Bytes != 8 {
		t.Fatalf("published download: %+v", item)
	}
	var retry jobView
	requestAI(t, s, "POST", "/models/download", bad, &retry)
	if retry.ID == failed.ID || retry.State != jobqueue.Queued {
		t.Fatalf("failed download was not resubmitted: %+v", retry)
	}
	awaitJob(t, s.jobs, retry.ID, jobqueue.Failed)
}
