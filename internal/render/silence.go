// SPDX-License-Identifier: AGPL-3.0-or-later

package render

import "sort"

// levelWindow is the length of one window of the level envelope, in seconds.
const levelWindow = 0.02

// trimParams controls silence trimming.
type trimParams struct {
	belowSpeech float64 // a window is silent when this many dB under the speech level
	minSilence  float64 // only silences at least this long are shortened (s)
	keep        float64 // how much of each silence is kept, split across both edges (s)
}

// defaultTrim is the spike's setting. It has not been tuned by ear yet; bump
// editVersion when it changes.
var defaultTrim = trimParams{belowSpeech: 32, minSilence: 0.55, keep: 0.30}

// publishedCuts turns whole silences into cuts that keep `keep` of each,
// split across both edges.
func publishedCuts(silences []Range, keep float64) []Range {
	out := make([]Range, 0, len(silences))
	for _, s := range silences {
		if s.End-s.Start > keep {
			out = append(out, Range{s.Start + keep/2, s.End - keep/2})
		}
	}
	return out
}

// speechLevel is the 90th percentile window level: a stable stand-in for "how
// loud speech is in this file", so the silence threshold is relative and
// works on quiet and loud recordings alike.
func speechLevel(db []float64) float64 {
	if len(db) == 0 {
		return -120
	}
	s := append([]float64(nil), db...)
	sort.Float64s(s)
	return s[len(s)*9/10]
}

// silenceCuts returns the source ranges to drop, given the level in dBFS of
// consecutive windows of the given length in seconds.
func silenceCuts(db []float64, window float64, p trimParams) []Range {
	if p.keep >= p.minSilence {
		return nil // would cut nothing, or a negative amount
	}
	thr := speechLevel(db) - p.belowSpeech
	var cuts []Range
	start := -1
	flush := func(end int) {
		if start < 0 {
			return
		}
		a, b := float64(start)*window, float64(end)*window
		if b-a >= p.minSilence-1e-9 {
			cuts = append(cuts, Range{a + p.keep/2, b - p.keep/2})
		}
		start = -1
	}
	for i, v := range db {
		if v < thr {
			if start < 0 {
				start = i
			}
		} else {
			flush(i)
		}
	}
	flush(len(db))
	return cuts
}
