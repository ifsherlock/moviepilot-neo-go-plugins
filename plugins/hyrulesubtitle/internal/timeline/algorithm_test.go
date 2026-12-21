package timeline

import (
	"errors"
	"math"
	"math/rand"
	"reflect"
	"testing"
	"time"

	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/subtitle"
)

func TestFFTAgainstDirectCorrelation(t *testing.T) {
	random := rand.New(rand.NewSource(299))
	for _, size := range [][2]int{{1, 1}, {7, 3}, {13, 25}, {100, 63}, {129, 256}} {
		ref, sub := make([]float64, size[0]), make([]float64, size[1])
		for i := range ref {
			ref[i] = float64(random.Intn(2)*2 - 1)
		}
		for i := range sub {
			sub[i] = float64(random.Intn(2)*2 - 1)
		}
		got := correlate(ref, sub)
		for offset := -len(sub) + 1; offset < len(ref); offset++ {
			expected := 0.0
			for i, v := range sub {
				if i+offset >= 0 && i+offset < len(ref) {
					expected += v * ref[i+offset]
				}
			}
			if math.Abs(got[len(sub)-1+offset]-expected) > 1e-8 {
				t.Fatalf("size %v offset %d: got %v want %v", size, offset, got[len(sub)-1+offset], expected)
			}
		}
	}
}

