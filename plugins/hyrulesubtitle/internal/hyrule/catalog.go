package hyrule

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/4Nest/moviepilot-neo-go/pkg/pluginsdk"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/contract"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/jobqueue"
)

// CatalogItem is one movie or series, independent of file layout and versions.
type CatalogItem struct {
	ID            string `json:"id"`
	Title         string `json:"title"`
	Year          string `json:"year"`
	MediaType     string `json:"media_type"`
	Poster        string `json:"poster,omitempty"`
	TargetCount   int    `json:"target_count"`
	SeasonCount   int    `json:"season_count"`
	SubtitleCount int    `json:"subtitle_count"`
}

// CatalogTarget can be passed directly to existing subtitle actions as Media.
type CatalogTarget struct {
	contract.Media
	Size          int64  `json:"size"`
	Name          string `json:"name"`
	SubtitleCount int    `json:"subtitle_count"`
}

// CatalogStatus exposes asynchronous work and errors without blocking reads.
type CatalogStatus struct {
	State       string    `json:"state"`
	Refreshing  bool      `json:"refreshing"`
	MediaCount  int       `json:"media_count"`
	TargetCount int       `json:"target_count"`
	UpdatedAt   time.Time `json:"indexed_at,omitzero"`
	Error       string    `json:"error,omitempty"`
}

// CatalogPage is the media-list payload inside the standard HTTP data envelope.
type CatalogPage struct {
	Items      []CatalogItem `json:"items"`
	Total      int           `json:"total"`
	Page       int           `json:"page"`
	PageSize   int           `json:"page_size"`
	HasMore    bool          `json:"has_more"`
	Refreshing bool          `json:"refreshing"`
	Error      string        `json:"error,omitempty"`
	IndexedAt  time.Time     `json:"indexed_at,omitzero"`
}

// CatalogTargets contains the season picker and actual storage targets.
type CatalogTargets struct {
	Media   CatalogItem     `json:"media"`
	Seasons []int           `json:"seasons"`
	Targets []CatalogTarget `json:"targets"`
}

type catalogBridge interface {
	ListDirectories(context.Context) ([]pluginsdk.DirectoryMapping, error)
	ListStorageFiles(context.Context, string, string) ([]pluginsdk.StorageEntry, error)
	ListTransferHistorySince(context.Context, int64, int) (*pluginsdk.TransferHistoryPage, error)
	ReadStorageStream(context.Context, string, string, string, string) (*http.Response, error)
}

type catalogRecord struct {
	CatalogTarget
	Poster    string   `json:"poster,omitempty"`
	Latest    int64    `json:"latest,omitempty"`
	Subtitles []string `json:"subtitles,omitempty"`
}

type catalogGroup struct {
	CatalogTargets
	latest int64
}

type mediaCatalog struct {
	mu            sync.RWMutex
	queue         *jobqueue.Queue
	file          string
	started       bool
	loadedFullJob string
	fullJobID     string
	directory     catalogDirectoryProgress
	status        CatalogStatus // Full-index status; directory work cannot clear it.
	groups        []catalogGroup
}

const catalogMaxAge = 15 * time.Minute

func newMediaCatalog(queue *jobqueue.Queue, dir string) *mediaCatalog {
	return &mediaCatalog{queue: queue, file: filepath.Join(dir, "catalog.json"), status: CatalogStatus{State: "idle"}}
}

func (c *mediaCatalog) refresh() CatalogStatus {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.observeLocked()
	return c.submitLocked()
}

func (c *mediaCatalog) submitLocked() CatalogStatus {
	if c.status.Refreshing {
		return c.status
	}
	job, err := c.queue.Submit("catalog", "", map[string]any{})
	if err != nil {
		c.status.State, c.status.Error = "error", err.Error()
		return c.status
	}
	c.fullJobID = job.ID
	c.status.State, c.status.Refreshing, c.status.Error = "queued", true, ""
	return c.status
}

func (s *Service) runCatalogJob(ctx context.Context, _ jobqueue.Job, _ jobqueue.Reporter) (json.RawMessage, error) {
	if s.catalog == nil {
		return nil, fmt.Errorf("当前媒体提供方不使用本地索引，旧本地刷新任务已停用")
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	snapshot, err := rebuildCatalog(ctx, s.host, filepath.Join(s.dir, "catalog.json"))
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{"media_count": len(groupCatalog(snapshot.Records)), "target_count": len(snapshot.Records), "updated_at": snapshot.UpdatedAt})
}

