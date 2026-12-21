package subtitle

import (
	"fmt"
	"html"
	"math"
	"strings"
	"time"
)

// Encode serializes UTF-8. Plain text needs AssignTiming before timed output.
// ASS styles and VTT settings survive same-format writes.
func (d Document) Encode(format Format) ([]byte, error) {
	if len(d.Cues) == 0 {
		return nil, ErrInvalidContent
	}
	if format == PlainText {
		var lines []string
		for _, c := range d.Cues {
			text := c.Text
			if d.Format != PlainText {
				text = plainDialogue(text, d.Format)
			}
			lines = append(lines, text)
		}
		return []byte(strings.Join(lines, "\n") + "\n"), nil
	}
	if err := d.ValidateTiming(); err != nil {
		return nil, err
	}
	if format != MicroDVD {
		for _, c := range d.Cues {
			if c.Start.Milliseconds() >= c.End.Milliseconds() {
				return nil, fmt.Errorf("%w: output requires millisecond precision", ErrInvalidTiming)
			}
		}
	}
	switch format {
	case MicroDVD:
		return encodeMicroDVD(d)
	case ASS, SSA:
		return encodeASS(d, format)
	case SAMI:
		return encodeSAMI(d), nil
	case TTML:
		return encodeTTML(d), nil
	case SRT, VTT, SBV:
	default:
		return nil, ErrUnsupportedFormat
	}
	var out strings.Builder
	if format == VTT {
		if d.Format == VTT && len(d.Header) > 0 {
			out.WriteString(strings.TrimRight(strings.Join(d.Header, "\n"), "\n"))
		} else {
			out.WriteString("WEBVTT")
		}
		out.WriteString("\n\n")
	}
	for i, c := range d.Cues {
		text := c.Text
		if d.Format != format {
			text = html.EscapeString(plainDialogue(text, d.Format))
			text = strings.ReplaceAll(text, "&#39;", "'")
		}
		switch format {
		case SRT:
			fmt.Fprintf(&out, "%d\n%s --> %s\n", i+1, formatClock(c.Start, ','), formatClock(c.End, ','))
		case VTT:
			if d.Format == VTT && c.ID != "" {
				if strings.ContainsAny(c.ID, "\r\n") || strings.Contains(c.ID, "-->") {
					return nil, ErrInvalidContent
				}
				out.WriteString(c.ID + "\n")
			}
			fmt.Fprintf(&out, "%s --> %s", formatClock(c.Start, '.'), formatClock(c.End, '.'))
			if d.Format == VTT && c.Settings != "" {
				if strings.ContainsAny(c.Settings, "\r\n") {
					return nil, ErrInvalidContent
				}
				out.WriteString(" " + c.Settings)
			}
			out.WriteByte('\n')
		case SBV:
			fmt.Fprintf(&out, "%s,%s\n", formatClock(c.Start, '.'), formatClock(c.End, '.'))
		}
		out.WriteString(text)
		out.WriteString("\n\n")
	}
	return []byte(out.String()), nil
}

// Convert parses and encodes without modifying the input bytes.
func Convert(name string, data []byte, to Format) ([]byte, error) {
	d, err := Parse(name, data)
	if err != nil {
		return nil, err
	}
	return d.Encode(to)
}

func formatClock(d time.Duration, sep byte) string {
	ms := d.Milliseconds()
	return fmt.Sprintf("%02d:%02d:%02d%c%03d", ms/3600000, ms/60000%60, ms/1000%60, sep, ms%1000)
}
func assClock(d time.Duration) string {
	cs := d.Milliseconds() / 10
	return fmt.Sprintf("%d:%02d:%02d.%02d", cs/360000, cs/6000%60, cs/100%60, cs%100)
}

const defaultASSHeader = `[Script Info]
ScriptType: v4.00+

[V4+ Styles]
Format: Name, Fontname, Fontsize, PrimaryColour, SecondaryColour, OutlineColour, BackColour, Bold, Italic, Underline, StrikeOut, ScaleX, ScaleY, Spacing, Angle, BorderStyle, Outline, Shadow, Alignment, MarginL, MarginR, MarginV, Encoding
Style: Default,Arial,20,&H00FFFFFF,&H000000FF,&H00000000,&H00000000,0,0,0,0,100,100,0,0,1,2,0,2,10,10,10,1

[Events]
Format: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text`

