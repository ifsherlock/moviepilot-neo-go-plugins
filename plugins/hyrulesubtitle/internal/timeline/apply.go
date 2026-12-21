package timeline

import (
	"fmt"
	"math"
	"time"

	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/subtitle"
)

// Apply explicitly transforms every cue without applying confidence policy.
// Units are seconds and a positive multiplier. Like pysubs2, output is rounded
// to milliseconds; negative starts are clamped and collapsed durations repaired.
// All mutable metadata is copied, including ASS fields and header/footer slices.
func Apply(doc subtitle.Document, offsetSeconds, scale float64) (subtitle.Document, error) {
	if !finite(offsetSeconds) || !finite(scale) || scale <= 0 {
		return subtitle.Document{}, ErrInvalidOptions
	}
	if err := doc.ValidateTiming(); err != nil {
		return subtitle.Document{}, err
	}
	out := clone(doc)
	offsetMS := math.RoundToEven(offsetSeconds * 1000)
	for i, cue := range doc.Cues {
		startMS := math.RoundToEven(float64(cue.Start) / float64(time.Millisecond))
		endMS := math.RoundToEven(float64(cue.End) / float64(time.Millisecond))
		duration := math.Max(1, math.RoundToEven(math.Max(1, endMS-startMS)*scale))
		start := math.Max(0, math.RoundToEven(startMS*scale+offsetMS))
		end := math.RoundToEven(endMS*scale + offsetMS)
		if end <= start {
			end = start + duration
		}
		const maxMS = float64(math.MaxInt64 / int64(time.Millisecond))
		if !finite(start) || !finite(end) || start >= maxMS || end >= maxMS {
			return subtitle.Document{}, fmt.Errorf("%w: transformed cue %d overflows time.Duration", subtitle.ErrInvalidTiming, i+1)
		}
		out.Cues[i].Start = time.Duration(start) * time.Millisecond
		out.Cues[i].End = time.Duration(end) * time.Millisecond
	}
	return out, nil
}

func clone(doc subtitle.Document) subtitle.Document {
	out := doc
	out.Cues = append([]subtitle.Cue(nil), doc.Cues...)
	out.Header = append([]string(nil), doc.Header...)
	out.Footer = append([]string(nil), doc.Footer...)
	for i, cue := range doc.Cues {
		if cue.Fields == nil {
			continue
		}
		out.Cues[i].Fields = make(map[string]string, len(cue.Fields))
		for k, v := range cue.Fields {
			out.Cues[i].Fields[k] = v
		}
	}
	return out
}
