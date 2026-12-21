package subtitle

import (
	"encoding/xml"
	"fmt"
	"html"
	"io"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type ttmlRate struct{ fps, tick, subframe float64 }
type ttmlFrame struct {
	start, end time.Duration
	preserve   bool
}

var ttmlOffsetRE = regexp.MustCompile(`^([0-9]+(?:\.[0-9]+)?)(ms|h|m|s|f|t)$`)
var ttmlFrameRE = regexp.MustCompile(`^([0-9]+):([0-5][0-9]):([0-5][0-9]):([0-9]+)(?:\.([0-9]+))?$`)

func parseTTML(doc *Document, text string) error {
	decoder := xml.NewDecoder(strings.NewReader(text))
	// The source has already been decoded; retain its XML encoding declaration.
	decoder.CharsetReader = func(_ string, r io.Reader) (io.Reader, error) { return r, nil }
	rate := ttmlRate{fps: 30, tick: 1, subframe: 1}
	stack := []ttmlFrame{{end: time.Duration(1<<63 - 1)}}
	var caption *Cue
	var body strings.Builder
	captionDepth := 0
	root := false
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("%w: TTML: %v", ErrInvalidContent, err)
		}
		switch t := token.(type) {
		case xml.StartElement:
			if root && len(stack) == 1 {
				return fmt.Errorf("%w: multiple XML roots", ErrInvalidContent)
			}
			if len(stack) > 128 {
				return ErrResourceLimit
			}
			if !root {
				if t.Name.Local != "tt" {
					return fmt.Errorf("%w: TTML needs tt root", ErrInvalidContent)
				}
				root = true
				if err = readTTMLRate(t.Attr, &rate); err != nil {
					return err
				}
			}
			parent := stack[len(stack)-1]
			frame := parent
			for _, a := range t.Attr {
				if a.Name.Local == "timeContainer" && a.Value != "par" {
					return fmt.Errorf("%w: TTML sequential time container", ErrUnsupportedFormat)
				}
				if a.Name.Local == "space" {
					frame.preserve = a.Value == "preserve"
				}
			}
			if v := xmlAttr(t.Attr, "begin"); v != "" {
				offset, e := ttmlTime(v, rate)
				if e != nil || offset > time.Duration(1<<63-1)-parent.start {
					return ErrInvalidTiming
				}
				frame.start = parent.start + offset
			}
			if v := xmlAttr(t.Attr, "end"); v != "" {
				offset, e := ttmlTime(v, rate)
				if e != nil || offset > time.Duration(1<<63-1)-parent.start {
					return ErrInvalidTiming
				}
				frame.end = parent.start + offset
			}
			if v := xmlAttr(t.Attr, "dur"); v != "" {
				duration, e := ttmlTime(v, rate)
				if e != nil || duration > time.Duration(1<<63-1)-frame.start {
					return ErrInvalidTiming
				}
				if end := frame.start + duration; end < frame.end {
					frame.end = end
				}
			}
			if frame.end > parent.end {
				frame.end = parent.end
			}
			if caption != nil && t.Name.Local == "span" && (frame.start != caption.Start || frame.end != caption.End) {
				return fmt.Errorf("%w: independently timed TTML span", ErrUnsupportedFormat)
			}
			stack = append(stack, frame)
			if t.Name.Local == "p" {
				if caption != nil {
					return ErrInvalidContent
				}
				if frame.end == time.Duration(1<<63-1) {
					return fmt.Errorf("%w: TTML p needs end or dur", ErrInvalidTiming)
				}
				caption = &Cue{Start: frame.start, End: frame.end}
				captionDepth = len(stack)
				body.Reset()
			}
			if caption != nil && t.Name.Local == "br" {
				body.WriteByte('\n')
			}
		case xml.CharData:
			if caption != nil {
				part := string(t)
				if !stack[len(stack)-1].preserve {
					part = collapseXMLSpace(part)
				}
				body.WriteString(part)
			}
		case xml.EndElement:
			if caption != nil && len(stack) == captionDepth {
				caption.Text = strings.TrimSpace(body.String())
				if caption.Text != "" {
					doc.Cues = append(doc.Cues, *caption)
				}
				caption = nil
			}
			if len(stack) <= 1 {
				return ErrInvalidContent
			}
			stack = stack[:len(stack)-1]
		case xml.Directive:
			return fmt.Errorf("%w: XML directives are unsupported", ErrInvalidContent)
		}
	}
	if !root || len(stack) != 1 {
		return ErrInvalidContent
	}
	return doc.ValidateTiming()
}

