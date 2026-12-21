package archiveio

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/subtitle"
)

// Components must remain safe on both the host and a Windows download client.
func safeComponent(name string) error {
	if name == "" || name == "." || name == ".." || len(name) > 255 || !utf8.ValidString(name) || strings.HasSuffix(name, ".") || strings.HasSuffix(name, " ") {
		return subtitle.ErrUnsafePath
	}
	for _, r := range name {
		if unicode.IsControl(r) || strings.ContainsRune("<>:\"/\\|?*", r) {
			return subtitle.ErrUnsafePath
		}
	}
	stem := strings.ToUpper(strings.SplitN(name, ".", 2)[0])
	if stem == "CON" || stem == "PRN" || stem == "AUX" || stem == "NUL" || len(stem) == 4 && (strings.HasPrefix(stem, "COM") || strings.HasPrefix(stem, "LPT")) && stem[3] >= '0' && stem[3] <= '9' {
		return subtitle.ErrUnsafePath
	}
	return nil
}
