package timeline

import (
	"bytes"
	"io"
	"testing"
	"time"
)

func TestLocalSearchCoversConfiguredRange(t *testing.T) {
	for _, shifts := range [][3]int{{-8, 0, 9}, {-15, 0, 20}, {0, 18, 36}} {
		candidate := fixtureDoc(90)
		reference := clone(candidate)
		for i := range reference.Cues {
			delta := time.Duration(shifts[i/30]) * time.Second
			reference.Cues[i].Start += delta
			reference.Cues[i].End += delta
		}
		result, err := Align(reference, candidate, Options{ScaleFactors: []float64{1}})
		if err != nil {
			t.Fatal(err)
		}
		if result.Applied || result.Confidence != ConfidenceRejected || !hasRisk(result, "local_alignment_unstable") {
			t.Fatalf("shifts %v: %+v", shifts, summary(result))
		}
	}
}

func TestDiagnosticBufferIsBoundedThroughIOCopy(t *testing.T) {
	var diagnostics diagnosticBuffer
	data := bytes.Repeat([]byte{'x'}, 100000)
	n, err := io.Copy(&diagnostics, bytes.NewBuffer(data))
	if err != nil || n != int64(len(data)) {
		t.Fatalf("copy: %d %v", n, err)
	}
	if diagnostics.buffer.Len() != 32768 {
		t.Fatalf("unbounded diagnostics: %d", diagnostics.buffer.Len())
	}
}
