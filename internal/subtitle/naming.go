package subtitle

import (
	"fmt"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"
)

// BuildName creates a basename such as Movie.chs.default.srt. Existing subtitle
// language/default suffixes are replaced, so repeated calls do not duplicate them.
func BuildName(videoName, language string, format Format, markDefault bool) (string, error) {
	if format.Extension() == "" {
		return "", ErrUnsupportedFormat
	}
	suffix, err := NormalizeLanguage(language)
	if err != nil {
		return "", err
	}
	base := portableBase(videoName)
	if err = validateBase(base); err != nil {
		return "", err
	}
	ext := strings.ToLower(path.Ext(base))
	mediaExtensions := ".mkv .mp4 .avi .mov .wmv .flv .ts .m2ts .m4v .webm .iso .mpg .mpeg .vob .strm"
	if SupportedExtension(base) || strings.Contains(" "+mediaExtensions+" ", " "+ext+" ") {
		base = strings.TrimSuffix(base, path.Ext(base))
	}
	for {
		tail := strings.TrimPrefix(path.Ext(base), ".")
		if strings.EqualFold(tail, "default") {
			base = strings.TrimSuffix(base, path.Ext(base))
			continue
		}
		if _, e := NormalizeLanguage(tail); e == nil {
			base = strings.TrimSuffix(base, path.Ext(base))
			continue
		}
		break
	}
	if err = validateBase(base); err != nil {
		return "", err
	}
	result := base + "." + suffix
	if markDefault {
		result += ".default"
	}
	result += format.Extension()
	if err = validateBase(result); err != nil {
		return "", err
	}
	return result, nil
}

func validateBase(name string) error {
	if name == "" || name == "." || name == ".." || strings.HasSuffix(name, ".") || strings.HasSuffix(name, " ") || len(name) > 255 || !utf8.ValidString(name) {
		return fmt.Errorf("%w: invalid basename", ErrUnsafePath)
	}
	for _, r := range name {
		if unicode.IsControl(r) || strings.ContainsRune(`<>:"/\|?*`, r) {
			return fmt.Errorf("%w: invalid filename character", ErrUnsafePath)
		}
	}
	stem := strings.ToUpper(strings.SplitN(name, ".", 2)[0])
	if stem == "CON" || stem == "PRN" || stem == "AUX" || stem == "NUL" || len(stem) == 4 && (strings.HasPrefix(stem, "COM") || strings.HasPrefix(stem, "LPT")) && stem[3] >= '0' && stem[3] <= '9' {
		return fmt.Errorf("%w: reserved basename", ErrUnsafePath)
	}
	return nil
}