func (c *mediaCatalog) observeLocked() {
	if !c.started {
		c.started = true
		if err := c.reloadLocked(); err != nil {
			c.status.State, c.status.Error = "error", err.Error()
		} else if !c.status.UpdatedAt.IsZero() {
			c.status.State = "ready"
		}
		for _, job := range c.queue.List() {
			switch job.Kind {
			case "catalog":
				c.fullJobID = job.ID
			case catalogSubtitlesKind:
				c.directory.jobID = job.ID
			}
		}
	}
	c.observeFullLocked()
	c.observeDirectoryLocked()
}

func (c *mediaCatalog) observeFullLocked() {
	if c.fullJobID == "" {
		return
	}
	job, ok := c.queue.Get(c.fullJobID)
	if !ok {
		c.status.State, c.status.Error = "error", "媒体索引任务不存在"
		return
	}
	c.status.Refreshing = job.State == jobqueue.Queued || job.State == jobqueue.Running
	switch job.State {
	case jobqueue.Queued, jobqueue.Running:
		c.status.State = job.State
	case jobqueue.Completed:
		if c.loadedFullJob != job.ID {
			if err := c.reloadLocked(); err != nil {
				c.status.State, c.status.Error = "error", err.Error()
				return
			}
			c.loadedFullJob = job.ID
		}
		c.status.State, c.status.Error = "ready", ""
	case jobqueue.Failed, jobqueue.Cancelled:
		c.status.State, c.status.Error = "error", job.Error
		if c.status.Error == "" {
			c.status.Error = "媒体索引任务已取消"
		}
	}
}

func (c *mediaCatalog) reloadLocked() error {
	snapshot, err := readCatalog(c.file)
	if err != nil {
		return err
	}
	c.groups = groupCatalog(snapshot.Records)
	c.status.MediaCount, c.status.TargetCount, c.status.UpdatedAt = len(c.groups), len(snapshot.Records), snapshot.UpdatedAt
	if len(snapshot.Records) > 0 && snapshot.SubtitleVersion < 1 {
		// Upgrade old snapshots once; their missing counts are not fresh data.
		c.status.UpdatedAt = time.Time{}
	}
	return nil
}

func (c *mediaCatalog) list(q url.Values) (CatalogPage, error) {
	kind := q.Get("type")
	if kind == "" {
		kind = "all"
	}
	if kind != "all" && kind != "movie" && kind != "tv" {
		return CatalogPage{}, fmt.Errorf("type 必须是 all、movie 或 tv")
	}
	page, err := catalogPageNumber(q.Get("page"), 1, 0)
	if err != nil {
		return CatalogPage{}, err
	}
	size, err := catalogPageNumber(q.Get("page_size"), 30, 100)
	if err != nil {
		return CatalogPage{}, err
	}
	query := strings.ToLower(strings.TrimSpace(q.Get("query")))
	result := CatalogPage{Items: make([]CatalogItem, 0), Page: page, PageSize: size}
	c.mu.Lock()
	c.observeLocked()
	// Reopening the iframe or restarting the plugin reuses the persisted index.
	// Only a missing/expired index starts background work; explicit refresh bypasses age.
	if !c.status.Refreshing && !c.directory.refreshing && c.status.Error == "" && c.directory.err == "" && (c.status.UpdatedAt.IsZero() || time.Since(c.status.UpdatedAt) >= catalogMaxAge) {
		c.submitLocked()
	}
	result.Refreshing, result.Error, result.IndexedAt = c.status.Refreshing || c.directory.refreshing, c.status.Error, c.status.UpdatedAt
	if c.directory.err != "" {
		if result.Error != "" {
			result.Error += "; "
		}
		result.Error += c.directory.err
	}
	for _, group := range c.groups {
		item := group.Media
		if kind != "all" && kind != item.MediaType || !strings.Contains(strings.ToLower(item.Title+" "+item.Year), query) {
			continue
		}
		// Division avoids overflow even for a very large client-supplied page.
		if result.Total/size == page-1 {
			result.Items = append(result.Items, item)
		}
		result.Total++
	}
	c.mu.Unlock()
	result.HasMore = result.Total > 0 && (result.Total-1)/size >= page
	return result, nil
}

func catalogPageNumber(raw string, fallback, maximum int) (int, error) {
	if raw == "" {
		return fallback, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 || maximum > 0 && n > maximum {
		return 0, fmt.Errorf("分页参数无效，page_size 范围为 1 至 100")
	}
	return n, nil
}

func (c *mediaCatalog) targets(id string) (CatalogTargets, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.observeLocked()
	for _, group := range c.groups {
		if group.Media.ID == id {
			return group.CatalogTargets, true
		}
	}
	return CatalogTargets{}, false
}
