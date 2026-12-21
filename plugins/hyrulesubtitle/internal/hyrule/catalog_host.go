package hyrule

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/4Nest/moviepilot-neo-go/pkg/pluginsdk"
)

// libraryCatalogHost is the official, scoped library capability, never a second index.
type libraryCatalogHost interface {
	ListLibraryMedia(context.Context, pluginsdk.LibraryMediaQuery) (*pluginsdk.LibraryMediaPage, error)
	ListLibraryTargets(context.Context, pluginsdk.LibraryTargetQuery) (*pluginsdk.LibraryTargetPage, error)
	ResolveLibraryArtwork(context.Context, pluginsdk.ResolveLibraryArtworkRequest) (*pluginsdk.ResolveLibraryArtworkResponse, error)
	ListStorageFiles(context.Context, string, string) ([]pluginsdk.StorageEntry, error)
}

const catalogSummaryTTL = 2 * time.Minute

type catalogHostSummary struct {
	item    pluginsdk.LibraryMediaItem
	expires time.Time
}

type catalogHostArtwork struct {
	url     string
	expires time.Time
}

type hostCatalogProvider struct {
	host    libraryCatalogHost
	overlay *catalogSubtitleOverlay
	mu      sync.Mutex
	summary map[string]catalogHostSummary
	artwork map[string]catalogHostArtwork
}

func newHostCatalogProvider(ctx context.Context, client libraryCatalogHost, dir string) (*hostCatalogProvider, error) {
	if strings.TrimSpace(dir) == "" {
		return nil, fmt.Errorf("宿主未分配插件数据目录")
	}
	overlay, err := openCatalogSubtitleOverlay(ctx, dir)
	if err != nil {
		return nil, err
	}
	return &hostCatalogProvider{host: client, overlay: overlay,
		summary: make(map[string]catalogHostSummary), artwork: make(map[string]catalogHostArtwork)}, nil
}

func hostCatalogQuery(q url.Values) (pluginsdk.LibraryMediaQuery, error) {
	kind := q.Get("type")
	if kind == "all" {
		kind = ""
	}
	if kind != "" && kind != "movie" && kind != "tv" {
		return pluginsdk.LibraryMediaQuery{}, catalogQueryError{fmt.Errorf("type 必须是 all、movie 或 tv")}
	}
	page, err := catalogPageNumber(q.Get("page"), 1, 0)
	if err != nil {
		return pluginsdk.LibraryMediaQuery{}, catalogQueryError{err}
	}
	size, err := catalogPageNumber(q.Get("page_size"), 30, 100)
	if err != nil {
		return pluginsdk.LibraryMediaQuery{}, catalogQueryError{err}
	}
	return pluginsdk.LibraryMediaQuery{Type: kind, Query: strings.TrimSpace(q.Get("query")), Page: page, PageSize: size}, nil
}

func (p *hostCatalogProvider) List(ctx context.Context, query url.Values) (CatalogPage, error) {
	if err := ctx.Err(); err != nil {
		return CatalogPage{}, err
	}
	q, err := hostCatalogQuery(query)
	if err != nil {
		return CatalogPage{}, err
	}
	page, err := p.host.ListLibraryMedia(ctx, q)
	if err != nil {
		return CatalogPage{}, fmt.Errorf("读取宿主媒体库: %w", err)
	}
	if page == nil {
		return CatalogPage{}, fmt.Errorf("宿主媒体库返回空响应")
	}
	p.remember(page.Items)
	posters, err := p.resolvePosters(ctx, page.Items)
	if err != nil {
		return CatalogPage{}, err
	}
	counts, problem := p.overlay.counts(page.Items)
	result := CatalogPage{Items: make([]CatalogItem, len(page.Items)), Total: page.Total,
		Page: page.Page, PageSize: page.PageSize, HasMore: page.HasMore, Error: problem}
	for i, item := range page.Items {
		result.Items[i] = hostCatalogItem(item, posters[i], counts[item.MediaID])
	}
	return result, nil
}

func hostCatalogItem(item pluginsdk.LibraryMediaItem, poster string, subtitles int) CatalogItem {
	return CatalogItem{ID: item.MediaID, Title: item.Title, Year: item.Year, MediaType: item.Type,
		Poster: poster, TargetCount: item.FileCount, SeasonCount: item.SeasonCount, SubtitleCount: subtitles}
}

func (p *hostCatalogProvider) remember(items []pluginsdk.LibraryMediaItem) {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now()
	for id, item := range p.summary {
		if !now.Before(item.expires) {
			delete(p.summary, id)
		}
	}
	if len(p.summary)+len(items) > 512 {
		clear(p.summary)
	}
	for _, item := range items {
		p.summary[item.MediaID] = catalogHostSummary{item: item, expires: now.Add(catalogSummaryTTL)}
	}
}

// A summary only fills the response DTO. Targets always rechecks host authorization first.
func (p *hostCatalogProvider) findSummary(ctx context.Context, id string) (pluginsdk.LibraryMediaItem, bool, error) {
	p.mu.Lock()
	cached, ok := p.summary[id]
	p.mu.Unlock()
	if ok && time.Now().Before(cached.expires) {
		return cached.item, true, nil
	}
	for page := 1; ; page++ {
		if err := ctx.Err(); err != nil {
			return pluginsdk.LibraryMediaItem{}, false, err
		}
		res, err := p.host.ListLibraryMedia(ctx, pluginsdk.LibraryMediaQuery{Page: page, PageSize: 100})
		if err != nil {
			return pluginsdk.LibraryMediaItem{}, false, fmt.Errorf("读取宿主作品摘要: %w", err)
		}
		if res == nil || res.HasMore && len(res.Items) == 0 {
			return pluginsdk.LibraryMediaItem{}, false, fmt.Errorf("宿主作品摘要分页无效")
		}
		p.remember(res.Items)
		for _, item := range res.Items {
			if item.MediaID == id {
				return item, true, nil
			}
		}
		if !res.HasMore {
			return pluginsdk.LibraryMediaItem{}, false, nil
		}
	}
}

func (p *hostCatalogProvider) Refresh(ctx context.Context) (CatalogStatus, error) {
	if err := ctx.Err(); err != nil {
		return CatalogStatus{}, err
	}
	p.mu.Lock()
	clear(p.summary)
	clear(p.artwork)
	p.mu.Unlock()
	// #163 provides current records, not a rescan/status API. Never enqueue a scan.
	page, err := p.host.ListLibraryMedia(ctx, pluginsdk.LibraryMediaQuery{Page: 1, PageSize: 1})
	if err != nil {
		return CatalogStatus{}, fmt.Errorf("重新读取宿主媒体库: %w", err)
	}
	if page == nil {
		return CatalogStatus{}, fmt.Errorf("宿主媒体库返回空响应")
	}
	p.remember(page.Items)
	return CatalogStatus{State: "ready", MediaCount: page.Total}, nil
}
