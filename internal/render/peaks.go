// SPDX-License-Identifier: AGPL-3.0-or-later

package render

import (
	"math"
	"slices"
)

// PeakPoints is how many points an episode's waveform has.
const PeakPoints = 480

// peaksFrom turns the 20 ms level envelope (dBFS per window) into the
// waveform clients draw: PeakPoints values, each the RMS amplitude of its
// stretch of the episode, spread over 0.1 to 1 between the episode's own
// 2nd and 98th percentile. Podcast audio is compressed, so plain RMS barely
// varies (talk sat at 0.78 on a real episode); this spread puts talk near the
// middle, quiet stretches low, music and inserted ads high, as the design
// (design canvas Waveform) expects. One loud blip does not flatten
// the rest.
func peaksFrom(db []float64) []float64 {
	if len(db) == 0 {
		return []float64{}
	}
	n := min(PeakPoints, len(db))
	out := make([]float64, n)
	for i := range n {
		a, b := i*len(db)/n, (i+1)*len(db)/n
		var power float64
		for _, d := range db[a:b] {
			power += math.Pow(10, d/10)
		}
		out[i] = math.Sqrt(power / float64(b-a))
	}
	sorted := slices.Clone(out)
	slices.Sort(sorted)
	lo, hi := sorted[len(sorted)*2/100], sorted[min(len(sorted)-1, len(sorted)*98/100)]
	if hi <= 0 {
		return make([]float64, n)
	}
	for i, v := range out {
		f := 1.0 // a level file: all at the top
		if hi > lo {
			f = 0.1 + 0.9*max(0, min(1, (v-lo)/(hi-lo)))
		}
		out[i] = math.Round(f*1000) / 1000
	}
	return out
}
