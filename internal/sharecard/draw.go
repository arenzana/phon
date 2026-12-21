// SPDX-License-Identifier: AGPL-3.0-or-later

package sharecard

import (
	_ "embed"
	"image"
	"image/color"
	"math"
	"strings"
	"sync"

	"golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
	"golang.org/x/image/vector"
)

// Fonts (all SIL OFL 1.1, licences beside them in fonts/): Fraunces 600 for
// titles and quotes, as the apps set them; Inter for the rest, the sans the
// design names after the Apple system font (which cannot be shipped).

//go:embed fonts/Fraunces-SemiBold.ttf
var frauncesTTF []byte

//go:embed fonts/Inter-Regular.ttf
var interRegularTTF []byte

//go:embed fonts/Inter-SemiBold.ttf
var interSemiBoldTTF []byte

//go:embed fonts/Inter-Bold.ttf
var interBoldTTF []byte

type family int

const (
	serif    family = iota // Fraunces 600
	regular                // Inter 400
	semibold               // Inter 600
	bold                   // Inter 700
)

var (
	fontOnce  sync.Once
	fonts     [4]*opentype.Font
	faceMu    sync.Mutex
	faceCache = map[[2]int]font.Face{}
)

func face(f family, size float64) font.Face {
	fontOnce.Do(func() {
		for i, b := range [][]byte{frauncesTTF, interRegularTTF, interSemiBoldTTF, interBoldTTF} {
			ft, err := opentype.Parse(b)
			if err != nil {
				panic(err) // embedded fonts always parse
			}
			fonts[i] = ft
		}
	})
	key := [2]int{int(f), int(math.Round(size * 100))}
	faceMu.Lock()
	defer faceMu.Unlock()
	if fc, ok := faceCache[key]; ok {
		return fc
	}
	fc, err := opentype.NewFace(fonts[f], &opentype.FaceOptions{Size: size, DPI: 72, Hinting: font.HintingNone})
	if err != nil {
		panic(err)
	}
	faceCache[key] = fc
	return fc
}

// text is a run of type: family, size in px, tracking in px (CSS
// letter-spacing) and line height as a multiple of size (0 = CSS "normal",
// the font's own ascent + descent + line gap).
type text struct {
	f        family
	size     float64
	tracking float64
	lh       float64
}

func (t text) face() font.Face { return face(t.f, t.size) }

func (t text) metrics() (asc, desc float64) {
	m := t.face().Metrics()
	return float64(m.Ascent) / 64, float64(m.Descent) / 64
}

// lineHeight is the CSS line box height.
func (t text) lineHeight() float64 {
	if t.lh > 0 {
		return t.size * t.lh
	}
	return float64(t.face().Metrics().Height) / 64
}

func (t text) width(s string) float64 {
	fc := t.face()
	w := fixed.Int26_6(0)
	prev := rune(-1)
	n := 0
	for _, r := range s {
		if prev >= 0 {
			w += fc.Kern(prev, r)
		}
		a, _ := fc.GlyphAdvance(r)
		w += a
		prev = r
		n++
	}
	return float64(w)/64 + t.tracking*float64(max(0, n-1))
}

// baseline is where the baseline sits in a CSS line box starting at top
// (half-leading above and below the glyph box).
func (t text) baseline(top float64) float64 {
	asc, desc := t.metrics()
	return top + (t.lineHeight()-(asc+desc))/2 + asc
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
		cx += float64(a)/64 + t.tracking
		prev = r
	}
}

// ellipsize cuts s to fit w, ending with "…" when it had to cut.
func (t text) ellipsize(s string, w float64) string {
	s = strings.TrimSpace(s)
	if t.width(s) <= w {
		return s
	}
	r := []rune(s)
	for len(r) > 0 && t.width(strings.TrimRight(string(r), " ,;:·—-")+"…") > w {
		r = r[:len(r)-1]
	}
	return strings.TrimRight(string(r), " ,;:·—-") + "…"
}

