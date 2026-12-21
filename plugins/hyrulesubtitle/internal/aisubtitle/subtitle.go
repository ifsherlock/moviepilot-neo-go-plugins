package aisubtitle

import (
	"fmt"
	"math"
	"path"
	"strings"
	"time"

	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/contract"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/subtitle"
)

// Segment is a timed subtitle cue, in seconds.
type Segment struct {
	Start float64 `json:"start"`
	End   float64 `json:"end"`
	Text  string  `json:"text"`
}

func cleanLine(text string) string {
	text = strings.ReplaceAll(text, `\N`, " ")
	text = strings.ReplaceAll(text, `\n`, " ")
	return strings.Join(strings.Fields(text), " ")
}
func parseSRT(data []byte) ([]Segment, error) {
	return parseSource(contract.Subtitle{Name: "source.srt"}, data)
}
func parseSource(source contract.Subtitle, data []byte) ([]Segment, error) {
	name := source.Name
	if name == "" {
		name = path.Base(source.Path)
	}
	if !subtitle.SupportedExtension(name) {
		format := source.Format
		if format == "" {
			format = "srt"
		}
		name = "source." + format
	}
	doc, err := subtitle.Parse(name, data)
	if err != nil {
		return nil, err
	}
	if err = doc.ValidateTiming(); err != nil {
		return nil, err
	}
	return documentSegments(doc)
}
func documentSegments(doc subtitle.Document) ([]Segment, error) {
	cues := make([]Segment, 0, len(doc.Cues))
	for _, cue := range doc.Cues {
		single := doc
		single.Cues = []subtitle.Cue{cue}
		plain, err := single.Encode(subtitle.PlainText)
		if err != nil {
			return nil, err
		}
		text := strings.TrimSpace(string(plain))
		if text == "" {
			continue
		}
		cues = append(cues, Segment{Start: cue.Start.Seconds(), End: cue.End.Seconds(), Text: text})
	}
	if len(cues) == 0 {
		return nil, fmt.Errorf("字幕没有有效文本条目")
	}
	return cues, nil
}
func segmentsDocument(cues []Segment) (subtitle.Document, error) {
	doc := subtitle.Document{Format: subtitle.SRT}
	for i, cue := range cues {
		if math.IsNaN(cue.Start) || math.IsNaN(cue.End) || math.IsInf(cue.Start, 0) || math.IsInf(cue.End, 0) || cue.Start < 0 || cue.End <= cue.Start || cue.End > 7*24*3600 || strings.TrimSpace(cue.Text) == "" {
			return doc, fmt.Errorf("第%d条字幕时间或内容无效", i+1)
		}
		doc.Cues = append(doc.Cues, subtitle.Cue{Start: time.Duration(math.Round(cue.Start*1000)) * time.Millisecond, End: time.Duration(math.Round(cue.End*1000)) * time.Millisecond, Text: strings.TrimSpace(cue.Text)})
	}
	return doc, doc.ValidateTiming()
}
func formatSRT(cues []Segment) ([]byte, error) {
	doc, err := segmentsDocument(cues)
	if err != nil {
		return nil, err
	}
	return doc.Encode(subtitle.SRT)
}
