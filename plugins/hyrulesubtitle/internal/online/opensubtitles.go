package online

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

type openSubtitle struct {
	Attributes struct {
		Release  string `json:"release"`
		Language string `json:"language"`
		URL      string `json:"url"`
		Season   int    `json:"season_number"`
		Episode  int    `json:"episode_number"`
		Feature  struct {
			Title     string `json:"title"`
			MovieName string `json:"movie_name"`
			Name      string `json:"name"`
		} `json:"feature_details"`
		Files []struct {
			ID   wireID `json:"file_id"`
			Name string `json:"file_name"`
		} `json:"files"`
	} `json:"attributes"`
}

func (c *Client) openAPI(ctx context.Context, method, endpoint, token string, params url.Values, input, output any) error {
	if c.cfg.OpenSubtitles.APIKey == "" {
		return sourceError(OpenSubtitles, "API key", ErrConfiguration)
	}
	raw := c.cfg.OpenSubtitles.APIURL + endpoint
	if len(params) > 0 {
		raw = queryURL(raw, params)
	}
	headers := http.Header{"Api-Key": {c.cfg.OpenSubtitles.APIKey}}
	if token != "" {
		headers.Set("Authorization", "Bearer "+token)
	}
	return c.json(ctx, OpenSubtitles, method, raw, headers, input, output)
}

func (c *Client) searchOpenSubtitles(ctx context.Context, q Query) ([]Candidate, error) {
	if err := identityQuery(q); err != nil {
		return nil, sourceError(OpenSubtitles, "query identifiers", err)
	}
	languages := "zh-cn,zh-tw,ze,en,ja,ko"
	if len(q.Languages) > 0 {
		languages = strings.Join(q.Languages, ",")
	}
	params := url.Values{"languages": {languages}, "order_by": {"download_count"}, "order_direction": {"desc"}}
	switch {
	case q.TMDBID != "":
		params.Set("tmdb_id", q.TMDBID)
	case strings.TrimSpace(q.Keyword) != "":
		params.Set("query", q.Keyword)
	case q.IMDBID != "":
		params.Set("imdb_id", strings.TrimPrefix(q.IMDBID, "tt"))
	default:
		return nil, sourceError(OpenSubtitles, "query identity", ErrProtocol)
	}
	if q.Season > 0 {
		params.Set("season_number", strconv.Itoa(q.Season))
	}
	if q.Episode > 0 {
		params.Set("episode_number", strconv.Itoa(q.Episode))
	}
	if q.MediaType != "" {
		params.Set("type", q.MediaType)
	}
	var payload struct {
		Data   []openSubtitle `json:"data"`
		Status wireInt        `json:"status"`
	}
	if err := c.openAPI(ctx, http.MethodGet, "/subtitles", "", params, nil, &payload); err != nil {
		return nil, err
	}
	if payload.Data == nil || (payload.Status.set && payload.Status.value != 200) {
		return nil, sourceError(OpenSubtitles, "subtitle list", ErrProtocol)
	}
	results := make([]Candidate, 0, len(payload.Data))
	for _, row := range payload.Data {
		a := row.Attributes
		if len(a.Files) == 0 {
			return nil, sourceError(OpenSubtitles, "subtitle files", ErrProtocol)
		}
		for _, file := range a.Files {
			if file.ID == "" {
				return nil, sourceError(OpenSubtitles, "file ID", ErrProtocol)
			}
			title := first(a.Release, a.Feature.Title, a.Feature.MovieName, a.Feature.Name, file.Name, "OpenSubtitles "+string(file.ID))
			season, episode := seasonEpisode(title)
			if season == 0 {
				season = a.Season
			}
			if episode == 0 {
				episode = a.Episode
			}
			results = append(results, Candidate{Provider: OpenSubtitles, ID: string(file.ID), Title: title, Language: a.Language, Format: guessFormat(title + " " + file.Name), DownloadURL: "opensubtitles-api:" + string(file.ID), PageURL: a.URL, Season: season, Episode: episode})
		}
	}
	return results, nil
}

func (c *Client) openToken(ctx context.Context) (string, error) {
	select {
	case c.authGate <- struct{}{}:
	case <-ctx.Done():
		return "", ctx.Err()
	}
	defer func() { <-c.authGate }()
	if c.token != "" {
		return c.token, nil
	}
	cfg := c.cfg.OpenSubtitles
	if cfg.Username == "" || cfg.Password == "" {
		return "", sourceError(OpenSubtitles, "username/password", ErrConfiguration)
	}
	input := struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}{cfg.Username, cfg.Password}
	var payload struct {
		Token  string  `json:"token"`
		Status wireInt `json:"status"`
	}
	if err := c.openAPI(ctx, http.MethodPost, "/login", "", nil, input, &payload); err != nil {
		return "", err
	}
	if payload.Token == "" || (payload.Status.set && payload.Status.value != 200) {
		return "", sourceError(OpenSubtitles, "login token", ErrAuthentication)
	}
	c.token = payload.Token
	return c.token, nil
}

func (c *Client) downloadOpenSubtitles(ctx context.Context, item Candidate) (DownloadResult, error) {
	if !digitsPattern.MatchString(item.ID) {
		return DownloadResult{}, sourceError(OpenSubtitles, "file ID", ErrProtocol)
	}
	token, err := c.openToken(ctx)
	if err != nil {
		return DownloadResult{}, err
	}
	var payload struct {
		Link     string  `json:"link"`
		Name     string  `json:"file_name"`
		Filename string  `json:"filename"`
		Status   wireInt `json:"status"`
	}
	// The original client transmits file_id as its decimal string.
	err = c.openAPI(ctx, http.MethodPost, "/download", token, nil, map[string]string{"file_id": item.ID}, &payload)
	if err != nil {
		if errors.Is(err, ErrAuthentication) {
			select {
			case c.authGate <- struct{}{}:
				if c.token == token {
					c.token = ""
				}
				<-c.authGate
			case <-ctx.Done():
			}
		}
		return DownloadResult{}, err
	}
	if payload.Link == "" || (payload.Status.set && payload.Status.value != 200) {
		return DownloadResult{}, sourceError(OpenSubtitles, "download URL", ErrProtocol)
	}
	return c.file(ctx, item, payload.Link, "", first(payload.Name, payload.Filename), "")
}
