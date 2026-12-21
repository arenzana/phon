// SPDX-License-Identifier: AGPL-3.0-or-later

package sharecard

import (
	"image"
	"image/color"
	"math"

	"golang.org/x/image/draw"
)

// A port of design canvas Waveform, variant A (engraved hairlines),
// including its zoomed-in mode (from/to) and the made-up envelope it shows
// when there is no analysis.

const waveSeed = 154

// mulberry32, as wfRand.
func wfRand(seed uint32) func() float64 {
	s := seed
	return func() float64 {
		s += 0x6D2B79F5
		t := (s ^ (s >> 15)) * (1 | s)
		t = (t + (t^(t>>7))*(61|t)) ^ t
		return float64(t^(t>>14)) / 4294967296
	}
}

// neutralPeaks is a stock waveform: a believable episode (intro, ad, talk with
// pauses, a quieter guest, a read, outro), for when the analysis is missing.
func neutralPeaks(seed uint32, n int) []float64 {
	r := wfRand(seed)
	type part struct {
		units int
		kind  string
	}
	plan := []part{{2, "music"}, {5, "ad"}, {12, "talk"}, {4, "guest"}, {12, "talk"}, {2, "read"}, {20, "talk"}, {14, "talk"}, {5, "talk"}, {1, "music"}}
	out := make([]float64, n)
	i, acc := 0, 0
	walk, pause := 0.0, 0
	for _, p := range plan {
		acc += p.units
		start, end := i, int(math.Round(float64(acc)/77*float64(n)))
		ln := max(1, end-start)
		for ; i < end; i++ {
			edge := min(i-start, end-1-i)
			var v float64
			switch p.kind {
			case "music":
				v = 0.7 + 0.05*(r()-0.5)
				if edge < 3 {
					v *= 0.45 + 0.18*float64(edge)
				}
			case "ad":
				v = 0.86 + 0.04*(r()-0.5)
			default:
				walk = walk*0.9 + (r()-0.5)*0.09
				base, jit := 0.53, 0.17
				if p.kind == "guest" {
					base = 0.4
				} else if p.kind == "read" {
					base, jit = 0.6, 0.08
				}
				v = base + walk + jit*(r()-0.5)
				if pause > 0 {
					v = 0.08 + 0.09*r()
					pause--
				} else if r() < 0.034 {
					pause = 1 + int(math.Floor(r()*2))
				} else if r() < 0.028 {
					v += 0.16 + 0.14*r()
				}
			}
			if edge == 0 && ln > 2 {
				v *= 0.3
			}
			out[i] = math.Max(0.04, math.Min(1, v))
		}
	}
	return out
}

func smooth(a []float64, rad int) []float64 {
	out := a
	for range 2 {
		b := make([]float64, len(out))
		for i := range out {
			s, c := 0.0, 0
			for k := -rad; k <= rad; k++ {
				if j := i + k; j >= 0 && j < len(out) {
					s += out[j]
					c++
				}
			}
			b[i] = s / float64(c)
		}
		out = b
	}
	return out
}

func wfAt(a []float64, t float64) float64 {
	t = math.Max(0, math.Min(1, t))
	x := t * float64(len(a)-1)
	i := int(math.Floor(x))
	f := x - float64(i)
	v := a[i] + (a[min(i+1, len(a)-1)]-a[i])*f
	return math.Max(0, math.Min(1, (v-0.2)/0.7))
}

func wfNoise(x float64, seed int32) float64 {
	h := func(i int64) float64 {
		t := (uint32(int32(i)) ^ uint32(seed)) * 0x2C1B3C6D
		t ^= 0x297A2D39
		t = (t ^ (t >> 15)) * 0x85EBCA6B
		t ^= t >> 13
		return float64(t%10000) / 10000
	}
	i := math.Floor(x)
	f := x - i
	u := f * f * (3 - 2*f)
	return h(int64(i)) + (h(int64(i)+1)-h(int64(i)))*u
}

