package subtitle

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io/fs"
	"strings"
	"testing"
)

type zipEntry struct {
	name string
	data []byte
	mode fs.FileMode
}

func makeZIP(t *testing.T, entries ...zipEntry) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for _, e := range entries {
		header := &zip.FileHeader{Name: e.name, Method: zip.Store}
		if e.mode != 0 {
			header.SetMode(e.mode)
		}
		member, err := w.CreateHeader(header)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = member.Write(e.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestZIPUploadOrderingDuplicatesAndVobSub(t *testing.T) {
	binary := []byte{0, 0, 1, 0xba, 0, 255, 128}
	idx := []byte("# VobSub index file, v7\nid: zh, index: 0\n")
	raw := makeZIP(t, zipEntry{name: "subs/Show.S01E02.chs.idx", data: idx}, zipEntry{name: "subs/Show.S01E02.chs.sub", data: binary}, zipEntry{name: "readme.md", data: []byte("notes")}, zipEntry{name: "x.srt", data: []byte(sampleSRT)}, zipEntry{name: "x.srt", data: []byte(sampleSRT)})
	assets, e := ReadZIP(raw, ZIPOptions{Prepare: Options{Simplify: true}})
	if e != nil {
		t.Fatal(e)
	}
	if len(assets) != 4 || assets[2].ArchiveIndex != 3 || assets[3].ArchiveIndex != 4 || assets[0].OriginalName != "subs/Show.S01E02.chs.idx" || assets[0].Name != "Show.S01E02.chs.idx" {
		t.Fatalf("%#v", assets)
	}
	if string(assets[0].Content) != string(idx) || string(assets[1].Content) != string(binary) || assets[0].Episode != 2 {
		t.Fatal("VobSub was modified")
	}
	pairs, e := PairVobSub(assets)
	if e != nil || len(pairs) != 1 || pairs[0] != (VobSubPair{Index: 0, Data: 1}) {
		t.Fatalf("%#v %v", pairs, e)
	}
	if _, e = PairVobSub(assets[:1]); !errors.Is(e, ErrMissingCompanion) {
		t.Fatal(e)
	}
	if _, e = ReadZIP(makeZIP(t, zipEntry{name: "x.sub", data: binary}), ZIPOptions{}); !errors.Is(e, ErrMissingCompanion) {
		t.Fatal(e)
	}
}

func TestZIPRejectsUnsafePathsAndSymlinks(t *testing.T) {
	for _, name := range []string{"../x.srt", "a/../../x.srt", "/x.srt", `C:\x.srt`, `a\..\x.srt`, "a//x.srt", "CON.txt", "a/./x.srt", "bad\x00.srt", "../ignored.md", "bad\xff.srt"} {
		t.Run(strings.ReplaceAll(name, "\x00", "NUL"), func(t *testing.T) {
			if _, e := ReadZIP(makeZIP(t, zipEntry{name: name, data: []byte(sampleSRT)}), ZIPOptions{}); !errors.Is(e, ErrUnsafePath) {
				t.Fatalf("%q accepted: %v", name, e)
			}
		})
	}
	if _, e := ReadZIP(makeZIP(t, zipEntry{name: "link.srt", data: []byte("target"), mode: fs.ModeSymlink | 0777}), ZIPOptions{}); !errors.Is(e, ErrUnsafePath) {
		t.Fatal(e)
	}
}

func TestZIPBoundsCancellationAndChecksum(t *testing.T) {
	data := makeZIP(t, zipEntry{name: "x.srt", data: []byte(sampleSRT)})
	for _, limits := range []ZIPLimits{{MaxArchiveBytes: 1}, {MaxMemberBytes: 10}, {MaxTotalBytes: 10}, {MaxAssets: -1}} {
		if _, e := ReadZIP(data, ZIPOptions{Limits: limits}); !errors.Is(e, ErrResourceLimit) {
			t.Fatal(e)
		}
	}
	multiple := makeZIP(t, zipEntry{name: "x.srt", data: []byte(sampleSRT)}, zipEntry{name: "y.srt", data: []byte(sampleSRT)})
	for _, limits := range []ZIPLimits{{MaxMembers: 1}, {MaxAssets: 1}, {MaxTotalBytes: int64(len(sampleSRT) + 1)}} {
		if _, e := ReadZIP(multiple, ZIPOptions{Limits: limits}); !errors.Is(e, ErrResourceLimit) {
			t.Fatal(e)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, e := ExtractZIP(ctx, data, ZIPOptions{}); !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
	corrupted := append([]byte(nil), data...)
	at := bytes.Index(corrupted, []byte(sampleSRT))
	if at < 0 {
		t.Fatal("fixture missing")
	}
	corrupted[at] ^= 1
	if _, e := ReadZIP(corrupted, ZIPOptions{}); !errors.Is(e, zip.ErrChecksum) {
		t.Fatalf("CRC failure hidden: %v", e)
	}
	if _, e := ReadZIP([]byte("not ZIP"), ZIPOptions{}); !errors.Is(e, ErrInvalidContent) {
		t.Fatal(e)
	}
}

func TestVobSubDirectoryAndAmbiguity(t *testing.T) {
	assets := []Asset{{Name: "x.idx", OriginalName: "one/x.idx", Format: VobSubIndex}, {Name: "x.sub", OriginalName: "two/x.sub", Format: VobSub}}
	if _, e := PairVobSub(assets); !errors.Is(e, ErrMissingCompanion) {
		t.Fatal(e)
	}
	assets[1].OriginalName = "one/x.sub"
	assets = append(assets, assets[1])
	if _, e := PairVobSub(assets); !errors.Is(e, ErrMissingCompanion) {
		t.Fatal(e)
	}
}
