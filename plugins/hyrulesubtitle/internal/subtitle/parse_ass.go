package subtitle

import (
	"fmt"
	"strings"
)

var defaultASSFields = []string{"layer", "start", "end", "style", "name", "marginl", "marginr", "marginv", "effect", "text"}

func parseASS(doc *Document, text string) error {
	section := ""
	fields := []string(nil)
	seenDialogue := false
	for n, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(line)
		lower := strings.ToLower(trimmed)
		if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
			section = lower
		}
		if section == "[events]" && strings.HasPrefix(lower, "format:") {
			next, err := assFields(strings.TrimSpace(trimmed[len("format:"):]))
			if err != nil {
				return err
			}
			if seenDialogue && strings.Join(fields, ",") != strings.Join(next, ",") {
				return fmt.Errorf("%w: changing ASS event format", ErrUnsupportedFormat)
			}
			fields = next
		}
		if section != "[events]" || !strings.HasPrefix(lower, "dialogue:") {
			if seenDialogue {
				doc.Footer = append(doc.Footer, line)
			} else {
				doc.Header = append(doc.Header, line)
			}
			continue
		}
		if fields == nil {
			return fmt.Errorf("%w: missing ASS event format", ErrInvalidContent)
		}
		parts := strings.SplitN(strings.TrimSpace(trimmed[len("dialogue:"):]), ",", len(fields))
		if len(parts) != len(fields) {
			return fmt.Errorf("%w: ASS line %d", ErrInvalidContent, n+1)
		}
		cue := Cue{Fields: make(map[string]string, len(fields))}
		for i, key := range fields {
			cue.Fields[key] = parts[i]
		}
		var err error
		cue.Start, err = parseClock(cue.Fields["start"], false)
		if err != nil {
			return err
		}
		cue.End, err = parseClock(cue.Fields["end"], false)
		if err != nil {
			return err
		}
		cue.Text = strings.ReplaceAll(strings.ReplaceAll(cue.Fields["text"], `\N`, "\n"), `\n`, "\n")
		doc.Cues = append(doc.Cues, cue)
		seenDialogue = true
	}
	return doc.ValidateTiming()
}

func assFields(s string) ([]string, error) {
	fields := strings.Split(strings.ToLower(s), ",")
	seen := map[string]bool{}
	for i := range fields {
		fields[i] = strings.TrimSpace(fields[i])
		if seen[fields[i]] || fields[i] == "" {
			return nil, ErrInvalidContent
		}
		seen[fields[i]] = true
	}
	if !seen["start"] || !seen["end"] || fields[len(fields)-1] != "text" {
		return nil, fmt.Errorf("%w: ASS format must end in Text and include Start/End", ErrInvalidContent)
	}
	return fields, nil
}
