package subtitle

import (
	"fmt"
	"strings"
	"time"
)

// Cue is one timed subtitle. Text preserves markup and embedded newlines.
// Fields holds ASS event fields; Settings holds WebVTT cue settings.
type Cue struct {
	ID         string
	Start, End time.Duration
	Text       string
	Settings   string
	Fields     map[string]string
}

// Document is a decoded subtitle. Header/Footer retain ASS styles or VTT metadata.
// PlainText cues have no timing until AssignTiming is explicitly called.
type Document struct {
	Format         Format
	Cues           []Cue
	Header, Footer []string
	Encoding       string
	FrameRate      float64
}

// ParseOptions allows explicit legacy encoding and MicroDVD frame rate.
type ParseOptions struct {
	Encoding string
	FPS      float64
}

// Parse reads a subtitle using detected encoding and the filename format.
func Parse(name string, data []byte) (Document, error) {
	return ParseWithOptions(name, data, ParseOptions{})
}

// ParseWithOptions reads timed text without permitting binary subtitles.
func ParseWithOptions(name string, data []byte, opts ParseOptions) (Document, error) {
	info, err := Classify(name, data)
	if err != nil {
		return Document{}, err
	}
	if info.Bitmap {
		return Document{}, ErrBitmapSubtitle
	}
	decoded, err := Decode(data, DecodeOptions{Encoding: opts.Encoding})
	if err != nil {
		return Document{}, err
	}
	doc := Document{Format: info.Format, Encoding: decoded.Encoding, FrameRate: opts.FPS}
	text := strings.ReplaceAll(strings.ReplaceAll(decoded.Text, "\r\n", "\n"), "\r", "\n")
	switch info.Format {
	case SRT, VTT, SBV:
		err = parseTimedText(&doc, text)
	case ASS, SSA:
		err = parseASS(&doc, text)
	case SAMI:
		err = parseSAMI(&doc, text)
	case TTML:
		err = parseTTML(&doc, text)
	case PlainText:
		for _, line := range strings.Split(text, "\n") {
			if strings.TrimSpace(line) != "" {
				doc.Cues = append(doc.Cues, Cue{Text: line})
			}
		}
	case MicroDVD:
		err = parseMicroDVD(&doc, text, opts.FPS)
	default:
		err = fmt.Errorf("%w: %s has no text parser", ErrUnsupportedFormat, info.Format)
	}
	if err != nil {
		return Document{}, err
	}
	if len(doc.Cues) == 0 {
		return Document{}, fmt.Errorf("%w: no cues", ErrInvalidContent)
	}
	return doc, nil
}

// ValidateTiming checks every cue without sorting or hiding bad source timestamps.
// Overlapping cues are valid; negative starts and nonpositive durations are not.
func (d Document) ValidateTiming() error {
	if len(d.Cues) == 0 {
		return fmt.Errorf("%w: no cues", ErrInvalidContent)
	}
	if d.Format == PlainText {
		return fmt.Errorf("%w: plain text needs AssignTiming", ErrInvalidTiming)
	}
	for i, c := range d.Cues {
		if c.Start < 0 || c.End <= c.Start {
			return fmt.Errorf("%w: cue %d", ErrInvalidTiming, i+1)
		}
	}
	return nil
}

// AssignTiming explicitly gives plain text a fixed duration and inter-cue gap.
// The returned document does not share mutable cues or metadata with the input.
func (d Document) AssignTiming(start, duration, gap time.Duration) (Document, error) {
	if len(d.Cues) == 0 {
		return Document{}, ErrInvalidContent
	}
	if start < 0 || duration <= 0 || gap < 0 {
		return Document{}, ErrInvalidTiming
	}
	result := cloneDocument(d)
	result.Format = SRT
	at := start
	for i := range result.Cues {
		end := at + duration
		if end < at {
			return Document{}, ErrInvalidTiming
		}
		result.Cues[i].Start = at
		result.Cues[i].End = end
		next := end + gap
		if next < end {
			return Document{}, ErrInvalidTiming
		}
		at = next
	}
	return result, nil
}

func cloneDocument(d Document) Document {
	out := d
	out.Header = append([]string(nil), d.Header...)
	out.Footer = append([]string(nil), d.Footer...)
	out.Cues = append([]Cue(nil), d.Cues...)
	for i, c := range d.Cues {
		if c.Fields != nil {
			out.Cues[i].Fields = make(map[string]string, len(c.Fields))
			for k, v := range c.Fields {
				out.Cues[i].Fields[k] = v
			}
		}
	}
	return out
}
