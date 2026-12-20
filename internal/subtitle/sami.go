package subtitle

import (
	"fmt"
	"html"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

var syncRE = regexp.MustCompile(`(?is)<sync\b[^>]*\bstart\s*=\s*["']?([0-9]+)["']?[^>]*>`)
var samiCommentRE = regexp.MustCompile(`(?s)<!--.*?-->`)
var samiParagraphRE = regexp.MustCompile(`(?i)</?p\b[^>]*>`)

func parseSAMI(doc *Document, text string) error {
	text = samiCommentRE.ReplaceAllString(text, "")
	syncs := syncRE.FindAllStringSubmatchIndex(text, -1)
	if len(syncs) == 0 {
		return fmt.Errorf("%w: missing SAMI sync", ErrInvalidContent)
	}
	for i, loc := range syncs {
		start, err := strconv.ParseInt(text[loc[2]:loc[3]], 10, 64)
		if err != nil || start < 0 || start > int64((1<<63-1)/int64(time.Millisecond)) {
			return ErrInvalidTiming
		}
		endAt := len(text)
		if i+1 < len(syncs) {
			endAt = syncs[i+1][0]
		}
		body := samiParagraphRE.ReplaceAllString(text[loc[1]:endAt], "\n")
		body = strings.TrimSpace(plainDialogue(body, SAMI))
		if body == "" {
			continue
		}
		if i+1 == len(syncs) {
			return fmt.Errorf("%w: SAMI final caption needs a closing sync", ErrInvalidTiming)
		}
		next := syncs[i+1]
		end, e := strconv.ParseInt(text[next[2]:next[3]], 10, 64)
		if e != nil || end > int64((1<<63-1)/int64(time.Millisecond)) {
			return ErrInvalidTiming
		}
		doc.Cues = append(doc.Cues, Cue{Start: time.Duration(start) * time.Millisecond, End: time.Duration(end) * time.Millisecond, Text: body})
	}
	return doc.ValidateTiming()
}

func encodeSAMI(d Document) []byte {
	type event struct {
		at    time.Duration
		index int
		start bool
	}
	events := make([]event, 0, len(d.Cues)*2)
	for i, c := range d.Cues {
		events = append(events, event{c.Start, i, true}, event{c.End, i, false})
	}
	sort.SliceStable(events, func(i, j int) bool { return events[i].at < events[j].at })
	var out strings.Builder
	out.WriteString("<SAMI>\n<BODY>\n")
	active := map[int]bool{}
	for at := 0; at < len(events); {
		when := events[at].at
		for at < len(events) && events[at].at == when {
			e := events[at]
			if e.start {
				active[e.index] = true
			} else {
				delete(active, e.index)
			}
			at++
		}
		fmt.Fprintf(&out, "<SYNC Start=%d><P Class=SUBTTL>", when.Milliseconds())
		lines := make([]string, 0, len(active))
		for i, c := range d.Cues {
			if active[i] {
				lines = append(lines, strings.ReplaceAll(html.EscapeString(plainDialogue(c.Text, d.Format)), "\n", "<br>"))
			}
		}
		if len(lines) == 0 {
			out.WriteString("&nbsp;")
		} else {
			out.WriteString(strings.Join(lines, "<br>"))
		}
		out.WriteByte('\n')
	}
	out.WriteString("</BODY>\n</SAMI>\n")
	return []byte(out.String())
}
