package online

import (
	"context"
	"net/url"
	"path"
	"regexp"
	"strings"
	"time"
)

var catPath = regexp.MustCompile(`^/subs/\d+/[^/]+$`)
var originalLanguage = regexp.MustCompile(`(?i)\(\s*translated from\s+([^()]+)\)`)
var catOriginalCall = regexp.MustCompile(`^\s*translate_from_server_folder\('[^']+',\s*'([^']+-orig\.srt)',\s*'(/subs/\d+/)'\);?\s*$`)

func (c *Client) catURL(value, base, suffix string) (string, error) {
	raw, err := resolve(base, value)
	if err != nil {
		return "", sourceError(SubtitleCat, "URL", err)
	}
	u, _ := parseHTTP(raw)
	if !sameOrigin(raw, c.cfg.SubtitleCat.BaseURL) || u.RawQuery != "" || u.Fragment != "" || !catPath.MatchString(u.Path) || !strings.HasSuffix(u.Path, suffix) || strings.Contains(u.Path, "\\") {
		return "", sourceError(SubtitleCat, "subtitle URL", ErrProtocol)
	}
	for _, segment := range strings.Split(u.Path, "/") {
		if segment == "." || segment == ".." {
			return "", sourceError(SubtitleCat, "subtitle path", ErrProtocol)
		}
	}
	return raw, nil
}

