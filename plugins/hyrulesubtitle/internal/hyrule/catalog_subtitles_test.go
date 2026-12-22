package hyrule

import (
	"context"
	"encoding/json"
	"net/url"
	"path"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/4Nest/moviepilot-neo-go/pkg/pluginsdk"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/contract"
)

func TestCatalogSubtitleAssociation(t *testing.T) {
	var entries []pluginsdk.StorageEntry
	for _, name := range []string{
		"Film.mkv", "Film.mp4", "Film.Extended.mkv", "Film.chs.srt", "Film.chs.idx", "Film.chs.SUB",
		"Film.orphan.idx", "Film.text.sub", "Film.Extended.chs.ass", "Filmography.chs.srt",
		"Show.S01E01.mkv", "Show.S01E010.mkv", "Show.S02E01.mkv", "Show.S01E010.chs.srt", "Show.S02E01.chs.sup",
	} {
		entries = append(entries, pluginsdk.StorageEntry{Name: name, Path: "/media/" + name, Storage: "local"})
	}
	groups := catalogSubtitleGroups(entries)
	want := map[string][]string{
		"/media/Film.mkv":          {"Film.chs.idx", "Film.chs.srt", "Film.text.sub"},
		"/media/Film.mp4":          {"Film.chs.idx", "Film.chs.srt", "Film.text.sub"},
		"/media/Film.Extended.mkv": {"Film.Extended.chs.ass"},
		"/media/Show.S01E010.mkv":  {"Show.S01E010.chs.srt"},
		"/media/Show.S02E01.mkv":   {"Show.S02E01.chs.sup"},
	}
	if !reflect.DeepEqual(groups, want) {
		t.Fatalf("subtitle association: %#v", groups)
	}
	var records []catalogRecord
	for file, names := range groups {
		if strings.HasPrefix(path.Base(file), "Film.") {
			records = append(records, catalogRecord{CatalogTarget: CatalogTarget{Media: contract.Media{Path: file, Storage: "local", Title: "Film", Type: "movie"}}, Subtitles: names})
		}
	}
	grouped := groupCatalog(records)
	if len(grouped) != 1 || grouped[0].Media.SubtitleCount != 4 {
		t.Fatalf("shared subtitles counted twice: %#v", grouped)
	}
	for _, target := range grouped[0].Targets {
		if target.SubtitleCount != len(want[target.Path]) {
			t.Errorf("%s: got %d subtitles, want %v", target.Path, target.SubtitleCount, want[target.Path])
		}
	}
	inventory := catalogInventory(contract.Media{Path: "/media/Film.mkv"}, entries)
	for _, entry := range inventory {
		if strings.Contains(entry.Name, "Extended") {
			t.Fatalf("inventory borrowed another edition: %s", entry.Name)
		}
	}
}

func TestCatalogSubtitleScanUsesExistingDirectoryEntries(t *testing.T) {
	b := newCatalogBridge()
	for _, file := range []string{"Film.mkv", "Film.chs.idx", "Film.chs.sub", "Film.eng.srt", "Silent.mkv"} {
		b.add("local", "/media/"+file, []byte("fixture"))
	}
	s := catalogTestService(t, b, "")
	page := waitCatalog(t, s)
	for _, item := range page.Items {
		want := 0
		if item.Title == "Film" {
			want = 2
		}
		if item.SubtitleCount != want {
			t.Fatalf("%s: got %d, want %d", item.Title, item.SubtitleCount, want)
		}
	}
	b.mu.Lock()
	calls := append([]string(nil), b.calls...)
	b.mu.Unlock()
	listed := 0
	for _, call := range calls {
		if strings.HasPrefix(call, "read:") {
			t.Fatalf("count read subtitle contents: %s", call)
		}
		if call == "list:local:/media" {
			listed++
		}
	}
	if listed != 1 {
		t.Fatalf("directory listed %d times: %v", listed, calls)
	}
	for range 3 {
		var result CatalogPage
		if _, err := s.catalogProvider.List(context.Background(), url.Values{}); err != nil {
			t.Fatal(err)
		}
		catalogHTTP(t, s, "GET", "/catalog", &result)
		data, err := json.Marshal(result)
		if err != nil || !strings.Contains(string(data), `"subtitle_count":0`) {
			t.Fatalf("zero count missing from wire JSON: %s %v", data, err)
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if !reflect.DeepEqual(calls, b.calls) {
		t.Fatalf("list read remote storage: %v", b.calls)
	}
}

func TestCatalogSubtitleLegacySnapshotRefreshesOnce(t *testing.T) {
	b := newCatalogBridge()
	b.add("local", "/media/Film.mkv", nil)
	b.add("local", "/media/Film.chs.srt", nil)
	dir := t.TempDir()
	file := path.Join(dir, "catalog.json")
	snapshot := catalogSnapshot{Version: 1, UpdatedAt: time.Now().UTC(), Roots: []catalogRoot{{Storage: "local", Path: "/media"}},
		Records: []catalogRecord{{CatalogTarget: CatalogTarget{Media: contract.Media{Storage: "local", Path: "/media/Film.mkv", Title: "Film", Type: "movie"}}}}}
	if err := writeCatalog(context.Background(), file, snapshot); err != nil {
		t.Fatal(err)
	}
	s := catalogTestService(t, b, dir)
	page := waitCatalog(t, s)
	if len(page.Items) != 1 || page.Items[0].SubtitleCount != 1 {
		t.Fatalf("legacy snapshot did not upgrade: %#v", page)
	}
	stored, err := readCatalog(file)
	if err != nil || stored.SubtitleVersion != 1 {
		t.Fatalf("upgrade not persisted: %#v %v", stored, err)
	}
}
