// SPDX-License-Identifier: AGPL-3.0-or-later

package render

import (
	"slices"
	"testing"
)

func TestPeaksFrom(t *testing.T) {
	// An hour at 20 ms: talk at -20 dBFS, a louder ad (+5 dB) in the first
	// tenth, a pause in the middle, and one very loud blip.
	db := make([]float64, 180000)
	for i := range db {
		switch {
		case i < 18000:
			db[i] = -15
		case i >= 90000 && i < 91000:
			db[i] = -60
		default:
			db[i] = -20
		}
	}
	db[150000] = 0
	p := peaksFrom(db)
	if len(p) != PeakPoints {
		t.Fatalf("%d points", len(p))
	}
	if p[10] != 1 {
		t.Errorf("ad: %v", p[10])
	}
	if p[300] != 0.1 {
		t.Errorf("talk, the quiet end of this file: %v", p[300])
	}
	if p[240] != 0.1 {
		t.Errorf("the pause's point: %v", p[240])
	}
	if p[400] <= p[401] || p[401] != 0.1 {
		t.Errorf("the blip raises its own point only: %v %v", p[400], p[401])
	}
	// Talk that varies spreads over the range.
	var mixed []float64
	for i := range 48000 {
		mixed = append(mixed, -20-float64(i%4800)/480) // -20 to -30 dB ramps
	}
	q := peaksFrom(mixed)
	s := slices.Clone(q)
	slices.Sort(s)
	if s[0] != 0.1 || s[len(s)-1] != 1 || s[len(s)/2] < 0.3 || s[len(s)/2] > 0.7 {
		t.Errorf("spread: min %v median %v max %v", s[0], s[len(s)/2], s[len(s)-1])
	}
	if got := peaksFrom(nil); len(got) != 0 {
		t.Error("no audio")
	}
	if got := peaksFrom([]float64{-20, -20, -20}); len(got) != 3 {
		t.Errorf("short file: %d points", len(got))
	}
}
