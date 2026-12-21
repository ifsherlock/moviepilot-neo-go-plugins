package timeline

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"testing"

	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/subtitle"
)

func fixturePCM(doc subtitle.Document, duration float64) []byte {
	data := make([]byte, int(duration*16000)*2)
	for _, cue := range doc.Cues {
		for i := int(cue.Start.Seconds() * 16000); i < int(cue.End.Seconds()*16000) && i*2 < len(data); i++ {
			sample := int16(9000 * math.Sin(2*math.Pi*220*float64(i)/16000))
			binary.LittleEndian.PutUint16(data[2*i:], uint16(sample))
		}
	}
	return data
}

func fixtureWAV(doc subtitle.Document, duration float64) []byte {
	pcm := fixturePCM(doc, duration)
	data := make([]byte, 44+len(pcm))
	copy(data, "RIFF")
	binary.LittleEndian.PutUint32(data[4:], uint32(36+len(pcm)))
	copy(data[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(data[16:], 16)
	binary.LittleEndian.PutUint16(data[20:], 1)
	binary.LittleEndian.PutUint16(data[22:], 1)
	binary.LittleEndian.PutUint32(data[24:], 16000)
	binary.LittleEndian.PutUint32(data[28:], 32000)
	binary.LittleEndian.PutUint16(data[32:], 2)
	binary.LittleEndian.PutUint16(data[34:], 16)
	copy(data[36:], "data")
	binary.LittleEndian.PutUint32(data[40:], uint32(len(pcm)))
	copy(data[44:], pcm)
	return data
}

func energyDetector(frame []int16) (bool, error) {
	sum := 0.0
	for _, sample := range frame {
		value := float64(sample)
		sum += value * value
	}
	return sum/float64(len(frame)) > 10000, nil
}

func TestPCMActivityAgainstKnownDialogue(t *testing.T) {
	reference := fixtureDoc(12)
	pcm := fixturePCM(reference, reference.Cues[len(reference.Cues)-1].End.Seconds()+2)
	for _, tc := range []struct {
		name     string
		detector SpeechDetector
	}{
		{"rms", nil}, {"native_detector", energyDetector},
	} {
		t.Run(tc.name, func(t *testing.T) {
			values, err := readPCM(bytes.NewReader(pcm), tc.detector)
			if err != nil {
				t.Fatal(err)
			}
			events, err := dialogue(reference)
			if err != nil {
				t.Fatal(err)
			}
			truth, err := subtitleActivity(events, 1)
			if err != nil {
				t.Fatal(err)
			}
			mistakes := 0
			for i := range truth {
				if truth[i] != values[i] {
					mistakes++
				}
			}
			if mistakes > len(reference.Cues)*3 {
				t.Fatalf("%d frame errors", mistakes)
			}
		})
	}
}

func TestPCMSilenceDensityAndErrors(t *testing.T) {
	for _, tc := range []struct {
		name     string
		data     []byte
		detector SpeechDetector
		expected error
	}{
		{"silence", make([]byte, 32000), nil, ErrUnstableAudio},
		{"speech_only", make([]byte, 32000), func([]int16) (bool, error) { return true, nil }, ErrUnstableAudio},
		{"too_short", make([]byte, 3200), nil, ErrInsufficientFeatures},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := readPCM(bytes.NewReader(tc.data), tc.detector); !errors.Is(err, tc.expected) {
				t.Fatal(err)
			}
		})
	}
	detectorErr := errors.New("native detector failed")
	if _, err := readPCM(bytes.NewReader(make([]byte, 32000)), func([]int16) (bool, error) { return false, detectorErr }); !errors.Is(err, detectorErr) {
		t.Fatal(err)
	}
	if _, err := readPCM(failingReader{}, nil); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatal(err)
	}
	if _, err := readPCM(bytes.NewReader([]byte{1}), nil); err == nil {
		t.Fatal("odd byte count accepted")
	}
}

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestAudioPolicyUsesSameAlignment(t *testing.T) {
	reference := fixtureDoc(70)
	events, err := dialogue(reference)
	if err != nil {
		t.Fatal(err)
	}
	values, err := subtitleActivity(events, 1)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		base    string
		applied bool
	}{
		{"audio:vad", true}, {"audio:rms", false},
	} {
		result, err := AlignVAD(VAD{Values: values, Base: tc.base}, candidateFor(reference, -4.5, 1), Options{})
		if err != nil {
			t.Fatal(err)
		}
		if result.Applied != tc.applied || math.Abs(result.OffsetSeconds+4.5) > 0.02 {
			t.Fatalf("%+v", summary(result))
		}
		if tc.base == "audio:rms" && !hasRisk(result, "rms_low_precision") {
			t.Fatal("RMS precision flag missing")
		}
	}
}
