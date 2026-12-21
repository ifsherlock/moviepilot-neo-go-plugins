package timeline

import (
	"fmt"
	"math"
	"sort"

	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/subtitle"
)

// Align matches subtitle activity, independently of dialogue language or text.
// Result.Document is adjusted only when the original Hyrule rules approve it.
func Align(reference, candidate subtitle.Document, opts Options) (Result, error) {
	events, err := dialogue(reference)
	if err != nil {
		return Result{}, fmt.Errorf("reference: %w", err)
	}
	values, err := subtitleActivity(events, 1)
	if err != nil {
		return Result{}, err
	}
	return AlignVAD(VAD{Values: values, Base: "subtitle"}, candidate, opts)
}

// AlignVAD aligns against precomputed, signed 100 Hz speech/activity features.
// This is also the common scoring path used by Align and AlignMedia.
func AlignVAD(reference VAD, candidate subtitle.Document, opts Options) (Result, error) {
	opts, err := normalizeOptions(opts)
	if err != nil {
		return Result{}, err
	}
	events, err := dialogue(candidate)
	if err != nil {
		return Result{}, fmt.Errorf("candidate: %w", err)
	}
	if len(reference.Values) < SampleRate {
		return Result{}, ErrInsufficientFeatures
	}
	if len(reference.Values) > maxFeatureFrames {
		return Result{}, ErrFeatureLimit
	}
	for _, v := range reference.Values {
		if v != -1 && v != 1 {
			return Result{}, ErrInvalidActivity
		}
	}
	fits := make([]fit, 0, len(opts.ScaleFactors))
	maxOffset := int(opts.MaxOffsetSeconds * SampleRate)
	for _, ratio := range opts.ScaleFactors {
		values, err := subtitleActivity(events, ratio)
		if err != nil {
			return Result{}, err
		}
		if len(values) < SampleRate {
			continue
		}
		match := bestFit(reference.Values, values, maxOffset)
		match.scale = ratio
		fits = append(fits, match)
	}
	if len(fits) == 0 {
		return Result{}, ErrInsufficientFeatures
	}
	sort.SliceStable(fits, func(i, j int) bool { return fits[i].score > fits[j].score })
	best := fits[0]
	second := 0.0
	if len(fits) > 1 {
		second = fits[1].score
	}
	result := Result{
		Enabled: true, Base: reference.Base,
		OffsetSeconds: float64(best.offset) / SampleRate, ScaleFactor: best.scale,
		Score: best.score, ScoreMargin: best.score - second, PeakScoreMargin: best.peakMargin,
		ActiveRatio: best.activity, BaseActiveRatio: activeRatio(reference.Values),
		RiskFlags: make([]string, 0), Document: clone(candidate),
	}
	assessConfidence(&result, opts)
	if localUnstable(reference.Values, events, best.scale, best.offset, maxOffset) {
		result.RiskFlags = append(result.RiskFlags, "local_alignment_unstable")
		result.Confidence = ConfidenceRejected
	}
	if !autoApproved(result, opts) {
		result.Reason = "timeline alignment rejected"
		if hasRisk(result, "offset_over_120s") && !opts.AllowRiskyOffset {
			result.Reason = "offset exceeds safe range"
		}
		return result, nil
	}
	if math.Abs(result.OffsetSeconds) < opts.MinOffsetSeconds && math.Abs(best.scale-1) < 0.0001 {
		result.Reason = "offset below threshold"
		return result, nil
	}
	result.Document, err = Apply(candidate, result.OffsetSeconds, best.scale)
	if err != nil {
		return Result{}, err
	}
	result.Applied, result.Reason = true, "timeline adjusted"
	return result, nil
}
