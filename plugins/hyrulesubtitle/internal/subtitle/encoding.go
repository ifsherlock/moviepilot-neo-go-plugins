package subtitle

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"golang.org/x/text/encoding/htmlindex"
)

// DecodeOptions gives an authoritative encoding and an optional byte ceiling.
// Empty or auto Encoding enables BOM/declaration/UTF detection, then legacy decoding.
type DecodeOptions struct {
	Encoding string
	MaxBytes int64
}

// DecodedText reports the chosen encoding and the evidence used to select it.
type DecodedText struct {
	Text     string
	Encoding string
	Evidence string
}

var declarationRE = regexp.MustCompile(`(?i)(?:charset|encoding)\s*=\s*["']?([a-z0-9_-]+)`)

// Decode rejects binary/control data rather than silently replacing bad bytes.
func Decode(raw []byte, opts DecodeOptions) (DecodedText, error) {
	limit := opts.MaxBytes
	if limit == 0 {
		limit = 20 << 20
	}
	if limit < 0 || int64(len(raw)) > limit {
		return DecodedText{}, ErrResourceLimit
	}
	if len(raw) == 0 {
		return DecodedText{}, fmt.Errorf("%w: empty input", ErrInvalidContent)
	}
	bom, skip := byteOrderMark(raw)
	label := normalizeEncoding(opts.Encoding)
	evidence := "explicit"
	if label != "" && bom != "" && label != bom && !(label == "utf-16" && strings.HasPrefix(bom, "utf-16")) {
		return DecodedText{}, fmt.Errorf("%w: encoding conflicts with BOM", ErrInvalidContent)
	}
	if bom != "" {
		label = bom
		evidence = "bom"
		raw = raw[skip:]
	}
	if label == "" {
		head := raw
		if len(head) > 4096 {
			head = head[:4096]
		}
		if m := declarationRE.FindSubmatch(head); len(m) > 0 {
			label = normalizeEncoding(string(m[1]))
			evidence = "declaration"
		}
	}
	if label != "" {
		text, err := decodeWith(raw, label)
		if err != nil {
			return DecodedText{}, err
		}
		return checkedText(text, label, evidence)
	}
	if utf8.Valid(raw) && !bytes.Contains(raw, []byte{0}) {
		return checkedText(string(raw), "utf-8", "utf8")
	}
	if label = guessUTF16(raw); label != "" {
		text, err := decodeWith(raw, label)
		if err == nil {
			return checkedText(text, label, "zero-pattern")
		}
	}
	best := DecodedText{}
	score := -1.0
	for _, candidate := range []string{"gb18030", "big5", "shift_jis", "euc-kr"} {
		text, err := decodeWith(raw, candidate)
		if err != nil {
			continue
		}
		decoded, err := checkedText(text, candidate, "heuristic")
		if err != nil {
			continue
		}
		rank := legacyTextScore(text)
		if rank > score {
			best = decoded
			score = rank
		}
	}
	if score < 0 {
		return DecodedText{}, fmt.Errorf("%w: specify Encoding for this file", ErrUnknownEncoding)
	}
	return best, nil
}

// NormalizeUTF8 encodes a text subtitle as UTF-8 without a BOM; bitmaps are rejected.
func NormalizeUTF8(name string, raw []byte, opts DecodeOptions) ([]byte, error) {
	info, err := Classify(name, raw)
	if err != nil {
		return nil, err
	}
	if info.Bitmap {
		return nil, ErrBitmapSubtitle
	}
	decoded, err := Decode(raw, opts)
	if err != nil {
		return nil, err
	}
	return []byte(decoded.Text), nil
}

func checkedText(text, label, evidence string) (DecodedText, error) {
	if !utf8.ValidString(text) {
		return DecodedText{}, ErrInvalidContent
	}
	for _, r := range text {
		if r == utf8.RuneError || (unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t' && r != '\f') {
			return DecodedText{}, fmt.Errorf("%w: invalid text codepoint", ErrInvalidContent)
		}
	}
	if strings.TrimSpace(text) == "" {
		return DecodedText{}, fmt.Errorf("%w: blank input", ErrInvalidContent)
	}
	return DecodedText{text, label, evidence}, nil
}

func normalizeEncoding(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.ReplaceAll(s, "_", "-")
	switch s {
	case "auto":
		return ""
	case "utf8":
		return "utf-8"
	case "utf16le", "utf-16-le":
		return "utf-16le"
	case "utf16be", "utf-16-be":
		return "utf-16be"
	case "utf32le":
		return "utf-32le"
	case "utf32be":
		return "utf-32be"
	case "gbk", "gb2312", "cp936":
		return "gb18030"
	case "big-5", "cp950":
		return "big5"
	case "shift-jis":
		return "shift_jis"
	}
	return s
}

