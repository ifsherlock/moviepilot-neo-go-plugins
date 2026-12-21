package online

import (
	"encoding/json"
	"errors"
	"html"
	"regexp"
	"strings"
)

var errNoDownloadLink = sourceError(SubHD, "missing download URL", ErrProtocol)
var relativeDownload = regexp.MustCompile(`(?i)^(?:download/|down/|api/)|\.(?:zip|rar|7z|srt|ass|ssa|sub|vtt)(?:$|[?#])`)

// These are the structured URL/envelope fields recognized by the old provider.
// Looking through alternative fields never initiates a speculative HTTP request.
func subhdDownloadLink(payload map[string]json.RawMessage, depth int) (string, error) {
	if depth > 8 {
		return "", sourceError(SubHD, "nested download response", ErrProtocol)
	}
	for _, key := range []string{"url", "download_url", "downloadUrl", "down_url", "downUrl", "file_url", "fileUrl", "link", "href", "path", "location", "redirect", "data", "result", "sub", "subtitle", "file", "download", "resource"} {
		value, err := subhdLinkValue(payload[key], depth+1)
		if err == nil {
			return value, nil
		}
		if !errors.Is(err, errNoDownloadLink) {
			return "", err
		}
	}
	return "", errNoDownloadLink
}

func subhdLinkValue(raw json.RawMessage, depth int) (string, error) {
	if depth > 8 {
		return "", sourceError(SubHD, "nested download response", ErrProtocol)
	}
	if len(raw) == 0 || string(raw) == "null" {
		return "", errNoDownloadLink
	}
	switch raw[0] {
	case '"':
		var value string
		if err := json.Unmarshal(raw, &value); err != nil {
			return "", sourceError(SubHD, "download field", ErrProtocol)
		}
		value = html.UnescapeString(strings.TrimSpace(value))
		if value == "" {
			return "", errNoDownloadLink
		}
		if value[0] == '{' || value[0] == '[' {
			return subhdLinkValue(json.RawMessage(value), depth+1)
		}
		if strings.HasPrefix(value, "http://") || strings.HasPrefix(value, "https://") || strings.HasPrefix(value, "/") {
			return value, nil
		}
		if strings.Contains(value, "<a") {
			root, err := parseHTML(value)
			if err != nil {
				return "", sourceError(SubHD, "download link HTML", err)
			}
			for _, node := range root.find("a") {
				href := node.attrs["href"]
				if relativeDownload.MatchString(href) {
					return href, nil
				}
			}
		}
		if relativeDownload.MatchString(value) && !strings.ContainsAny(value, " \t\r\n<>") {
			return value, nil
		}
	case '{':
		var nested map[string]json.RawMessage
		if err := json.Unmarshal(raw, &nested); err != nil {
			return "", sourceError(SubHD, "download object", ErrProtocol)
		}
		return subhdDownloadLink(nested, depth+1)
	case '[':
		var entries []json.RawMessage
		if err := json.Unmarshal(raw, &entries); err != nil {
			return "", sourceError(SubHD, "download array", ErrProtocol)
		}
		for _, entry := range entries {
			value, err := subhdLinkValue(entry, depth+1)
			if err == nil {
				return value, nil
			}
			if !errors.Is(err, errNoDownloadLink) {
				return "", err
			}
		}
	}
	return "", errNoDownloadLink
}