func (c *Client) searchSubtitleCat(ctx context.Context, q Query) ([]Candidate, error) {
	if strings.TrimSpace(q.Keyword) == "" {
		return nil, sourceError(SubtitleCat, "keyword", ErrProtocol)
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	base := c.cfg.SubtitleCat.BaseURL
	page, err := c.page(ctx, SubtitleCat, queryURL(base+"/index.php", url.Values{"search": {q.Keyword}}), base)
	if err != nil {
		return nil, err
	}
	root, err := parseHTML(page)
	if err != nil {
		return nil, sourceError(SubtitleCat, "search HTML", err)
	}
	var table *htmlNode
	for _, node := range root.find("table") {
		if node.hasClass("sub-table") {
			table = node
			break
		}
	}
	if table == nil {
		return nil, sourceError(SubtitleCat, "search table", ErrProtocol)
	}
	results := make([]Candidate, 0)
	seen := map[string]bool{}
	for _, row := range table.find("tr") {
		cells := row.find("td")
		if len(cells) == 0 {
			continue
		}
		links := cells[0].find("a")
		if len(links) == 0 {
			return nil, sourceError(SubtitleCat, "first table cell", ErrProtocol)
		}
		link := links[0]
		raw, err := c.catURL(link.attrs["href"], base+"/", ".html")
		if err != nil {
			return nil, err
		}
		title := link.content()
		if title == "" {
			return nil, sourceError(SubtitleCat, "subtitle title", ErrProtocol)
		}
		if seen[raw] {
			continue
		}
		seen[raw] = true
		season, episode := seasonEpisode(title)
		if q.MediaType == "tv" || q.Season > 0 || q.Episode > 0 {
			if episode == 0 || (q.Season > 0 && q.Season != season) || (q.Episode > 0 && q.Episode != episode) {
				continue
			}
		}
		language := "Unknown"
		if match := originalLanguage.FindStringSubmatch(cells[0].content()); len(match) > 0 {
			language = strings.TrimSpace(match[1])
		}
		results = append(results, Candidate{Provider: SubtitleCat, ID: stableID(raw + "|original"), Title: title, Language: language, Format: "SRT", PageURL: raw, DownloadURL: "subtitlecat-original:" + raw, Season: season, Episode: episode, TranslationSource: "original_upload"})
		if len(results) >= 20 {
			break
		}
	}
	if c.cfg.SubtitleCat.IncludeTranslations {
		for _, item := range results[:min(4, len(results))] {
			links, err := c.catDetail(ctx, item.PageURL)
			if err != nil {
				return nil, err
			}
			for _, code := range []string{"zh-CN", "zh-TW"} {
				if links.translations[code] == "" {
					continue
				}
				if _, err := c.catTranslation(links.translations[code], item.PageURL, code); err != nil {
					return nil, err
				}
				translated := item
				translated.ID = stableID(item.PageURL + "|" + code)
				translated.Language = code
				translated.TranslationSource = "site_translation"
				translated.DownloadURL = "subtitlecat-" + code + ":" + item.PageURL
				results = append(results, translated)
			}
		}
	}
	return results, nil
}

type catLinks struct {
	originals    []string
	translations map[string]string
}

func (c *Client) catDetail(ctx context.Context, raw string) (catLinks, error) {
	page, err := c.page(ctx, SubtitleCat, raw, c.cfg.SubtitleCat.BaseURL)
	if err != nil {
		return catLinks{}, err
	}
	root, err := parseHTML(page)
	if err != nil {
		return catLinks{}, sourceError(SubtitleCat, "detail HTML", err)
	}
	links := catLinks{translations: map[string]string{}}
	for _, node := range root.find("a") {
		href := node.attrs["href"]
		if strings.HasPrefix(node.attrs["id"], "download_") {
			links.translations[strings.TrimPrefix(node.attrs["id"], "download_")] = href
		}
		if strings.HasSuffix(href, "-orig.srt") {
			links.originals = append(links.originals, href)
		}
		if match := catOriginalCall.FindStringSubmatch(node.attrs["onclick"]); len(match) > 0 {
			links.originals = append(links.originals, match[2]+match[1])
		}
	}
	if len(links.originals) == 0 && len(links.translations) == 0 {
		return catLinks{}, sourceError(SubtitleCat, "detail download links", ErrProtocol)
	}
	return links, nil
}

func (c *Client) catTranslation(value, pageURL, code string) (string, error) {
	raw, err := c.catURL(value, pageURL, "-"+code+".srt")
	if err != nil {
		return "", err
	}
	u, _ := parseHTTP(raw)
	p, _ := parseHTTP(pageURL)
	if path.Base(u.Path) != strings.TrimSuffix(path.Base(p.Path), ".html")+"-"+code+".srt" {
		return "", sourceError(SubtitleCat, "translation filename", ErrProtocol)
	}
	return raw, nil
}

func (c *Client) downloadSubtitleCat(ctx context.Context, item Candidate) (DownloadResult, error) {
	pageURL, err := c.catURL(item.PageURL, c.cfg.SubtitleCat.BaseURL, ".html")
	if err != nil {
		return DownloadResult{}, err
	}
	marker, markerPage, ok := strings.Cut(item.DownloadURL, ":")
	if !ok || markerPage != pageURL {
		return DownloadResult{}, sourceError(SubtitleCat, "download marker", ErrProtocol)
	}
	code := ""
	switch marker {
	case "subtitlecat-original":
	case "subtitlecat-zh-CN", "subtitlecat-zh-TW":
		if !c.cfg.SubtitleCat.IncludeTranslations {
			return DownloadResult{}, sourceError(SubtitleCat, "translations disabled", ErrConfiguration)
		}
		code = strings.TrimPrefix(marker, "subtitlecat-")
	default:
		return DownloadResult{}, sourceError(SubtitleCat, "language marker", ErrProtocol)
	}
	links, err := c.catDetail(ctx, pageURL)
	if err != nil {
		return DownloadResult{}, err
	}
	raw := ""
	if code == "" {
		expected := strings.TrimSuffix(pageURL, ".html") + "-orig.srt"
		for _, value := range links.originals {
			link, err := c.catURL(value, pageURL, "-orig.srt")
			if err != nil {
				return DownloadResult{}, err
			}
			if link == expected {
				raw = link
				break
			}
		}
		if raw == "" {
			return DownloadResult{}, sourceError(SubtitleCat, "original address not confirmed", ErrProtocol)
		}
	} else {
		raw, err = c.catTranslation(links.translations[code], pageURL, code)
		if err != nil {
			return DownloadResult{}, err
		}
	}
	return c.file(ctx, item, raw, pageURL, "", c.cfg.SubtitleCat.BaseURL)
}
