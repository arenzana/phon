// SPDX-License-Identifier: AGPL-3.0-or-later

// Package palette derives the player's colours from an episode's artwork.
//
// The player tints itself from the artwork: a quiet background taken from
// the artwork's dominant colour, text that reads on it, and an accent for
// controls and progress taken from the artwork's most vivid colour. The
// colours are chosen in OKLCH, a perceptual space, so "same hue, darker"
// means what it says.
//
// Guarantees, checked on the final 8-bit colours with the WCAG 2 formula:
// Ink against Background is at least 7:1, Accent against Background at least
// 3:1. The result depends only on the pixels: the same image always gives
// the same palette.
package palette

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	_ "image/gif" // artwork formats Decode accepts
	_ "image/jpeg"
	_ "image/png"
	"io"
	"math"

	_ "golang.org/x/image/webp"
)

// Palette is the set of colours the player uses for one piece of artwork.
type Palette struct {
	Background string `json:"background"` // "#rrggbb", the tint behind the player
	Ink        string `json:"ink"`        // text colour on Background
	Accent     string `json:"accent"`     // controls / progress colour
	Dark       bool   `json:"dark"`       // true when Background is dark (use light chrome)
}

const (
	// MinInkContrast and MinAccentContrast are the contrast ratios against
	// Background that every Palette meets.
	MinInkContrast    = 7.0
	MinAccentContrast = 3.0

	// Decode refuses artwork larger than this, before decoding the pixels.
	MaxBytes  = 32 << 20
	MaxPixels = 64_000_000

	grid = 64 // the image is sampled on a grid of at most grid x grid points

	// The colour histogram: OKLab split into lBins x abBins x abBins cells.
	lBins   = 8
	abBins  = 12
	abRange = 0.4 // a and b run from -abRange to +abRange

	darkBelow = 0.65 // a dominant colour darker than this (OKLab L) gives a dark player

	// Where the background sits. Dark tints stay dark enough and light
	// tints light enough that the contrast targets are always reachable
	// without leaving the hue.
	darkBgMinL, darkBgMaxL, darkBgMaxC    = 0.17, 0.30, 0.07
	lightBgMinL, lightBgMaxL, lightBgMaxC = 0.90, 0.96, 0.045

	// A cell can supply the accent when it is at least this vivid and holds
	// at least this share of the image.
	accentMinChroma = 0.06
	accentMinShare  = 0.01
)

// Neutral is the palette of artwork that has no colour information at all
// (fully transparent, or empty), and a reasonable stand-in when there is no
// artwork.
func Neutral() Palette { return build(lch{L: 0.2}, nil) }

