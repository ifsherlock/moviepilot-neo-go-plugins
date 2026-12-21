package online

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
)

type assrtSubtitle struct {
	ID         wireID          `json:"id"`
	NativeName string          `json:"native_name"`
	Title      string          `json:"title"`
	VideoName  string          `json:"videoname"`
	Filename   string          `json:"filename"`
	Desc       string          `json:"desc"`
	Lang       json.RawMessage `json:"lang"`
	Subtype    string          `json:"subtype"`
	URL        string          `json:"url"`
	Filelist   json.RawMessage `json:"filelist"`
}

func (c *Client) assrtAPI(ctx context.Context, endpoint string, params url.Values) ([]assrtSubtitle, error) {
	if c.cfg.ASSRT.APIKey == "" {
		return nil, sourceError(ASSRT, "API key", ErrConfiguration)
	}
	var payload struct {
		Status json.RawMessage `json:"status"`
		Sub    json.RawMessage `json:"sub"`
		Subs   json.RawMessage `json:"subs"`
	}
	headers := http.Header{"Authorization": []string{"Bearer " + c.cfg.ASSRT.APIKey}}
	if err := c.json(ctx, ASSRT, http.MethodGet, queryURL(c.cfg.ASSRT.APIURL+endpoint, params), headers, nil, &payload); err != nil {
		return nil, err
	}
	if string(payload.Status) != "0" && string(payload.Status) != `"0"` {
		return nil, sourceError(ASSRT, "API status", ErrProtocol)
	}
	raw := payload.Subs
	if len(payload.Sub) > 0 {
		if payload.Sub[0] == '[' {
			raw = payload.Sub
		} else {
			var nested struct {
				Subs json.RawMessage `json:"subs"`
				Sub  json.RawMessage `json:"sub"`
			}
			if err := json.Unmarshal(payload.Sub, &nested); err != nil {
				return nil, sourceError(ASSRT, "subtitle envelope", ErrProtocol)
			}
			raw = nested.Subs
			if len(raw) == 0 {
				raw = nested.Sub
			}
		}
	}
	if len(raw) == 0 || string(raw) == "null" {
		return nil, sourceError(ASSRT, "subtitle list", ErrProtocol)
	}
	var rows []assrtSubtitle
	if raw[0] == '{' {
		var row assrtSubtitle
		if err := json.Unmarshal(raw, &row); err != nil {
			return nil, sourceError(ASSRT, "subtitle entry", ErrProtocol)
		}
		rows = []assrtSubtitle{row}
	} else {
		if err := json.Unmarshal(raw, &rows); err != nil {
			return nil, sourceError(ASSRT, "subtitle list", ErrProtocol)
		}
	}
	return rows, nil
}

func (c *Client) searchASSRT(ctx context.Context, q Query) ([]Candidate, error) {
	if strings.TrimSpace(q.Keyword) == "" {
		return nil, sourceError(ASSRT, "keyword", ErrProtocol)
	}
	rows, err := c.assrtAPI(ctx, "/v1/sub/search", url.Values{"q": {q.Keyword}, "cnt": {"15"}, "pos": {"0"}, "is_file": {"1"}, "no_muxer": {"1"}, "filelist": {"1"}})
	if err != nil {
		return nil, err
	}
	results := make([]Candidate, 0, len(rows))
	for _, row := range rows {
		if row.ID == "" {
			return nil, sourceError(ASSRT, "subtitle ID", ErrProtocol)
		}
		title := first(row.NativeName, row.Title, row.VideoName, row.Filename, "ASSRT "+string(row.ID))
		lang := guessLanguage(title + " " + string(row.Lang) + " " + row.Desc)
		season, episode := seasonEpisode(title)
		results = append(results, Candidate{Provider: ASSRT, ID: string(row.ID), Title: title, Language: lang, Format: guessFormat(title + " " + row.Subtype + " " + row.Filename), DownloadURL: "assrt-api:" + string(row.ID), Season: season, Episode: episode})
	}
	return results, nil
}

func (c *Client) downloadASSRT(ctx context.Context, item Candidate) (DownloadResult, error) {
	if !digitsPattern.MatchString(item.ID) {
		return DownloadResult{}, sourceError(ASSRT, "subtitle ID", ErrProtocol)
	}
	rows, err := c.assrtAPI(ctx, "/v1/sub/detail", url.Values{"id": {item.ID}})
	if err != nil {
		return DownloadResult{}, err
	}
	if len(rows) == 0 {
		return DownloadResult{}, sourceError(ASSRT, "empty detail", ErrProtocol)
	}
	row := rows[0]
	link, name := row.URL, row.Filename
	if link == "" && len(row.Filelist) > 0 && string(row.Filelist) != "null" {
		type entry struct {
			URL  string `json:"url"`
			Name string `json:"f"`
		}
		var files []entry
		if row.Filelist[0] == '{' {
			var f entry
			if err := json.Unmarshal(row.Filelist, &f); err != nil {
				return DownloadResult{}, sourceError(ASSRT, "file list", ErrProtocol)
			}
			files = []entry{f}
		} else {
			if err := json.Unmarshal(row.Filelist, &files); err != nil {
				return DownloadResult{}, sourceError(ASSRT, "file list", ErrProtocol)
			}
		}
		for _, f := range files {
			if f.URL != "" {
				link, name = f.URL, first(name, f.Name)
				break
			}
		}
	}
	if link == "" {
		return DownloadResult{}, sourceError(ASSRT, "download URL", ErrProtocol)
	}
	return c.file(ctx, item, link, "", name, "")
}
