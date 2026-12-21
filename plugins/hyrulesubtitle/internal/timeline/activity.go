package timeline

import (
	"math"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/subtitle"
)

var textTags = regexp.MustCompile("\\{[^}]*\\}|<[^>]+>")

type event struct{ start, end float64 } // milliseconds, rounded as in pysubs2

func dialogue(doc subtitle.Document) ([]event, error) {
	if err := doc.ValidateTiming(); err != nil {
		return nil, err
	}
	events := make([]event, 0, len(doc.Cues))
	for _, cue := range doc.Cues {
		if strings.EqualFold(cue.Fields["type"], "comment") || strings.EqualFold(cue.Fields["Type"], "comment") {
			continue
		}
		text := textTags.ReplaceAllString(cue.Text, " ")
		text = strings.ReplaceAll(strings.ReplaceAll(text, "\\N", " "), "\\n", " ")
		if !strings.ContainsFunc(text, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsNumber(r) }) {
			continue
		}
		start := math.RoundToEven(float64(cue.Start) / 1e6)
		end := math.Max(start+1, math.RoundToEven(float64(cue.End)/1e6))
		events = append(events, event{start, end})
	}
	sort.SliceStable(events, func(i, j int) bool {
		if events[i].start == events[j].start {
			return events[i].end < events[j].end
		}
		return events[i].start < events[j].start
	})
	if len(events) < minEvents {
		return nil, ErrInsufficientDialogue
	}
	return events, nil
}

func subtitleActivity(events []event, scale float64) ([]float64, error) {
	last := 0.0
	for _, e := range events {
		last = math.Max(last, math.RoundToEven(e.end*scale))
	}
	length := math.Floor(last/frameMS) + 2
	if !finite(length) || length > maxFeatureFrames {
		return nil, ErrFeatureLimit
	}
	values := make([]float64, int(length))
	for i := range values {
		values[i] = -1
	}
	for _, e := range events {
		start := math.Max(0, math.RoundToEven(e.start*scale))
		end := math.Max(start+1, math.RoundToEven(e.end*scale))
		first := int(math.Ceil(start / frameMS))
		last := min(len(values)-1, int(math.Floor(end/frameMS)))
		for i := first; i <= last; i++ {
			values[i] = 1
		}
	}
	return values, nil
}

func activeRatio(values []float64) float64 {
	count := 0
	for _, value := range values {
		if value > 0 {
			count++
		}
	}
	return float64(count) / float64(len(values))
}