// Decode reads artwork in JPEG, PNG, GIF or WebP and returns its palette.
// It reads at most MaxBytes and refuses images of more than MaxPixels, so a
// hostile feed cannot make it allocate without bound.
func Decode(r io.Reader) (Palette, error) {
	data, err := io.ReadAll(io.LimitReader(r, MaxBytes+1))
	if err != nil {
		return Palette{}, fmt.Errorf("palette: read artwork: %w", err)
	}
	if len(data) > MaxBytes {
		return Palette{}, errors.New("palette: artwork is larger than 32 MB")
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return Palette{}, fmt.Errorf("palette: artwork: %w", err)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > MaxPixels {
		return Palette{}, fmt.Errorf("palette: %s artwork is %d x %d: too large", format, cfg.Width, cfg.Height)
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return Palette{}, fmt.Errorf("palette: decode %s artwork: %w", format, err)
	}
	return FromImage(img), nil
}

// FromImage returns the palette of an image. It looks at no more than 4096
// evenly spaced pixels, so its cost does not grow with the size of the image.
func FromImage(img image.Image) Palette {
	type cell struct {
		n       int
		L, a, b float64
	}
	var cells [lBins * abBins * abBins]cell
	total := 0

	if img != nil {
		b := img.Bounds()
		nx, ny := min(grid, b.Dx()), min(grid, b.Dy())
		for j := range ny {
			y := b.Min.Y + (2*j+1)*b.Dy()/(2*ny)
			for i := range nx {
				x := b.Min.X + (2*i+1)*b.Dx()/(2*nx)
				r, g, bl, a := img.At(x, y).RGBA()
				if a < 0x8000 {
					continue // mostly transparent: not part of the artwork
				}
				// undo the alpha premultiplication and drop to 8 bits
				lab := toLab(uint8(r*0xff/a), uint8(g*0xff/a), uint8(bl*0xff/a))
				c := &cells[cellIndex(lab)]
				c.n++
				c.L += lab.L
				c.a += lab.a
				c.b += lab.b
				total++
			}
		}
	}
	if total == 0 {
		return Neutral()
	}

	// Background: the best-populated cell, leaning towards muted colours so
	// that a busy vivid detail does not beat a calm field of similar size.
	// Accent: the most vivid cell that is more than a speck. Ties go to the
	// lower index, which keeps the result deterministic.
	bestBg, bestBgScore := -1, 0.0
	bestAc, bestAcScore := -1, 0.0
	means := func(i int) lch {
		c := cells[i]
		n := float64(c.n)
		return oklab{c.L / n, c.a / n, c.b / n}.lch()
	}
	minCount := max(2, int(math.Ceil(accentMinShare*float64(total))))
	for i := range cells {
		if cells[i].n == 0 {
			continue
		}
		m := means(i)
		share := float64(cells[i].n) / float64(total)
		if s := share * (1 - 0.35*math.Min(m.C/0.25, 1)); s > bestBgScore {
			bestBg, bestBgScore = i, s
		}
		if cells[i].n >= minCount && m.C >= accentMinChroma {
			// chroma decides; share only separates colours of similar vividness
			if s := m.C * math.Pow(share, 0.25); s > bestAcScore {
				bestAc, bestAcScore = i, s
			}
		}
	}
	var accent *lch
	if bestAc >= 0 {
		m := means(bestAc)
		accent = &m
	}
	return build(means(bestBg), accent)
}

// build turns the dominant colour and the accent candidate (nil when the
// artwork has no vivid colour) into a palette that meets the guarantees.
func build(dom lch, accent *lch) Palette {
	dark := dom.L < darkBelow
	// toward is the lightness direction that increases contrast with the background
	bg, toward := dom, 1.0
	if dark {
		bg.L = clamp(dom.L, darkBgMinL, darkBgMaxL)
		bg.C = math.Min(dom.C, darkBgMaxC)
	} else {
		bg.L = clamp(dom.L, lightBgMinL, lightBgMaxL)
		bg.C = math.Min(dom.C, lightBgMaxC)
		toward = -1
	}
	bgRGB := bg.rgb()

	// Ink: nearly white or nearly black, with a trace of the background hue.
	ink := lch{L: 0.20, C: math.Min(dom.C, 0.03), H: dom.H}
	if dark {
		ink = lch{L: 0.96, C: math.Min(dom.C, 0.02), H: dom.H}
	}
	inkRGB := contrasting(ink, bgRGB, toward, MinInkContrast)

	// Accent: the artwork's vivid colour, moved to a lightness that works on
	// the background; or, for greyscale artwork, a neutral that stands out
	// without competing with the ink.
	var ac lch
	switch {
	case accent != nil && dark:
		ac = lch{L: math.Max(accent.L, 0.70), C: math.Max(accent.C, 0.10), H: accent.H}
	case accent != nil:
		ac = lch{L: math.Min(accent.L, 0.55), C: math.Max(accent.C, 0.10), H: accent.H}
	case dark:
		ac = lch{L: 0.82, C: math.Min(dom.C, 0.02), H: dom.H}
	default:
		ac = lch{L: 0.42, C: math.Min(dom.C, 0.02), H: dom.H}
	}
	acRGB := contrasting(ac, bgRGB, toward, MinAccentContrast)

	return Palette{Background: bgRGB.hex(), Ink: inkRGB.hex(), Accent: acRGB.hex(), Dark: dark}
}

// contrasting returns c as an sRGB colour, with its lightness moved in the
// given direction (+1 lighter, -1 darker) as far as needed to reach the
// contrast ratio against bg. It ends at white or black, which always suffices
// for the backgrounds this package produces.
func contrasting(c lch, bg rgb, toward, ratio float64) rgb {
	for {
		out := c.rgb()
		if contrast(out, bg) >= ratio {
			return out
		}
		if c.L <= 0 || c.L >= 1 {
			return out
		}
		c.L = clamp(c.L+0.01*toward, 0, 1)
	}
}

// Contrast returns the WCAG 2 contrast ratio (1 to 21) between two "#rrggbb"
// colours, or 0 when either is not one.
func Contrast(a, b string) float64 {
	ca, ok1 := parseHex(a)
	cb, ok2 := parseHex(b)
	if !ok1 || !ok2 {
		return 0
	}
	return contrast(ca, cb)
}

type rgb struct{ R, G, B uint8 }

func (c rgb) hex() string { return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B) }

