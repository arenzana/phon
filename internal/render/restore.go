// SPDX-License-Identifier: AGPL-3.0-or-later

package render

import (
	"encoding/binary"
	"math"
	"sort"
)

// DuckRestore is the wake-word treatment the native experiment chose
// (the native app's wake-word study): inside each
// span the word is chopped at 10 Hz, 50 ms of word then 50 ms of pink noise
// at the span's speech level + RestoreNoiseDB, with 5 ms raised-cosine
// ramps and 12 ms crossfades inside the span's edges. The listener still
// follows the word; an assistant in the room rarely wakes. This port is
// sample-exact with the spec's reference (testdata/wake vectors), so the web
// render and the app sound the same.
const DuckRestore = "restore"

// RestoreNoiseDB is the noise level over the word's speech level. The
// experiment picked +3 dB; it may move between +3 and 0 after more listening.
// Changing it changes renders: bump duckVersion with it.
const RestoreNoiseDB = 3.0

const (
	restoreFade    = 0.012 // s, crossfade inside each region edge
	restoreRate    = 10.0  // chop cycles per second
	restoreDuty    = 0.5   // word part of each cycle
	restoreRamp    = 0.005 // s, ramp at each word/noise switch
	restorePinkRMS = 0.194
	restoreWarmup  = 4096
	// Word spans come padded 80 ms already (wordspans.Pad): the spec's
	// PAD_S is 0 here. Pad once, never twice.
)

// restoreRegion is one treated region, frames [a, b), with its noise level.
type restoreRegion struct {
	a, b int64
	amp  float64
}

// pyRound rounds half to even, as the spec's Python reference does.
func pyRound(v float64) int64 { return int64(math.RoundToEven(v)) }

// restoreRegions turns spans (seconds) into merged frame regions.
func restoreRegions(spans []Duck, rate int, frames int64) []restoreRegion {
	F := pyRound(restoreFade * float64(rate))
	var rs []restoreRegion
	for _, s := range spans {
		a, b := max(0, pyRound(s.Start*float64(rate))), min(frames, pyRound(s.End*float64(rate)))
		rs = append(rs, restoreRegion{a: a, b: b})
	}
	sort.Slice(rs, func(i, j int) bool { return rs[i].a < rs[j].a || (rs[i].a == rs[j].a && rs[i].b < rs[j].b) })
	var out []restoreRegion
	for _, r := range rs {
		if r.b <= r.a {
			continue
		}
		if k := len(out) - 1; k >= 0 && r.a <= out[k].b+2*F {
			out[k].b = max(out[k].b, r.b)
			continue
		}
		out = append(out, r)
	}
	return out
}

// restoreLevel is the linear RMS of the loudest half of the 10 ms frames of
// a region's mono mix (mono holds the region's samples).
func restoreLevel(mono []float64, rate int) float64 {
	m := int(pyRound(0.010 * float64(rate)))
	k := len(mono) / m
	if k == 0 {
		if len(mono) == 0 {
			return 0
		}
		s := 0.0
		for _, v := range mono {
			s += v * v
		}
		return math.Sqrt(s / float64(len(mono)))
	}
	e := make([]float64, k)
	for j := range k {
		s := 0.0
		for _, v := range mono[j*m : (j+1)*m] {
			s += v * v
		}
		e[j] = s / float64(m)
	}
	sort.Sort(sort.Reverse(sort.Float64Slice(e)))
	h := max(1, k/2)
	s := 0.0
	for _, v := range e[:h] {
		s += v
	}
	return math.Sqrt(s / float64(h))
}

// pinkNoise is the spec's noise: xorshift32 seeded from the region start
// into Paul Kellet's refined pink filter (as ffmpeg's anoisesrc), warmed up.
type pinkNoise struct {
	s uint32
	b [7]float64
}

func newPinkNoise(a int64) *pinkNoise {
	s := uint32(0x9E3779B9) ^ uint32(a)
	if s == 0 {
		s = 0x9E3779B9
	}
	p := &pinkNoise{s: s}
	for range restoreWarmup {
		p.next()
	}
	return p
}

func (p *pinkNoise) next() float64 {
	s := p.s
	s ^= s << 13
	s ^= s >> 17
	s ^= s << 5
	p.s = s
	w := float64(s)/2147483648.0 - 1.0
	b := &p.b
	b[0] = 0.99886*b[0] + w*0.0555179
	b[1] = 0.99332*b[1] + w*0.0750759
	b[2] = 0.96900*b[2] + w*0.1538520
	b[3] = 0.86650*b[3] + w*0.3104856
	b[4] = 0.55000*b[4] + w*0.5329522
	b[5] = -0.7616*b[5] - w*0.0168980
	v := b[0] + b[1] + b[2] + b[3] + b[4] + b[5] + b[6] + w*0.5362
	b[6] = w * 0.115926
	return v * 0.11 / restorePinkRMS
}

