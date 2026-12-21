// SPDX-License-Identifier: AGPL-3.0-or-later

package clip

import (
	"encoding/binary"
	"math"
	"slices"
)

// envelope turns 16-bit mono PCM into n RMS levels spread over 0.1 to 1
// between the clip's own 2nd and 98th percentile (as render.peaksFrom does
// for a whole episode), so the clip's waveform has shape even in steady talk.
func envelope(pcm []byte, n int) []float64 {
	samples := len(pcm) / 2
	if samples < n || n < 2 {
		return nil
	}
	out := make([]float64, n)
	for i := range n {
		a, b := i*samples/n, (i+1)*samples/n
		var p float64
		for j := a; j < b; j++ {
			v := float64(int16(binary.LittleEndian.Uint16(pcm[2*j:]))) / 32768
			p += v * v
		}
		out[i] = math.Sqrt(p / float64(b-a))
	}
	sorted := slices.Clone(out)
	slices.Sort(sorted)
	lo, hi := sorted[n*2/100], sorted[min(n-1, n*98/100)]
	for i, v := range out {
		f := 1.0
		if hi > lo {
			f = 0.1 + 0.9*max(0, min(1, (v-lo)/(hi-lo)))
		}
		out[i] = f
	}
	return out
}

// The rest ports waveLines in web/src/ui/Waveform.tsx (variant A).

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

func at(a []float64, t float64) float64 {
	x := t * float64(len(a)-1)
	i := int(math.Floor(x))
	f := x - float64(i)
	v := a[i] + (a[min(i+1, len(a)-1)]-a[i])*f
	return math.Max(0, math.Min(1, (v-0.2)/0.7))
}

type pt struct{ x, y float64 }

func waveLines(peaks []float64, w, h float64, lines int, gap float64) [][]pt {
	if len(peaks) < 2 {
		return nil
	}
	cy, half := h/2, h/2-1
	m := int(math.Max(24, math.Min(360, math.Round(w/2.5))))
	xs := make([]float64, m)
	for j := range xs {
		xs[j] = float64(j) / float64(m-1) * w
	}
	env := smooth(peaks, 2)
	e := make([]float64, m)
	for j := range e {
		e[j] = at(env, float64(j)/float64(m-1))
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