func parseHex(s string) (rgb, bool) {
	if len(s) != 7 || s[0] != '#' {
		return rgb{}, false
	}
	var v [3]uint8
	for i := range 3 {
		hi, ok1 := hexDigit(s[1+2*i])
		lo, ok2 := hexDigit(s[2+2*i])
		if !ok1 || !ok2 {
			return rgb{}, false
		}
		v[i] = hi<<4 | lo
	}
	return rgb{v[0], v[1], v[2]}, true
}

func hexDigit(c byte) (uint8, bool) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', true
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10, true
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10, true
	}
	return 0, false
}

// linear maps an 8-bit sRGB channel to linear light.
var linear = func() (t [256]float64) {
	for i := range t {
		v := float64(i) / 255
		if v <= 0.04045 {
			t[i] = v / 12.92
		} else {
			t[i] = math.Pow((v+0.055)/1.055, 2.4)
		}
	}
	return
}()

// luminance is WCAG relative luminance.
func luminance(c rgb) float64 {
	return 0.2126*linear[c.R] + 0.7152*linear[c.G] + 0.0722*linear[c.B]
}

func contrast(a, b rgb) float64 {
	la, lb := luminance(a), luminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

// oklab is a colour in OKLab; lch is the same colour in polar form (H in radians).
type oklab struct{ L, a, b float64 }
type lch struct{ L, C, H float64 }

func (c oklab) lch() lch { return lch{c.L, math.Hypot(c.a, c.b), math.Atan2(c.b, c.a)} }

func toLab(r, g, b uint8) oklab {
	lr, lg, lb := linear[r], linear[g], linear[b]
	l := math.Cbrt(0.4122214708*lr + 0.5363325363*lg + 0.0514459929*lb)
	m := math.Cbrt(0.2119034982*lr + 0.6806995451*lg + 0.1073969566*lb)
	s := math.Cbrt(0.0883024619*lr + 0.2817188376*lg + 0.6299787005*lb)
	return oklab{
		L: 0.2104542553*l + 0.7936177850*m - 0.0040720468*s,
		a: 1.9779984951*l - 2.4285922050*m + 0.4505937099*s,
		b: 0.0259040371*l + 0.7827717662*m - 0.8086757660*s,
	}
}

func cellIndex(c oklab) int {
	li := min(max(int(c.L*lBins), 0), lBins-1)
	ai := min(max(int((c.a+abRange)/(2*abRange)*abBins), 0), abBins-1)
	bi := min(max(int((c.b+abRange)/(2*abRange)*abBins), 0), abBins-1)
	return (li*abBins+ai)*abBins + bi
}

// linearRGB converts to linear sRGB, which may lie outside 0..1 when the
// colour is not displayable.
func (c lch) linearRGB() (r, g, b float64) {
	ca, cb := c.C*math.Cos(c.H), c.C*math.Sin(c.H)
	l := c.L + 0.3963377774*ca + 0.2158037573*cb
	m := c.L - 0.1055613458*ca - 0.0638541728*cb
	s := c.L - 0.0894841775*ca - 1.2914855480*cb
	l, m, s = l*l*l, m*m*m, s*s*s
	return 4.0767416621*l - 3.3077115913*m + 0.2309699292*s,
		-1.2684380046*l + 2.6097574011*m - 0.3413193965*s,
		-0.0041960863*l - 0.7034186147*m + 1.7076147010*s
}

// rgb converts to 8-bit sRGB. A colour outside the sRGB gamut keeps its
// lightness and hue and gives up chroma until it fits.
func (c lch) rgb() rgb {
	c.L = clamp(c.L, 0, 1)
	inGamut := func(c lch) bool {
		const eps = 1e-4
		r, g, b := c.linearRGB()
		return r >= -eps && r <= 1+eps && g >= -eps && g <= 1+eps && b >= -eps && b <= 1+eps
	}
	if !inGamut(c) {
		lo, hi := 0.0, c.C
		for range 20 {
			c.C = (lo + hi) / 2
			if inGamut(c) {
				lo = c.C
			} else {
				hi = c.C
			}
		}
		c.C = lo
	}
	r, g, b := c.linearRGB()
	return rgb{encode(r), encode(g), encode(b)}
}

// encode maps linear light to an 8-bit sRGB channel.
func encode(v float64) uint8 {
	v = clamp(v, 0, 1)
	if v <= 0.0031308 {
		v *= 12.92
	} else {
		v = 1.055*math.Pow(v, 1/2.4) - 0.055
	}
	return uint8(math.Round(v * 255))
}

func clamp(v, lo, hi float64) float64 { return math.Min(math.Max(v, lo), hi) }
