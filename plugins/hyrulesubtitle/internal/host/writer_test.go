package host

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"path"
	"testing"

	"github.com/4Nest/moviepilot-neo-go/pkg/pluginsdk"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/contract"
)

type fakeStorage struct {
	files  map[string][]byte
	writes int
	fail   bool
}

func (f *fakeStorage) ReadStorageStream(_ context.Context, _, file, _, _ string) (*http.Response, error) {
	b, ok := f.files[file]
	if !ok {
		return nil, errors.New("not found")
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(b))}, nil
}
func (f *fakeStorage) ListStorageFiles(_ context.Context, _, dir string) ([]pluginsdk.StorageEntry, error) {
	out := []pluginsdk.StorageEntry{}
	for file, b := range f.files {
		if path.Dir(file) == dir {
			out = append(out, pluginsdk.StorageEntry{Name: path.Base(file), Path: file, Size: int64(len(b))})
		}
	}
	return out, nil
}
func (f *fakeStorage) WriteStorageFile(_ context.Context, _, _, file string, b []byte, overwrite bool) (*pluginsdk.StorageWriteResponse, error) {
	if f.fail {
		return nil, errors.New("disk full")
	}
	if _, ok := f.files[file]; ok && !overwrite {
		return nil, errors.New("exists")
	}
	f.writes++
	f.files[file] = bytes.Clone(b)
	return &pluginsdk.StorageWriteResponse{Success: true, Path: file}, nil
}

func TestWriterPreservesFirstOriginalAndRestoresAfterRestart(t *testing.T) {
	ctx := context.Background()
	media := contract.Media{Path: "/media/Film.mkv", Storage: "local"}
	dest := "/media/Film.chs.srt"
	fs := &fakeStorage{files: map[string][]byte{dest: []byte("original")}}
	dir := t.TempDir()
	w, err := NewWriter(fs, dir)
	if err != nil {
		t.Fatal(err)
	}
	rec, err := w.Write(ctx, "first", media, dest, []byte("first"), BackupReplace, "upload")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(ctx, "first", media, dest, []byte("first"), BackupReplace, "upload"); err != nil {
		t.Fatal(err)
	}
	if fs.writes != 1 {
		t.Fatalf("duplicate callback wrote %d times", fs.writes)
	}
	if _, err := w.Write(ctx, "second", media, dest, []byte("second"), BackupReplace, "upload"); err != nil {
		t.Fatal(err)
	}
	w, err = NewWriter(fs, dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Restore(ctx, rec.ID); err != nil {
		t.Fatal(err)
	}
	if got := string(fs.files[dest]); got != "original" {
		t.Fatalf("restore=%q", got)
	}
	for _, row := range w.History() {
		if row.Backup != "" {
			t.Fatal("public history exposes private path")
		}
	}
}

func TestWriterSkipAndFailureRemainVisible(t *testing.T) {
	ctx := context.Background()
	media := contract.Media{Path: "/media/Film.mkv"}
	dest := "/media/Film.chs.srt"
	fs := &fakeStorage{files: map[string][]byte{dest: []byte("keep")}}
	w, err := NewWriter(fs, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	rec, err := w.Write(ctx, "skip", media, dest, []byte("new"), Skip, "upload")
	if err != nil || rec.State != "skipped" || fs.writes != 0 {
		t.Fatalf("skip: %+v %v", rec, err)
	}
	fs.fail = true
	rec, err = w.Write(ctx, "failed", media, dest, []byte("new"), BackupReplace, "upload")
	if err == nil || rec.State != "failed" {
		t.Fatalf("failure hidden: %+v %v", rec, err)
	}
	if _, err := w.Write(ctx, "bad", media, "/media/other.mkv", []byte("bad"), BackupReplace, "upload"); err == nil {
		t.Fatal("accepted video destination")
	}
	if _, err := w.Write(ctx, "bad", media, "/outside/Film.chs.srt", []byte("bad"), BackupReplace, "upload"); err == nil {
		t.Fatal("accepted unrelated directory")
	}
}
