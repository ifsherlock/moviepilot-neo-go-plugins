package hyrule

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/4Nest/moviepilot-neo-go/pkg/pluginsdk"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/contract"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/host"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/jobqueue"
)

func TestArchiveUploadMatchesAndWritesThroughQueue(t *testing.T) {
	for _, name := range []string{"minimal-rar4.rar", "minimal-rar5.rar", "minimal-stored.7z", "minimal-compressed-header.7z"} {
		t.Run(name, func(t *testing.T) {
			media := contract.Media{Storage: "local", Path: "/media/Show.S01E02.mkv", Season: 1, Episode: 2}
			bridge := &testBridge{files: map[string][]byte{media.Path: []byte("media")}, kv: map[string]json.RawMessage{}}
			service, err := NewService(bridge, pluginsdk.InitRequest{DataDir: t.TempDir(), Config: map[string]any{"auto_refresh": false}})
			if err != nil {
				t.Fatal(err)
			}
			defer service.Close(context.Background())
			archive, err := os.ReadFile(filepath.Join("..", "archiveio", "testdata", name))
			if err != nil {
				t.Fatal(err)
			}
			var body bytes.Buffer
			form := multipart.NewWriter(&body)
			mediaJSON, err := json.Marshal([]contract.Media{media})
			if err != nil {
				t.Fatal(err)
			}
			if err := form.WriteField("media", string(mediaJSON)); err != nil {
				t.Fatal(err)
			}
			file, err := form.CreateFormFile("files", name)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := file.Write(archive); err != nil {
				t.Fatal(err)
			}
			if err := form.Close(); err != nil {
				t.Fatal(err)
			}
			req := httptest.NewRequest("POST", "/upload", &body)
			req.Header.Set("Content-Type", form.FormDataContentType())
			recorder := httptest.NewRecorder()
			service.ServeHTTP(recorder, req)
			if recorder.Code != 200 {
				t.Fatalf("upload %d: %s", recorder.Code, recorder.Body.String())
			}
			var preview struct{ Data Session }
			if err := json.Unmarshal(recorder.Body.Bytes(), &preview); err != nil {
				t.Fatal(err)
			}
			if len(preview.Data.Assets) != 1 || preview.Data.Assets[0].Media == nil || preview.Data.Assets[0].Media.Path != media.Path {
				t.Fatalf("missing automatic episode match: %+v", preview.Data)
			}
			apply := ApplyRequest{SessionID: preview.Data.ID, OverwritePolicy: host.Skip, Assignments: []Assignment{{AssetID: preview.Data.Assets[0].ID, Media: media}}}
			raw, err := json.Marshal(apply)
			if err != nil {
				t.Fatal(err)
			}
			recorder = httptest.NewRecorder()
			service.ServeHTTP(recorder, httptest.NewRequest("POST", "/apply", bytes.NewReader(raw)))
			if recorder.Code != 200 {
				t.Fatalf("apply %d: %s", recorder.Code, recorder.Body.String())
			}
			var accepted struct{ Data jobqueue.Job }
			if err := json.Unmarshal(recorder.Body.Bytes(), &accepted); err != nil {
				t.Fatal(err)
			}
			deadline := time.Now().Add(3 * time.Second)
			for time.Now().Before(deadline) {
				job, ok := service.queue.Get(accepted.Data.ID)
				if !ok {
					t.Fatal("accepted job disappeared")
				}
				if job.State == jobqueue.Failed {
					t.Fatal(job.Error)
				}
				if job.State == jobqueue.Completed {
					history := service.writer.History()
					if len(history) != 1 || history[0].State != "written" {
						t.Fatalf("unexpected write records: %+v", history)
					}
					return
				}
				time.Sleep(5 * time.Millisecond)
			}
			t.Fatal("archive write did not finish")
		})
	}
}
