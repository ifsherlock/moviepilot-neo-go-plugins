// Package tmdbproxy serves read-only TMDB metadata using the plugin's episode mapping.
package tmdbproxy

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Provider supplies authenticated TMDB reads and the runtime's shared mapping.
// Fetch receives a relative path such as "tv/42" without the /3/ prefix.
type Provider interface {
	Fetch(context.Context, string, url.Values) (json.RawMessage, error)
	Mapping(context.Context, int) (Mapping, error)
}

// Mapping describes logical seasons. Without episode links the show passes through.
type Mapping struct {
	Episodes     []Episode
	SeasonCounts map[int]int
	Source       string
}

// Episode links one physical TMDB episode to its logical coordinates.
type Episode struct {
	SourceSeason, SourceEpisode, Season, Episode int
}

const (
	maxConcurrent = 4
	maxEntries    = 128
	maxEntrySize  = 256 << 10
	cacheTTL      = 5 * time.Minute
)

// Handler owns its response cache and concurrency budget for one runtime.
type Handler struct {
	provider Provider
	slots    chan struct{}
	mu       sync.Mutex
	cache    map[string]entry
}

type entry struct {
	body    json.RawMessage
	expires time.Time
}

// New constructs a handler with an empty, private cache.
func New(provider Provider) http.Handler {
	return &Handler{provider: provider, slots: make(chan struct{}, maxConcurrent), cache: make(map[string]entry)}
}

var metadataPath = regexp.MustCompile(`^(tv|movie|search|find|discover|person|collection|company|network|genre|keyword|trending|configuration|certification|watch|review|credit|changes|providers)(/[A-Za-z0-9_-]+)*$`)

func requestParams(u *url.URL) (string, url.Values, bool) {
	path := strings.TrimPrefix(u.Path, "/")
	path = strings.TrimSuffix(strings.TrimPrefix(path, "3/"), "/")
	if len(path) > 512 || u.IsAbs() || u.Host != "" || u.RawPath != "" || !metadataPath.MatchString(path) {
		return "", nil, false
	}
	q := make(url.Values)
	for field := range strings.SplitSeq(u.RawQuery, "&") {
		key, raw, _ := strings.Cut(field, "=")
		switch key {
		case "query", "language", "page", "include_adult", "append_to_response", "include_image_language", "include_video_language", "region", "year", "first_air_date_year", "primary_release_year", "external_source", "country", "timezone", "sort_by", "with_genres", "with_original_language", "with_origin_country", "with_networks", "with_keywords", "watch_region", "with_watch_providers", "air_date.gte", "air_date.lte", "first_air_date.gte", "first_air_date.lte", "primary_release_date.gte", "primary_release_date.lte":
			value, err := url.QueryUnescape(raw)
			if err != nil {
				return "", nil, false
			}
			q.Add(key, value)
		}
	}
	return path, q, len(q.Encode()) <= 8192
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeError(w, http.StatusMethodNotAllowed, "只支持 GET")
		return
	}
	path, q, ok := requestParams(r.URL)
	if !ok {
		writeError(w, http.StatusBadRequest, "无效的 TMDB 请求")
		return
	}
	body, err := h.response(r.Context(), path, q)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	if _, err := w.Write(body); err != nil {
		return
	}
}

func (h *Handler) response(ctx context.Context, path string, q url.Values) (json.RawMessage, error) {
	select {
	case h.slots <- struct{}{}:
		defer func() { <-h.slots }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	key := path + "?" + q.Encode()
	h.mu.Lock()
	hit, ok := h.cache[key]
	h.mu.Unlock()
	if ok && time.Now().Before(hit.expires) {
		return hit.body, nil
	}
	body, err := h.resolve(ctx, path, q)
	if err != nil {
		return nil, err
	}
	// Cache only complete JSON responses. No mutable mapping or decoded object is shared.
	if len(body)+len(key) <= maxEntrySize {
		h.mu.Lock()
		defer h.mu.Unlock()
		if len(h.cache) >= maxEntries {
			var oldest string
			for k, v := range h.cache {
				if oldest == "" || v.expires.Before(h.cache[oldest].expires) {
					oldest = k
				}
			}
			delete(h.cache, oldest)
		}
		h.cache[key] = entry{body: body, expires: time.Now().Add(cacheTTL)}
	}
	return body, nil
}