// wfFine adds speech-like detail (syllables, short word gaps) on top of a
// coarse envelope when zoomed in; sec is the time on the episode in seconds.
func wfFine(env []float64, u, sec float64) float64 {
	base := wfAt(env, u)
	syl, word := wfNoise(sec*2.1, waveSeed), wfNoise(sec*0.55+77, waveSeed+1)
	k := 1.0
	if word < 0.2 {
		k = 0.25
	}
	return math.Max(0, math.Min(1, base*(0.4+0.75*syl)*k))
}

// waveLines gives the 11 polylines of variant A in a w×h box: the centre
// line and five each side. from/to (0..1) zoom into part of the episode,
// whose length in seconds drives the zoomed-in detail.
func waveLines(peaks []float64, w, h float64, lines int, gap, from, to, duration float64) [][]pt {
	if len(peaks) < 2 {
		peaks = neutralPeaks(waveSeed, 480)
	}
	if duration <= 0 {
		duration = 4084
	}
	cy, half := h/2, h/2-1
	m := int(math.Max(24, math.Min(360, math.Round(w/2.5))))
	xs := make([]float64, m)
	for j := range xs {
		xs[j] = float64(j) / float64(m-1) * w
	}
	env := smooth(peaks, 2)
	zoom := to-from < 0.5
	e := make([]float64, m)
	for j := range e {
		u := from + float64(j)/float64(m-1)*(to-from)
		if zoom {
			e[j] = wfFine(env, u, u*duration)
		} else {
			e[j] = wfAt(env, u)
		}
	}
	K := max(1, lines)
	g := math.Min(gap, half*0.45/float64(K))
	amp := half - float64(K)*g - 0.6
	centre := make([]pt, m)
	for j, x := range xs {
		centre[j] = pt{x, cy}
	}
	out := [][]pt{centre}
	for _, side := range []float64{-1, 1} {
		for k := range K {
			wk := math.Pow(float64(k+1)/float64(K), 0.9)
			ph := float64(k) * 1.7
			if side > 0 {
				ph += 0.9
			}
			l := make([]pt, m)
			for j, x := range xs {
				l[j] = pt{x, cy + side*(g*(float64(k)+0.6)+e[j]*amp*wk+0.3*math.Sin(x*0.055+ph)*(0.25+e[j])*float64(k+1)/float64(K))}
			}
			out = append(out, l)
		}
	}
	return out
}

type wave struct {
	x, y, w, h   float64
	gap, sw      float64
	from, to     float64
	progress     float64
	played, rest float64 // opacities
	ink, head    color.NRGBA
}

// drawWave draws the wave: strokes left of the playhead at played opacity,
// right of it at rest, then the playhead (full height, 1.25 px, round caps).
func drawWave(dst *image.RGBA, wv wave, peaks []float64, duration float64) {
	ls := waveLines(peaks, wv.w, wv.h, 5, wv.gap, wv.from, wv.to, duration)
	var p path
	for _, l := range ls {
		sm := quadSmooth(l)
		for i := range sm {
			sm[i].x += wv.x
			sm[i].y += wv.y
		}
		p = append(p, strokeOutline(sm, wv.sw, false, true)...)
	}
	m, at := p.mask(dst.Bounds())
	if m != nil {
		pw := wv.x + math.Round(wv.w*math.Max(0, math.Min(1, wv.progress))*10)/10
		split := int(math.Round(pw)) - at.X
		mb := m.Bounds()
		left := image.Rect(mb.Min.X, mb.Min.Y, max(mb.Min.X, min(mb.Max.X, split)), mb.Max.Y)
		right := image.Rect(left.Max.X, mb.Min.Y, mb.Max.X, mb.Max.Y)
		draw.DrawMask(dst, left.Add(at), image.NewUniform(alpha(wv.ink, wv.played)), image.Point{}, m, left.Min, draw.Over)
		draw.DrawMask(dst, right.Add(at), image.NewUniform(alpha(wv.ink, wv.rest)), image.Point{}, m, right.Min, draw.Over)
	}
	hx := wv.x + math.Round(wv.w*math.Max(0, math.Min(1, wv.progress))*10)/10
	fill(dst, strokeOutline([]pt{{hx, wv.y}, {hx, wv.y + wv.h}}, 1.25, false, true), wv.head)
}
