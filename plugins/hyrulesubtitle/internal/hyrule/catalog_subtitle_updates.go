package hyrule

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"time"

	"github.com/4Nest/moviepilot-neo-go/pkg/pluginsdk"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/contract"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/host"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/jobqueue"
)

const catalogSubtitlesKind = "catalog_subtitles"

type catalogDirectory struct {
	Storage string `json:"storage"`
	Path    string `json:"path"`
}

type catalogDirectoryProgress struct {
	jobID      string
	loadedJob  string
	refreshing bool
	err        string
}

func (c *mediaCatalog) observeDirectoryLocked() {
	if c.directory.jobID == "" {
		return
	}
	job, ok := c.queue.Get(c.directory.jobID)
	if !ok {
		c.directory.err = "字幕标记刷新任务不存在"
		return
	}
	c.directory.refreshing = job.State == jobqueue.Queued || job.State == jobqueue.Running
	switch job.State {
	case jobqueue.Completed:
		if c.directory.loadedJob != job.ID {
			if err := c.reloadLocked(); err != nil {
				c.directory.err = err.Error()
				return
			}
			c.directory.loadedJob = job.ID
		}
		c.directory.err = ""
	case jobqueue.Failed, jobqueue.Cancelled:
		c.directory.err = job.Error
		if c.directory.err == "" {
			c.directory.err = "字幕标记刷新任务已取消"
		}
	}
}

func (c *mediaCatalog) invalidateDirectory(storage, dir string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.observeLocked()
	if c.status.UpdatedAt.IsZero() && !c.status.Refreshing {
		return nil // The initial full scan will include the change.
	}
	target := catalogDirectory{Storage: catalogStorage(storage), Path: dir}
	for _, job := range c.queue.List() {
		if job.Kind != catalogSubtitlesKind || job.State != jobqueue.Queued {
			continue
		}
		var pending catalogDirectory
		if json.Unmarshal(job.Payload, &pending) == nil && pending == target {
			return nil // Still queued: its directory read will include this mutation.
		}
	}
	// Empty key permits later changes to the same directory after completion.
	job, err := c.queue.Submit(catalogSubtitlesKind, "", target)
	if err != nil {
		c.directory.err = err.Error()
		return fmt.Errorf("字幕已变更，媒体标记刷新入队失败: %w", err)
	}
	c.directory.jobID = job.ID
	c.directory.refreshing, c.directory.err = true, ""
	return nil
}

func (s *Service) runCatalogSubtitlesJob(ctx context.Context, job jobqueue.Job) (json.RawMessage, error) {
	if s.catalog == nil {
		return nil, fmt.Errorf("当前媒体提供方不使用本地索引，旧字幕标记刷新任务已停用")
	}
	var target catalogDirectory
	if err := json.Unmarshal(job.Payload, &target); err != nil {
		return nil, err
	}
	snapshot, err := readCatalog(s.catalog.file)
	if err != nil {
		return nil, err
	}
	indexed := false
	for _, record := range snapshot.Records {
		if catalogStorage(record.Storage) == target.Storage && path.Dir(record.Path) == target.Path {
			indexed = true
			break
		}
	}
	if !indexed {
		return json.Marshal(target) // No card in this directory needs updating.
	}
	root, ok := catalogFindRoot(snapshot.Roots, target.Storage, target.Path)
	if !ok {
		return nil, fmt.Errorf("字幕标记刷新目录超出媒体库根目录")
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	b := &catalogBuilder{host: s.host, directories: make(map[string][]pluginsdk.StorageEntry)}
	entries, err := b.readDir(ctx, root, target.Path)
	if err != nil {
		return nil, err
	}
	groups := catalogSubtitleGroups(entries)
	for i := range snapshot.Records {
		record := &snapshot.Records[i]
		if catalogStorage(record.Storage) == target.Storage && path.Dir(record.Path) == target.Path {
			record.Subtitles = groups[record.Path]
		}
	}
	// Preserve UpdatedAt: a directory refresh must not extend the full-index TTL.
	if err := writeCatalog(ctx, s.catalog.file, snapshot); err != nil {
		return nil, err
	}
	return json.Marshal(target)
}

// Keep all writes behind this boundary, including partial/uncertain failures.
// The durable refresh outlives the initiating HTTP request or subtitle job.
func (s *Service) writeSubtitle(ctx context.Context, key string, media contract.Media, dest string, content []byte, policy, source string) (host.WriteRecord, error) {
	record, err := s.writer.Write(ctx, key, media, dest, content, policy, source)
	if record.Path != "" {
		err = errors.Join(err, s.catalogSubtitlesChanged(record.Media))
	}
	return record, err
}
