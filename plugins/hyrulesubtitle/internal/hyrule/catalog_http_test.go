package hyrule

import (
	"context"
	"fmt"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/4Nest/moviepilot-neo-go/pkg/pluginsdk"
)

func TestCatalogInitialPageRefreshesWithoutBlockingAndPollCompletes(t *testing.T) {
	b := newCatalogBridge()
	gate := make(chan struct{})
	b.block = gate
	b.add("local", "/media/Film.2024.mkv", []byte("video"))
	s := catalogTestService(t, b, "")
	b.mu.Lock()
	calls := len(b.calls)
	b.mu.Unlock()
	if calls != 0 {
		t.Fatal("route registration invoked SDK")
	}
	page := catalogPage(t, s, "/catalog")
	if !page.Refreshing || page.Total != 0 || page.Items == nil {
		t.Fatalf("initial page: %+v", page)
	}
	select {
	case <-b.entered:
	case <-time.After(time.Second):
		t.Fatal("background scan did not start")
	}
	for i := 0; i < 5; i++ {
		var status CatalogStatus
		if code := catalogHTTP(t, s, "POST", "/catalog/refresh", &status); code != 200 || !status.Refreshing {
			t.Fatalf("refresh: %d %+v", code, status)
		}
		if !catalogPage(t, s, "/catalog").Refreshing {
			t.Fatal("scan stopped before release")
		}
	}
	if len(s.queue.List()) != 1 {
		t.Fatal("duplicate refreshes queued extra scans")
	}
	close(gate)
	page = waitCatalog(t, s)
	if page.Error != "" || page.Total != 1 || page.IndexedAt.IsZero() || page.Items[0].Title != "Film" {
		t.Fatalf("poll did not load result: %+v", page)
	}
	b.mu.Lock()
	before := len(b.calls)
	b.mu.Unlock()
	for i := 0; i < 3; i++ {
		catalogPage(t, s, "/catalog")
		catalogHTTP(t, s, "GET", "/catalog/targets?id="+url.QueryEscape(page.Items[0].ID), new(CatalogTargets))
	}
	b.mu.Lock()
	after := len(b.calls)
	b.mu.Unlock()
	if before != after {
		t.Fatal("cached HTTP reads scanned the library")
	}
}

