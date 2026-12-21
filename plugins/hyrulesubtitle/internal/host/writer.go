package host

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/contract"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/state"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/subtitle"
)

const (
	Skip          = "skip"
	BackupReplace = "backup_replace"
	NewVariant    = "new_variant"
)

type WriteRecord struct {
	ID         string         `json:"id"`
	Media      contract.Media `json:"media"`
	Path       string         `json:"path"`
	Source     string         `json:"source"`
	State      string         `json:"state"`
	Hash       string         `json:"hash"`
	Backup     string         `json:"backup,omitempty"`
	CanRestore bool           `json:"can_restore"`
	Error      string         `json:"error,omitempty"`
	CreatedAt  time.Time      `json:"created_at"`
}

// Writer serializes replacement and preserves the first original in private storage.
type Writer struct {
	mu      sync.Mutex
	storage Storage
	dir     string
	records map[string]WriteRecord
}

func NewWriter(storage Storage, dataDir string) (*Writer, error) {
	w := &Writer{storage: storage, dir: filepath.Join(dataDir, "writes"), records: make(map[string]WriteRecord)}
	if err := os.MkdirAll(w.dir, 0700); err != nil {
		return nil, err
	}
	files, err := filepath.Glob(filepath.Join(w.dir, "*.json"))
	if err != nil {
		return nil, err
	}
	for _, file := range files {
		var rec WriteRecord
		if _, err := state.Read(file, &rec); err != nil {
			return nil, err
		}
		w.records[rec.ID] = rec
	}
	return w, nil
}

func digest(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

func (w *Writer) save(rec WriteRecord) error {
	if err := state.Write(filepath.Join(w.dir, rec.ID+".json"), rec); err != nil {
		return err
	}
	w.records[rec.ID] = rec
	return nil
}

func (w *Writer) Write(ctx context.Context, key string, media contract.Media, dest string, content []byte, policy, source string) (WriteRecord, error) {
	if err := contract.ValidateMedia(media); err != nil {
		return WriteRecord{}, err
	}
	if len(content) == 0 || int64(len(content)) > MaxSubtitleBytes {
		return WriteRecord{}, fmt.Errorf("字幕为空或超过50MiB")
	}
	if !subtitle.SupportedExtension(dest) {
		return WriteRecord{}, fmt.Errorf("目标必须是字幕文件")
	}
	if path.Dir(dest) != path.Dir(media.Path) || strings.ContainsAny(path.Base(dest), "\\\x00\r\n") {
		return WriteRecord{}, fmt.Errorf("字幕必须写在所选媒体旁边")
	}
	if policy != Skip && policy != BackupReplace && policy != NewVariant {
		return WriteRecord{}, fmt.Errorf("不支持的覆盖策略: %s", policy)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	id := digest(key + "\x00" + media.Storage + "\x00" + dest)
	if rec, ok := w.records[id]; ok && rec.State == "written" {
		return rec, nil
	}
	rec := WriteRecord{ID: id, Media: media, Path: dest, Source: source, State: "pending", Hash: digest(string(content)), CreatedAt: time.Now().UTC()}
	existing, err := Find(ctx, w.storage, media.Storage, dest)
	if err != nil {
		return rec, err
	}
	if existing != nil {
		if policy == Skip || policy == NewVariant {
			rec.State = "skipped"
			return rec, w.save(rec)
		}
		backup := filepath.Join(w.dir, "backup-"+digest(media.Storage+"\x00"+dest)+".bin")
		if _, err := os.Stat(backup); errors.Is(err, os.ErrNotExist) {
			original, err := Read(ctx, w.storage, media.Storage, dest, existing.PickCode, MaxSubtitleBytes)
			if err != nil {
				return rec, err
			}
			if err := os.WriteFile(backup, original, 0600); err != nil {
				return rec, err
			}
		} else if err != nil {
			return rec, err
		}
		rec.Backup = backup
	}
	if err := w.save(rec); err != nil {
		return rec, err
	}
	if err := Write(ctx, w.storage, media, dest, content, policy == BackupReplace); err != nil {
		rec.State, rec.Error = "failed", err.Error()
		return rec, errors.Join(err, w.save(rec))
	}
	rec.State = "written"
	return rec, w.save(rec)
}

func (w *Writer) History() []WriteRecord {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := make([]WriteRecord, 0, len(w.records))
	for _, r := range w.records {
		r.CanRestore = r.Backup != ""
		r.Backup = ""
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return out
}

func (w *Writer) Restore(ctx context.Context, id string) (WriteRecord, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	rec, ok := w.records[id]
	if !ok {
		return rec, fmt.Errorf("写入记录不存在")
	}
	if rec.Backup == "" {
		return rec, fmt.Errorf("这次写入没有原始字幕备份")
	}
	content, err := os.ReadFile(rec.Backup)
	if err != nil {
		return rec, err
	}
	if err := Write(ctx, w.storage, rec.Media, rec.Path, content, true); err != nil {
		return rec, err
	}
	rec.State = "restored"
	return rec, w.save(rec)
}
