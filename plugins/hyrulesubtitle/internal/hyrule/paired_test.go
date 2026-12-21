package hyrule

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/4Nest/moviepilot-neo-go/pkg/pluginsdk"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/contract"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/host"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/jobqueue"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/online"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/subtitle"
)

var pairedIDX = []byte("# VobSub index file, v7\nid: zh, index: 0\n")
var pairedSUB = []byte{0, 0, 1, 0xba, 0, 0xff, 0x80}
var pairedMedia = contract.Media{Storage: "local", Path: "/media/Film.mkv", Title: "Film"}

type pairedBridge struct {
	*testBridge
	renames                    []pluginsdk.StorageRenameRequest
	deletes                    []pluginsdk.StorageDeleteRequest
	readFailure                string
	writeFailure               string
	rejectRename, rejectDelete bool
}

func (b *pairedBridge) WriteStorageFile(ctx context.Context, target, storage, file string, data []byte, overwrite bool) (*pluginsdk.StorageWriteResponse, error) {
	if file == b.writeFailure {
		return nil, fmt.Errorf("fixture write failure")
	}
	return b.testBridge.WriteStorageFile(ctx, target, storage, file, data, overwrite)
}

func newPairedService(t *testing.T, files map[string][]byte) (*Service, *pairedBridge) {
	t.Helper()
	if files == nil {
		files = map[string][]byte{}
	}
	b := &pairedBridge{testBridge: &testBridge{files: files}}
	writer, err := host.NewWriter(b, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return &Service{host: b, writer: writer, candidates: make(map[string]online.Candidate), cfg: Config{Enabled: true, Language: "chs", DefaultSubtitle: true, OverwritePolicy: host.Skip, AutoStrategy: "online_source_only"}}, b
}
func (b *pairedBridge) ReadStorageStream(ctx context.Context, kind, file, pick, rangeHeader string) (*http.Response, error) {
	if file == b.readFailure {
		return nil, fmt.Errorf("fixture read failure")
	}
	return b.testBridge.ReadStorageStream(ctx, kind, file, pick, rangeHeader)
}
func (b *pairedBridge) RenameStorageFile(_ context.Context, req pluginsdk.StorageRenameRequest) (*pluginsdk.StorageMutationResponse, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.renames = append(b.renames, req)
	if b.rejectRename {
		return &pluginsdk.StorageMutationResponse{Success: false, Message: "rename rejected"}, nil
	}
	data, ok := b.files[req.Path]
	if !ok {
		return nil, fmt.Errorf("missing source")
	}
	if _, ok = b.files[req.NewPath]; ok {
		return nil, fmt.Errorf("rename destination exists")
	}
	b.files[req.NewPath] = data
	delete(b.files, req.Path)
	return &pluginsdk.StorageMutationResponse{Success: true}, nil
}
func (b *pairedBridge) DeleteStorageFile(_ context.Context, req pluginsdk.StorageDeleteRequest) (*pluginsdk.StorageMutationResponse, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.deletes = append(b.deletes, req)
	if b.rejectDelete {
		return &pluginsdk.StorageMutationResponse{Success: false, Message: "delete rejected"}, nil
	}
	if _, ok := b.files[req.Path]; !ok {
		return nil, fmt.Errorf("missing source")
	}
	delete(b.files, req.Path)
	return &pluginsdk.StorageMutationResponse{Success: true}, nil
}
func pairedAssets(t *testing.T, stem string) []subtitle.Asset {
	t.Helper()
	var assets []subtitle.Asset
	for _, item := range []struct {
		ext  string
		data []byte
	}{{".idx", pairedIDX}, {".sub", pairedSUB}} {
		a, err := subtitle.Prepare(stem+item.ext, item.data, subtitle.Options{})
		if err != nil {
			t.Fatal(err)
		}
		assets = append(assets, a)
	}
	return assets
}
func pairedZIP(t *testing.T) []byte {
	t.Helper()
	var out bytes.Buffer
	writer := zip.NewWriter(&out)
	for _, a := range pairedAssets(t, "Film.chs") {
		f, err := writer.Create(a.Name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = f.Write(a.Content); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}
func pairedProvider(t *testing.T, s *Service, data []byte) online.Candidate {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/search":
			w.Header().Set("Content-Type", "application/json")
			if err := json.NewEncoder(w).Encode(map[string]any{"status": true, "subtitles": []map[string]any{{"release_name": "Film", "name": "Film", "url": "/pack.zip", "lang": "zh"}}}); err != nil {
				t.Error(err)
			}
		case "/pack.zip":
			w.Header().Set("Content-Type", "application/zip")
			w.Header().Set("Content-Disposition", `attachment; filename="pack.zip"`)
			if _, err := w.Write(data); err != nil {
				t.Error(err)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	client, err := online.New(online.Config{SubDL: online.SubDLConfig{APIConfig: online.APIConfig{APIURL: server.URL + "/search", APIKey: "fixture"}, DownloadBaseURL: server.URL}})
	if err != nil {
		t.Fatal(err)
	}
	s.online = client
	s.onlineCtx = context.Background()
	s.cfg.Providers = map[string]map[string]any{online.SubDL: {"enabled": true}}
	return online.Candidate{Provider: online.SubDL, ID: "fixture", DownloadURL: "/pack.zip"}
}
func pairedReport(jobqueue.Progress) error { return nil }

func callPairedMutation(t *testing.T, handler http.HandlerFunc, req mutationRequest) *httptest.ResponseRecorder {
	t.Helper()
	raw, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	response := httptest.NewRecorder()
	handler(response, httptest.NewRequest(http.MethodPost, "/subtitles", bytes.NewReader(raw)))
	return response
}
