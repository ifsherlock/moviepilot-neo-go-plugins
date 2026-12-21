package archiveio

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strings"
	"testing"

	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/subtitle"
)

func TestUnsafeMembersRejectedAcrossFormats(t *testing.T) {
	for format, build := range formats(t) {
		t.Run(format, func(t *testing.T) {
			for _, name := range []string{"../a.srt", "/a.srt", "C:/a.srt", "a/../b.srt", "a\\..\\b.srt", "a//b.srt", "CON.srt", "a./b.srt", "a\x00.srt"} {
				assets, err := Extract(context.Background(), "bad."+format, build([]fixtureMember{{name: name, data: []byte(sampleSRT)}}), subtitle.Options{})
				if !errors.Is(err, subtitle.ErrUnsafePath) || assets != nil {
					t.Fatalf("path %q accepted: %v", name, err)
				}
			}
			assets, err := Extract(context.Background(), "bad."+format, build([]fixtureMember{{name: "ignored.bin", data: []byte("target"), mode: 0xa1ff}}), subtitle.Options{})
			if !errors.Is(err, subtitle.ErrUnsafePath) || assets != nil {
				t.Fatalf("symlink accepted: %v", err)
			}
			_, err = Extract(context.Background(), "deep."+format, build([]fixtureMember{{name: strings.Repeat("d/", MaxPathDepth) + "a.srt", data: []byte(sampleSRT)}}), subtitle.Options{})
			if !errors.Is(err, subtitle.ErrResourceLimit) {
				t.Fatalf("directory depth: %v", err)
			}
			for _, member := range []fixtureMember{{name: "inner.zip", data: []byte("archive")}, {name: "ignored.bin", data: make7z(sampleMembers())}} {
				_, err = Extract(context.Background(), "nested."+format, build([]fixtureMember{member}), subtitle.Options{})
				if !errors.Is(err, ErrNestedArchive) {
					t.Fatalf("nested archive: %v", err)
				}
			}
		})
	}
}

