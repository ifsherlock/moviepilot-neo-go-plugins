package online

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
)

var episodePattern = regexp.MustCompile(`(?i)(?:\bS(\d{1,2})[ ._-]*E(\d{1,3})\b|\b(\d{1,2})x(\d{1,3})\b)`)
var seasonPattern = regexp.MustCompile(`(?i)\bS(\d{1,2})\b`)
var digitsPattern = regexp.MustCompile(`^\d+$`)

func seasonEpisode(text string) (int, int) {
	m := episodePattern.FindStringSubmatch(text)
	if len(m) > 0 {
		a, b := m[1], m[2]
		if a == "" {
			a, b = m[3], m[4]
		}
		season, _ := strconv.Atoi(a)
		episode, _ := strconv.Atoi(b)
		return season, episode
	}
	if m = seasonPattern.FindStringSubmatch(text); len(m) > 0 {
		s, _ := strconv.Atoi(m[1])
		return s, 0
	}
	return 0, 0
}

func guessFormat(text string) string {
	text = strings.ToLower(text)
	var found []string
	for _, ext := range []string{"ass", "srt", "ssa", "vtt", "sub", "sup", "idx", "smi", "sami", "ttml", "dfxp", "zip", "rar", "7z"} {
		if strings.Contains(text, "."+ext) {
			found = append(found, strings.ToUpper(ext))
		}
	}
	return strings.Join(found, " / ")
}

func guessLanguage(text string) string {
	text = strings.ToLower(text)
	chinese := strings.Contains(text, "中文") || strings.Contains(text, "简体") || strings.Contains(text, "繁体") || strings.Contains(text, "chinese") || strings.Contains(text, "chs") || strings.Contains(text, "cht")
	english := strings.Contains(text, "英文") || strings.Contains(text, "english") || strings.Contains(text, "eng")
	if strings.Contains(text, "中英") || strings.Contains(text, "简英") || (chinese && english) {
		return "中英双语"
	}
	if strings.Contains(text, "繁体") || strings.Contains(text, "cht") {
		return "繁体中文"
	}
	if chinese {
		return "简体中文"
	}
	if english {
		return "英文"
	}
	if strings.Contains(text, "日文") || strings.Contains(text, "japanese") {
		return "日文"
	}
	return ""
}

func stableID(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:16])
}

func first(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// wireID accepts the number-or-string identifiers used by the source APIs.
type wireID string

func (id *wireID) UnmarshalJSON(data []byte) error {
	if string(data) == "null" {
		*id = ""
		return nil
	}
	var s string
	if len(data) > 0 && data[0] == '"' {
		if err := json.Unmarshal(data, &s); err != nil {
			return err
		}
	} else {
		s = string(data)
		if !digitsPattern.MatchString(s) {
			return ErrProtocol
		}
	}
	*id = wireID(s)
	return nil
}

// wireInt records absence separately from the valid season number zero.
type wireInt struct {
	value int
	set   bool
}

func (n *wireInt) UnmarshalJSON(data []byte) error {
	if string(data) == "null" {
		return nil
	}
	var id wireID
	if err := json.Unmarshal(data, &id); err != nil {
		return err
	}
	value, err := strconv.Atoi(string(id))
	if err != nil || value < 0 {
		return ErrProtocol
	}
	n.value, n.set = value, true
	return nil
}

func identityQuery(q Query) error {
	if q.TMDBID != "" && !digitsPattern.MatchString(q.TMDBID) {
		return ErrProtocol
	}
	if q.DoubanID != "" && !digitsPattern.MatchString(q.DoubanID) {
		return ErrProtocol
	}
	if q.IMDBID != "" && !digitsPattern.MatchString(strings.TrimPrefix(q.IMDBID, "tt")) {
		return ErrProtocol
	}
	return nil
}
