// Package online implements five subtitle protocols using plugin-owned credentials.
// It performs no background work, reads no environment/host settings, and owns no
// job state. The caller owns task scheduling and should reuse one Client.
package online

import (
	"context"
	"net/http"
	"time"
)

// Supported provider identifiers.
const (
	SubHD         = "subhd"
	ASSRT         = "assrt"
	OpenSubtitles = "opensubtitles"
	SubtitleCat   = "subtitlecat"
	SubDL         = "subdl"
)

// Config belongs to the plugin. Secrets never come from host settings or a jar.
// Zero limits select 4 MiB metadata, 50 MiB files, 30 seconds per HTTP request
// and 5 minutes per human challenge. HTTPClient.Transport may be injected;
// its Jar is deliberately replaced with a new private jar.
// UserAgent overrides default identification; SubHD.UserAgent takes precedence
// for SubHD. Empty selects a browser UA for SubHD and the plugin UA elsewhere.
type Config struct {
	HTTPClient       *http.Client        `json:"-"`
	SessionFile      string              `json:"-"` // Private SubHD session path; empty keeps cookies in memory.
	UserAgent        string              `json:"user_agent"`
	Timeout          time.Duration       `json:"timeout"`
	MaxResponseBytes int64               `json:"max_response_bytes"`
	MaxDownloadBytes int64               `json:"max_download_bytes"`
	ChallengeTTL     time.Duration       `json:"challenge_ttl"`
	SubHD            SubHDConfig         `json:"subhd"`
	ASSRT            APIConfig           `json:"assrt"`
	OpenSubtitles    OpenSubtitlesConfig `json:"opensubtitles"`
	SubtitleCat      SubtitleCatConfig   `json:"subtitlecat"`
	SubDL            SubDLConfig         `json:"subdl"`
}

// SubHDConfig holds the site root and a stable, explicitly saved browser UA.
type SubHDConfig struct {
	BaseURL   string `json:"base_url"`
	UserAgent string `json:"user_agent,omitempty"`
}

// APIConfig holds the explicit plugin API endpoint and credential.
type APIConfig struct {
	APIURL string `json:"api_url"`
	APIKey string `json:"api_key"`
}

// OpenSubtitlesConfig supports key-only search; downloads also require login.
type OpenSubtitlesConfig struct {
	APIConfig
	Username string `json:"username"`
	Password string `json:"password"`
}

// SubtitleCatConfig includes only existing site translations when enabled.
type SubtitleCatConfig struct {
	BaseURL             string `json:"base_url"`
	IncludeTranslations bool   `json:"include_translations"`
}

// SubDLConfig defaults to the official v1 API and pinned download origin.
type SubDLConfig struct {
	APIConfig
	DownloadBaseURL string `json:"download_base_url"`
}

// Query is one transport query. Empty languages use the original source defaults.
// Zero season/episode means unspecified, never guessed from the query.
// Ranking, aliases, multi-query planning and business matching belong to callers.
type Query struct {
	Keyword   string   `json:"keyword"`
	MediaType string   `json:"media_type"`
	IMDBID    string   `json:"imdb_id"`
	TMDBID    string   `json:"tmdb_id"`
	DoubanID  string   `json:"douban_id"`
	Languages []string `json:"languages"`
	Season    int      `json:"season"`
	Episode   int      `json:"episode"`
}

// Candidate has stable source identity and source-declared/inferred metadata.
// DownloadURL may be an opaque provider marker; always pass it to Download.
// Unknown language/format are empty, except the explicit SubtitleCat Unknown label.
type Candidate struct {
	Provider          string `json:"provider"`
	ID                string `json:"id"`
	Title             string `json:"title"`
	Language          string `json:"language"`
	Format            string `json:"format"`
	DownloadURL       string `json:"download_url"`
	PageURL           string `json:"page_url,omitempty"`
	Season            int    `json:"season"`
	Episode           int    `json:"episode"`
	TranslationSource string `json:"translation_source,omitempty"`
}

// DownloadResult is bounded raw file/archive bytes, without automatic extraction.
type DownloadResult struct {
	Candidate Candidate `json:"candidate"`
	Filename  string    `json:"filename"`
	Content   []byte    `json:"content"`
}

// Source is the unified client contract consumed by plugin business services.
type Source interface {
	Search(context.Context, string, Query) ([]Candidate, error)
	Download(context.Context, Candidate) (DownloadResult, error)
}