// wrap breaks s into lines no wider than w. With maxLines > 0 it clamps
// like -webkit-line-clamp: the last line ends with "…" when text was cut.
func (t text) wrap(s string, w float64, maxLines int) []string {
	var lines []string
	cur := ""
	words := strings.Fields(s)
	for i := 0; i < len(words); i++ {
		word := words[i]
		try := word
		if cur != "" {
			try = cur + " " + word
		}
		if t.width(try) <= w {
			cur = try
			continue
		}
		if cur == "" {
			// one word wider than the line: break it by characters
			r := []rune(word)
			n := len(r)
			for n > 1 && t.width(string(r[:n])) > w {
				n--
			}
			lines = append(lines, string(r[:n]))
			words[i] = string(r[n:])
			i--
		} else {
			lines = append(lines, cur)
			cur = ""
			i--
		}
		if maxLines > 0 && len(lines) == maxLines {
			lines[maxLines-1] = t.ellipsize(lines[maxLines-1]+"…", w)
			return lines
		}
	}
	if cur != "" {
		lines = append(lines, cur)
	}
	if maxLines > 0 && len(lines) > maxLines {
		lines = lines[:maxLines]
		lines[maxLines-1] = t.ellipsize(lines[maxLines-1]+"…", w)
	}
	return lines
}

// ---- vector shapes ----

type pt struct{ x, y float64 }

// path is a set of closed polygons (flattened), filled with the
// rasteriser's even-area rule: give holes the opposite winding.
type path [][]pt

func (p path) bounds() (x0, y0, x1, y1 float64) {
	x0, y0, x1, y1 = math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, poly := range p {
		for _, q := range poly {
			x0, y0 = math.Min(x0, q.x), math.Min(y0, q.y)
			x1, y1 = math.Max(x1, q.x), math.Max(y1, q.y)
		}
	}
	return
}

// mask rasterises p into an alpha mask covering only its bounding box
// (clipped to clip); the returned point is the mask's origin on the canvas.
func (p path) mask(clip image.Rectangle) (*image.Alpha, image.Point) {
	x0, y0, x1, y1 := p.bounds()
	r := image.Rect(int(math.Floor(x0))-1, int(math.Floor(y0))-1, int(math.Ceil(x1))+1, int(math.Ceil(y1))+1).Intersect(clip)
	if r.Empty() {
		return nil, image.Point{}
	}
	z := vector.NewRasterizer(r.Dx(), r.Dy())
	ox, oy := float32(r.Min.X), float32(r.Min.Y)
	for _, poly := range p {
		if len(poly) < 3 {
			continue
		}
		z.MoveTo(float32(poly[0].x)-ox, float32(poly[0].y)-oy)
		for _, q := range poly[1:] {
			z.LineTo(float32(q.x)-ox, float32(q.y)-oy)
		}
		z.ClosePath()
	}
	m := image.NewAlpha(image.Rect(0, 0, r.Dx(), r.Dy()))
	z.Draw(m, m.Bounds(), image.Opaque, image.Point{})
	return m, r.Min
}

func fill(dst *image.RGBA, p path, c color.Color) {
	m, at := p.mask(dst.Bounds())
	if m == nil {
		return
	}
	draw.DrawMask(dst, m.Bounds().Add(at), image.NewUniform(c), image.Point{}, m, image.Point{}, draw.Over)
}

// roundRect is a rounded rectangle outline (clockwise).
func roundRect(x, y, w, h, r float64) []pt {
	r = math.Min(r, math.Min(w, h)/2)
	var out []pt
	corner := func(cx, cy, a0 float64) {
		const n = 16
		for i := 0; i <= n; i++ {
			a := a0 + float64(i)/n*math.Pi/2
			out = append(out, pt{cx + r*math.Cos(a), cy + r*math.Sin(a)})
		}
	}
	corner(x+w-r, y+r, -math.Pi/2)
	corner(x+w-r, y+h-r, 0)
	corner(x+r, y+h-r, math.Pi/2)
	corner(x+r, y+r, math.Pi)
	return out
}

func circle(cx, cy, r float64) []pt { return roundRect(cx-r, cy-r, 2*r, 2*r, r) }

