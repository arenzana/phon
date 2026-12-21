// SPDX-License-Identifier: AGPL-3.0-or-later

package clip

import (
	"fmt"
	"image"
	"math"

	"golang.org/x/image/draw"
)

// Formats.
const (
	Square = "square"
	Story  = "story"
	Audio  = "audio"
)

// Card is what the frames show, from design canvas ClipSquare and
// ClipStory.dc.html.
type Card struct {
	Format   string
	Show     string
	Title    string
	Art      image.Image // nil: an empty square
	Tones    Tones
	Start    float64 // the clip on the episode's timeline
	End      float64
	Chapter  string // "Chapter 5, Polar night", or ""
	Captions bool
	Words    []Word
	Breaks   []int
	Speakers []Speaker
	Peaks    []float64 // the clip's own envelope
	waveH    float64
	waveW    float64
	waveAt   image.Point
	wavePlay *image.RGBA // ink at 0.46 over the strokes
	waveRest *image.RGBA // ink at 0.17
	middle   image.Rectangle
	clockAt  image.Point // square: right edge; story: centre
	base     *image.RGBA
	chunks   []chunk
	capCache map[[2]int]*image.RGBA
	capFont  text
	spkFont  text
}

// Clock is a time as minutes:seconds, minutes not wrapped at the hour ("64:05").
func Clock(t float64) string {
	s := int(math.Max(0, math.Floor(t)))
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}

func (c *Card) size() (int, int) {
	if c.Format == Story {
		return 1080, 1920
	}
	return 1080, 1080
}

// prepare draws the parts that never change and lays out the rest.
func (c *Card) prepare() {
	w, h := c.size()
	t := c.Tones
	c.base = image.NewRGBA(image.Rect(0, 0, w, h))
	c.capCache = map[[2]int]*image.RGBA{}
	var lines int
	var gap float64 = 6
	var middleTop, middleBottom int
	if c.Format == Story {
		gradient(c.base, 180, t.BG2, t.BG, 0.55)
		// Phon logo, centred.
		logo := text{serif, 40, -0.01, 1.2}
		lw := 52 + 14 + logo.width("Phon")
		lx := (1080 - lw) / 2
		picture(c.base, icon(t.Dark), lx, 120, 52, 0, 0, 0, 0, nil) // the mark alone, not the app-icon tile
		logo.draw(c.base, "Phon", lx+66, 120+(52-48)/2, alpha(t.Ink, 0.88))
		picture(c.base, c.Art, 260, 268, 560, 52, 50, 100, 0.4, nil)
		show := text{medium, 34, 0, 1.2}
		y := 828.0 + 64
		for _, l := range show.wrap(c.Show, 888, 1) {
			show.draw(c.base, l, (1080-show.width(l))/2, y, t.Sub)
			y += 34 * 1.2
		}
		title := text{serif, 66, -0.02, 1.08}
		y += 14
		for _, l := range title.wrap(c.Title, 860, 3) {
			title.draw(c.base, l, (1080-title.width(l))/2, y, t.Ink)
			y += 66 * 1.08
		}
		c.waveW, c.waveH, lines = 888, 170, 6
		c.waveAt = image.Pt(96, 1810-34-28-170)
		c.clockAt = image.Pt(540, 1810-34)
		middleTop, middleBottom = int(y), c.waveAt.Y
		c.capFont, c.spkFont = text{bold, 64, -0.01, 1.22}, text{medium, 28, 0, 1.2}
	} else {
		gradient(c.base, 165, t.BG2, t.BG, 0.62)
		show, title := text{medium, 30, 0, 1.2}, text{serif, 54, -0.02, 1.08}
		tl := title.wrap(c.Title, 632, 3)
		block := 36 + 10 + float64(len(tl))*54*1.08
		top := 84.0
		rowH := math.Max(232, block)
		artY := top + (rowH-232)/2
		picture(c.base, c.Art, 88, artY, 232, 30, 30, 60, 0.35, nil)
		y := top + (rowH-block)/2
		for _, l := range show.wrap(c.Show, 632, 1) {
			show.draw(c.base, l, 360, y, t.Sub)
		}
		y += 36 + 10
		for _, l := range tl {
			title.draw(c.base, l, 360, y, t.Ink)
			y += 54 * 1.08
		}
		// Footer: icon and Phon on the left, the clock on the right.
		footTop := 1080.0 - 72 - 44
		picture(c.base, icon(t.Dark), 88, footTop, 44, 0, 0, 0, 0, nil)
		logo := text{serif, 34, -0.012, 1.2}
		logo.draw(c.base, "Phon", 88+44+12, footTop+(44-34*1.2)/2, alpha(t.Ink, 0.88))
		c.clockAt = image.Pt(992, int(footTop))
		c.waveW, c.waveH, lines = 920, 150, 5
		c.waveAt = image.Pt(80, int(footTop)-26-150)
		middleTop, middleBottom = int(top+rowH), c.waveAt.Y
		c.capFont, c.spkFont = text{bold, 60, -0.01, 1.22}, text{medium, 26, 0, 1.2}
	}
	c.middle = image.Rect(0, middleTop, w, middleBottom)
	if !c.Captions || len(c.Words) == 0 {
		c.Captions = false
		c.drawNoCaption()
	} else {
		max := 70
		if c.Format == Story {
			max = 64
		}
		c.chunks = chunks(c.Words, c.Breaks, max)
	}
	// The waveform: strokes once, then two tinted copies to cut per frame.
	ww, wh := int(c.waveW), int(c.waveH)
	m := strokes(ww, wh, waveLines(c.Peaks, c.waveW, c.waveH, lines, gap), 1.3)
	c.wavePlay = image.NewRGBA(m.Rect)
	c.waveRest = image.NewRGBA(m.Rect)
	draw.DrawMask(c.wavePlay, m.Rect, image.NewUniform(alpha(t.Ink, 0.46)), image.Point{}, m, image.Point{}, draw.Src)
	draw.DrawMask(c.waveRest, m.Rect, image.NewUniform(alpha(t.Ink, 0.17)), image.Point{}, m, image.Point{}, draw.Src)
}

