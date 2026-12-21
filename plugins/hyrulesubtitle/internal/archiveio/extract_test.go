package archiveio

import (
	"bytes"
	"context"
	"errors"
	"os"
	"reflect"
	"testing"

	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/subtitle"
)

func formats(t *testing.T) map[string]func([]fixtureMember) []byte {
	t.Helper()
	return map[string]func([]fixtureMember) []byte{
		"zip": func(m []fixtureMember) []byte { return makeZIP(t, m) },
		"rar": func(m []fixtureMember) []byte { return makeRAR4(m, 0) },
		"7z":  make7z,
	}
}

func TestExtractRealFormats(t *testing.T) {
	for format, build := range formats(t) {
		t.Run(format, func(t *testing.T) {
			members := []fixtureMember{{name: "ignored.bin", data: []byte("ignored")}, {name: "nested/Show.S01E02.en.srt", data: []byte(sampleSRT)}}
			data := build(members)
			before := append([]byte(nil), data...)
			assets, err := Extract(context.Background(), "upload."+format, data, subtitle.Options{TargetFormat: subtitle.VTT})
			if err != nil {
				t.Fatal(err)
			}
			if len(assets) != 1 || assets[0].Format != subtitle.VTT || assets[0].ArchiveIndex != 1 || assets[0].OriginalName != members[1].name || assets[0].Episode != 2 {
				t.Fatalf("%+v", assets)
			}
			if !bytes.HasPrefix(assets[0].Content, []byte("WEBVTT")) {
				t.Fatal("Prepare was not applied")
			}
			if !bytes.Equal(data, before) {
				t.Fatal("input was modified")
			}
		})
	}
	assets, err := Extract(context.Background(), "rar5.rar", makeRAR5(sampleMembers(), 0), subtitle.Options{})
	if err != nil || len(assets) != 1 {
		t.Fatalf("RAR5: %v %+v", err, assets)
	}
}

func TestFixtureFiles(t *testing.T) {
	for _, name := range []string{"minimal-rar4.rar", "minimal-rar5.rar", "minimal-stored.7z", "minimal-compressed-header.7z"} {
		t.Run(name, func(t *testing.T) {
			data, err := os.ReadFile("testdata/" + name)
			if err != nil {
				t.Fatal(err)
			}
			assets, err := Extract(context.Background(), name, data, subtitle.Options{})
			if err != nil {
				t.Fatal(err)
			}
			if len(assets) == 0 {
				t.Fatal("fixture did not yield a subtitle")
			}
		})
	}
}

func TestUpstreamNonSubtitleFixtures(t *testing.T) {
	for _, name := range []string{"plain.7z", "compressed-header.7z"} {
		data, err := os.ReadFile("testdata/" + name)
		if err != nil {
			t.Fatal(err)
		}
		assets, err := Extract(context.Background(), name, data, subtitle.Options{})
		if err != nil || len(assets) != 0 {
			t.Fatalf("non-subtitle fixture %s: %v %+v", name, err, assets)
		}
	}
}

func TestEncrypted7zFixtures(t *testing.T) {
	for _, name := range []string{"encrypted-header.7z", "encrypted-compressed-header.7z", "encrypted-content.7z", "encrypted-stored-content.7z"} {
		t.Run(name, func(t *testing.T) {
			data, err := os.ReadFile("testdata/" + name)
			if err != nil {
				t.Fatal(err)
			}
			assets, err := Extract(context.Background(), name, data, subtitle.Options{})
			if !errors.Is(err, ErrEncrypted) || assets != nil {
				t.Fatalf("encryption not rejected: %v %+v", err, assets)
			}
		})
	}
}

func TestPairVobSubAndDuplicateNames(t *testing.T) {
	for format, build := range formats(t) {
		t.Run(format, func(t *testing.T) {
			members := []fixtureMember{{name: "same/a.idx", data: []byte("# VobSub index file")}, {name: "same/a.sub", data: []byte{0, 0, 1, 0xba, 0, 1}}, {name: "x.srt", data: []byte(sampleSRT)}, {name: "x.srt", data: []byte(sampleSRT)}}
			assets, err := Extract(context.Background(), "sub."+format, build(members), subtitle.Options{})
			if err != nil {
				t.Fatal(err)
			}
			if len(assets) != 4 || !assets[0].Bitmap || !assets[1].Bitmap || !reflect.DeepEqual(assets[1].Content, members[1].data) || assets[2].ArchiveIndex == assets[3].ArchiveIndex {
				t.Fatalf("%+v", assets)
			}
			assets, err = Extract(context.Background(), "sub."+format, build(members[:1]), subtitle.Options{})
			if !errors.Is(err, subtitle.ErrMissingCompanion) || assets != nil {
				t.Fatalf("missing pair: %v", err)
			}
		})
	}
}