func TestLimitsAcrossFormats(t *testing.T) {
	for format, build := range formats(t) {
		t.Run(format, func(t *testing.T) {
			members := make([]fixtureMember, MaxMembers+1)
			for i := range members {
				members[i] = fixtureMember{name: fmt.Sprintf("ignored-%d.bin", i)}
			}
			_, err := Extract(context.Background(), "many."+format, build(members), subtitle.Options{})
			if !errors.Is(err, subtitle.ErrResourceLimit) {
				t.Fatalf("member count: %v", err)
			}
			members = make([]fixtureMember, MaxAssets+1)
			for i := range members {
				members[i] = fixtureMember{name: fmt.Sprintf("a-%d.srt", i), data: []byte(sampleSRT)}
			}
			_, err = Extract(context.Background(), "many."+format, build(members), subtitle.Options{})
			if !errors.Is(err, subtitle.ErrResourceLimit) {
				t.Fatalf("subtitle count: %v", err)
			}
			data := make([]byte, MaxTextBytes+1)
			_, err = Extract(context.Background(), "large."+format, build([]fixtureMember{{name: "ignored.bin", data: data}}), subtitle.Options{})
			if !errors.Is(err, subtitle.ErrResourceLimit) {
				t.Fatalf("ignored text size: %v", err)
			}
			copy(data, []byte("PG"))
			data[10] = 0x15
			assets, err := Extract(context.Background(), "image."+format, build([]fixtureMember{{name: "large.sup", data: data}}), subtitle.Options{})
			if err != nil || len(assets) != 1 || !assets[0].Bitmap || len(assets[0].Content) != len(data) {
				t.Fatalf("bitmap >20MiB rejected: %v", err)
			}
		})
	}
	limits := budget{}
	for _, size := range []uint64{MaxBitmapBytes, MaxTotalBytes - MaxBitmapBytes} {
		if _, err := limits.admit(member{name: "a.sup", size: size}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := limits.admit(member{name: "ignored.bin", size: 1}); !errors.Is(err, subtitle.ErrResourceLimit) {
		t.Fatalf("total bytes: %v", err)
	}
	if _, err := (&budget{}).admit(member{name: "a.sup", size: MaxBitmapBytes + 1}); !errors.Is(err, subtitle.ErrResourceLimit) {
		t.Fatalf("bitmap limit: %v", err)
	}
	if _, err := Extract(context.Background(), "huge.rar", make([]byte, MaxInputBytes+1), subtitle.Options{}); !errors.Is(err, subtitle.ErrResourceLimit) {
		t.Fatalf("input limit: %v", err)
	}
}

func TestEncryptionAndMultipleVolumes(t *testing.T) {
	zipData := makeZIP(t, sampleMembers())
	central := bytes.Index(zipData, []byte{'P', 'K', 1, 2})
	binary.LittleEndian.PutUint16(zipData[central+8:], 1)
	for name, data := range map[string][]byte{
		"encrypted.zip":        zipData,
		"encrypted.rar":        makeRAR4([]fixtureMember{{name: "a.srt", data: []byte(sampleSRT), flags: 4}}, 0),
		"encrypted-header.rar": makeRAR4(sampleMembers(), 0x80),
	} {
		if _, err := Extract(context.Background(), name, data, subtitle.Options{}); !errors.Is(err, ErrEncrypted) {
			t.Fatalf("%s: %v", name, err)
		}
	}
	volumeZIP := makeZIP(t, sampleMembers())
	end := bytes.LastIndex(volumeZIP, []byte{'P', 'K', 5, 6})
	binary.LittleEndian.PutUint16(volumeZIP[end+4:], 1)
	for name, data := range map[string][]byte{
		"volume.zip": volumeZIP, "volume.rar": makeRAR4(sampleMembers(), 1), "volume5.rar": makeRAR5(sampleMembers(), 1),
		"video.part1.rar": makeRAR4(sampleMembers(), 0), "video.7z.001": make7z(sampleMembers()),
	} {
		if _, err := Extract(context.Background(), name, data, subtitle.Options{}); !errors.Is(err, ErrMultiVolume) {
			t.Fatalf("%s: %v", name, err)
		}
	}
}

func TestDamageAndCancellation(t *testing.T) {
	for format, build := range formats(t) {
		t.Run(format, func(t *testing.T) {
			data := build(sampleMembers())
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			if _, err := Extract(ctx, "a."+format, data, subtitle.Options{}); !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
			for _, length := range []int{0, 1, len(data) / 2} {
				if assets, err := Extract(context.Background(), "bad."+format, data[:length], subtitle.Options{}); err == nil || assets != nil {
					t.Fatalf("truncation %d accepted", length)
				}
			}
			at := 32
			if format == "rar" {
				at = 52 + len(sampleMembers()[0].name)
			}
			if format == "zip" {
				at = 30 + len(sampleMembers()[0].name)
			}
			data[at] ^= 0x55
			if assets, err := Extract(context.Background(), "bad."+format, data, subtitle.Options{}); !errors.Is(err, subtitle.ErrInvalidContent) || assets != nil {
				t.Fatalf("damaged data accepted: %v", err)
			}
		})
	}
	ctx, cancel := context.WithCancel(context.Background())
	_, err := readMember(ctx, cancelReader{cancel: cancel, reader: bytes.NewReader(make([]byte, 100))}, "ignored.bin", 100)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("mid-read cancellation: %v", err)
	}
	_, err = readMember(context.Background(), bytes.NewReader([]byte("short")), "ignored.bin", 100)
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("short member: %v", err)
	}
	if _, err = Extract(context.Background(), "not.tar", nil, subtitle.Options{}); !errors.Is(err, subtitle.ErrUnsupportedFormat) {
		t.Fatal(err)
	}
	if _, err = (&budget{}).admit(member{name: "pipe.bin", mode: fs.ModeNamedPipe}); !errors.Is(err, subtitle.ErrUnsafePath) {
		t.Fatal(err)
	}
}

type cancelReader struct {
	cancel context.CancelFunc
	reader io.Reader
}

func (r cancelReader) Read(p []byte) (int, error) {
	n, err := r.reader.Read(p)
	r.cancel()
	return n, err
}
