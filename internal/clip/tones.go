// SPDX-License-Identifier: AGPL-3.0-or-later

package clip

import (
	"image/color"
	"math"
	"regexp"
	"strconv"
)

// Palette is an episode's artwork palette (store: episodes.palette).
type Palette struct {
	Background string `json:"background"`
	Ink        string `json:"ink"`
	Accent     string `json:"accent"`
	Dark       bool   `json:"dark"`
}

// Tones are the player's colours for a palette: a port of tones() in
// web/src/screens/player/palette.ts, so the frames match the player.
type Tones struct {
	BG, BG2, Ink, Sub, Faint, Accent color.NRGBA
	Dark                             bool
}

var neutral = Palette{Background: "#1c1c1f", Ink: "#f4f3f1", Accent: "#e9e4da", Dark: true}

var hexRE = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

type lchT struct{ l, c, h float64 }

func toLinear(v float64) float64 {
	v /= 255
	if v <= 0.04045 {
		return v / 12.92
	}
	return math.Pow((v+0.055)/1.055, 2.4)
}

func toGamma(v float64) uint8 {
	if v <= 0.0031308 {
		v = 12.92 * v
	} else {
		v = 1.055*math.Pow(v, 1/2.4) - 0.055
	}
	return uint8(math.Round(255 * math.Min(1, math.Max(0, v))))
}

func parseHex(s string) color.NRGBA {
	n, _ := strconv.ParseUint(s[1:], 16, 32)
	return color.NRGBA{uint8(n >> 16), uint8(n >> 8), uint8(n), 255}
}

func lch(c color.NRGBA) lchT {
	r, g, b := toLinear(float64(c.R)), toLinear(float64(c.G)), toLinear(float64(c.B))
	l := math.Cbrt(0.4122214708*r + 0.5363325363*g + 0.0514459929*b)
	m := math.Cbrt(0.2119034982*r + 0.6806995451*g + 0.1073969566*b)
	s := math.Cbrt(0.0883024619*r + 0.2817188376*g + 0.6299787005*b)
	A := 1.9779984951*l - 2.428592205*m + 0.4505937099*s
	B := 0.0259040371*l + 0.7827717662*m - 0.808675766*s
	return lchT{0.2104542553*l + 0.793617785*m - 0.0040720468*s, math.Hypot(A, B), math.Atan2(B, A)}
}

func fromLCH(t lchT) color.NRGBA {
	A, B := t.c*math.Cos(t.h), t.c*math.Sin(t.h)
	l := math.Pow(t.l+0.3963377774*A+0.2158037573*B, 3)
	m := math.Pow(t.l-0.1055613458*A-0.0638541728*B, 3)
	s := math.Pow(t.l-0.0894841775*A-1.291485548*B, 3)
	return color.NRGBA{
		toGamma(4.0767416621*l - 3.3077115913*m + 0.2309699292*s),
		toGamma(-1.2684380046*l + 2.6097574011*m - 0.3413193965*s),
		toGamma(-0.0041960863*l - 0.7034186147*m + 1.707614701*s), 255}
}

// ToneSet computes the tones; an invalid palette falls back to the neutral one.
func ToneSet(p Palette) Tones {
	if !hexRE.MatchString(p.Background) || !hexRE.MatchString(p.Ink) || !hexRE.MatchString(p.Accent) {
		p = neutral
	}
	bgc, inkc := parseHex(p.Background), parseHex(p.Ink)
	bg, ink := lch(bgc), lch(inkc)
	h := bg.h
	if ink.c > 0.01 {
		h = ink.h
	}
	capC := math.Max(bg.c, ink.c) * 1.6
	between := func(t, c float64) color.NRGBA {
		return fromLCH(lchT{ink.l - t*(ink.l-bg.l), math.Min(c, capC), h})
	}
	out := Tones{BG: bgc, Ink: inkc, Accent: parseHex(p.Accent), Dark: p.Dark}
	if p.Dark {
		out.BG2 = fromLCH(lchT{bg.l + 0.095, bg.c * 1.4, bg.h})
		out.Sub, out.Faint = between(0.17, 0.036), between(0.42, 0.049)
	} else {
		out.BG2 = fromLCH(lchT{bg.l - 0.063, bg.c * 2, bg.h})
		out.Sub, out.Faint = between(0.32, 0.056), between(0.53, 0.057)
	}
	return out
}

func alpha(c color.NRGBA, a float64) color.NRGBA {
	c.A = uint8(math.Round(float64(c.A) * a))
	return c
}
