// SPDX-License-Identifier: AGPL-3.0-or-later

package render

import (
	"encoding/binary"
	"math"
	"sort"
)

// Ways to treat a word span (design notes "Wake words and bleeping").
const (
	DuckWake  = "duck"  // about 30 dB down: a phone in the room does not react, the listener still follows
	DuckMute  = "mute"  // silent
	DuckBleep = "bleep" // a soft 1 kHz tone at speech level in place of the word
)

// duckVersion is part of the rendition key of renders with spans.
// 2: the restore treatment.
const duckVersion = 2

const (
	duckGain   = 0.0316 // -30 dB
	duckFade   = 0.010  // seconds of fade at each edge
	bleepFreq  = 1000.0
	bleepBelow = 6.0 // dB under the speech loudness
)

// Duck is a source range to treat, in seconds.
type Duck struct {
	Start float64 `json:"start"`
	End   float64 `json:"end"`
	Mode  string  `json:"mode"`
}

// ducker applies ducks to blocks of float frames read from the source.
type ducker struct {
	restore *restorer // DuckRestore spans
	ducks   []frameDuck
	rate    int
	ch      int
	fade    int64
	toneAmp float64
}

type frameDuck struct {
	start, end int64
	mode       string
}

// newDucker prepares the ducks for a source of `frames` frames at rate with
// ch channels (for a stream, a bound it will not reach); speechLUFS sets
// the tone's level; src gives restore spans their speech level. nil when
// there is nothing to do.
func newDucker(ducks []Duck, rate, ch int, speechLUFS float64, frames int64, src frameReader) *ducker {
	if len(ducks) == 0 {
		return nil
	}
	// Restore spans that touch a muted or bleeped one are left to it: the
	// word is gone anyway.
	var restore, rest []Duck
	for _, x := range ducks {
		if x.Mode == DuckRestore {
			restore = append(restore, x)
		} else {
			rest = append(rest, x)
		}
	}
	keep := restore[:0:0]
	for _, x := range restore {
		hit := false
		for _, y := range rest {
			if y.Mode != DuckWake && x.Start < y.End+2*duckFade && y.Start < x.End+2*duckFade {
				hit = true
			}
		}
		if !hit {
			keep = append(keep, x)
		}
	}
	ducks = rest
	d := &ducker{rate: rate, ch: ch, fade: int64(duckFade * float64(rate))}
	if len(keep) > 0 && src != nil {
		d.restore = newRestorer(keep, rate, ch, frames, src)
	}
	if speechLUFS > -70 && speechLUFS < 0 {
		d.toneAmp = math.Sqrt2 * math.Pow(10, (speechLUFS-bleepBelow)/20)
	} else {
		d.toneAmp = math.Sqrt2 * math.Pow(10, (-20-bleepBelow)/20)
	}
	for _, x := range ducks {
		if x.End > x.Start {
			d.ducks = append(d.ducks, frameDuck{int64(x.Start * float64(rate)), int64(x.End * float64(rate)), x.Mode})
		}
	}
	sort.Slice(d.ducks, func(i, j int) bool { return d.ducks[i].start < d.ducks[j].start })
	// Join spans that overlap or whose fades would: each frame is treated
	// once, by the stronger treatment.
	var merged []frameDuck
	for _, x := range d.ducks {
		if k := len(merged) - 1; k >= 0 && x.start <= merged[k].end+2*d.fade {
			merged[k].end = max(merged[k].end, x.end)
			if merged[k].mode == DuckWake {
				merged[k].mode = x.mode
			}
			continue
		}
		merged = append(merged, x)
	}
	d.ducks = merged
	return d
}

// apply treats the frames of buf, which hold source frames [at, at+n).
func (d *ducker) apply(buf []byte, at, n int64) {
	if d == nil {
		return
	}
	d.restore.apply(buf, at, n)
	fs := d.ch * 4
	i := sort.Search(len(d.ducks), func(i int) bool { return d.ducks[i].end > at })
	for ; i < len(d.ducks) && d.ducks[i].start < at+n; i++ {
		x := d.ducks[i]
		// The span plus its fades, clipped to this block.
		from, to := max(x.start-d.fade, at), min(x.end+d.fade, at+n)
		for f := from; f < to; f++ {
			// w: how far into the treatment, 0 outside .. 1 inside.
			w := 1.0
			if f < x.start {
				w = 1 - float64(x.start-f)/float64(d.fade)
			} else if f >= x.end {
				w = 1 - float64(f-x.end+1)/float64(d.fade)
			}
			if w <= 0 {
				continue
			}
			var g, tone float64
			switch x.mode {
			case DuckWake:
				g = 1 - w*(1-duckGain)
			case DuckMute:
				g = 1 - w
			case DuckBleep:
				g = 1 - w
				tone = w * d.toneAmp * math.Sin(2*math.Pi*bleepFreq*float64(f)/float64(d.rate))
			default:
				continue
			}
			o := int(f-at) * fs
			for range d.ch {
				v := float64(math.Float32frombits(binary.LittleEndian.Uint32(buf[o:])))*g + tone
				binary.LittleEndian.PutUint32(buf[o:], math.Float32bits(float32(v)))
				o += 4
			}
		}
	}
}
