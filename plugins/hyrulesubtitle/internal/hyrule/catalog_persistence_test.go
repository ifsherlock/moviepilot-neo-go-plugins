package hyrule

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/4Nest/moviepilot-neo-go/pkg/pluginsdk"
)

func TestCatalogEmptyLibraryDoesNotInventMediaFromOldHistory(t *testing.T) {
	b := newCatalogBridge()
	b.history = []pluginsdk.TransferHistoryEntry{
		{ID: 1, Status: true, DestPath: "/media/Removed/Old.2020.mkv", Title: "Deleted", Type: "movie"},
		{ID: 2, Status: true, DestPath: "/outside/Private.mkv", Title: "Outside"},
		{ID: 3, Status: false, DestPath: "/media/Failed.mkv", Title: "Failed"},
	}
	s := catalogTestService(t, b, "")
	page := waitCatalog(t, s)
	if page.Error != "" || page.Total != 0 || page.Items == nil || len(page.Items) != 0 {
		t.Fatalf("empty library: %+v", page)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, call := range b.calls {
		if strings.Contains(call, "Removed") || strings.Contains(call, "outside") {
			t.Fatalf("read a nonexistent/outside directory: %s", call)
		}
	}
}

func TestCatalogNoMappingsIsAnEmptySuccessfulIndex(t *testing.T) {
	b := newCatalogBridge()
	b.mappings = nil
	s := catalogTestService(t, b, "")
	page := waitCatalog(t, s)
	if page.Error != "" || page.Total != 0 || page.IndexedAt.IsZero() {
		t.Fatalf("empty index: %+v", page)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.calls) != 1 || b.calls[0] != "roots" {
		t.Fatalf("unconfigured library performed extra calls: %v", b.calls)
	}
}

func TestCatalogRestoresSnapshotAndPrunesDeletedTargets(t *testing.T) {
	dir := t.TempDir()
	b := newCatalogBridge()
	b.add("local", "/media/Film.2024.mkv", []byte("video"))
	b.add("local", "/media/Film.2024.nfo", []byte(`<movie><title>真实片名</title><year>2024</year><tmdbid>88</tmdbid><thumb>https://poster.example/movie.jpg</thumb></movie>`))
	s := catalogTestService(t, b, dir)
	if page := waitCatalog(t, s); page.Error != "" || page.Total != 1 || page.Items[0].Title != "真实片名" {
		t.Fatalf("initial scan: %+v", page)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	b2 := newCatalogBridge()
	s2 := catalogTestService(t, b2, dir)
	page := catalogPage(t, s2, "/catalog")
	if page.Refreshing || page.Total != 1 || page.Items[0].ID != "tmdb:movie:88" {
		t.Fatalf("persisted card not restored: %+v", page)
	}
	b2.mu.Lock()
	calls := len(b2.calls)
	b2.mu.Unlock()
	if calls != 0 || len(s2.queue.List()) != len(s.queue.List()) {
		t.Fatal("reading a fresh snapshot started a library scan")
	}
	catalogHTTP(t, s2, "POST", "/catalog/refresh", new(CatalogStatus))
	page = waitCatalog(t, s2)
	if page.Error != "" || page.Total != 0 {
		t.Fatalf("deleted media retained: %+v", page)
	}
}

func TestCatalogExpiredSnapshotRefreshesInBackground(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "catalog.json")
	snapshot := catalogSnapshot{Version: 1, UpdatedAt: time.Now().Add(-catalogMaxAge - time.Second)}
	if err := writeCatalog(context.Background(), file, snapshot); err != nil {
		t.Fatal(err)
	}
	b := newCatalogBridge()
	gate := make(chan struct{})
	b.block = gate
	s := catalogTestService(t, b, dir)
	page := catalogPage(t, s, "/catalog")
	if !page.Refreshing || !page.IndexedAt.Equal(snapshot.UpdatedAt) {
		t.Fatalf("expired snapshot did not refresh in background: %+v", page)
	}
	for i := 0; i < 3; i++ {
		catalogPage(t, s, "/catalog")
	}
	if len(s.queue.List()) != 1 {
		t.Fatal("expired snapshot queued duplicate scans")
	}
	close(gate)
	if page := waitCatalog(t, s); page.Refreshing || page.Error != "" || !page.IndexedAt.After(snapshot.UpdatedAt) {
		t.Fatalf("refresh did not publish new index: %+v", page)
	}
}

func TestCatalogFreshEmptySnapshotNeedsNoQueueHistory(t *testing.T) {
	dir := t.TempDir()
	snapshot := catalogSnapshot{Version: 1, UpdatedAt: time.Now().UTC()}
	if err := writeCatalog(context.Background(), filepath.Join(dir, "catalog.json"), snapshot); err != nil {
		t.Fatal(err)
	}
	b := newCatalogBridge()
	s := catalogTestService(t, b, dir)
	for i := 0; i < 3; i++ {
		page := catalogPage(t, s, "/catalog")
		if page.Refreshing || page.Total != 0 || !page.IndexedAt.Equal(snapshot.UpdatedAt) {
			t.Fatalf("fresh empty snapshot not reused: %+v", page)
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.calls) != 0 || len(s.queue.List()) != 0 || s.catalog.status.State != "ready" {
		t.Fatal("restoring a valid empty snapshot scanned the library")
	}
}

func TestCatalogRefreshFailurePreservesCompleteSnapshot(t *testing.T) {
	b := newCatalogBridge()
	b.add("local", "/media/Film.mkv", []byte("video"))
	s := catalogTestService(t, b, "")
	if page := waitCatalog(t, s); page.Error != "" {
		t.Fatal(page.Error)
	}
	file := filepath.Join(s.dir, "catalog.json")
	before, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	b.mu.Lock()
	b.listErr = errors.New("SDK unavailable")
	b.mu.Unlock()
	catalogHTTP(t, s, "POST", "/catalog/refresh", new(CatalogStatus))
	page := waitCatalog(t, s)
	if !strings.Contains(page.Error, "SDK unavailable") || page.Total != 1 {
		t.Fatalf("failure hidden or previous index lost: %+v", page)
	}
	after, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("failed refresh replaced index")
	}
}

func TestCatalogHistoryCursorIsIncrementalAndResetWhenRootsChange(t *testing.T) {
	b := newCatalogBridge()
	b.add("local", "/media/Film.mkv", []byte("video"))
	b.history = []pluginsdk.TransferHistoryEntry{{ID: 10, Status: true, DestPath: "/media/Film.mkv", Title: "From history", TMDBID: 1}}
	s := catalogTestService(t, b, "")
	if page := waitCatalog(t, s); page.Error != "" {
		t.Fatal(page.Error)
	}
	b.add("local", "/media/Other.mkv", []byte("video"))
	b.mu.Lock()
	b.history = append(b.history, pluginsdk.TransferHistoryEntry{ID: 11, Status: true, DestPath: "/media/Other.mkv", Title: "Second", TMDBID: 2})
	b.mu.Unlock()
	catalogHTTP(t, s, "POST", "/catalog/refresh", nil)
	if page := waitCatalog(t, s); page.Error != "" || page.Total != 2 {
		t.Fatalf("incremental index: %+v", page)
	}
	b.mu.Lock()
	if len(b.cursors) != 2 || b.cursors[0] != 0 || b.cursors[1] != 10 {
		t.Fatalf("cursors: %v", b.cursors)
	}
	b.mappings = append(b.mappings, pluginsdk.DirectoryMapping{Storage: "local", LibraryPath: "/additional"})
	b.mu.Unlock()
	catalogHTTP(t, s, "POST", "/catalog/refresh", nil)
	if page := waitCatalog(t, s); page.Error != "" {
		t.Fatal(page.Error)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.cursors[len(b.cursors)-1] != 0 {
		t.Fatal("root change failed to recover historical metadata")
	}
}

func TestCatalogCorruptPersistenceIsReported(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "catalog.json"), []byte("{broken"), 0600); err != nil {
		t.Fatal(err)
	}
	b := newCatalogBridge()
	s := catalogTestService(t, b, dir)
	page := catalogPage(t, s, "/catalog")
	if page.Refreshing || !strings.Contains(page.Error, "JSON") || page.Total != 0 {
		t.Fatalf("corruption hidden: %+v", page)
	}
}
