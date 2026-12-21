package timeline

import (
	"encoding/json"
	"math"
	"math/rand"
	"reflect"
	"testing"
	"time"

	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/subtitle"
)

func fixtureDoc(count int) subtitle.Document {
	random := rand.New(rand.NewSource(1947))
	doc := subtitle.Document{Format: subtitle.SRT, Encoding: "utf-8"}
	at := 20.0
	for i := 0; i < count; i++ {
		at += 0.7 + random.Float64()*6
		end := at + 0.5 + random.Float64()*2.3
		doc.Cues = append(doc.Cues, subtitle.Cue{Start: seconds(at), End: seconds(end), Text: "reference dialogue"})
		at = end
	}
	return doc
}

func seconds(value float64) time.Duration { return time.Duration(math.Round(value * 1e9)) }

// Construct the inverse independently of Apply, including different-language text.
func candidateFor(reference subtitle.Document, offset, scale float64) subtitle.Document {
	candidate := clone(reference)
	for i, cue := range reference.Cues {
		candidate.Cues[i].Start = seconds((cue.Start.Seconds() - offset) / scale)
		candidate.Cues[i].End = seconds((cue.End.Seconds() - offset) / scale)
		candidate.Cues[i].Text = "这是不同语言的对白"
	}
	return candidate
}

func TestAlignSynthetic(t *testing.T) {
	reference := fixtureDoc(90)
	for _, tc := range []struct {
		name          string
		offset, scale float64
	}{
		{"late", -7.25, 1}, {"early", 4.8, 1},
		{"pal", 3.2, 24.0 / 25}, {"ntsc", -2.4, 24 / 23.976},
	} {
		t.Run(tc.name, func(t *testing.T) {
			candidate := candidateFor(reference, tc.offset, tc.scale)
			before := clone(candidate)
			result, err := Align(reference, candidate, Options{})
			if err != nil {
				t.Fatal(err)
			}
			if !result.Applied || math.Abs(result.OffsetSeconds-tc.offset) > 0.03 || math.Abs(result.ScaleFactor-tc.scale) > 1e-6 {
				t.Fatalf("wrong transform: %+v", summary(result))
			}
			if result.Score < 0.9 {
				t.Fatalf("unexpected score: %v", result.Score)
			}
			if !reflect.DeepEqual(before, candidate) {
				t.Fatal("analysis modified its input")
			}
			for i, cue := range result.Document.Cues {
				if absInt(int((cue.Start-reference.Cues[i].Start)/time.Millisecond)) > 30 {
					t.Fatalf("cue %d drifted", i)
				}
			}
			encoded, err := result.Document.Encode(subtitle.SRT)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = subtitle.Parse("aligned.srt", encoded); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func summary(r Result) Result { r.Document = subtitle.Document{}; return r }

func TestAlreadyAlignedAndBelowThreshold(t *testing.T) {
	reference := fixtureDoc(70)
	for _, offset := range []float64{0, 0.1} {
		candidate := candidateFor(reference, offset, 1)
		result, err := Align(reference, candidate, Options{})
		if err != nil {
			t.Fatal(err)
		}
		if result.Applied || result.Reason != "offset below threshold" {
			t.Fatalf("%+v", summary(result))
		}
		if !reflect.DeepEqual(result.Document, candidate) {
			t.Fatal("below-threshold document changed")
		}
	}
}

func TestLocalInconsistencyRejected(t *testing.T) {
	candidate := fixtureDoc(90)
	reference := clone(candidate)
	for i := range reference.Cues {
		shift := time.Duration(0)
		if i < 30 {
			shift = -8 * time.Second
		}
		if i >= 60 {
			shift = 9 * time.Second
		}
		reference.Cues[i].Start += shift
		reference.Cues[i].End += shift
	}
	result, err := Align(reference, candidate, Options{ScaleFactors: []float64{1}})
	if err != nil {
		t.Fatal(err)
	}
	if result.Applied || result.Confidence != ConfidenceRejected || !hasRisk(result, "local_alignment_unstable") {
		t.Fatalf("inconsistent edit accepted: %+v", summary(result))
	}
	if !reflect.DeepEqual(result.Document, candidate) {
		t.Fatal("refusal must retain input timings")
	}
}

func TestAmbiguousIndependentPeaksRejected(t *testing.T) {
	candidate := fixtureDoc(30)
	events, err := dialogue(candidate)
	if err != nil {
		t.Fatal(err)
	}
	values, err := subtitleActivity(events, 1)
	if err != nil {
		t.Fatal(err)
	}
	reference := make([]float64, len(values)*2+2000)
	for i := range reference {
		reference[i] = -1
	}
	copy(reference, values)
	duplicateAt := len(values) + 1000
	copy(reference[duplicateAt:], values)
	result, err := AlignVAD(VAD{Values: reference, Base: "subtitle"}, candidate, Options{MaxOffsetSeconds: 300, ScaleFactors: []float64{1}})
	if err != nil {
		t.Fatal(err)
	}
	if result.Applied || !hasRisk(result, "ambiguous_peak") {
		t.Fatalf("ambiguous match accepted: %+v", summary(result))
	}
	data, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err = json.Unmarshal(data, &fields); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"offset_seconds", "scale_factor", "score", "confidence", "score_margin", "active_ratio", "risk_flags", "applied"} {
		if _, ok := fields[key]; !ok {
			t.Fatalf("missing result field %s", key)
		}
	}
}

func TestLargeOffsetAuthorization(t *testing.T) {
	reference := fixtureDoc(100)
	candidate := candidateFor(reference, -135, 1)
	for _, allow := range []bool{false, true} {
		result, err := Align(reference, candidate, Options{MaxOffsetSeconds: 200, AllowRiskyOffset: allow})
		if err != nil {
			t.Fatal(err)
		}
		if result.Applied != allow || !hasRisk(result, "offset_over_120s") {
			t.Fatalf("allow=%v: %+v", allow, summary(result))
		}
	}
}

func TestSearchBoundaryRejected(t *testing.T) {
	reference := fixtureDoc(60)
	for _, offset := range []float64{-12, 12} {
		result, err := Align(reference, candidateFor(reference, offset, 1), Options{MaxOffsetSeconds: 12})
		if err != nil {
			t.Fatal(err)
		}
		if result.Applied || !hasRisk(result, "boundary_offset") || math.Abs(result.OffsetSeconds-offset) > 0.02 {
			t.Fatalf("boundary: %+v", summary(result))
		}
	}
}
