// Package timeline aligns subtitles using the Hyrule activity correlation,
// frame-rate search and local consistency rules. It never writes media files.
package timeline

import (
	"errors"
	"fmt"
	"math"

	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/subtitle"
)

const (
	// SampleRate is the fixed activity sampling rate, in frames per second.
	SampleRate       = 100
	frameMS          = 10
	minEvents        = 4
	minScore         = 0.02
	minMargin        = 0.002
	riskyOffset      = 120.0
	hardMaxOffset    = 300.0
	maxFeatureFrames = 24 * 60 * 60 * SampleRate
)

// Confidence describes the quality of a match independently of Applied.
type Confidence string

const (
	ConfidenceHigh     Confidence = "high"
	ConfidenceMedium   Confidence = "medium"
	ConfidenceLow      Confidence = "low"
	ConfidenceRejected Confidence = "rejected"
)

// Errors distinguish malformed input and unusable speech from a scored refusal.
var (
	ErrInsufficientDialogue = errors.New("not enough dialogue lines for timeline alignment")
	ErrInsufficientFeatures = errors.New("not enough reference speech features")
	ErrUnstableAudio        = errors.New("audio speech feature is unstable")
	ErrInvalidOptions       = errors.New("invalid timeline options")
	ErrInvalidActivity      = errors.New("activity must contain only -1 and +1 at 100 Hz")
	ErrFeatureLimit         = errors.New("timeline features exceed 24 hours")
)

// Options uses Hyrule defaults when fields are zero. MaxOffsetSeconds is capped
// at 300 seconds. AllowRiskyOffset only permits the over-120-second risk.
type Options struct {
	MaxOffsetSeconds float64
	MinOffsetSeconds float64
	ScaleFactors     []float64
	AllowRiskyOffset bool
}

// Result contains the proposed transform and the actual returned document.
// A refusal is a successful analysis (nil error), with Applied false.
type Result struct {
	Enabled         bool              `json:"enabled"`
	Applied         bool              `json:"applied"`
	Reason          string            `json:"reason"`
	Base            string            `json:"base"`
	OffsetSeconds   float64           `json:"offset_seconds"`
	ScaleFactor     float64           `json:"scale_factor"`
	Score           float64           `json:"score"`
	Confidence      Confidence        `json:"confidence"`
	ScoreMargin     float64           `json:"score_margin"`
	PeakScoreMargin float64           `json:"peak_score_margin"`
	ActiveRatio     float64           `json:"active_ratio"`
	BaseActiveRatio float64           `json:"base_active_ratio"`
	RiskFlags       []string          `json:"risk_flags"`
	Document        subtitle.Document `json:"-"`
}

// VAD holds signed voice/activity frames at SampleRate. Base identifies the
// reference, e.g. embedded:subrip, audio:rms or audio:webrtc. Values are read-only.
type VAD struct {
	Values []float64
	Base   string
}

func normalizeOptions(o Options) (Options, error) {
	if !finite(o.MaxOffsetSeconds) || !finite(o.MinOffsetSeconds) || o.MinOffsetSeconds < 0 {
		return o, ErrInvalidOptions
	}
	if o.MaxOffsetSeconds <= 0 {
		o.MaxOffsetSeconds = 120
	}
	o.MaxOffsetSeconds = math.Min(o.MaxOffsetSeconds, hardMaxOffset)
	if o.MaxOffsetSeconds < 1.0/SampleRate {
		return o, ErrInvalidOptions
	}
	if o.MinOffsetSeconds == 0 {
		o.MinOffsetSeconds = 0.2
	}
	if len(o.ScaleFactors) == 0 {
		o.ScaleFactors = []float64{1, 24 / 23.976, 25 / 23.976, 25.0 / 24, 23.976 / 24, 23.976 / 25, 24.0 / 25}
	}
	ratios := make([]float64, 0, len(o.ScaleFactors))
	for _, ratio := range o.ScaleFactors {
		if !finite(ratio) || ratio <= 0 {
			return o, fmt.Errorf("%w: scale factor", ErrInvalidOptions)
		}
		duplicate := false
		for _, v := range ratios {
			if math.Abs(v-ratio) < 0.000001 {
				duplicate = true
				break
			}
		}
		if !duplicate {
			ratios = append(ratios, ratio)
		}
	}
	o.ScaleFactors = ratios
	return o, nil
}

func finite(value float64) bool { return !math.IsNaN(value) && !math.IsInf(value, 0) }
