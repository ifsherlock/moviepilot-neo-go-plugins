package hyrule

import (
	"errors"
	"strings"
	"testing"

	"github.com/4Nest/moviepilot-neo-go/pkg/pluginsdk"
)

func TestCatalogOnlyScansLibraryAndStrmRootsWithTheirStorage(t *testing.T) {
	b := newCatalogBridge()
	b.mappings = []pluginsdk.DirectoryMapping{{Storage: "local", LibraryStorage: "u115", DownloadPath: "/download", LibraryPath: "/library", StrmPath: "/strm"}}
	b.add("u115", "/library/Cloud.2024.mkv", []byte("video"))
	b.add("local", "/strm/Local.2024.strm", []byte("https://media.example/video"))
	b.add("local", "/download/Unimported.mkv", []byte("download"))
	b.history = []pluginsdk.TransferHistoryEntry{{ID: 1, Status: true, DestPath: "/download/Unimported.mkv"}, {ID: 2, Status: true, DestPath: "/library/WrongStorage.mkv"}}
	s := catalogTestService(t, b, "")
	page := waitCatalog(t, s)
	if page.Error != "" || page.Total != 2 {
		t.Fatalf("scoped catalog: %+v", page)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, call := range b.calls {
		if strings.Contains(call, "/download") || strings.Contains(call, "list:local:/library") || strings.HasPrefix(call, "read:") {
			t.Fatalf("unauthorized read: %s", call)
		}
	}
}

func TestCatalogRejectsUnsafeSDKEntriesAndExcessiveDepth(t *testing.T) {
	tests := []struct{ name, file string }{
		{"outside", "/private/Film.mkv"},
		{"sibling-prefix", "/media-other/Film.mkv"},
		{"traversal", "/media/../private/Film.mkv"},
		{"not-direct-child", "/media/Hidden/Film.mkv"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			b := newCatalogBridge()
			b.dirs[catalogPathKey("local", "/media")] = []pluginsdk.StorageEntry{{Name: "Film.mkv", Path: test.file}}
			s := catalogTestService(t, b, "")
			page := waitCatalog(t, s)
			if page.Error == "" || page.Total != 0 {
				t.Fatalf("unsafe entry accepted: %+v", page)
			}
		})
	}
	t.Run("depth", func(t *testing.T) {
		b := newCatalogBridge()
		b.add("local", "/media"+strings.Repeat("/dir", 17)+"/Film.mkv", []byte("video"))
		s := catalogTestService(t, b, "")
		page := waitCatalog(t, s)
		if !strings.Contains(page.Error, "16") || page.Total != 0 {
			t.Fatalf("unbounded scan: %+v", page)
		}
	})
}

func TestCatalogNFOErrorsAndStalledHistoryAreVisible(t *testing.T) {
	tests := []struct {
		name  string
		setup func(*catalogTestBridge)
		want  string
	}{
		{"malformed-nfo", func(b *catalogTestBridge) { b.add("local", "/media/Film.nfo", []byte("<movie>")) }, "XML"},
		{"nfo-read-error", func(b *catalogTestBridge) {
			b.add("local", "/media/Film.nfo", []byte("<movie/>"))
			b.readErr = errors.New("NFO unavailable")
		}, "NFO unavailable"},
		{"nfo-budget", func(b *catalogTestBridge) { b.add("local", "/media/Film.nfo", make([]byte, catalogMaxNFOBytes+1)) }, "1MiB"},
		{"stalled-history", func(b *catalogTestBridge) { b.stuckHistory = true }, "没有推进游标"},
		{"root-error", func(b *catalogTestBridge) { b.err = errors.New("roots unavailable") }, "roots unavailable"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			b := newCatalogBridge()
			b.add("local", "/media/Film.mkv", []byte("video"))
			test.setup(b)
			s := catalogTestService(t, b, "")
			page := waitCatalog(t, s)
			if !strings.Contains(page.Error, test.want) || page.Total != 0 {
				t.Fatalf("failure hidden: %+v", page)
			}
		})
	}
}

func TestCatalogPosterAcceptsOnlyHTTPURLsWithoutCredentials(t *testing.T) {
	for _, raw := range []string{"/media/poster.jpg", "poster.jpg", "file:///private/poster.jpg", "javascript:alert(1)", "data:image/png;base64,AAAA", "//example.com/poster.jpg", "https://name:password@example.com/p.jpg", "https:///p.jpg", "https://example.com/\nsecret"} {
		if got := catalogPoster(raw); got != "" {
			t.Errorf("accepted %q: %q", raw, got)
		}
	}
	for _, raw := range []string{"http://images.example/p.jpg", "https://images.example/p.jpg?signature=abc"} {
		if got := catalogPoster(raw); got != raw {
			t.Errorf("valid poster %q became %q", raw, got)
		}
	}
	b := newCatalogBridge()
	b.add("local", "/media/Film.mkv", []byte("video"))
	b.add("local", "/media/Film.nfo", []byte(`<movie><title>有名称无海报</title><thumb>/private/poster.jpg</thumb></movie>`))
	s := catalogTestService(t, b, "")
	page := waitCatalog(t, s)
	if page.Error != "" || page.Total != 1 || page.Items[0].Poster != "" || page.Items[0].Title != "有名称无海报" {
		t.Fatalf("local poster leaked: %+v", page)
	}
}