func reversed(p []pt) []pt {
	out := make([]pt, len(p))
	for i, q := range p {
		out[len(p)-1-i] = q
	}
	return out
}

// strokeOutline turns a polyline into a polygon of width sw (butt ends, or
// round ones with round). closed joins the last point to the first and
// gives two rings (outer, then inner reversed).
func strokeOutline(l []pt, sw float64, closed, round bool) path {
	n := len(l)
	if n < 2 {
		return nil
	}
	hw := sw / 2
	norm := func(a, b pt) pt {
		dx, dy := b.x-a.x, b.y-a.y
		d := math.Hypot(dx, dy)
		if d == 0 {
			return pt{}
		}
		return pt{-dy / d, dx / d}
	}
	left := make([]pt, n)
	right := make([]pt, n)
	for i := range l {
		var a, b pt
		switch {
		case closed:
			a, b = l[(i-1+n)%n], l[(i+1)%n]
		case i == 0:
			a, b = l[0], l[1]
		case i == n-1:
			a, b = l[n-2], l[n-1]
		default:
			a, b = l[i-1], l[i+1]
		}
		nv := norm(a, b)
		left[i] = pt{l[i].x + nv.x*hw, l[i].y + nv.y*hw}
		right[i] = pt{l[i].x - nv.x*hw, l[i].y - nv.y*hw}
	}
	if closed {
		return path{left, reversed(right)}
	}
	poly := append([]pt{}, left...)
	cap := func(c pt, from pt) {
		if !round {
			return
		}
		a0 := math.Atan2(from.y-c.y, from.x-c.x)
		for k := 1; k < 8; k++ {
			a := a0 + float64(k)/8*math.Pi
			poly = append(poly, pt{c.x + hw*math.Cos(a), c.y + hw*math.Sin(a)})
		}
	}
	cap(l[n-1], left[n-1])
	poly = append(poly, reversed(right)...)
	cap(l[0], right[0])
	return path{poly}
}

// quadSmooth follows the design's wfPath / phonQ: quadratic curves through
// the midpoints of the points, flattened.
func quadSmooth(pts []pt) []pt {
	if len(pts) < 3 {
		return pts
	}
	out := []pt{pts[0]}
	cur := pts[0]
	for i := 1; i < len(pts)-1; i++ {
		c := pts[i]
		e := pt{(pts[i].x + pts[i+1].x) / 2, (pts[i].y + pts[i+1].y) / 2}
		out = appendQuad(out, cur, c, e)
		cur = e
	}
	return append(out, pts[len(pts)-1])
}

// quadLoop is the closed version (phonRingLine): starts at the midpoint of
// the last and first points.
func quadLoop(pts []pt) []pt {
	n := len(pts)
	mid := func(a, b pt) pt { return pt{(a.x + b.x) / 2, (a.y + b.y) / 2} }
	cur := mid(pts[n-1], pts[0])
	out := []pt{cur}
	for i := range n {
		e := mid(pts[i], pts[(i+1)%n])
		out = appendQuad(out, cur, pts[i], e)
		cur = e
	}
	return out[:len(out)-1]
}

func appendQuad(out []pt, a, c, b pt) []pt {
	d := math.Hypot(c.x-a.x, c.y-a.y) + math.Hypot(b.x-c.x, b.y-c.y)
	n := max(1, min(8, int(d/1.5)))
	for k := 1; k <= n; k++ {
		t := float64(k) / float64(n)
		u := 1 - t
		out = append(out, pt{u*u*a.x + 2*u*t*c.x + t*t*b.x, u*u*a.y + 2*u*t*c.y + t*t*b.y})
	}
	return out
}

// ---- colours ----

func hex(s string) color.NRGBA {
	var v uint32
	for _, ch := range strings.TrimPrefix(s, "#") {
		v <<= 4
		switch {
		case ch >= '0' && ch <= '9':
			v |= uint32(ch - '0')
		case ch >= 'a' && ch <= 'f':
			v |= uint32(ch-'a') + 10
		case ch >= 'A' && ch <= 'F':
			v |= uint32(ch-'A') + 10
		}
	}
	return color.NRGBA{uint8(v >> 16), uint8(v >> 8), uint8(v), 255}
}

