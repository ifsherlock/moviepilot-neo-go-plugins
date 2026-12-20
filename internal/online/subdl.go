package online

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type subdlEntry struct {
	ReleaseName string   `json:"release_name"`
	Releases    []string `json:"releases"`
	Name        string   `json:"name"`
	URL         string   `json:"url"`
	Language    string   `json:"language"`
	Lang        string   `json:"lang"`
	Format      string   `json:"format"`
	Season      wireInt  `json:"season"`
	Episode     wireInt  `json:"episode"`
}

type subdlRow struct {
	subdlEntry
	FullSeason   bool         `json:"full_season"`
	EpisodeFrom  wireInt      `json:"episode_from"`
	EpisodeEnd   wireInt      `json:"episode_end"`
	UnpackFiles  []subdlEntry `json:"unpack_files"`
	SubtitlePage string       `json:"subtitlePage"`
}

func (c *Client) tripSubDL(data []byte, wait time.Duration) time.Duration {
	var metadata struct {
		Retry int `json:"retryAfterSeconds"`
	}
	if json.Unmarshal(data, &metadata) == nil && metadata.Retry > 0 {
		wait = time.Duration(min(metadata.Retry, 86400)) * time.Second
	}
	if wait <= 0 {
		wait = 30 * time.Minute
	}
	if wait > 24*time.Hour {
		wait = 24 * time.Hour
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	until := time.Now().Add(wait)
	if until.After(c.subdlUntil) {
		c.subdlUntil = until
	}
	return time.Until(c.subdlUntil)
}

func (c *Client) checkSubDL() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if wait := time.Until(c.subdlUntil); wait > 0 {
		return &Error{Provider: SubDL, Operation: "quota cooldown", Reason: ErrRateLimited, RetryAfter: wait}
	}
	return nil
}

func (c *Client) searchSubDL(ctx context.Context, q Query) ([]Candidate, error) {
	if c.cfg.SubDL.APIKey == "" {
		return nil, sourceError(SubDL, "API key", ErrConfiguration)
	}
	if err := c.checkSubDL(); err != nil {
		return nil, err
	}
	if err := identityQuery(q); err != nil {
		return nil, sourceError(SubDL, "query identifiers", err)
	}
	mediaType := "movie"
	if q.MediaType == "tv" || q.Season > 0 || q.Episode > 0 {
		mediaType = "tv"
	}
	languages := "ZH,EN"
	if len(q.Languages) > 0 {
		languages = strings.Join(q.Languages, ",")
	}
	params := url.Values{"api_key": {c.cfg.SubDL.APIKey}, "type": {mediaType}, "languages": {languages}, "subs_per_page": {"30"}, "releases": {"1"}}
	switch {
	case q.IMDBID != "":
		params.Set("imdb_id", "tt"+strings.TrimPrefix(q.IMDBID, "tt"))
	case q.TMDBID != "":
		params.Set("tmdb_id", q.TMDBID)
	case strings.TrimSpace(q.Keyword) != "":
		title := strings.TrimSpace(q.Keyword)
		if loc := episodePattern.FindStringIndex(title); loc != nil {
			title = strings.TrimSpace(title[:loc[0]])
		}
		if title == "" {
			return nil, sourceError(SubDL, "film name", ErrProtocol)
		}
		params.Set("film_name", title)
	default:
		return nil, sourceError(SubDL, "query identity", ErrProtocol)
	}
	if q.Season > 0 {
		params.Set("season_number", strconv.Itoa(q.Season))
	}
	if q.Episode > 0 {
		params.Set("episode_number", strconv.Itoa(q.Episode))
	}
	var payload struct {
		Status    bool       `json:"status"`
		Error     string     `json:"error"`
		Message   string     `json:"message"`
		Retry     int        `json:"retryAfterSeconds"`
		Subtitles []subdlRow `json:"subtitles"`
		Results   []struct {
			Type   string `json:"type"`
			IMDBID string `json:"imdb_id"`
			TMDBID wireID `json:"tmdb_id"`
		} `json:"results"`
	}
	if err := c.json(ctx, SubDL, http.MethodGet, queryURL(c.cfg.SubDL.APIURL, params), nil, nil, &payload); err != nil {
		return nil, err
	}
	if !payload.Status {
		detail := strings.ToLower(payload.Error + " " + payload.Message)
		reason := ErrProtocol
		if strings.Contains(detail, "limit") || strings.Contains(detail, "quota") || strings.Contains(detail, "too many") {
			wait := c.tripSubDL(nil, time.Duration(max(0, min(payload.Retry, 86400)))*time.Second)
			return nil, &Error{Provider: SubDL, Operation: "API quota", Reason: ErrRateLimited, RetryAfter: wait}
		}
		for _, s := range []string{"api_key", "api key", "apikey", "unauthorized", "not_authorized", "forbidden", "authentication"} {
			if strings.Contains(detail, s) {
				reason = ErrAuthentication
				break
			}
		}
		return nil, sourceError(SubDL, "API status", reason)
	}
	if payload.Subtitles == nil {
		return nil, sourceError(SubDL, "subtitle list", ErrProtocol)
	}
	if len(payload.Results) > 0 {
		meta := payload.Results[0]
		if (meta.Type != "" && meta.Type != mediaType) || (q.IMDBID != "" && meta.IMDBID != "" && strings.TrimPrefix(q.IMDBID, "tt") != strings.TrimPrefix(meta.IMDBID, "tt")) || (q.TMDBID != "" && meta.TMDBID != "" && q.TMDBID != string(meta.TMDBID)) {
			return []Candidate{}, nil
		}
	}
	results := make([]Candidate, 0)
	seen := map[string]bool{}
	for _, row := range payload.Subtitles {
		entries := []subdlEntry{row.subdlEntry}
		if mediaType == "tv" {
			if len(row.UnpackFiles) > 0 {
				entries = row.UnpackFiles
			} else if row.FullSeason || row.EpisodeFrom.value != row.EpisodeEnd.value {
				continue
			}
		}
		for _, entry := range entries {
			candidate, ok, err := c.subdlCandidate(row, entry, q, mediaType)
			if err != nil {
				return nil, err
			}
			if ok && !seen[candidate.ID] {
				results = append(results, candidate)
				seen[candidate.ID] = true
			}
		}
	}
	return results, nil
}