// restoreK is the treatment weight at sample i of a region of length L:
// 0 = the original, 1 = noise.
func restoreK(i, L, f int64, rate int) float64 {
	w := 1.0
	if i < f {
		w = 0.5 - 0.5*math.Cos(math.Pi*(float64(i)+0.5)/float64(f))
	} else if i >= L-f {
		w = 0.5 - 0.5*math.Cos(math.Pi*(float64(L-i)-0.5)/float64(f))
	}
	T := float64(rate) / restoreRate
	D := restoreDuty * T
	R := restoreRamp * float64(rate)
	ph := math.Mod(float64(i), T)
	var d float64
	if ph < D {
		d = min(ph, D-ph)
	} else {
		d = -min(ph-D, T-ph)
	}
	g := 0.5 - 0.5*math.Cos(math.Pi*min(1, max(0, d/R+0.5)))
	return w * (1 - g)
}

// restorer applies the treatment to blocks of float frames. A region is
// measured and its noise made when the first block reaches it (regions are
// short), so the restorer works on a stream as well as on a file, and blocks
// can come in any size.
type restorer struct {
	regions []restoreRegion
	ready   []bool
	k       [][]float32 // per region: K(i); nil when it could not be read
	noise   [][]float32 // per region: amp·noise(i)
	ch      int
	rate    int
	read    frameReader
}

// newRestorer prepares the regions of spans in a source of `frames` frames
// (for a stream, a bound it will not reach) whose samples src serves.
func newRestorer(spans []Duck, rate, ch int, frames int64, src frameReader) *restorer {
	rs := restoreRegions(spans, rate, frames)
	if len(rs) == 0 {
		return nil
	}
	return &restorer{regions: rs, ready: make([]bool, len(rs)), k: make([][]float32, len(rs)),
		noise: make([][]float32, len(rs)), ch: ch, rate: rate, read: src}
}

// prepare measures region i's speech level and makes its noise. A region
// that runs past the end of the audio is cut short there.
func (r *restorer) prepare(i int) {
	r.ready[i] = true
	g := &r.regions[i]
	ch := r.ch
	buf := make([]byte, int(g.b-g.a)*ch*4)
	n, err := r.read.readAvail(buf, g.a)
	if err != nil || n <= 0 {
		return
	}
	g.b = g.a + n
	L := n
	mono := make([]float64, L)
	for i := range mono {
		s := 0.0
		for c := range ch {
			s += float64(math.Float32frombits(binary.LittleEndian.Uint32(buf[(i*ch+c)*4:])))
		}
		mono[i] = s / float64(ch)
	}
	g.amp = restoreLevel(mono, r.rate) * math.Pow(10, RestoreNoiseDB/20)
	f := min(pyRound(restoreFade*float64(r.rate)), L/2)
	ks, ns := make([]float32, L), make([]float32, L)
	pn := newPinkNoise(g.a)
	for i := range L {
		k := restoreK(i, L, f, r.rate)
		ks[i] = float32(k)
		ns[i] = float32(g.amp * pn.next() * k)
	}
	r.k[i], r.noise[i] = ks, ns
}

// apply treats the frames of buf, which hold source frames [at, at+n).
func (r *restorer) apply(buf []byte, at, n int64) {
	if r == nil {
		return
	}
	fs := r.ch * 4
	i := sort.Search(len(r.regions), func(i int) bool { return r.regions[i].b > at })
	for ; i < len(r.regions) && r.regions[i].a < at+n; i++ {
		if !r.ready[i] {
			r.prepare(i)
		}
		g := r.regions[i]
		if r.k[i] == nil {
			continue
		}
		for f := max(g.a, at); f < min(g.b, at+n); f++ {
			k, nz := float64(r.k[i][f-g.a]), float64(r.noise[i][f-g.a])
			o := int(f-at) * fs
			for range r.ch {
				x := float64(math.Float32frombits(binary.LittleEndian.Uint32(buf[o:])))
				binary.LittleEndian.PutUint32(buf[o:], math.Float32bits(float32(x*(1-k)+nz)))
				o += 4
			}
		}
	}
}