func (c *Card) drawNoCaption() {
	if c.Format == Story {
		return // the footer says where the clip is from
	}
	s := "From " + Clock(c.Start)
	if c.Chapter != "" {
		s += " · " + c.Chapter
	}
	f := text{serif, 40, 0, 1.2}
	ls := f.wrap(s, 904, 2)
	y := float64(c.middle.Min.Y) + (float64(c.middle.Dy())-float64(len(ls))*48)/2
	for _, l := range ls {
		f.draw(c.base, l, 88, y, c.Tones.Sub)
		y += 48
	}
}

// caption draws caption i with word cur lit, on a transparent layer the
// size of the middle area.
func (c *Card) caption(i, cur int) *image.RGBA {
	key := [2]int{i, cur}
	if img, ok := c.capCache[key]; ok {
		return img
	}
	t := c.Tones
	ch := c.chunks[i]
	layer := image.NewRGBA(image.Rect(0, 0, c.middle.Dx(), c.middle.Dy()))
	story := c.Format == Story
	width, left := 904.0, 88.0
	if story {
		width, left = 888, 96
	}
	// Lay the words out into lines.
	f := c.capFont
	space := f.width(" ")
	type placed struct {
		i    int
		x    float64
		line int
	}
	var ws []placed
	var lineW []float64
	x, line := 0.0, 0
	for k := ch.a; k < ch.b; k++ {
		ww := f.width(c.Words[k].Text)
		if x > 0 && x+ww > width {
			lineW = append(lineW, x-space)
			x, line = 0, line+1
		}
		ws = append(ws, placed{k, x, line})
		x += ww + space
	}
	lineW = append(lineW, x-space)
	lh := f.size * f.lh
	sp := -1
	if ch.speaker >= 0 && ch.speaker < len(c.Speakers) && c.Speakers[ch.speaker].Name != "" {
		sp = ch.speaker
	}
	rowH := 0.0
	circleD := 34.0
	if story {
		circleD = 36
	}
	if sp >= 0 {
		rowH = circleD + 18
	}
	total := rowH + float64(len(lineW))*lh
	y := (float64(layer.Rect.Dy()) - total) / 2
	if sp >= 0 {
		s := c.Speakers[sp]
		name := c.spkFont
		rw := circleD + 14 + name.width(s.Name)
		rx := left
		if story {
			rx = (1080 - rw) / 2
		}
		circle(layer, rx+circleD/2, y+circleD/2, circleD/2, parseHex(s.Color))
		ini := text{bold, circleD * 0.38, 0, 1}
		ini.draw(layer, s.Initials, rx+(circleD-ini.width(s.Initials))/2, y+(circleD-ini.size)/2, parseHex(dotInk))
		name.draw(layer, s.Name, rx+circleD+14, y+(circleD-name.size*name.lh)/2, t.Sub)
		y += rowH
	}
	for _, p := range ws {
		col := alpha(t.Ink, 0.38)
		switch {
		case p.i < cur:
			col = t.Ink
		case p.i == cur:
			col = t.Accent
		}
		lx := left
		if story {
			lx = (1080 - lineW[p.line]) / 2
		}
		f.draw(layer, c.Words[p.i].Text, lx+p.x, y+float64(p.line)*lh, col)
	}
	if len(c.capCache) > 64 {
		clear(c.capCache)
	}
	c.capCache[key] = layer
	return layer
}

// frame draws the frame at clip time t (seconds from the clip's start) into dst.
func (c *Card) frame(dst *image.RGBA, t float64) {
	copy(dst.Pix, c.base.Pix)
	at := c.Start + t
	if c.Captions {
		if i, cur := captionAt(c.Words, c.chunks, at); i >= 0 {
			layer := c.caption(i, cur)
			draw.Draw(dst, c.middle, layer, image.Point{}, draw.Over)
		}
	}
	// Waveform: played part, the rest, the head in the accent.
	dur := c.End - c.Start
	p := math.Max(0, math.Min(1, t/dur))
	px := int(math.Round(p * c.waveW))
	wr := c.wavePlay.Rect
	if px > 0 {
		draw.Draw(dst, image.Rect(0, 0, px, wr.Dy()).Add(c.waveAt), c.wavePlay, image.Point{}, draw.Over)
	}
	if px < wr.Dx() {
		draw.Draw(dst, image.Rect(px, 0, wr.Dx(), wr.Dy()).Add(c.waveAt), c.waveRest, image.Pt(px, 0), draw.Over)
	}
	hx := c.waveAt.X + px
	draw.Draw(dst, image.Rect(hx-1, c.waveAt.Y, hx+1, c.waveAt.Y+wr.Dy()), image.NewUniform(c.Tones.Accent), image.Point{}, draw.Over)
	// The clock.
	clock := Clock(at)
	if c.Format == Story {
		s := clock
		if c.Chapter != "" {
			s += " · " + c.Chapter
		}
		f := text{medium, 28, 0, 1.2}
		ls := f.wrap(s, 888, 1)
		if len(ls) > 0 {
			f.draw(dst, ls[0], float64(c.clockAt.X)-f.width(ls[0])/2, float64(c.clockAt.Y), c.Tones.Faint)
		}
	} else {
		f := text{medium, 26, 0, 1.2}
		f.draw(dst, clock, float64(c.clockAt.X)-f.width(clock), float64(c.clockAt.Y)+(44-26*1.2)/2, c.Tones.Faint)
	}
}