func TestSubtitleActivityRoundingAndUnion(t *testing.T) {
	values, err := subtitleActivity([]event{{11, 29}, {20, 45}, {1000, 1010}}, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(values) != 103 {
		t.Fatalf("length=%d", len(values))
	}
	for i, v := range values {
		expected := -1.0
		if (i >= 2 && i <= 4) || i == 100 || i == 101 {
			expected = 1
		}
		if v != expected {
			t.Fatalf("frame %d: got %v want %v", i, v, expected)
		}
	}
	intervals, count := localIntervals([]event{{11, 29}, {20, 45}}, 1)
	if count != 4 || len(intervals) != 1 || intervals[0] != [2]int{1, 5} {
		t.Fatalf("%v %v", intervals, count)
	}
}

func TestDialogueCleaningAndSort(t *testing.T) {
	doc := fixtureDoc(5)
	doc.Cues[0], doc.Cues[4] = doc.Cues[4], doc.Cues[0]
	doc.Cues = append(doc.Cues, subtitle.Cue{Start: time.Second, End: 2 * time.Second, Text: "{\\pos(1,2)}<i>...！</i>"})
	doc.Cues = append(doc.Cues, subtitle.Cue{Start: time.Second, End: 2 * time.Second, Text: "comment", Fields: map[string]string{"type": "Comment"}})
	events, err := dialogue(doc)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 5 {
		t.Fatalf("dialogue count=%d", len(events))
	}
	for i := 1; i < len(events); i++ {
		if events[i].start < events[i-1].start {
			t.Fatal("unsorted events")
		}
	}
}

func TestApplyMetadataClampingAndRounding(t *testing.T) {
	doc := subtitle.Document{Format: subtitle.ASS, Encoding: "utf-8", Header: []string{"styles"}, Footer: []string{"footer"}, Cues: []subtitle.Cue{
		{ID: "id", Start: time.Second, End: 2 * time.Second, Text: "{\\i1}你好", Settings: "align:start", Fields: map[string]string{"style": "Default"}},
		{Start: 2 * time.Second, End: 4 * time.Second, Text: "line"},
	}}
	out, err := Apply(doc, -3, 1.25)
	if err != nil {
		t.Fatal(err)
	}
	if out.Cues[0].Start != 0 || out.Cues[0].End != 1250*time.Millisecond {
		t.Fatalf("clamp: %+v", out.Cues[0])
	}
	if out.Cues[1].Start != 0 || out.Cues[1].End != 2*time.Second {
		t.Fatalf("partial clamp: %+v", out.Cues[1])
	}
	if out.Cues[0].Text != doc.Cues[0].Text || out.Cues[0].Settings != doc.Cues[0].Settings || out.Format != doc.Format {
		t.Fatal("metadata lost")
	}
	out.Header[0] = "modified"
	out.Footer[0] = "modified"
	out.Cues[0].Fields["style"] = "modified"
	if doc.Header[0] != "styles" || doc.Footer[0] != "footer" || doc.Cues[0].Fields["style"] != "Default" {
		t.Fatal("mutable metadata shared")
	}
	rounded, err := Apply(subtitle.Document{Format: subtitle.SRT, Cues: []subtitle.Cue{{Start: 1001 * time.Millisecond, End: 2003 * time.Millisecond, Text: "round"}}}, 0.0005, 1.5)
	if err != nil {
		t.Fatal(err)
	}
	if rounded.Cues[0].Start != 1502*time.Millisecond || rounded.Cues[0].End != 3004*time.Millisecond {
		t.Fatalf("Python rounding: %+v", rounded.Cues[0])
	}
}

func TestInvalidInputs(t *testing.T) {
	reference := fixtureDoc(10)
	for _, opts := range []Options{{MaxOffsetSeconds: math.NaN()}, {MinOffsetSeconds: -1}, {ScaleFactors: []float64{0}}, {ScaleFactors: []float64{math.Inf(1)}}} {
		if _, err := Align(reference, reference, opts); !errors.Is(err, ErrInvalidOptions) {
			t.Fatalf("%+v: %v", opts, err)
		}
	}
	insufficient := clone(reference)
	insufficient.Cues = insufficient.Cues[:3]
	if _, err := Align(reference, insufficient, Options{}); !errors.Is(err, ErrInsufficientDialogue) {
		t.Fatal(err)
	}
	bad := clone(reference)
	bad.Cues[0].End = bad.Cues[0].Start
	if _, err := Align(reference, bad, Options{}); !errors.Is(err, subtitle.ErrInvalidTiming) {
		t.Fatal(err)
	}
	if _, err := AlignVAD(VAD{Values: []float64{1}}, reference, Options{}); !errors.Is(err, ErrInsufficientFeatures) {
		t.Fatal(err)
	}
	if _, err := AlignVAD(VAD{Values: make([]float64, 100)}, reference, Options{}); !errors.Is(err, ErrInvalidActivity) {
		t.Fatal(err)
	}
	if _, err := Apply(reference, math.Inf(1), 1); !errors.Is(err, ErrInvalidOptions) {
		t.Fatal(err)
	}
	if _, err := Apply(reference, 0, -1); !errors.Is(err, ErrInvalidOptions) {
		t.Fatal(err)
	}
	if _, err := Apply(reference, 1e30, 1); !errors.Is(err, subtitle.ErrInvalidTiming) {
		t.Fatal(err)
	}
	if _, err := subtitleActivity([]event{{0, 1e30}}, 1); !errors.Is(err, ErrFeatureLimit) {
		t.Fatal(err)
	}
	opts, err := normalizeOptions(Options{MaxOffsetSeconds: 1000, ScaleFactors: []float64{1, 1, 1.00000001, 0.96}})
	if err != nil || opts.MaxOffsetSeconds != 300 || !reflect.DeepEqual(opts.ScaleFactors, []float64{1, 0.96}) {
		t.Fatalf("%+v %v", opts, err)
	}
}

func TestConfidenceAndRiskPolicy(t *testing.T) {
	good := Result{Base: "subtitle", OffsetSeconds: 3, ScaleFactor: 1, Score: 0.8, ScoreMargin: 0.1, PeakScoreMargin: 0.1, ActiveRatio: 0.3, BaseActiveRatio: 0.3}
	for _, tc := range []struct {
		name       string
		change     func(*Result)
		risk       string
		confidence Confidence
	}{
		{"large", func(r *Result) { r.OffsetSeconds = 130 }, "offset_over_120s", ConfidenceLow},
		{"max", func(r *Result) { r.OffsetSeconds = 201 }, "offset_over_configured_max", ConfidenceRejected},
		{"score", func(r *Result) { r.Score = 0.01 }, "low_score", ConfidenceRejected},
		{"margin", func(r *Result) { r.ScoreMargin = 0 }, "weak_score_margin", ConfidenceLow},
		{"peak", func(r *Result) { r.PeakScoreMargin = 0 }, "ambiguous_peak", ConfidenceRejected},
		{"activity", func(r *Result) { r.ActiveRatio = 0.99 }, "unstable_subtitle_activity", ConfidenceLow},
		{"audio_density", func(r *Result) { r.Base = "audio:vad"; r.BaseActiveRatio = 0.99 }, "audio_base_activity_unstable", ConfidenceRejected},
		{"audio_subtitle", func(r *Result) { r.Base = "audio:vad"; r.ActiveRatio = 0.01 }, "audio_subtitle_activity_unstable", ConfidenceRejected},
		{"audio_scale", func(r *Result) { r.Base = "audio:vad"; r.ScaleFactor = 0.96 }, "audio_scale_factor", ConfidenceRejected},
		{"rms", func(r *Result) { r.Base = "audio:rms" }, "rms_low_precision", ConfidenceLow},
		{"unusual", func(r *Result) { r.ScaleFactor = 1.1 }, "unusual_scale_factor", ConfidenceMedium},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result := good
			tc.change(&result)
			opts := Options{MaxOffsetSeconds: 200, AllowRiskyOffset: true}
			assessConfidence(&result, opts)
			if result.Confidence != tc.confidence || !hasRisk(result, tc.risk) {
				t.Fatalf("%+v", summary(result))
			}
			if autoApproved(result, opts) != (tc.risk == "offset_over_120s") {
				t.Fatalf("incorrect authorization: %+v", summary(result))
			}
		})
	}
}
