// SPDX-License-Identifier: AGPL-3.0-or-later

package clip

import (
	"bytes"
	_ "embed"
	"image"
	"image/color"
	"image/png"
	"math"
	"strings"
	"sync"

	"golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/gomedium"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
	"golang.org/x/image/vector"
)

// The design sets titles in Fraunces (as the apps do, SIL OFL, see
// fonts/Fraunces-OFL.txt) and the rest in the system sans, which cannot be
// shipped; the Go fonts (BSD) stand in: Go Medium for 600, Go Bold for 700+.

//go:embed fonts/Fraunces-SemiBold.ttf
var frauncesTTF []byte

//go:embed assets/dark-120.png
var iconDarkPNG []byte

//go:embed assets/light-120.png
var iconLightPNG []byte

type family int

const (
	serif family = iota
	medium
	bold
)

var (
	fontOnce  sync.Once
	fonts     [3]*opentype.Font
	faceMu    sync.Mutex
	faceCache = map[[2]int]font.Face{}
)

func face(f family, size float64) font.Face {
	fontOnce.Do(func() {
		fonts[serif], _ = opentype.Parse(frauncesTTF)
		fonts[medium], _ = opentype.Parse(gomedium.TTF)
		fonts[bold], _ = opentype.Parse(gobold.TTF)
	})
	key := [2]int{int(f), int(size * 10)}
	faceMu.Lock()
	defer faceMu.Unlock()
	if fc, ok := faceCache[key]; ok {
		return fc
	}
	fc, err := opentype.NewFace(fonts[f], &opentype.FaceOptions{Size: size, DPI: 72, Hinting: font.HintingNone})
	if err != nil {
		panic(err) // embedded fonts always parse
	}
	faceCache[key] = fc
	return fc
}

// text is a run of type: family, size, tracking (em) and line height.
type text struct {
	f        family
	size     float64
	tracking float64
	lh       float64
}

func (t text) face() font.Face { return face(t.f, t.size) }

func (t text) width(s string) float64 {
	fc := t.face()
	w := fixed.Int26_6(0)
	prev := rune(-1)
	for _, r := range s {
		if prev >= 0 {
			w += fc.Kern(prev, r)
		}
		a, _ := fc.GlyphAdvance(r)
		w += a
		prev = r
	}
	return float64(w)/64 + t.tracking*t.size*float64(max(0, len([]rune(s))-1))
}

// baseline is where the baseline sits in a line box starting at top.
func (t text) baseline(top float64) float64 {
	m := t.face().Metrics()
	asc, desc := float64(m.Ascent)/64, float64(m.Descent)/64
	return top + (t.size*t.lh-(asc+desc))/2 + asc
}

func (t text) draw(dst draw.Image, s string, x, top float64, c color.Color) {
	fc := t.face()
	d := font.Drawer{Dst: dst, Src: image.NewUniform(c), Face: fc}
	y := fixed.Int26_6(math.Round(t.baseline(top) * 64))
	cx := x
	prev := rune(-1)
	for _, r := range s {
		if prev >= 0 {
			cx += float64(fc.Kern(prev, r)) / 64
		}
		d.Dot = fixed.Point26_6{X: fixed.Int26_6(math.Round(cx * 64)), Y: y}
		d.DrawString(string(r))
		a, _ := fc.GlyphAdvance(r)
		cx += float64(a)/64 + t.tracking*t.size
		prev = r
	}
}

// wrap breaks s into lines no wider than w, at most maxLines (the last
// one ends with an ellipsis when text was cut).
func (t text) wrap(s string, w float64, maxLines int) []string {
	var lines []string
	cur := ""
	words := strings.Fields(s)
	for i, word := range words {
		try := word
		if cur != "" {
			try = cur + " " + word
		}
		if cur == "" || t.width(try) <= w {
			cur = try
			continue
		}
		lines = append(lines, cur)
		cur = word
		if len(lines) == maxLines {
			last := lines[maxLines-1]
			for t.width(last+"…") > w && strings.Contains(last, " ") {
				last = last[:strings.LastIndex(last, " ")]
			}
			lines[maxLines-1] = strings.TrimRight(last, ",;:—- ") + "…"
			_ = i
			return lines
		}
	}
	if cur != "" {
		lines = append(lines, cur)
	}
	return lines
}

