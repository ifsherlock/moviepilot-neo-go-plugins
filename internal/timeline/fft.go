package timeline

import (
	"math"
	"math/cmplx"
)

// correlate returns sum(ref[t+offset] * sub[t]) for every overlap.
// Missing samples contribute zero, preserving Hyrule's uncentered score.
func correlate(ref, sub []float64) []float64 {
	size := 1
	for size < len(ref)+len(sub) {
		size <<= 1
	}
	a, b := make([]complex128, size), make([]complex128, size)
	for i, v := range ref {
		a[i] = complex(v, 0)
	}
	for i, v := range sub {
		b[len(sub)-1-i] = complex(v, 0)
	}
	fft(a, false)
	fft(b, false)
	for i := range a {
		a[i] *= b[i]
	}
	fft(a, true)
	scores := make([]float64, len(ref)+len(sub)-1)
	for i := range scores {
		// Signed activity products are integers; remove FFT round-off so equal
		// peaks remain equal and ratio ordering does not depend on transform size.
		scores[i] = math.Round(real(a[i]))
	}
	return scores
}

func fft(values []complex128, inverse bool) {
	n := len(values)
	for i, j := 1, 0; i < n; i++ {
		bit := n >> 1
		for j&bit != 0 {
			j ^= bit
			bit >>= 1
		}
		j ^= bit
		if i < j {
			values[i], values[j] = values[j], values[i]
		}
	}
	sign := -1.0
	if inverse {
		sign = 1
	}
	for width := 2; width <= n; width <<= 1 {
		step := cmplx.Rect(1, sign*2*math.Pi/float64(width))
		for start := 0; start < n; start += width {
			w := complex(1, 0)
			for j := 0; j < width/2; j++ {
				u, v := values[start+j], values[start+j+width/2]*w
				values[start+j], values[start+j+width/2] = u+v, u-v
				w *= step
			}
		}
	}
	if inverse {
		for i := range values {
			values[i] /= complex(float64(n), 0)
		}
	}
}

type fit struct {
	offset                             int
	score, peakMargin, scale, activity float64
}

func bestFit(ref, sub []float64, maxOffset int) fit {
	scores := correlate(ref, sub)
	best := fit{score: math.Inf(-1)}
	// Descending order matches the original reversed convolution's tie order.
	for offset := maxOffset; offset >= -maxOffset; offset-- {
		index := len(sub) - 1 + offset
		if index < 0 || index >= len(scores) {
			continue
		}
		if scores[index] > best.score {
			best.offset, best.score = offset, scores[index]
		}
	}
	second := math.Inf(-1)
	for offset := -maxOffset; offset <= maxOffset; offset++ {
		index := len(sub) - 1 + offset
		if index < 0 || index >= len(scores) || absInt(offset-best.offset) <= 5*SampleRate {
			continue
		}
		second = math.Max(second, scores[index])
	}
	// No independent peak in the search window: serialize a finite margin.
	if math.IsInf(second, -1) {
		second = best.score - float64(len(sub))
	}
	best.peakMargin = (best.score - second) / float64(len(sub))
	best.score /= float64(len(sub))
	best.activity = activeRatio(sub)
	return best
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