func byteOrderMark(b []byte) (string, int) {
	for _, m := range []struct {
		sig   []byte
		label string
	}{{[]byte{0xff, 0xfe, 0, 0}, "utf-32le"}, {[]byte{0, 0, 0xfe, 0xff}, "utf-32be"}, {[]byte{0xef, 0xbb, 0xbf}, "utf-8"}, {[]byte{0xff, 0xfe}, "utf-16le"}, {[]byte{0xfe, 0xff}, "utf-16be"}} {
		if bytes.HasPrefix(b, m.sig) {
			return m.label, len(m.sig)
		}
	}
	return "", 0
}

func decodeWith(raw []byte, label string) (string, error) {
	switch label {
	case "utf-8":
		if !utf8.Valid(raw) {
			return "", ErrInvalidContent
		}
		return string(raw), nil
	case "utf-16le", "utf-16be":
		if len(raw)%2 != 0 {
			return "", ErrInvalidContent
		}
		var order binary.ByteOrder = binary.LittleEndian
		if label == "utf-16be" {
			order = binary.BigEndian
		}
		units := make([]uint16, len(raw)/2)
		for i := range units {
			units[i] = order.Uint16(raw[i*2:])
		}
		for i := 0; i < len(units); i++ {
			if units[i] >= 0xd800 && units[i] <= 0xdbff {
				if i+1 >= len(units) || units[i+1] < 0xdc00 || units[i+1] > 0xdfff {
					return "", ErrInvalidContent
				}
				i++
			} else if units[i] >= 0xdc00 && units[i] <= 0xdfff {
				return "", ErrInvalidContent
			}
		}
		return string(utf16.Decode(units)), nil
	case "utf-32le", "utf-32be":
		if len(raw)%4 != 0 {
			return "", ErrInvalidContent
		}
		var order binary.ByteOrder = binary.LittleEndian
		if label == "utf-32be" {
			order = binary.BigEndian
		}
		out := make([]rune, 0, len(raw)/4)
		for i := 0; i < len(raw); i += 4 {
			r := rune(order.Uint32(raw[i:]))
			if !utf8.ValidRune(r) {
				return "", ErrInvalidContent
			}
			out = append(out, r)
		}
		return string(out), nil
	case "utf-16":
		return "", fmt.Errorf("%w: utf-16 needs BOM or byte order", ErrUnknownEncoding)
	}
	enc, err := htmlindex.Get(label)
	if err != nil {
		return "", fmt.Errorf("%w: %s", ErrUnknownEncoding, label)
	}
	decoded, err := enc.NewDecoder().Bytes(raw)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrInvalidContent, err)
	}
	return string(decoded), nil
}

func guessUTF16(raw []byte) string {
	if len(raw) < 4 || len(raw)%2 != 0 {
		return ""
	}
	even, odd := 0, 0
	for i, b := range raw {
		if b == 0 {
			if i%2 == 0 {
				even++
			} else {
				odd++
			}
		}
	}
	if odd > len(raw)/6 && even == 0 {
		return "utf-16le"
	}
	if even > len(raw)/6 && odd == 0 {
		return "utf-16be"
	}
	return ""
}

func legacyTextScore(text string) float64 {
	common := "的一是不了在人有我他这這个個们們中来來上大为為和国國地到以说說时時要就出会會可也你对對生能而子那得于於着著下自之年过過发發后後作里裡用道行所然家种種事成方多经經么麼去法学學如都同现現当當没沒动動面起看定天分还還进進好小部其些主样樣理心她本前开開但因只从從想实實日军軍者意无無力它与與长長把机機十民第公此已工使情明性知全三又关關点點正业業外将將两兩高间間由问問很最重并並物手应應战戰向头頭文体體字幕测试測試繁简簡爱愛欢歡龙龍台臺湾灣学习習欢迎歡迎"
	score, total := 0.0, 0
	for _, r := range text {
		if r < 128 {
			continue
		}
		total++
		switch {
		case strings.ContainsRune(common, r):
			score += 5
		case unicode.In(r, unicode.Han):
			score += 0.5
		case unicode.In(r, unicode.Hiragana, unicode.Katakana, unicode.Hangul):
			score += 1
		case unicode.IsLetter(r):
			score += 0.2
		case unicode.IsPunct(r) || unicode.IsSpace(r):
			score += 0.4
		default:
			score -= 1
		}
	}
	if total == 0 {
		return 0
	}
	return score / float64(total)
}
