package subtitle

import (
	"fmt"
	"path"
	"strings"
)

// Options controls text preparation. Empty fields preserve the source format.
// Language is an explicit suffix override; bitmaps always retain their bytes.
type Options struct {
	Encoding     string  `json:"encoding"`
	Language     string  `json:"language"`
	Simplify     bool    `json:"simplify"`
	TargetFormat Format  `json:"target_format"`
	FPS          float64 `json:"fps"`
}

// Asset is ready for the host writer. Name is a basename, OriginalName retains
// a ZIP member's validated path, and ArchiveIndex disambiguates duplicate names.
// ArchiveIndex is -1 for a directly uploaded file. Zero season/episode is unknown.
type Asset struct {
	Name, OriginalName string
	Format             Format
	Language           Language
	Content            []byte
	Season, Episode    int
	Episodes           []int
	Bitmap             bool
	Encoding           string
	ArchiveIndex       int
}

// Prepare validates and normalizes a subtitle without touching the filesystem.
func Prepare(name string, data []byte, opts Options) (Asset, error) {
	info, err := Classify(name, data)
	if err != nil {
		return Asset{}, err
	}
	base := portableBase(name)
	if err = validateBase(base); err != nil {
		return Asset{}, err
	}
	if len(data) == 0 {
		return Asset{}, fmt.Errorf("%w: empty input", ErrInvalidContent)
	}
	a := Asset{Name: base, OriginalName: name, Format: info.Format, Bitmap: info.Bitmap, ArchiveIndex: -1}
	episode := DetectEpisode(name)
	a.Season = episode.Season
	a.Episode = episode.Episode
	a.Episodes = episode.Episodes
	if opts.Language != "" {
		suffix, e := NormalizeLanguage(opts.Language)
		if e != nil {
			return Asset{}, e
		}
		a.Language = languageFor(suffix, "explicit")
	}
	if info.Bitmap {
		if opts.TargetFormat != "" && opts.TargetFormat != info.Format {
			return Asset{}, ErrBitmapSubtitle
		}
		a.Content = append([]byte(nil), data...)
		if a.Language.Suffix == "" {
			a.Language = DetectLanguage(name, nil)
		}
		a.Name = strings.TrimSuffix(base, path.Ext(base)) + info.Format.Extension()
		return a, nil
	}
	decoded, err := Decode(data, DecodeOptions{Encoding: opts.Encoding})
	if err != nil {
		return Asset{}, err
	}
	a.Encoding = decoded.Encoding
	doc, err := ParseWithOptions(name, []byte(decoded.Text), ParseOptions{Encoding: "utf-8", FPS: opts.FPS})
	if err != nil {
		return Asset{}, err
	}
	if opts.Simplify {
		doc = doc.Simplify()
	}
	target := opts.TargetFormat
	if target == "" {
		target = info.Format
	}
	a.Content, err = doc.Encode(target)
	if err != nil {
		return Asset{}, err
	}
	a.Format = target
	if a.Language.Suffix == "" {
		a.Language = DetectLanguage(strings.TrimSuffix(name, path.Ext(name))+a.Format.Extension(), a.Content)
	}
	if opts.Simplify && a.Language.Chinese && !a.Language.Bilingual && opts.Language == "" {
		a.Language = languageFor("chs", "simplified")
	}
	a.Name = strings.TrimSuffix(base, path.Ext(base)) + a.Format.Extension()
	if err = validateBase(a.Name); err != nil {
		return Asset{}, err
	}
	return a, nil
}