func alpha(c color.NRGBA, a float64) color.NRGBA {
	c.A = uint8(math.Round(float64(c.A) * math.Max(0, math.Min(1, a))))
	return c
}

// ---- pictures and shadows ----

// picture draws img object-fit: cover into a size×size rounded square.
func picture(dst *image.RGBA, img image.Image, x, y, size, radius float64) {
	s := int(math.Round(size))
	scaled := image.NewRGBA(image.Rect(0, 0, s, s))
	b := img.Bounds()
	src := b
	if b.Dx() > b.Dy() {
		d := (b.Dx() - b.Dy()) / 2
		src = image.Rect(b.Min.X+d, b.Min.Y, b.Min.X+d+b.Dy(), b.Max.Y)
	} else if b.Dy() > b.Dx() {
		d := (b.Dy() - b.Dx()) / 2
		src = image.Rect(b.Min.X, b.Min.Y+d, b.Max.X, b.Min.Y+d+b.Dx())
	}
	draw.CatmullRom.Scale(scaled, scaled.Bounds(), img, src, draw.Src, nil)
	at := image.Pt(int(math.Round(x)), int(math.Round(y)))
	m, mat := path{roundRect(float64(at.X), float64(at.Y), float64(s), float64(s), radius)}.mask(dst.Bounds())
	if m == nil {
		return
	}
	draw.DrawMask(dst, m.Bounds().Add(mat), scaled, mat.Sub(at), m, image.Point{}, draw.Over)
}

// boxShadow draws CSS box-shadow: 0 dy blur spread c under a rounded box.
func boxShadow(dst *image.RGBA, x, y, w, h, radius, dy, blur, spread float64, c color.NRGBA) {
	const q = 4 // work at quarter size
	x, y, w, h = x-spread, y+dy-spread, w+2*spread, h+2*spread
	radius = math.Max(0, radius+spread)
	pad := blur * 1.2
	fw, fh := w+2*pad, h+2*pad
	nw, nh := int(math.Ceil(fw/q)), int(math.Ceil(fh/q))
	m, o := path{roundRect(pad/q, pad/q, w/q, h/q, radius/q)}.mask(image.Rect(0, 0, nw, nh))
	full := image.NewAlpha(image.Rect(0, 0, nw, nh))
	if m != nil {
		draw.Draw(full, m.Bounds().Add(o), m, image.Point{}, draw.Src)
	}
	// three box blurs approximate a Gaussian of sigma blur/2
	sigma := blur / 2 / q
	r := max(1, int(math.Round((math.Sqrt(4*sigma*sigma+1)-1)/2)))
	for range 3 {
		boxBlur(full, r)
	}
	big := image.NewAlpha(image.Rect(0, 0, int(fw), int(fh)))
	draw.BiLinear.Scale(big, big.Bounds(), full, full.Bounds(), draw.Src, nil)
	at := image.Pt(int(math.Round(x-pad)), int(math.Round(y-pad)))
	draw.DrawMask(dst, big.Bounds().Add(at), image.NewUniform(c), image.Point{}, big, image.Point{}, draw.Over)
}

func boxBlur(m *image.Alpha, r int) {
	w, h := m.Rect.Dx(), m.Rect.Dy()
	tmp := make([]int, max(w, h))
	pass := func(get func(i int) *uint8, n int) {
		for i := range n {
			tmp[i] = int(*get(i))
		}
		sum := 0
		at := func(i int) int {
			if i < 0 || i >= n {
				return 0
			}
			return tmp[i]
		}
		for i := -r; i <= r; i++ {
			sum += at(i)
		}
		for i := range n {
			*get(i) = uint8(sum / (2*r + 1))
			sum += at(i+r+1) - at(i-r)
		}
	}
	for y := range h {
		pass(func(i int) *uint8 { return &m.Pix[y*m.Stride+i] }, w)
	}
	for x := range w {
		pass(func(i int) *uint8 { return &m.Pix[i*m.Stride+x] }, h)
	}
}