func TestCatalogServiceCloseCancelsAndWaitsForSDK(t *testing.T) {
	b := newCatalogBridge()
	b.block = make(chan struct{})
	s := catalogTestService(t, b, "")
	if !catalogPage(t, s, "/catalog").Refreshing {
		t.Fatal("refresh not submitted")
	}
	select {
	case <-b.entered:
	case <-time.After(time.Second):
		t.Fatal("SDK call did not start")
	}
	closed := make(chan error, 1)
	go func() { closed <- s.Close(context.Background()) }()
	select {
	case err := <-closed:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("Service.Close left catalog running")
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.cancelled || b.active != 0 {
		t.Fatalf("close returned before SDK cancellation: cancelled=%v active=%d", b.cancelled, b.active)
	}
}

func TestCatalogPaginationAndQuery(t *testing.T) {
	b := newCatalogBridge()
	for i := 0; i < 37; i++ {
		b.add("local", fmt.Sprintf("/media/Film%02d.2024.mkv", i), []byte("video"))
	}
	s := catalogTestService(t, b, "")
	if page := waitCatalog(t, s); page.Error != "" {
		t.Fatal(page.Error)
	}
	tests := []struct {
		url          string
		total, count int
		more         bool
	}{
		{"/catalog", 37, 30, true},
		{"/catalog?page=2", 37, 7, false},
		{"/catalog?page=9223372036854775807", 37, 0, false},
		{"/catalog?query=fILm03&type=movie&page_size=1", 1, 1, false},
		{"/catalog?type=tv", 0, 0, false},
		{"/catalog?query=missing", 0, 0, false},
	}
	for _, test := range tests {
		t.Run(test.url, func(t *testing.T) {
			page := catalogPage(t, s, test.url)
			if page.Total != test.total || len(page.Items) != test.count || page.HasMore != test.more {
				t.Fatalf("page: %+v", page)
			}
		})
	}
	for _, target := range []string{"/catalog?type=directory", "/catalog?page=0", "/catalog?page_size=101", "/catalog?page=x", "/catalog/targets"} {
		if code := catalogHTTP(t, s, "GET", target, nil); code != 400 {
			t.Errorf("%s: %d", target, code)
		}
	}
	if code := catalogHTTP(t, s, "GET", "/catalog/targets?id=missing", nil); code != 404 {
		t.Fatalf("unknown target: %d", code)
	}
}

func TestCatalogGroupsTransferTargetsAndEnrichesShowNFO(t *testing.T) {
	b := newCatalogBridge()
	b.mappings = append(b.mappings, pluginsdk.DirectoryMapping{Storage: "u115", LibraryPath: "/cloud", MediaType: "movie"})
	b.add("local", "/media/Show/tvshow.nfo", []byte(`<tvshow><title>测试剧集</title><year>2023</year><uniqueid type="tmdb">321</uniqueid><thumb aspect="poster">https://images.example/show.jpg</thumb></tvshow>`))
	for _, name := range []string{"S02E01", "S01E02", "S01E01", "S00E01"} {
		b.add("local", "/media/Show/Season "+name[1:3]+"/Show."+name+".mkv", []byte("video"))
	}
	b.add("local", "/media/Show/Season 01/Show.S01E01.nfo", []byte(`<episodedetails><title>第一集</title><showtitle>测试剧集</showtitle><season>1</season><episode>1</episode><uniqueid type="tmdb">99999</uniqueid></episodedetails>`))
	b.add("local", "/media/Film.2020.1080p.mkv", []byte("video"))
	b.add("u115", "/cloud/Film.2020.2160p.mkv", []byte("cloud-video"))
	b.history = []pluginsdk.TransferHistoryEntry{
		{ID: 1, Status: true, DestPath: "/media/Film.2020.1080p.mkv", Title: "电影", Year: "2020", Type: "电影", TMDBID: 42},
		{ID: 2, Status: true, DestPath: "/media/Film.2020.1080p.mkv", Title: "电影", Year: "2020", Type: "movie", TMDBID: 42},
		{ID: 3, Status: true, DestStorage: "u115", DestPath: "/cloud/Film.2020.2160p.mkv", Title: "电影", Year: "2020", Type: "movie", TMDBID: 42},
	}
	s := catalogTestService(t, b, "")
	page := waitCatalog(t, s)
	if page.Error != "" || page.Total != 2 {
		t.Fatalf("catalog: %+v", page)
	}
	for _, item := range page.Items {
		var detail CatalogTargets
		if code := catalogHTTP(t, s, "GET", "/catalog/targets?id="+url.QueryEscape(item.ID), &detail); code != 200 {
			t.Fatal(code)
		}
		switch item.MediaType {
		case "tv":
			if item.ID != "tmdb:tv:321" || item.Title != "测试剧集" || item.Year != "2023" || item.TargetCount != 4 || item.SeasonCount != 3 || !reflect.DeepEqual(detail.Seasons, []int{0, 1, 2}) {
				t.Fatalf("series: %+v %+v", item, detail)
			}
			if item.Poster != "https://images.example/show.jpg" {
				t.Fatal(item.Poster)
			}
			if detail.Targets[0].Season != 0 || detail.Targets[1].Episode != 1 || detail.Targets[2].Episode != 2 {
				t.Fatalf("episode ordering: %+v", detail.Targets)
			}
			for _, target := range detail.Targets {
				if target.TMDBID != 321 || target.Size != 5 || target.PickCode == "" || !strings.HasSuffix(target.Name, ".mkv") {
					t.Fatalf("target: %+v", target)
				}
			}
		case "movie":
			if item.ID != "tmdb:movie:42" || item.TargetCount != 2 || item.SeasonCount != 0 || len(detail.Seasons) != 0 {
				t.Fatalf("movie: %+v", detail)
			}
			if detail.Targets[0].TransferID == 1 || detail.Targets[1].TransferID == 1 {
				t.Fatal("older duplicate history won")
			}
		}
	}
}
