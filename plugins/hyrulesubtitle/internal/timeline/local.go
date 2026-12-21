package timeline

import "math"

const (
	localMinEvents    = 9
	localSegments     = 3
	localMaxSpread    = 4 * SampleRate
	localMinScore     = 0.12
	localMinAdvantage = 0.05
)

func localUnstable(base []float64, events []event, scale float64, offset, maxOffset int) bool {
	if len(events) < localMinEvents {
		return false
	}
	// Prefix counts let each cue interval be scored in O(1), rather than the
	// original O(window * segment duration) dense local correlation.
	prefix := make([]int, len(base)+1)
	for i, v := range base {
		prefix[i+1] = prefix[i]
		if v > 0 {
			prefix[i+1]++
		}
	}
	size := (len(events) + localSegments - 1) / localSegments
	offsets := make([]int, 0, localSegments)
	conflicts := 0
	for at := 0; at < len(events); at += size {
		segment := events[at:min(at+size, len(events))]
		if len(segment) < 3 {
			continue
		}
		intervals, count := localIntervals(segment, scale)
		if count < SampleRate/2 {
			continue
		}
		scoreAt := func(delta int) float64 {
			hits := 0
			for _, interval := range intervals {
				start := max(0, min(len(base), interval[0]+offset+delta))
				end := max(0, min(len(base), interval[1]+offset+delta))
				hits += prefix[end] - prefix[start]
			}
			return float64(hits) / float64(count)
		}
		// A local segment may differ from the global fit by more than 12 seconds
		// after an edit. Search the configured absolute range, not a neighborhood
		// centered on the very global fit that this check is meant to challenge.
		expected := scoreAt(0)
		best, bestDelta := expected, 0
		for localOffset := -maxOffset; localOffset <= maxOffset; localOffset++ {
			delta := localOffset - offset
			score := scoreAt(delta)
			if score > best || (score == best && absInt(delta) < absInt(bestDelta)) {
				best, bestDelta = score, delta
			}
		}
		if best < localMinScore {
			continue
		}
		offsets = append(offsets, offset+bestDelta)
		if absInt(bestDelta) > localMaxSpread && best-expected >= localMinAdvantage {
			conflicts++
		}
	}
	if len(offsets) < 2 || conflicts < 2 {
		return false
	}
	low, high, delta := offsets[0], offsets[0], 0
	for _, v := range offsets {
		low = min(low, v)
		high = max(high, v)
		delta = max(delta, absInt(v-offset))
	}
	return high-low > localMaxSpread || delta > localMaxSpread
}

// Intervals are half-open and merged so overlapping bilingual cues count once.
func localIntervals(events []event, scale float64) ([][2]int, int) {
	intervals := make([][2]int, 0, len(events))
	for _, e := range events {
		start := max(0, int(math.RoundToEven(e.start*scale/frameMS)))
		end := max(start+1, int(math.RoundToEven(e.end*scale/frameMS))) + 1
		last := len(intervals) - 1
		if last >= 0 && start <= intervals[last][1] {
			intervals[last][1] = max(intervals[last][1], end)
			continue
		}
		intervals = append(intervals, [2]int{start, end})
	}
	count := 0
	for _, v := range intervals {
		count += v[1] - v[0]
	}
	return intervals, count
}