func xmlAttr(attrs []xml.Attr, key string) string {
	for _, a := range attrs {
		if a.Name.Local == key {
			return a.Value
		}
	}
	return ""
}
func readTTMLRate(attrs []xml.Attr, r *ttmlRate) error {
	for _, item := range []struct {
		key  string
		dest *float64
	}{{"frameRate", &r.fps}, {"tickRate", &r.tick}, {"subFrameRate", &r.subframe}} {
		if v := xmlAttr(attrs, item.key); v != "" {
			n, e := strconv.ParseFloat(v, 64)
			if e != nil || math.IsNaN(n) || math.IsInf(n, 0) || n <= 0 || n > 1e9 {
				return ErrInvalidTiming
			}
			*item.dest = n
		}
	}
	if v := xmlAttr(attrs, "frameRateMultiplier"); v != "" {
		parts := strings.Fields(v)
		if len(parts) != 2 {
			return ErrInvalidTiming
		}
		a, e := strconv.ParseFloat(parts[0], 64)
		b, f := strconv.ParseFloat(parts[1], 64)
		if e != nil || f != nil || a <= 0 || b <= 0 || math.IsNaN(a) || math.IsNaN(b) || math.IsInf(a, 0) || math.IsInf(b, 0) {
			return ErrInvalidTiming
		}
		r.fps *= a / b
		if r.fps <= 0 || math.IsInf(r.fps, 0) {
			return ErrInvalidTiming
		}
	}
	return nil
}
func ttmlTime(s string, rate ttmlRate) (time.Duration, error) {
	if m := ttmlOffsetRE.FindStringSubmatch(s); m != nil {
		n, _ := strconv.ParseFloat(m[1], 64)
		unit := map[string]float64{"h": 3600, "m": 60, "s": 1, "ms": 0.001, "f": 1 / rate.fps, "t": 1 / rate.tick}[m[2]]
		return secondsDuration(n * unit)
	}
	if m := ttmlFrameRE.FindStringSubmatch(s); m != nil {
		h, _ := strconv.ParseFloat(m[1], 64)
		min, _ := strconv.ParseFloat(m[2], 64)
		sec, _ := strconv.ParseFloat(m[3], 64)
		frame, _ := strconv.ParseFloat(m[4], 64)
		sub := 0.0
		if m[5] != "" {
			sub, _ = strconv.ParseFloat(m[5], 64)
		}
		if frame >= rate.fps || sub >= rate.subframe {
			return 0, ErrInvalidTiming
		}
		return secondsDuration(h*3600 + min*60 + sec + (frame+sub/rate.subframe)/rate.fps)
	}
	if strings.Count(s, ":") == 2 && !strings.ContainsAny(s, ".,") {
		s += ".000"
	}
	return parseClock(s, false)
}
func secondsDuration(seconds float64) (time.Duration, error) {
	n := seconds * float64(time.Second)
	if n < 0 || math.IsNaN(n) || math.IsInf(n, 0) || n >= float64(int64(1<<63-1)) {
		return 0, ErrInvalidTiming
	}
	return time.Duration(n), nil
}
func collapseXMLSpace(s string) string {
	var b strings.Builder
	space := false
	for _, r := range s {
		if r == ' ' || r == '\n' || r == '\t' || r == '\r' {
			if !space {
				b.WriteByte(' ')
			}
			space = true
		} else {
			b.WriteRune(r)
			space = false
		}
	}
	return b.String()
}
func encodeTTML(d Document) []byte {
	var out strings.Builder
	out.WriteString("<?xml version=\"1.0\" encoding=\"utf-8\"?>\n<tt xmlns=\"http://www.w3.org/ns/ttml\"><body><div>\n")
	for _, c := range d.Cues {
		text := strings.ReplaceAll(html.EscapeString(plainDialogue(c.Text, d.Format)), "\n", "<br/>")
		fmt.Fprintf(&out, "<p begin=\"%s\" end=\"%s\">%s</p>\n", formatClock(c.Start, '.'), formatClock(c.End, '.'), text)
	}
	out.WriteString("</div></body></tt>\n")
	return []byte(out.String())
}
