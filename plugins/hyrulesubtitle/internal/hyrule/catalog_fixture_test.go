package hyrule

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/4Nest/moviepilot-neo-go/pkg/pluginsdk"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/jobqueue"
)

// The SDK boundary is replaced; HTTP routing, queue cancellation, grouping,
// NFO parsing and on-disk persistence execute as production code.
type catalogTestBridge struct {
	Bridge
	mu           sync.Mutex
	mappings     []pluginsdk.DirectoryMapping
	dirs         map[string][]pluginsdk.StorageEntry
	files        map[string][]byte
	history      []pluginsdk.TransferHistoryEntry
	calls        []string
	cursors      []int64
	err          error
	listErr      error
	readErr      error
	stuckHistory bool
	block        <-chan struct{}
	entered      chan struct{}
	enterOnce    sync.Once
	cancelled    bool
	active       int
}

func newCatalogBridge() *catalogTestBridge {
	return &catalogTestBridge{mappings: []pluginsdk.DirectoryMapping{{Storage: "local", LibraryPath: "/media"}},
		dirs: make(map[string][]pluginsdk.StorageEntry), files: make(map[string][]byte), entered: make(chan struct{})}
}

func (b *catalogTestBridge) add(storage, file string, data []byte) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.files[catalogPathKey(storage, file)] = bytes.Clone(data)
	child := pluginsdk.StorageEntry{Name: path.Base(file), Path: file, Storage: storage, Size: int64(len(data)), PickCode: "pick-" + path.Base(file)}
	for {
		parent := path.Dir(child.Path)
		key := catalogPathKey(storage, parent)
		entries := b.dirs[key]
		found := false
		for i := range entries {
			if entries[i].Path == child.Path {
				entries[i] = child
				found = true
				break
			}
		}
		if !found {
			entries = append(entries, child)
		}
		b.dirs[key] = entries
		if parent == "/" {
			break
		}
		child = pluginsdk.StorageEntry{Name: path.Base(parent), Path: parent, Storage: storage, IsDir: true}
	}
}

func (b *catalogTestBridge) ListDirectories(ctx context.Context) ([]pluginsdk.DirectoryMapping, error) {
	b.mu.Lock()
	b.calls = append(b.calls, "roots")
	b.active++
	block := b.block
	b.mu.Unlock()
	defer func() { b.mu.Lock(); b.active--; b.mu.Unlock() }()
	b.enterOnce.Do(func() { close(b.entered) })
	if block != nil {
		select {
		case <-ctx.Done():
			b.mu.Lock()
			b.cancelled = true
			b.mu.Unlock()
			return nil, ctx.Err()
		case <-block:
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.mappings), b.err
}

func (b *catalogTestBridge) ListStorageFiles(ctx context.Context, storage, dir string) ([]pluginsdk.StorageEntry, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.calls = append(b.calls, "list:"+storage+":"+dir)
	return slices.Clone(b.dirs[catalogPathKey(storage, dir)]), b.listErr
}

func (b *catalogTestBridge) ListTransferHistorySince(ctx context.Context, cursor int64, limit int) (*pluginsdk.TransferHistoryPage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.calls = append(b.calls, "history")
	b.cursors = append(b.cursors, cursor)
	if b.stuckHistory {
		return &pluginsdk.TransferHistoryPage{HasMore: true}, nil
	}
	items := make([]pluginsdk.TransferHistoryEntry, 0)
	for _, entry := range b.history {
		if entry.ID > cursor {
			items = append(items, entry)
		}
	}
	sort.Slice(items, func(i, j int) bool { return items[i].ID < items[j].ID })
	hasMore := len(items) > limit
	if hasMore {
		items = items[:limit]
	}
	return &pluginsdk.TransferHistoryPage{Items: items, HasMore: hasMore}, nil
}

func (b *catalogTestBridge) ReadStorageStream(ctx context.Context, storage, file, _, _ string) (*http.Response, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.calls = append(b.calls, "read:"+storage+":"+file)
	if b.readErr != nil {
		return nil, b.readErr
	}
	data, ok := b.files[catalogPathKey(storage, file)]
	if !ok {
		return nil, fmt.Errorf("not found: %s", file)
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(bytes.Clone(data)))}, nil
}

func catalogTestService(t *testing.T, b *catalogTestBridge, dir string) *Service {
	t.Helper()
	if dir == "" {
		dir = t.TempDir()
	}
	s := &Service{host: b, dir: dir, mux: http.NewServeMux(), ready: make(chan struct{})}
	s.onlineCtx, s.onlineStop = context.WithCancel(context.Background())
	close(s.ready)
	var err error
	s.queue, err = jobqueue.New(context.Background(), jobqueue.Config{DataDir: filepath.Join(dir, "jobs"), Workers: 1, Capacity: 8}, s.runJob)
	if err != nil {
		t.Fatal(err)
	}
	s.catalogRoutes()
	t.Cleanup(func() {
		if err := s.Close(context.Background()); err != nil {
			t.Error(err)
		}
	})
	return s
}

func catalogHTTP(t *testing.T, s *Service, method, target string, out any) int {
	t.Helper()
	w := httptest.NewRecorder()
	s.ServeHTTP(w, httptest.NewRequest(method, target, nil))
	if w.Code != 200 {
		return w.Code
	}
	var envelope struct {
		Success bool
		Data    json.RawMessage
	}
	if err := json.Unmarshal(w.Body.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	if !envelope.Success {
		t.Fatalf("API failed: %s", w.Body.String())
	}
	if out != nil {
		if err := json.Unmarshal(envelope.Data, out); err != nil {
			t.Fatal(err)
		}
	}
	return w.Code
}

func catalogPage(t *testing.T, s *Service, target string) CatalogPage {
	t.Helper()
	var page CatalogPage
	if code := catalogHTTP(t, s, "GET", target, &page); code != 200 {
		t.Fatalf("GET %s: %d", target, code)
	}
	return page
}

func waitCatalog(t *testing.T, s *Service) CatalogPage {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		page := catalogPage(t, s, "/catalog")
		if !page.Refreshing {
			return page
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("catalog did not finish")
	return CatalogPage{}
}