func (c *Client) subdlCandidate(row subdlRow, entry subdlEntry, q Query, mediaType string) (Candidate, bool, error) {
	release := ""
	if len(entry.Releases) > 0 {
		release = entry.Releases[0]
	}
	title := first(entry.ReleaseName, release, entry.Name)
	if title == "" || entry.URL == "" {
		return Candidate{}, false, sourceError(SubDL, "subtitle entry", ErrProtocol)
	}
	raw, err := c.subdlURL(entry.URL)
	if err != nil {
		return Candidate{}, false, err
	}
	season, episode := seasonEpisode(title)
	fs, fe := seasonEpisode(entry.Name)
	if episode > 0 && fe > 0 && (season != fs || episode != fe) {
		return Candidate{}, false, nil
	}
	if fe > 0 {
		season, episode = fs, fe
	}
	if (entry.Season.set && season > 0 && entry.Season.value != season) || (entry.Episode.set && episode > 0 && entry.Episode.value != episode) {
		return Candidate{}, false, nil
	}
	if entry.Season.set {
		season = entry.Season.value
	}
	if entry.Episode.set {
		episode = entry.Episode.value
	}
	if mediaType == "tv" {
		if episode == 0 || (q.Season > 0 && season != q.Season) || (q.Episode > 0 && episode != q.Episode) {
			return Candidate{}, false, nil
		}
		if len(row.UnpackFiles) > 0 && row.Season.set && row.Season.value != season {
			return Candidate{}, false, nil
		}
	}
	language := first(entry.Lang, entry.Language, row.Lang, row.Language)
	item := Candidate{Provider: SubDL, ID: stableID(raw + "|" + language), Title: title, Language: language, Format: first(entry.Format, guessFormat(title+" "+raw)), DownloadURL: raw, Season: season, Episode: episode}
	return item, true, nil
}

func (c *Client) subdlURL(value string) (string, error) {
	raw, err := resolve(c.cfg.SubDL.DownloadBaseURL+"/", value)
	if err != nil || !sameOrigin(raw, c.cfg.SubDL.DownloadBaseURL) {
		return "", sourceError(SubDL, "download origin", ErrProtocol)
	}
	return raw, nil
}

func (c *Client) downloadSubDL(ctx context.Context, item Candidate) (DownloadResult, error) {
	if err := c.checkSubDL(); err != nil {
		return DownloadResult{}, err
	}
	raw, err := c.subdlURL(item.DownloadURL)
	if err != nil {
		return DownloadResult{}, err
	}
	return c.file(ctx, item, raw, "", "", c.cfg.SubDL.DownloadBaseURL)
}