const defaultSSAHeader = `[Script Info]
ScriptType: v4.00

[V4 Styles]
Format: Name, Fontname, Fontsize, PrimaryColour, SecondaryColour, TertiaryColour, BackColour, Bold, Italic, BorderStyle, Outline, Shadow, Alignment, MarginL, MarginR, MarginV, AlphaLevel, Encoding
Style: Default,Arial,20,16777215,255,0,0,0,0,1,2,0,2,10,10,10,0,1

[Events]
Format: Marked, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text`

func encodeASS(d Document, format Format) ([]byte, error) {
	var out strings.Builder
	fields := defaultASSFields
	same := (d.Format == ASS || d.Format == SSA) && d.Format == format
	if same && len(d.Header) > 0 {
		out.WriteString(strings.TrimRight(strings.Join(d.Header, "\n"), "\n"))
		section := ""
		for _, line := range d.Header {
			lower := strings.ToLower(strings.TrimSpace(line))
			if strings.HasPrefix(lower, "[") {
				section = lower
			}
			if section == "[events]" && strings.HasPrefix(lower, "format:") {
				var err error
				fields, err = assFields(strings.TrimSpace(lower[7:]))
				if err != nil {
					return nil, err
				}
			}
		}
	} else {
		if format == SSA {
			out.WriteString(defaultSSAHeader)
			fields = append([]string(nil), defaultASSFields...)
			fields[0] = "marked"
		} else {
			out.WriteString(defaultASSHeader)
		}
	}
	out.WriteByte('\n')
	for _, c := range d.Cues {
		values := make([]string, len(fields))
		for i, key := range fields {
			value := ""
			if same {
				value = c.Fields[key]
			}
			switch key {
			case "marked":
				if value == "" {
					value = "Marked=0"
				}
			case "start":
				value = assClock(c.Start)
			case "end":
				value = assClock(c.End)
				if value == assClock(c.Start) {
					return nil, fmt.Errorf("%w: ASS requires at least 10ms duration", ErrInvalidTiming)
				}
			case "text":
				value = c.Text
				if !same {
					value = plainDialogue(value, d.Format)
					value = strings.ReplaceAll(strings.ReplaceAll(value, "{", "｛"), "}", "｝")
				}
				value = strings.ReplaceAll(value, "\n", `\N`)
			case "style":
				if value == "" {
					value = "Default"
				}
			case "layer", "marginl", "marginr", "marginv":
				if value == "" {
					value = "0"
				}
			}
			if strings.ContainsAny(value, "\r\n") || key != "text" && strings.Contains(value, ",") {
				return nil, ErrInvalidContent
			}
			values[i] = value
		}
		out.WriteString("Dialogue: " + strings.Join(values, ",") + "\n")
	}
	if same {
		out.WriteString(strings.Join(d.Footer, "\n"))
	}
	return []byte(out.String()), nil
}

func encodeMicroDVD(d Document) ([]byte, error) {
	fps := d.FrameRate
	if fps <= 0 || fps > 240 || math.IsNaN(fps) || math.IsInf(fps, 0) {
		return nil, fmt.Errorf("%w: MicroDVD output requires FPS", ErrInvalidTiming)
	}
	var out strings.Builder
	fmt.Fprintf(&out, "{1}{1}%g\n", fps)
	for _, c := range d.Cues {
		start := int64(math.Round(c.Start.Seconds() * fps))
		end := int64(math.Round(c.End.Seconds() * fps))
		if end <= start {
			return nil, ErrInvalidTiming
		}
		text := c.Text
		if d.Format != MicroDVD {
			text = plainDialogue(text, d.Format)
		}
		fmt.Fprintf(&out, "{%d}{%d}%s\n", start, end, strings.ReplaceAll(text, "\n", "|"))
	}
	return []byte(out.String()), nil
}
