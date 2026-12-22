package hyrule

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/4Nest/moviepilot-neo-go/pkg/pluginsdk"
)

type catalogHostFake struct {
	*catalogTestBridge
	media   func(context.Context, pluginsdk.LibraryMediaQuery) (*pluginsdk.LibraryMediaPage, error)
	targets func(context.Context, pluginsdk.LibraryTargetQuery) (*pluginsdk.LibraryTargetPage, error)
	art     func(context.Context, pluginsdk.ResolveLibraryArtworkRequest) (*pluginsdk.ResolveLibraryArtworkResponse, error)
}

func newCatalogHostFake() *catalogHostFake {
	return &catalogHostFake{catalogTestBridge: newCatalogBridge()}
}

func hostMovie() pluginsdk.LibraryMediaItem {
	return pluginsdk.LibraryMediaItem{MediaID: "tmdb:movie:603", Title: "The Matrix", Type: "movie", Year: "1999", TMDBID: 603, FileCount: 1}
}

func (f *catalogHostFake) ListLibraryMedia(ctx context.Context, q pluginsdk.LibraryMediaQuery) (*pluginsdk.LibraryMediaPage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if f.media != nil {
		return f.media(ctx, q)
	}
	return &pluginsdk.LibraryMediaPage{Items: []pluginsdk.LibraryMediaItem{hostMovie()}, Total: 1, Page: q.Page, PageSize: q.PageSize}, nil
}

func (f *catalogHostFake) ListLibraryTargets(ctx context.Context, q pluginsdk.LibraryTargetQuery) (*pluginsdk.LibraryTargetPage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if f.targets != nil {
		return f.targets(ctx, q)
	}
	return &pluginsdk.LibraryTargetPage{MediaID: q.MediaID, Items: []pluginsdk.LibraryTargetItem{{
		FileID: "matrix", Storage: "local", Path: "/media/Matrix.mkv", FileName: "Matrix.mkv", TransferID: 42,
	}}, Total: 1, Page: q.Page, PageSize: q.PageSize}, nil
}

func (f *catalogHostFake) ResolveLibraryArtwork(ctx context.Context, q pluginsdk.ResolveLibraryArtworkRequest) (*pluginsdk.ResolveLibraryArtworkResponse, error) {
	if f.art != nil {
		return f.art(ctx, q)
	}
	return &pluginsdk.ResolveLibraryArtworkResponse{}, nil
}

