package hyrule

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path"
	"reflect"
	"strings"
	"testing"

	"github.com/4Nest/moviepilot-neo-go/pkg/pluginsdk"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/contract"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/host"
)

type subtitleCatalogBridge struct {
	*catalogTestBridge
	failDelete string
}

func (b *subtitleCatalogBridge) WriteStorageFile(ctx context.Context, _, storage, file string, data []byte, _ bool) (*pluginsdk.StorageWriteResponse, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	b.add(catalogStorage(storage), file, data)
	return &pluginsdk.StorageWriteResponse{Success: true, Path: file}, nil
}

func (b *subtitleCatalogBridge) remove(file string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.files, catalogPathKey("local", file))
	key := catalogPathKey("local", path.Dir(file))
	entries := b.dirs[key]
	for i, entry := range entries {
		if entry.Path == file {
			b.dirs[key] = append(entries[:i], entries[i+1:]...)
			break
		}
	}
}

func (b *subtitleCatalogBridge) DeleteStorageFile(_ context.Context, req pluginsdk.StorageDeleteRequest) (*pluginsdk.StorageMutationResponse, error) {
	if req.Path == b.failDelete {
		return nil, fmt.Errorf("fixture delete failed")
	}
	b.remove(req.Path)
	return &pluginsdk.StorageMutationResponse{Success: true}, nil
}

func (b *subtitleCatalogBridge) RenameStorageFile(_ context.Context, req pluginsdk.StorageRenameRequest) (*pluginsdk.StorageMutationResponse, error) {
	b.mu.Lock()
	data := bytes.Clone(b.files[catalogPathKey("local", req.Path)])
	b.mu.Unlock()
	b.remove(req.Path)
	b.add("local", req.NewPath, data)
	return &pluginsdk.StorageMutationResponse{Success: true}, nil
}

func subtitleCatalogService(t *testing.T, files map[string][]byte) (*Service, *subtitleCatalogBridge) {
	t.Helper()
	b := &subtitleCatalogBridge{catalogTestBridge: newCatalogBridge()}
	for file, data := range files {
		b.add("local", file, data)
	}
	s := catalogTestService(t, b.catalogTestBridge, "")
	s.host = b
	var err error
	s.writer, err = host.NewWriter(b, s.dir)
	if err != nil {
		t.Fatal(err)
	}
	if page := waitCatalog(t, s); page.Error != "" {
		t.Fatal(page.Error)
	}
	return s, b
}

func requireSubtitleCount(t *testing.T, s *Service, title string, want int) CatalogPage {
	t.Helper()
	page := waitCatalog(t, s)
	if page.Error != "" {
		t.Fatal(page.Error)
	}
	for _, item := range page.Items {
		if item.Title == title {
			if item.SubtitleCount != want {
				t.Fatalf("%s subtitle_count=%d, want %d", title, item.SubtitleCount, want)
			}
			return page
		}
	}
	t.Fatalf("missing card %s: %#v", title, page)
	return page
}

func TestCatalogSubtitleWriteDeleteRestoreAndDefault(t *testing.T) {
	s, b := subtitleCatalogService(t, map[string][]byte{
		"/media/Film/Film.mkv": nil, "/media/Film/Film.chs.srt": []byte("original"),
		"/media/Other/Other.mkv": nil,
	})
	before := requireSubtitleCount(t, s, "Film", 1)
	b.mu.Lock()
	b.calls = nil
	b.mu.Unlock()
	media := contract.Media{Path: "/media/Film/Film.mkv"} // Empty storage means local.
	rec, err := s.writeSubtitle(context.Background(), "replace", media, "/media/Film/Film.chs.srt", []byte("replacement"), host.BackupReplace, "upload")
	if err != nil {
		t.Fatal(err)
	}
	requireSubtitleCount(t, s, "Film", 1)
	if _, err := s.writeSubtitle(context.Background(), "new", media, "/media/Film/Film.eng.srt", []byte("English"), host.Skip, "online"); err != nil {
		t.Fatal(err)
	}
	requireSubtitleCount(t, s, "Film", 2)
	marked := callPairedMutation(t, s.markDefault, mutationRequest{Media: media, Path: "/media/Film/Film.eng.srt", Default: true})
	if marked.Code != 200 {
		t.Fatalf("default: %d %s", marked.Code, marked.Body.String())
	}
	requireSubtitleCount(t, s, "Film", 2)
	for _, file := range []string{"/media/Film/Film.eng.default.srt", "/media/Film/Film.chs.srt"} {
		deleted := callPairedMutation(t, s.deleteSubtitle, mutationRequest{Media: media, Path: file})
		if deleted.Code != 200 {
			t.Fatalf("delete: %d %s", deleted.Code, deleted.Body.String())
		}
	}
	requireSubtitleCount(t, s, "Film", 0)
	body, err := json.Marshal(map[string]string{"id": rec.ID})
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	s.restore(w, httptest.NewRequest(http.MethodPost, "/restore", bytes.NewReader(body)))
	if w.Code != 200 {
		t.Fatalf("restore: %d %s", w.Code, w.Body.String())
	}
	after := requireSubtitleCount(t, s, "Film", 1)
	if !after.IndexedAt.Equal(before.IndexedAt) {
		t.Fatalf("directory refresh extended full-index TTL: %s -> %s", before.IndexedAt, after.IndexedAt)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if string(b.files[catalogPathKey("local", "/media/Film/Film.chs.srt")]) != "original" {
		t.Fatal("restore did not restore original contents")
	}
	for _, call := range b.calls {
		if call == "roots" || strings.HasPrefix(call, "history") || strings.Contains(call, "/Other") || call == "list:local:/media" {
			t.Fatalf("subtitle mutation rescanned unrelated media: %s", call)
		}
	}
}

func TestCatalogSubtitlePartialPairDeletionStillRefreshes(t *testing.T) {
	s, b := subtitleCatalogService(t, map[string][]byte{
		"/media/Film.mkv": nil, "/media/Film.chs.idx": pairedIDX, "/media/Film.chs.sub": pairedSUB,
	})
	requireSubtitleCount(t, s, "Film", 1)
	b.failDelete = "/media/Film.chs.sub"
	resp := callPairedMutation(t, s.deleteSubtitle, mutationRequest{Media: pairedMedia, Path: "/media/Film.chs.idx"})
	if resp.Code != 502 || !strings.Contains(resp.Body.String(), "fixture delete failed") {
		t.Fatalf("partial error hidden: %d %s", resp.Code, resp.Body.String())
	}
	page := requireSubtitleCount(t, s, "Film", 1) // Standalone SUB remains discoverable.
	if page.Refreshing {
		t.Fatal("refresh did not settle")
	}
	snapshot, err := readCatalog(s.catalog.file)
	if err != nil || !reflect.DeepEqual(snapshot.Records[0].Subtitles, []string{"Film.chs.sub"}) {
		t.Fatalf("partial mutation was not reflected: %#v %v", snapshot, err)
	}
}
