package timeline

import (
	"math"
	"strings"
)

func assessConfidence(r *Result, opts Options) {
	add := func(test bool, flag string) {
		if test {
			r.RiskFlags = append(r.RiskFlags, flag)
		}
	}
	offset := math.Abs(r.OffsetSeconds)
	audio := strings.HasPrefix(r.Base, "audio:")
	add(offset > riskyOffset, "offset_over_120s")
	add(offset > opts.MaxOffsetSeconds, "offset_over_configured_max")
	add(offset >= math.Max(0, opts.MaxOffsetSeconds-1), "boundary_offset")
	add(r.Score < minScore, "low_score")
	add(r.ScoreMargin < minMargin, "weak_score_margin")
	add(r.PeakScoreMargin < minMargin, "ambiguous_peak")
	add(r.ActiveRatio <= 0.01 || r.ActiveRatio >= 0.95, "unstable_subtitle_activity")
	add(audio && (r.ActiveRatio <= 0.02 || r.ActiveRatio >= 0.85), "audio_subtitle_activity_unstable")
	add(audio && (r.BaseActiveRatio <= 0.02 || r.BaseActiveRatio >= 0.85), "audio_base_activity_unstable")
	add(math.Abs(r.ScaleFactor-1) > 0.08, "unusual_scale_factor")
	add(audio && math.Abs(r.ScaleFactor-1) > 0.0001, "audio_scale_factor")
	add(strings.HasPrefix(r.Base, "audio:rms"), "rms_low_precision")
	for _, flag := range []string{"offset_over_configured_max", "low_score", "boundary_offset", "ambiguous_peak", "audio_base_activity_unstable", "audio_subtitle_activity_unstable", "audio_scale_factor"} {
		if hasRisk(*r, flag) {
			r.Confidence = ConfidenceRejected
			return
		}
	}
	for _, flag := range []string{"offset_over_120s", "weak_score_margin", "unstable_subtitle_activity", "rms_low_precision"} {
		if hasRisk(*r, flag) {
			r.Confidence = ConfidenceLow
			return
		}
	}
	r.Confidence = ConfidenceHigh
	if math.Abs(r.ScaleFactor-1) > 0.0001 {
		r.Confidence = ConfidenceMedium
	}
}

func autoApproved(r Result, opts Options) bool {
	if r.Confidence == ConfidenceRejected {
		return false
	}
	// Every risk except the specifically authorized large offset blocks writes.
	for _, flag := range r.RiskFlags {
		if flag != "offset_over_120s" {
			return false
		}
	}
	if r.Confidence == ConfidenceLow && !opts.AllowRiskyOffset {
		return false
	}
	return math.Abs(r.OffsetSeconds) <= riskyOffset || opts.AllowRiskyOffset
}

func hasRisk(r Result, flag string) bool {
	for _, risk := range r.RiskFlags {
		if risk == flag {
			return true
		}
	}
	return false
}