// roundRect is a filled rounded rectangle as an alpha mask the size of dst.
func roundRect(w, h int, x, y, rw, rh, r float64) *image.Alpha {
	z := vector.NewRasterizer(w, h)
	k := float32(0.5523 * r)
	x0, y0, x1, y1, R := float32(x), float32(y), float32(x+rw), float32(y+rh), float32(r)
	z.MoveTo(x0+R, y0)
	z.LineTo(x1-R, y0)
	z.CubeTo(x1-R+k, y0, x1, y0+R-k, x1, y0+R)
	z.LineTo(x1, y1-R)
	z.CubeTo(x1, y1-R+k, x1-R+k, y1, x1-R, y1)
	z.LineTo(x0+R, y1)
	z.CubeTo(x0+R-k, y1, x0, y1-R+k, x0, y1-R)
	z.LineTo(x0, y0+R)
	z.CubeTo(x0, y0+R-k, x0+R-k, y0, x0+R, y0)
	z.ClosePath()
	m := image.NewAlpha(image.Rect(0, 0, w, h))
	z.Draw(m, m.Bounds(), image.Opaque, image.Point{})
	return m
}

func circle(dst draw.Image, cx, cy, r float64, c color.Color) {
	b := dst.Bounds()
	m := roundRect(b.Dx(), b.Dy(), cx-r, cy-r, 2*r, 2*r, r)
	draw.DrawMask(dst, b, image.NewUniform(c), image.Point{}, m, image.Point{}, draw.Over)
}

// picture draws img scaled into a size×size square at (x, y) with rounded
// corners, a drop shadow (CSS 0 dy blur rgba(0,0,0,a)) and an optional ring.
func picture(dst *image.RGBA, img image.Image, x, y, size, radius, dy, blur, shadow float64, ring color.Color) {
	if shadow > 0 {
		dropShadow(dst, x, y+dy, size, radius, blur, shadow)
	}
	s := int(math.Round(size))
	scaled := image.NewRGBA(image.Rect(0, 0, s, s))
	if img != nil {
		draw.CatmullRom.Scale(scaled, scaled.Bounds(), img, img.Bounds(), draw.Src, nil)
	}
	mask := roundRect(s, s, 0, 0, size, size, radius)
	at := image.Pt(int(math.Round(x)), int(math.Round(y)))
	draw.DrawMask(dst, image.Rectangle{at, at.Add(image.Pt(s, s))}, scaled, image.Point{}, mask, image.Point{}, draw.Over)
	if ring != nil {
		outer := roundRect(s+2, s+2, 0, 0, size+2, size+2, radius+1)
		inner := roundRect(s+2, s+2, 1, 1, size, size, radius)
		for i := range outer.Pix {
			outer.Pix[i] = uint8(max(0, int(outer.Pix[i])-int(inner.Pix[i])))
		}
		o := at.Sub(image.Pt(1, 1))
		draw.DrawMask(dst, image.Rectangle{o, o.Add(image.Pt(s+2, s+2))}, image.NewUniform(ring), image.Point{}, outer, image.Point{}, draw.Over)
	}
}

// dropShadow blurs a rounded rectangle (three box blurs at quarter size,
// about a Gaussian of blur/2) and lays it under the picture.
func dropShadow(dst *image.RGBA, x, y, size, radius, blur, a float64) {
	const q = 4
	pad := blur * 1.5
	full := size + 2*pad
	n := int(math.Ceil(full / q))
	m := roundRect(n, n, pad/q, pad/q, size/q, size/q, radius/q)
	r := int(math.Max(1, math.Round(blur/2/q*0.9)))
	for range 3 {
		boxBlur(m, r)
	}
	big := image.NewAlpha(image.Rect(0, 0, int(full), int(full)))
	draw.BiLinear.Scale(big, big.Bounds(), m, m.Bounds(), draw.Src, nil)
	at := image.Pt(int(math.Round(x-pad)), int(math.Round(y-pad)))
	draw.DrawMask(dst, big.Bounds().Add(at), image.NewUniform(color.NRGBA{0, 0, 0, uint8(255 * a)}), image.Point{}, big, image.Point{}, draw.Over)
}

