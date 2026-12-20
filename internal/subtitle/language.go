package subtitle

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"
)

// Language records a canonical filename suffix and how it was obtained.
type Language struct {
	Suffix, Label, Evidence string
	Chinese, Bilingual      bool
}

var languageAliases = map[string]string{
	"chi": "chi", "zho": "chi", "zh": "chi", "chinese": "chi", "中文": "chi",
	"chs": "chs", "sc": "chs", "zh-cn": "chs", "zh-hans": "chs", "简体": "chs", "简中": "chs", "簡體": "chs",
	"cht": "cht", "tc": "cht", "zh-tw": "cht", "zh-hant": "cht", "繁体": "cht", "繁體": "cht", "繁中": "cht",
	"en": "eng", "eng": "eng", "english": "eng", "英文": "eng",
	"jp": "jpn", "ja": "jpn", "jpn": "jpn", "japanese": "jpn", "日语": "jpn", "日語": "jpn",
	"kr": "kor", "ko": "kor", "kor": "kor", "korean": "kor", "韩语": "kor", "韓語": "kor",
	"fr": "fre", "fra": "fre", "fre": "fre", "de": "ger", "deu": "ger", "ger": "ger",
	"es": "spa", "spa": "spa", "ru": "rus", "rus": "rus", "it": "ita", "ita": "ita",
	"pt": "por", "por": "por", "ar": "ara", "ara": "ara", "th": "tha", "tha": "tha",
	"vi": "vie", "vie": "vie", "und": "und",
}

// NormalizeLanguage validates suffixes. Chinese bilingual suffixes use the
// original plugin contract: chi&eng, chi&jp and chi&kr.
func NormalizeLanguage(s string) (string, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	switch s {
	case "双语", "雙語", "中英", "简英", "繁英":
		return "chi&eng", nil
	case "中日":
		return "chi&jp", nil
	case "中韩", "中韓":
		return "chi&kr", nil
	}
	parts := strings.Split(strings.ReplaceAll(s, "+", "&"), "&")
	if len(parts) == 1 {
		if v, ok := languageAliases[s]; ok {
			return v, nil
		}
	}
	if len(parts) == 2 {
		a, oka := languageAliases[parts[0]]
		b, okb := languageAliases[parts[1]]
		if oka && okb {
			if isChinese(b) {
				a, b = b, a
			}
			if isChinese(a) {
				switch b {
				case "eng":
					return "chi&eng", nil
				case "jpn":
					return "chi&jp", nil
				case "kor":
					return "chi&kr", nil
				}
			}
		}
	}
	return "", fmt.Errorf("%w: %q", ErrInvalidLanguage, s)
}

var nameLanguageRE = regexp.MustCompile(`(?i)(?:^|[. _\[\](){}-])(zh-hans|zh-hant|zh-cn|zh-tw|chi[&+]eng|chi[&+]jp|chi[&+]kr|chs[&+]eng|cht[&+]eng|中英|中日|中韩|中韓|简英|繁英|简体|簡體|繁体|繁體|简中|繁中|中文|chs|cht|chi|zho|zh|eng|en|english|jpn|jp|ja|kor|kr|ko|fre|fra|ger|deu|spa|rus|ita|por|ara|tha|vie)(?:$|[. _\[\](){}-])`)

// DetectLanguage prefers explicit filename tags, then counts dialogue scripts.
// It never decodes bitmap bytes. Unknown content returns suffix und.
func DetectLanguage(name string, data []byte) Language {
	if m := nameLanguageRE.FindStringSubmatch(portableBase(name)); m != nil {
		if s, err := NormalizeLanguage(m[1]); err == nil {
			return languageFor(s, "filename")
		}
	}
	info, err := Classify(name, data)
	if err != nil || info.Bitmap || len(data) == 0 {
		return languageFor("und", "unknown")
	}
	var dialogue strings.Builder
	if d, e := Parse(name, data); e == nil {
		for _, c := range d.Cues {
			dialogue.WriteString(plainDialogue(c.Text, d.Format))
			dialogue.WriteByte('\n')
		}
	} else {
		return languageFor("und", "unknown")
	}
	text := dialogue.String()
	han, kana, hangul, latin, trad := 0, 0, 0, 0, 0
	for _, r := range text {
		switch {
		case unicode.In(r, unicode.Hiragana, unicode.Katakana):
			kana++
		case unicode.In(r, unicode.Hangul):
			hangul++
		case unicode.In(r, unicode.Han):
			han++
			if strings.ContainsRune("體國學習愛歡龍臺灣這個們來為說時會對於著過發後裡種經麼現當沒動還進樣開從實無與長機關點業將兩間問並應戰頭簡測試語轉聲聽見讓歡觀萬樂書貓嗎麼", r) {
				trad++
			}
		case unicode.In(r, unicode.Latin):
			latin++
		}
	}
	suffix := "und"
	switch {
	case han > 0 && kana > 0:
		// Japanese naturally includes kanji; require a separate Chinese line.
		suffix = "jpn"
		for _, line := range strings.Split(text, "\n") {
			if hasHanWithoutKana(line) {
				suffix = "chi&jp"
				break
			}
		}
	case han > 0 && hangul > 0:
		suffix = "chi&kr"
	case han > 0 && latin >= 4:
		suffix = "chi&eng"
	case han > 0:
		if trad > 0 {
			suffix = "cht"
		} else {
			suffix = "chs"
		}
	case kana > 0:
		suffix = "jpn"
	case hangul > 0:
		suffix = "kor"
	case latin > 0:
		suffix = "eng"
	}
	return languageFor(suffix, "content")
}

func hasHanWithoutKana(s string) bool {
	han := false
	for _, r := range s {
		if unicode.In(r, unicode.Hiragana, unicode.Katakana) {
			return false
		}
		if unicode.In(r, unicode.Han) {
			han = true
		}
	}
	return han
}
func isChinese(s string) bool { return s == "chi" || s == "chs" || s == "cht" }
func languageFor(s, e string) Language {
	labels := map[string]string{"chi": "中文", "chs": "简体中文", "cht": "繁体中文", "eng": "英语", "jpn": "日语", "kor": "韩语", "chi&eng": "中英双语", "chi&jp": "中日双语", "chi&kr": "中韩双语", "und": "未知"}
	label := labels[s]
	if label == "" {
		label = s
	}
	return Language{Suffix: s, Label: label, Evidence: e, Chinese: isChinese(s) || strings.HasPrefix(s, "chi&"), Bilingual: strings.Contains(s, "&")}
}
