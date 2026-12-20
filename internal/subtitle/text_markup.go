package subtitle

import (
	"html"
	"regexp"
	"strings"
)

var assBlockRE = regexp.MustCompile(`\{[^{}]*\}`)
var htmlTagRE = regexp.MustCompile(`<[^>]*>`)
var breakTagRE = regexp.MustCompile(`(?i)<br\s*/?>`)
var drawingRE = regexp.MustCompile(`\\p([0-9]+)`)
var markupMarkersRE = regexp.MustCompile(`\{[^{}]*\}|<[^>]*>|\\[Nnh]`)

func plainDialogue(text string, format Format) string {
	if format == ASS || format == SSA {
		var out strings.Builder
		drawing := false
		at := 0
		for _, loc := range assBlockRE.FindAllStringIndex(text, -1) {
			if !drawing {
				out.WriteString(text[at:loc[0]])
			}
			if m := drawingRE.FindAllStringSubmatch(text[loc[0]:loc[1]], -1); len(m) > 0 {
				drawing = m[len(m)-1][1] != "0"
			}
			at = loc[1]
		}
		if !drawing {
			out.WriteString(text[at:])
		}
		text = out.String()
		text = strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(text, `\N`, "\n"), `\n`, "\n"), `\h`, " ")
	}
	text = breakTagRE.ReplaceAllString(text, "\n")
	text = htmlTagRE.ReplaceAllString(text, "")
	return html.UnescapeString(text)
}

// mapDialogue protects presentation tags and ASS overrides from dictionary edits.
func mapDialogue(text string, convert func(string) string) string {
	var out strings.Builder
	at := 0
	for _, loc := range markupMarkersRE.FindAllStringIndex(text, -1) {
		out.WriteString(convert(text[at:loc[0]]))
		out.WriteString(text[loc[0]:loc[1]])
		at = loc[1]
	}
	out.WriteString(convert(text[at:]))
	return out.String()
}
