package online

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Client is safe for concurrent use. It starts no goroutines and retains only
// a private HTTP jar, login token, SubDL cooldown and at most 64 human challenges.
type Client struct {
	cfg        Config
	http       *http.Client
	authGate   chan struct{}
	subhdGate  chan struct{}
	token      string // Guarded by authGate.
	mu         sync.Mutex
	challenges map[string]*challengeRun
	subdlUntil time.Time
}

var _ Source = (*Client)(nil)

// New validates plugin-owned endpoints and creates isolated HTTP session state.
// Empty keys are permitted; the corresponding source fails explicitly on use.
func New(cfg Config) (*Client, error) {
	if cfg.Timeout < 0 || cfg.MaxResponseBytes < 0 || cfg.MaxDownloadBytes < 0 || cfg.ChallengeTTL < 0 {
		return nil, ErrConfiguration
	}
	if cfg.Timeout == 0 {
		cfg.Timeout = 30 * time.Second
	}
	if cfg.MaxResponseBytes == 0 {
		cfg.MaxResponseBytes = 4 << 20
	}
	if cfg.MaxDownloadBytes == 0 {
		cfg.MaxDownloadBytes = 50 << 20
	}
	if cfg.MaxResponseBytes >= 1<<63-1 || cfg.MaxDownloadBytes >= 1<<63-1 {
		return nil, ErrConfiguration
	}
	if cfg.ChallengeTTL == 0 {
		cfg.ChallengeTTL = 5 * time.Minute
	}
	if strings.ContainsAny(cfg.UserAgent, "\r\n") {
		return nil, ErrConfiguration
	}
	if strings.ContainsAny(cfg.SubHD.UserAgent, "\r\n") {
		return nil, ErrConfiguration
	}
	cfg.SubHD.UserAgent = strings.TrimSpace(cfg.SubHD.UserAgent)
	if len(cfg.SubHD.UserAgent) > maxSubHDUserAgentBytes {
		return nil, ErrConfiguration
	}
	defaults := []struct {
		value    *string
		fallback string
	}{
		{&cfg.SubHD.BaseURL, "https://subhd.tv"},
		{&cfg.ASSRT.APIURL, "https://api.assrt.net"},
		{&cfg.OpenSubtitles.APIURL, "https://api.opensubtitles.com/api/v1"},
		{&cfg.SubtitleCat.BaseURL, "https://www.subtitlecat.com"},
		{&cfg.SubDL.APIURL, "https://api.subdl.com/api/v1/subtitles"},
		{&cfg.SubDL.DownloadBaseURL, "https://dl.subdl.com"},
	}
	roots := make([]string, 0, len(defaults))
	for _, item := range defaults {
		if *item.value == "" {
			*item.value = item.fallback
		}
		*item.value = strings.TrimRight(*item.value, "/")
		u, err := parseHTTP(*item.value)
		if err != nil || u.RawQuery != "" || u.Fragment != "" {
			return nil, ErrConfiguration
		}
		roots = append(roots, *item.value)
	}
	for _, raw := range []string{cfg.SubHD.BaseURL, cfg.SubtitleCat.BaseURL} {
		u, _ := parseHTTP(raw)
		if u.Path != "" && u.Path != "/" {
			return nil, ErrConfiguration
		}
	}
	cfg.ASSRT.APIKey = strings.TrimSpace(cfg.ASSRT.APIKey)
	cfg.OpenSubtitles.APIKey = strings.TrimSpace(cfg.OpenSubtitles.APIKey)
	cfg.SubDL.APIKey = strings.TrimSpace(cfg.SubDL.APIKey)
	jar, err := newPrivateJar(roots)
	if err == nil {
		err = jar.enablePersistence(cfg.SessionFile, cfg.SubHD.BaseURL)
	}
	if err != nil {
		return nil, fmt.Errorf("create private cookie jar: %w", err)
	}
	h := http.Client{Transport: &http.Transport{ForceAttemptHTTP2: true, IdleConnTimeout: 90 * time.Second}}
	if cfg.HTTPClient != nil {
		h = *cfg.HTTPClient
	}
	h.Jar = jar
	redirect := h.CheckRedirect
	h.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return ErrProtocol
		}
		if _, err := parseHTTP(req.URL.String()); err != nil {
			return err
		}
		pin, _ := via[0].Context().Value(originKey{}).(string)
		if pin != "" && !sameOrigin(req.URL.String(), pin) {
			return ErrProtocol
		}
		if via[0].URL.Scheme == "https" && req.URL.Scheme != "https" {
			return ErrProtocol
		}
		if redirect != nil {
			return redirect(req, via)
		}
		return nil
	}
	return &Client{cfg: cfg, http: &h, authGate: make(chan struct{}, 1), subhdGate: make(chan struct{}, 1), challenges: make(map[string]*challengeRun)}, nil
}

// Search performs one query. It returns protocol/network errors directly rather
// than hiding them as empty results or silently switching sources.
func (c *Client) Search(ctx context.Context, provider string, q Query) ([]Candidate, error) {
	if ctx == nil {
		return nil, sourceError(provider, "search context", ErrProtocol)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if q.Season < 0 || q.Episode < 0 || (q.MediaType != "" && q.MediaType != "movie" && q.MediaType != "tv") {
		return nil, sourceError(provider, "query", ErrProtocol)
	}
	switch provider {
	case ASSRT:
		return c.searchASSRT(ctx, q)
	case OpenSubtitles:
		return c.searchOpenSubtitles(ctx, q)
	case SubDL:
		return c.searchSubDL(ctx, q)
	case SubtitleCat:
		return c.searchSubtitleCat(ctx, q)
	case SubHD:
		return c.searchSubHD(ctx, q)
	default:
		return nil, ErrProvider
	}
}

// Download resolves provider markers and retrieves a bounded file/archive.
// A SubHD ChallengeError signals waiting; it never signifies a completed download.
func (c *Client) Download(ctx context.Context, item Candidate) (DownloadResult, error) {
	if ctx == nil {
		return DownloadResult{}, sourceError(item.Provider, "download context", ErrProtocol)
	}
	if err := ctx.Err(); err != nil {
		return DownloadResult{}, err
	}
	if strings.TrimSpace(item.ID) == "" {
		return DownloadResult{}, sourceError(item.Provider, "candidate ID", ErrProtocol)
	}
	switch item.Provider {
	case ASSRT:
		return c.downloadASSRT(ctx, item)
	case OpenSubtitles:
		return c.downloadOpenSubtitles(ctx, item)
	case SubDL:
		return c.downloadSubDL(ctx, item)
	case SubtitleCat:
		return c.downloadSubtitleCat(ctx, item)
	case SubHD:
		return c.downloadSubHD(ctx, item)
	default:
		return DownloadResult{}, ErrProvider
	}
}
