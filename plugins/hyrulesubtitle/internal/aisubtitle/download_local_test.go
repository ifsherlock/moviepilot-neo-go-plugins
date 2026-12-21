package aisubtitle

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/jobqueue"
)

func TestLocalModelRedownload(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_, _ = w.Write([]byte("lmggfixture"))
	}))
	defer server.Close()
	s, _ := openService(t, &fakeHost{}, configMap(t, "https://example.invalid"), nil)
	file := filepath.Join(s.modelDir, "ggml-tiny.bin")
	download := func() string {
		t.Helper()
		var job jobView
		requestAI(t, s, "POST", "/models/download", map[string]string{"model": "tiny", "url": server.URL}, &job)
		awaitJob(t, s.jobs, job.ID, jobqueue.Completed)
		item := inventoryFor(t, s, "").Models[0]
		if item.State != "downloaded" || item.Download == nil || item.Download.ID != job.ID || job.ProfileID != "" {
			t.Fatalf("download %s returned %s but file is %s, requests=%d", job.ID, job.State, item.State, calls.Load())
		}
		return job.ID
	}
	first := download()
	if download() != first || calls.Load() != 1 {
		t.Fatal("valid file was downloaded twice")
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	second := download()
	if second == first || calls.Load() != 2 {
		t.Fatal("deleted file was not downloaded again")
	}
	if err := os.WriteFile(file, []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	if download() == second || calls.Load() != 3 {
		t.Fatal("invalid file was not replaced")
	}
}

func TestLocalModelDownloadProfiles(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("lmggfixture"))
	}))
	defer server.Close()
	for _, profile := range []string{"", "p"} {
		s, _ := openService(t, &fakeHost{}, localConfig(t, ""), nil)
		var job jobView
		requestAI(t, s, "POST", "/models/download", ModelDownloadRequest{ProfileID: profile, URL: server.URL}, &job)
		if job.Model != "base" || job.ProfileID != "p" {
			t.Fatalf("profile %q: %+v", profile, job)
		}
		awaitJob(t, s.jobs, job.ID, jobqueue.Completed)
	}
	s, _ := openService(t, &fakeHost{}, configMap(t, "https://example.invalid"), nil)
	for _, body := range []string{`{"model":"../tiny"}`, `{"model":"Tiny"}`, `{"profile_id":"p","model":"tiny"}`, `{"profile_id":"unknown","model":"tiny"}`, `{}`} {
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest("POST", "/models/download", strings.NewReader(body)))
		if w.Code != 400 || len(s.jobs.List()) != 0 {
			t.Fatalf("unexpected admission for %s: %d %s", body, w.Code, w.Body.String())
		}
	}
}
