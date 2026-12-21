package timeline

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"sort"
)

const pcmSamples = 160 // 16 kHz * 10 ms

func readPCM(reader io.Reader, detector SpeechDetector) ([]float64, error) {
	raw := make([]byte, pcmSamples*2)
	samples := make([]int16, pcmSamples)
	frames := make([]float64, 0, SampleRate*60)
	for {
		n, err := io.ReadFull(reader, raw)
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			if n%2 != 0 {
				return nil, fmt.Errorf("truncated PCM sample")
			}
			break // Hyrule ignores an incomplete final 10 ms frame.
		}
		if err != nil {
			return nil, fmt.Errorf("read PCM: %w", err)
		}
		if len(frames) >= maxFeatureFrames {
			return nil, ErrFeatureLimit
		}
		energy := 0.0
		for i := range samples {
			samples[i] = int16(binary.LittleEndian.Uint16(raw[2*i:]))
			value := float64(samples[i])
			energy += value * value
		}
		if detector == nil {
			frames = append(frames, math.Log1p(math.Sqrt(energy/pcmSamples)))
			continue
		}
		active, err := detector(samples)
		if err != nil {
			return nil, fmt.Errorf("speech detector: %w", err)
		}
		value := -1.0
		if active {
			value = 1
		}
		frames = append(frames, value)
	}
	if len(frames) < SampleRate {
		return nil, ErrInsufficientFeatures
	}
	if detector == nil {
		frames = rmsActivity(frames)
	}
	ratio := activeRatio(frames)
	if ratio <= 0.002 || ratio >= 0.998 {
		return nil, ErrUnstableAudio
	}
	return frames, nil
}

func rmsActivity(logEnergies []float64) []float64 {
	ordered := append([]float64(nil), logEnergies...)
	sort.Float64s(ordered)
	low, high := percentile(ordered, 0.20), percentile(ordered, 0.92)
	threshold := low + math.Max((high-low)*0.32, 0.12)
	prefix := make([]int, len(logEnergies)+1)
	for i, value := range logEnergies {
		prefix[i+1] = prefix[i]
		if value >= threshold {
			prefix[i+1]++
		}
	}
	values := make([]float64, len(logEnergies))
	for i := range values {
		// Seven-frame centered average >= 0.36 means at least three active frames.
		count := prefix[min(len(values), i+4)] - prefix[max(0, i-3)]
		values[i] = -1
		if count >= 3 {
			values[i] = 1
		}
	}
	return values
}

func percentile(sorted []float64, quantile float64) float64 {
	position := float64(len(sorted)-1) * quantile
	lo, hi := int(math.Floor(position)), int(math.Ceil(position))
	fraction := position - float64(lo)
	return sorted[lo]*(1-fraction) + sorted[hi]*fraction
}
