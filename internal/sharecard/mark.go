// SPDX-License-Identifier: AGPL-3.0-or-later

package sharecard

import (
	"image"
	"image/color"
	"math"
)

// The Phon ring mark, "mid" cut, as phonRingPaths('mid') in
// design canvas PhonMark: waveform A wrapped into an o, five rings
// (the spine and two each side) in a 1024 box drawn at 0.92, strokes 24
// units, the outer inner-side ring the accent at 1.6×.

type markRing struct {
	pts    []pt // closed, in the 1024 box
	accent bool
}

var markRings = func() []markRing {
	const g = 13.0
	mo := [2]float64{g * 3, g * 6.5}
	ma := [2]float64{80 * math.Pow(0.5, 0.9), 80}
	spine := make([]pt, 0, 200)
	for i := range 200 {
		a := float64(i) / 200 * 2 * math.Pi
		spine = append(spine, pt{512 + 268*math.Sin(a), 512 - 268*math.Cos(a)})
	}
	return []markRing{
		{ringLine(-1, mo[1], ma[1]), true},
		{ringLine(-1, mo[0], ma[0]), false},
		{spine, false},
		{ringLine(1, mo[0], ma[0]), false},
		{ringLine(1, mo[1], ma[1]), false},
	}
}()

// ringLine is phonRingLine: a gentle envelope round a circle of radius 268,
// blended into its start so the loop has no seam, smoothed through midpoints.
func ringLine(side, off, amp float64) []pt {
	const N = 200
	f := func(u float64) float64 {
		return math.Pow(wfNoise(u*13, 11)*0.6+wfNoise(u*5+2, 5)*0.55, 1.7) * 0.7
	}
	pts := make([]pt, N)
	for i := range N {
		a, t := float64(i)/N*2*math.Pi, float64(i)/N
		w := 0.0
		if t >= 0.85 {
			w = (t - 0.85) / 0.15
		}
		w = w * w * (3 - 2*w)
		e := f(t)*(1-w) + f(t-1)*w
		r := 268 + side*(off+e*amp)
		pts[i] = pt{512 + math.Sin(a)*r, 512 - math.Cos(a)*r}
	}
	return quadLoop(pts)
}

// drawMark draws the bare ring glyph (no tile) in a size×size box at x, y.
func drawMark(dst *image.RGBA, x, y, size float64, ink, accent color.NRGBA) {
	k := size / 1024 * 0.92
	for _, r := range markRings {
		pts := make([]pt, len(r.pts))
		for i, q := range r.pts {
			pts[i] = pt{x + size/2 + (q.x-512)*k, y + size/2 + (q.y-512)*k}
		}
		sw, c := 24*k, ink
		if r.accent {
			sw, c = 24*1.6*k, accent
		}
		fill(dst, strokeOutline(pts, sw, true, false), c)
	}
}
