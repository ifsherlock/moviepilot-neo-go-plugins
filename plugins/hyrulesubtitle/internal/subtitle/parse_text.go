package subtitle

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var clockRE = regexp.MustCompile(`^(?:(\d{1,6}):)?([0-5]?\d):([0-5]\d)([.,])(\d{1,3})$`)
var microDVDRE = regexp.MustCompile(`^\{(\d+)\}\{(\d+)\}(.*)$`)

func parseClock(s string, allowShort bool) (time.Duration, error) {
	m := clockRE.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil || (!allowShort && m[1] == "") {
		return 0, fmt.Errorf("%w: timestamp %q", ErrInvalidTiming, s)
	}
	hours := int64(0)
	if m[1] != "" {
		hours, _ = strconv.ParseInt(m[1], 10, 64)
	}
	minutes, _ := strconv.ParseInt(m[2], 10, 64)
	seconds, _ := strconv.ParseInt(m[3], 10, 64)
	fraction, _ := strconv.ParseInt(m[5]+strings.Repeat("0", 3-len(m[5])), 10, 64)
	return time.Duration(((hours*60+minutes)*60+seconds)*1000+fraction) * time.Millisecond, nil
}

func parseTimedText(doc *Document, text string) error {
	lines := strings.Split(text, "\n")
	pos := 0
	if doc.Format == VTT {
		if len(lines) == 0 || !(lines[0] == "WEBVTT" || strings.HasPrefix(lines[0], "WEBVTT ") || strings.HasPrefix(lines[0], "WEBVTT\t")) {
			return fmt.Errorf("%w: missing WEBVTT header", ErrInvalidContent)
		}
		doc.Header = append(doc.Header, lines[0])
		pos = 1
		for pos < len(lines) && strings.TrimSpace(lines[pos]) != "" {
			doc.Header = append(doc.Header, lines[pos])
			pos++
		}
	}
	for pos < len(lines) {
		for pos < len(lines) && strings.TrimSpace(lines[pos]) == "" {
			pos++
		}
		if pos >= len(lines) {
			break
		}
		end := pos
		for end < len(lines) && strings.TrimSpace(lines[end]) != "" {
			end++
		}
		block := lines[pos:end]
		pos = end
		if doc.Format == VTT && (block[0] == "STYLE" || block[0] == "REGION" || block[0] == "NOTE" || strings.HasPrefix(block[0], "NOTE ")) {
			doc.Header = append(doc.Header, "")
			doc.Header = append(doc.Header, block...)
			continue
		}
		cue, err := parseCueBlock(doc.Format, block)
		if err != nil {
			return fmt.Errorf("cue %d: %w", len(doc.Cues)+1, err)
		}
		doc.Cues = append(doc.Cues, cue)
	}
	return doc.ValidateTiming()
}

func parseCueBlock(format Format, block []string) (Cue, error) {
	cue := Cue{}
	index := 0
	separator := "-->"
	if format == SBV {
		separator = ","
	}
	if !strings.Contains(block[0], separator) {
		cue.ID = block[0]
		index++
	}
	if index >= len(block) {
		return Cue{}, fmt.Errorf("%w: missing timestamps", ErrInvalidContent)
	}
	pair := strings.SplitN(block[index], separator, 2)
	if len(pair) != 2 {
		return Cue{}, ErrInvalidTiming
	}
	endFields := strings.Fields(pair[1])
	if len(endFields) == 0 {
		return Cue{}, ErrInvalidTiming
	}
	var err error
	cue.Start, err = parseClock(pair[0], format == VTT)
	if err != nil {
		return Cue{}, err
	}
	cue.End, err = parseClock(endFields[0], format == VTT)
	if err != nil {
		return Cue{}, err
	}
	if len(endFields) > 1 {
		cue.Settings = strings.Join(endFields[1:], " ")
	}
	cue.Text = strings.Join(block[index+1:], "\n")
	if strings.TrimSpace(cue.Text) == "" {
		return Cue{}, fmt.Errorf("%w: empty cue", ErrInvalidContent)
	}
	return cue, nil
}

func parseMicroDVD(doc *Document, text string, fps float64) error {
	for n, line := range strings.Split(text, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		m := microDVDRE.FindStringSubmatch(line)
		if m == nil {
			return fmt.Errorf("%w: MicroDVD line %d", ErrInvalidContent, n+1)
		}
		start, err := strconv.ParseInt(m[1], 10, 64)
		if err != nil {
			return ErrInvalidTiming
		}
		end, err := strconv.ParseInt(m[2], 10, 64)
		if err != nil {
			return ErrInvalidTiming
		}
		if len(doc.Cues) == 0 && start == end && (start == 0 || start == 1) {
			if rate, e := strconv.ParseFloat(m[3], 64); e == nil && rate > 0 && rate <= 240 {
				fps = rate
				continue
			}
		}
		if fps <= 0 || fps > 240 || math.IsNaN(fps) || math.IsInf(fps, 0) {
			return fmt.Errorf("%w: MicroDVD requires FPS", ErrInvalidTiming)
		}
		begin, e := secondsDuration(float64(start) / fps)
		if e != nil {
			return e
		}
		finish, e := secondsDuration(float64(end) / fps)
		if e != nil {
			return e
		}
		doc.FrameRate = fps
		doc.Cues = append(doc.Cues, Cue{Start: begin, End: finish, Text: strings.ReplaceAll(m[3], "|", "\n")})
	}
	return doc.ValidateTiming()
}