func openCatalogHostTest(t *testing.T, f *catalogHostFake) *hostCatalogProvider {
	t.Helper()
	p, err := newHostCatalogProvider(context.Background(), f, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestHostCatalogListMapsHostPageWithoutDirectoryReads(t *testing.T) {
	f := newCatalogHostFake()
	type traceKey struct{}
	ctx := context.WithValue(context.Background(), traceKey{}, "request")
	f.media = func(got context.Context, q pluginsdk.LibraryMediaQuery) (*pluginsdk.LibraryMediaPage, error) {
		want := pluginsdk.LibraryMediaQuery{Query: "Matrix", Page: 2, PageSize: 1}
		if !reflect.DeepEqual(q, want) || got.Value(traceKey{}) != "request" {
			t.Errorf("query/context lost: %#v", q)
		}
		return &pluginsdk.LibraryMediaPage{Items: []pluginsdk.LibraryMediaItem{hostMovie()}, Total: 3, Page: 2, PageSize: 1, HasMore: true}, nil
	}
	p := openCatalogHostTest(t, f)
	page, err := p.List(ctx, url.Values{"type": {"all"}, "query": {" Matrix "}, "page": {"2"}, "page_size": {"1"}})
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 3 || page.Page != 2 || page.PageSize != 1 || !page.HasMore || len(page.Items) != 1 || page.Items[0].ID != hostMovie().MediaID || page.Items[0].TargetCount != 1 {
		t.Fatalf("wrong DTO: %#v", page)
	}
	if len(f.calls) != 0 || !page.IndexedAt.IsZero() || page.Refreshing {
		t.Fatal("host list triggered a scan or fabricated index status")
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(p.overlay.file), "catalog.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("local catalog created: %v", err)
	}
}

func TestHostCatalogTargetsLoadsAllPagesDeduplicatesAndKeepsHandles(t *testing.T) {
	f := newCatalogHostFake()
	f.add("u115", "/media/Show.S00E00.mkv", nil)
	pages := 0
	f.targets = func(_ context.Context, q pluginsdk.LibraryTargetQuery) (*pluginsdk.LibraryTargetPage, error) {
		pages++
		if q.PageSize != 200 || q.Page != pages {
			t.Fatalf("target pagination: %#v", q)
		}
		zero := 0
		items := []pluginsdk.LibraryTargetItem{{FileID: "zero", Storage: "u115", Path: "/media/Show.S00E00.mkv", FileName: "Show.S00E00.mkv", PickCode: "cloud-handle", TransferID: 42, Season: &zero, Episode: &zero}}
		if pages == 1 {
			for i := 1; i < 200; i++ {
				items = append(items, pluginsdk.LibraryTargetItem{FileID: fmt.Sprint(i), Storage: "u115", Path: fmt.Sprintf("/media/Show.%d.mkv", i), FileName: fmt.Sprintf("Show.%d.mkv", i)})
			}
		} else {
			items = append(items, pluginsdk.LibraryTargetItem{FileID: "last", Storage: "u115", Path: "/media/Last.strm", FileName: "Last.strm", IsSTRM: true})
		}
		return &pluginsdk.LibraryTargetPage{MediaID: q.MediaID, Items: items, HasMore: pages == 1, Total: 201, Page: q.Page, PageSize: 200}, nil
	}
	p := openCatalogHostTest(t, f)
	p.remember([]pluginsdk.LibraryMediaItem{hostMovie()})
	got, found, err := p.Targets(context.Background(), hostMovie().MediaID)
	if err != nil || !found {
		t.Fatalf("targets: found=%v %v", found, err)
	}
	if pages != 2 || len(got.Targets) != 201 || got.Targets[0].PickCode != "cloud-handle" || got.Targets[0].TransferID != 42 || got.Targets[0].TMDBID != 603 || !reflect.DeepEqual(got.Seasons, []int{0}) {
		t.Fatalf("lost target fields/pages: %#v", got)
	}
	if len(f.calls) != 1 || f.calls[0] != "list:u115:/media" {
		t.Fatalf("directories must be read once, without recursion: %v", f.calls)
	}
}

func TestHostCatalogSubtitlesBelongToEachFile(t *testing.T) {
	f := newCatalogHostFake()
	items := []pluginsdk.LibraryTargetItem{
		{FileID: "one", Storage: "local", Path: "/media/Matrix.mkv"},
		{FileID: "two", Storage: "local", Path: "/media/Matrix.Extended.mkv"},
		{FileID: "three", Storage: "local", Path: "/other/Matrix.mkv"},
		{FileID: "four", Storage: "u115", Path: "/media/Matrix.mkv"},
	}
	for _, item := range items {
		f.add(item.Storage, item.Path, nil)
	}
	f.add("local", "/media/Matrix.Extended.chs.srt", nil)
	f.add("local", "/other/Matrix.en.srt", nil)
	f.add("local", "/other/Matrix.chs.idx", nil)
	f.add("local", "/other/Matrix.chs.sub", nil)
	f.targets = func(context.Context, pluginsdk.LibraryTargetQuery) (*pluginsdk.LibraryTargetPage, error) {
		return &pluginsdk.LibraryTargetPage{Items: items}, nil
	}
	p := openCatalogHostTest(t, f)
	got, found, err := p.Targets(context.Background(), hostMovie().MediaID)
	if err != nil || !found || len(got.Targets) != len(items) || got.Media.SubtitleCount != 3 {
		t.Fatalf("targets: %+v, found=%v, err=%v", got, found, err)
	}
	for i, want := range []int{0, 1, 2, 0} {
		if got.Targets[i].SubtitleCount != want {
			t.Errorf("target %d: got %d subtitles, want %d", i, got.Targets[i].SubtitleCount, want)
		}
	}
	if len(f.calls) != 3 {
		t.Fatalf("expected one read per directory: %v", f.calls)
	}
}

func TestHostCatalogTargetsSummaryCacheIsNotAuthorization(t *testing.T) {
	f := newCatalogHostFake()
	p := openCatalogHostTest(t, f)
	p.remember([]pluginsdk.LibraryMediaItem{hostMovie()})
	f.targets = func(context.Context, pluginsdk.LibraryTargetQuery) (*pluginsdk.LibraryTargetPage, error) {
		return &pluginsdk.LibraryTargetPage{Items: []pluginsdk.LibraryTargetItem{}}, nil
	}
	if _, found, err := p.Targets(context.Background(), hostMovie().MediaID); err != nil || found {
		t.Fatalf("cached summary revived revoked targets: %v %v", found, err)
	}
	if len(f.calls) != 0 {
		t.Fatal("revoked target directory was read")
	}
}

func TestHostCatalogDirectTargetsFindsSummaryByHostPagination(t *testing.T) {
	f := newCatalogHostFake()
	f.add("local", "/media/Matrix.mkv", nil)
	var pages []int
	f.media = func(_ context.Context, q pluginsdk.LibraryMediaQuery) (*pluginsdk.LibraryMediaPage, error) {
		pages = append(pages, q.Page)
		if q.Page == 1 {
			return &pluginsdk.LibraryMediaPage{Items: []pluginsdk.LibraryMediaItem{{MediaID: "other"}}, HasMore: true}, nil
		}
		return &pluginsdk.LibraryMediaPage{Items: []pluginsdk.LibraryMediaItem{hostMovie()}}, nil
	}
	p := openCatalogHostTest(t, f)
	got, found, err := p.Targets(context.Background(), hostMovie().MediaID)
	if err != nil || !found || got.Media.Title != "The Matrix" || !reflect.DeepEqual(pages, []int{1, 2}) {
		t.Fatalf("summary lookup: %v %v %#v %v", found, err, got.Media, pages)
	}
}

func TestHostCatalogRefreshAndErrorsNeverFallBack(t *testing.T) {
	f := newCatalogHostFake()
	p := openCatalogHostTest(t, f)
	p.remember([]pluginsdk.LibraryMediaItem{hostMovie()})
	status, err := p.Refresh(context.Background())
	if err != nil || status.State != "ready" || status.Refreshing || status.MediaCount != 1 || !status.UpdatedAt.IsZero() {
		t.Fatalf("refresh fabricated host work: %#v %v", status, err)
	}
	upstream := errors.New("host HTTP 404")
	f.media = func(context.Context, pluginsdk.LibraryMediaQuery) (*pluginsdk.LibraryMediaPage, error) {
		return nil, upstream
	}
	f.targets = func(context.Context, pluginsdk.LibraryTargetQuery) (*pluginsdk.LibraryTargetPage, error) {
		return nil, upstream
	}
	for _, operation := range []string{"list", "targets", "refresh"} {
		t.Run(operation, func(t *testing.T) {
			var err error
			switch operation {
			case "list":
				_, err = p.List(context.Background(), nil)
			case "targets":
				_, _, err = p.Targets(context.Background(), hostMovie().MediaID)
			case "refresh":
				_, err = p.Refresh(context.Background())
			}
			if !errors.Is(err, upstream) {
				t.Fatalf("upstream failure hidden: %v", err)
			}
		})
	}
	if len(f.calls) != 0 {
		t.Fatalf("host failure used local source: %v", f.calls)
	}
}

func TestHostCatalogTargetsCancellationStopsPagination(t *testing.T) {
	f := newCatalogHostFake()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	calls := 0
	f.targets = func(context.Context, pluginsdk.LibraryTargetQuery) (*pluginsdk.LibraryTargetPage, error) {
		calls++
		cancel()
		return &pluginsdk.LibraryTargetPage{Items: []pluginsdk.LibraryTargetItem{{FileID: "one"}}, HasMore: true}, nil
	}
	p := openCatalogHostTest(t, f)
	if _, _, err := p.Targets(ctx, hostMovie().MediaID); !errors.Is(err, context.Canceled) || calls != 1 {
		t.Fatalf("cancel did not stop paging: %v calls=%d", err, calls)
	}
}