func boxBlur(m *image.Alpha, r int) {
	w, h := m.Rect.Dx(), m.Rect.Dy()
	tmp := make([]int, max(w, h))
	pass := func(get func(i int) *uint8, n int) {
		for i := range n {
			tmp[i] = int(*get(i))
		}
		sum := 0
		for i := -r; i <= r; i++ {
			sum += tmp[max(0, min(n-1, i))]
		}
		for i := range n {
			*get(i) = uint8(sum / (2*r + 1))
			sum += tmp[min(n-1, i+r+1)] - tmp[max(0, i-r)]
		}
	}
	for y := range h {
		pass(func(i int) *uint8 { return &m.Pix[y*m.Stride+i] }, w)
	}
	for x := range w {
		pass(func(i int) *uint8 { return &m.Pix[i*m.Stride+x] }, h)
	}
}

// gradient fills dst with a CSS linear-gradient(deg, a 0%, b stop) with a
// little dither, so the video encoder shows no bands.
func gradient(dst *image.RGBA, deg float64, a, b color.NRGBA, stop float64) {
	w, h := float64(dst.Rect.Dx()), float64(dst.Rect.Dy())
	th := deg * math.Pi / 180
	dx, dy := math.Sin(th), -math.Cos(th)
	length := math.Abs(w*dx) + math.Abs(h*dy)
	seed := uint32(1)
	for y := range dst.Rect.Dy() {
		for x := range dst.Rect.Dx() {
			p := ((float64(x)+0.5-w/2)*dx+(float64(y)+0.5-h/2)*dy)/length + 0.5
			f := math.Max(0, math.Min(1, p/stop))
			seed = seed*1664525 + 1013904223
			n := float64(seed>>24)/255 - 0.5
			mix := func(u, v uint8) uint8 {
				return uint8(math.Max(0, math.Min(255, math.Round(float64(u)+(float64(v)-float64(u))*f+n))))
			}
			i := dst.PixOffset(x, y)
			dst.Pix[i], dst.Pix[i+1], dst.Pix[i+2], dst.Pix[i+3] = mix(a.R, b.R), mix(a.G, b.G), mix(a.B, b.B), 255
		}
	}
}

// strokes rasterises polylines of width sw into an alpha mask.
func strokes(w, h int, lines [][]pt, sw float64) *image.Alpha {
	z := vector.NewRasterizer(w, h)
	hw := sw / 2
	for _, l := range lines {
		for i := 0; i+1 < len(l); i++ {
			a, b := l[i], l[i+1]
			dx, dy := b.x-a.x, b.y-a.y
			n := math.Hypot(dx, dy)
			if n == 0 {
				continue
			}
			// extend each piece a little so the joints close
			ex, ey := dx/n*hw*0.6, dy/n*hw*0.6
			nx, ny := -dy/n*hw, dx/n*hw
			z.MoveTo(float32(a.x-ex+nx), float32(a.y-ey+ny))
			z.LineTo(float32(b.x+ex+nx), float32(b.y+ey+ny))
			z.LineTo(float32(b.x+ex-nx), float32(b.y+ey-ny))
			z.LineTo(float32(a.x-ex-nx), float32(a.y-ey-ny))
			z.ClosePath()
		}
	}
	m := image.NewAlpha(image.Rect(0, 0, w, h))
	z.Draw(m, m.Bounds(), image.Opaque, image.Point{})
	return m
}

func icon(dark bool) image.Image {
	b := iconLightPNG
	if dark {
		b = iconDarkPNG
	}
	img, _ := png.Decode(bytes.NewReader(b))
	return img
}
