// SPDX-License-Identifier: AGPL-3.0-or-later

// Package sharecard renders Phon's share-card images (link previews and
// share-sheet pictures) as PNGs, following design canvas ShareCard and
// the board and spec in design canvas ShareCards.
//
// Three formats (OG 1200×630, Square 1080×1080, Story 1080×1920), five kinds
// (episode, moment, show, clip, quote) and two grounds (Paper and Night).
package sharecard

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"strings"
	"unicode/utf8"
)

// Format is the image size.
type Format int

const (
	OG     Format = iota // 1200×630, og:image / twitter:image
	Square               // 1080×1080, square thumbnails and the share sheet
	Story                // 1080×1920, stories (top 250 px and bottom 340 px kept clear)
)

// Size is the format's width and height in pixels.
func (f Format) Size() (w, h int) {
	switch f {
	case Square:
		return 1080, 1080
	case Story:
		return 1080, 1920
	}
	return 1200, 630
}

func (f Format) String() string {
	switch f {
	case Square:
		return "square"
	case Story:
		return "story"
	}
	return "og"
}

// Kinds of card.
const (
	KindEpisode = "episode" // artwork, title, show, meta, the episode's wave
	KindMoment  = "moment"  // "Listen from 6:17", wave with the playhead at Start
	KindShow    = "show"    // artwork, cadence, latest episode; no wave
	KindClip    = "clip"    // play badge, wave of just Start..End
	KindQuote   = "quote"   // the passage as type, small artwork, Attrib (and Speaker)
)

// MaxQuote is the longest quote a card shows, in characters; longer ones are
// cut at a word with an ellipsis.
const MaxQuote = 220

// Card is what a share card shows.
type Card struct {
	Kind   string // KindEpisode, KindMoment, KindShow, KindClip or KindQuote ("" = episode)
	Title  string // episode title (for a show card, the show's name)
	Show   string // show name (for a show card, e.g. "Weekly · in Spanish")
	Meta   string // grey line, e.g. "1 h 44 m" or "In chapter: X · 1 h 31 m"
	Kicker string // pill text; "" derives it: "Episode", "Listen from 6:17", "Show", "Clip · 0:08"

	Art   image.Image // decoded artwork (600 px is plenty); nil = the ring glyph on a Night tile
	Peaks []float32   // whole-episode loudness envelope 0..1; nil = a neutral made-up wave

	Duration   float64 // episode length, seconds
	Start, End float64 // moment (Start) or clip (Start..End), seconds on the episode

	Quote   string // quote cards: the passage (clamped to MaxQuote)
	Speaker string // quote cards: the speaker's name, or ""
	Attrib  string // quote cards: "Show · Episode · 6:17"
}

// Clock is a time as m:ss, or h:mm:ss from an hour.
func Clock(t float64) string {
	s := int(math.Max(0, math.Floor(t)))
	if s >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", s/3600, s/60%60, s%60)
	}
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}

// ClampQuote cuts q to MaxQuote characters at a word, ending with "…".
func ClampQuote(q string) string {
	q = strings.Join(strings.Fields(q), " ")
	if utf8.RuneCountInString(q) <= MaxQuote {
		return q
	}
	r := []rune(q)[:MaxQuote-1]
	s := string(r)
	if i := strings.LastIndex(s, " "); i > MaxQuote/2 {
		s = s[:i]
	}
	return strings.TrimRight(s, " ,;:.—-") + "…"
}

// Render draws the card as a PNG.
func Render(c Card, f Format, dark bool) ([]byte, error) {
	img, err := Image(c, f, dark)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := enc.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Image draws the card.
func Image(c Card, f Format, dark bool) (*image.RGBA, error) {
	switch c.Kind {
	case "":
		c.Kind = KindEpisode
	case "time":
		c.Kind = KindMoment
	case KindEpisode, KindMoment, KindShow, KindClip, KindQuote:
	default:
		return nil, fmt.Errorf("sharecard: unknown kind %q", c.Kind)
	}
	if f < OG || f > Story {
		return nil, errors.New("sharecard: unknown format")
	}
	w, h := f.Size()
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	r := &renderer{dst: dst, c: c, f: f, t: themeFor(dark)}
	r.draw()
	return dst, nil
}

// theme is the component's colour variables.
type theme struct {
	dark                bool
	bg, ink, acc, sub   color.NRGBA
	tile                color.NRGBA
	shadow              color.NRGBA
	shadowSpread        float64
	pillRing, pillFg    color.NRGBA
	quoteOp             float64
	played, clipPlayed  float64
	unplayed, ringsBase float64
	ringsAccent         float64
}

var (
	burgundy = hex("#7D2335")
	paper    = hex("#FBF9F6")
	night    = hex("#211E1B")
)

func themeFor(dark bool) theme {
	if dark {
		// Burgundy + paper rule: on Night, accents and thin lines are paper.
		return theme{
			dark: true, bg: night, ink: paper, acc: paper, sub: hex("#A49C92"), tile: hex("#2B2824"),
			shadow: color.NRGBA{0, 0, 0, 153}, shadowSpread: -20,
			pillRing: alpha(paper, 0.55), pillFg: paper,
			quoteOp: 0.55, played: 0.55, clipPlayed: 0.6, unplayed: 0.2, ringsBase: 0.15, ringsAccent: 0.5,
		}
	}
	return theme{
		bg: paper, ink: hex("#17151A"), acc: burgundy, sub: hex("#6B655D"), tile: hex("#EFE9E0"),
		shadow: color.NRGBA{23, 21, 26, 89}, shadowSpread: -24,
		pillRing: alpha(burgundy, 0.55), pillFg: burgundy,
		quoteOp: 0.75, played: 0.5, clipPlayed: 0.55, unplayed: 0.17, ringsBase: 0.12, ringsAccent: 0.55,
	}
}

type renderer struct {
	dst *image.RGBA
	c   Card
	f   Format
	t   theme
}

func (r *renderer) draw() {
	b := r.dst.Bounds()
	fillRect(r.dst, b, r.t.bg)
	scale := map[Format]float64{OG: 1, Square: 1.15, Story: 1.6}[r.f]
	r.rings(scale)
	if r.c.Kind == KindQuote {
		r.quote()
	} else {
		r.item()
	}
	r.wordmark()
}

func fillRect(dst *image.RGBA, rect image.Rectangle, c color.NRGBA) {
	for y := rect.Min.Y; y < rect.Max.Y; y++ {
		row := dst.Pix[dst.PixOffset(rect.Min.X, y):dst.PixOffset(rect.Max.X, y)]
		for i := 0; i < len(row); i += 4 {
			row[i], row[i+1], row[i+2], row[i+3] = c.R, c.G, c.B, 255
		}
	}
}

// rings is the title ornament: 18 wavering arcs from the top-right corner,
// the seventh in the accent.
func (r *renderer) rings(scale float64) {
	W := float64(r.dst.Bounds().Dx())
	cx, cy := W+4, -4.0
	for i := range 18 {
		fi := float64(i)
		rad := (90 + 26*fi) * scale
		var pts []pt
		for a := math.Pi / 2; a <= math.Pi+0.001; a += 0.01 {
			rr := rad + 2*scale*(0.55*math.Sin(a*40+fi*1.7)+0.3*math.Sin(a*97+fi))
			pts = append(pts, pt{cx + rr*math.Cos(a), cy + rr*math.Sin(a)})
		}
		isA := i == 6
		c, o, sw := r.t.ink, r.t.ringsBase*(1-fi/22), 1.1*math.Max(1, scale*0.9)
		if isA {
			c, o, sw = r.t.acc, r.t.ringsAccent, 1.6*math.Max(1, scale*0.9)
		}
		fill(r.dst, strokeOutline(pts, sw, false, true), alpha(c, o))
	}
}

// artwork draws the cover (or the glyph tile) with rounded corners and,
// when shadow, the card's soft drop shadow.
func (r *renderer) artwork(x, y, size, radius float64, shadow bool) {
	if shadow {
		boxShadow(r.dst, x, y, size, size, radius, 30, 60, r.t.shadowSpread, r.t.shadow)
	}
	if r.c.Art != nil {
		picture(r.dst, r.c.Art, x, y, size, radius)
		return
	}
	// Missing artwork: the ring glyph on a Night tile (paper lines on Night).
	tile := night
	if r.t.dark {
		tile = r.t.tile // a touch lighter than the Night ground so the tile reads
	}
	fill(r.dst, path{roundRect(x, y, size, size, radius)}, tile)
	g := size * 0.56
	drawMark(r.dst, x+(size-g)/2, y+(size-g)/2, g, paper, paper)
}

// layout of the item cards (episode, moment, show, clip), per format.
type itemLayout struct {
	artX, artY, artS, artR float64
	badge, badgeIcon       float64 // 0 = no clip badge in this format
	left, top, width       float64
	centre                 bool
	pillH, pillPad, pillFS float64
	pillTrack              float64
	titleGap, titleFS      float64
	titleLH                float64
	titleLines             int
	showGap, showFS        float64
	metaGap, metaFS        float64
	waveY, waveH           float64
	waveGap, waveSW        float64
}

func (r *renderer) itemLayout() itemLayout {
	switch r.f {
	case Square:
		return itemLayout{88, 96, 400, 40, 88, 38, 88, 548, 904, false, 50, 22, 27, 0, 24, 70, 1.05, 2, 16, 38, 6, 30, 900, 60, 3, 0.9}
	case Story:
		if r.c.Kind != KindShow {
			// Deviation: in the design the wave (top 1480, 70 high) sits on
			// the wordmark (1488..1540). With a wave the artwork is 680 (not
			// 760) and everything below it moves up 80 px, so the wave ends
			// above the wordmark; cards without a wave keep the design.
			return itemLayout{200, 300, 680, 60, 0, 0, 110, 1040, 860, true, 52, 24, 27, 0, 30, 72, 1.06, 3, 20, 38, 8, 30, 1400, 70, 3.4, 1}
		}
		return itemLayout{160, 300, 760, 64, 0, 0, 110, 1120, 860, true, 52, 24, 27, 0, 30, 72, 1.06, 3, 20, 38, 8, 30, 1480, 70, 3.4, 1}
	}
	fs := 72.0
	if utf8.RuneCountInString(r.c.Title) > 30 {
		fs = 62
	}
	return itemLayout{64, 120, 360, 34, 80, 34, 476, 112, 652, false, 46, 20, 25, 0.2, 24, fs, 1.06, 3, 16, 33, 6, 27, 452, 72, 3.2, 0.9}
}

func (r *renderer) kicker() string {
	if r.c.Kicker != "" {
		return r.c.Kicker
	}
	switch r.c.Kind {
	case KindMoment:
		return "Listen from " + Clock(r.c.Start)
	case KindShow:
		return "Show"
	case KindClip:
		return "Clip · " + Clock(math.Max(0, r.c.End-r.c.Start))
	}
	return "Episode"
}

func (r *renderer) item() {
	L := r.itemLayout()
	t := r.t
	r.artwork(L.artX, L.artY, L.artS, L.artR, true)
	if r.c.Kind == KindClip && L.badge > 0 {
		cx, cy := L.artX+L.artS/2, L.artY+L.artS/2
		rad := L.badge / 2
		fill(r.dst, path{circle(cx, cy, rad+5)}, alpha(paper, 0.85))
		fill(r.dst, path{circle(cx, cy, rad+3)}, t.bg)
		fill(r.dst, path{circle(cx, cy, rad)}, burgundy)
		// play triangle, M8 5.5v13l10.5-6.5z in a 24 box
		k := L.badgeIcon / 24
		ox, oy := cx-L.badgeIcon/2, cy-L.badgeIcon/2
		fill(r.dst, path{{{ox + 8*k, oy + 5.5*k}, {ox + 18.5*k, oy + 12*k}, {ox + 8*k, oy + 18.5*k}}}, paper)
	}

	hasWave := r.c.Kind != KindShow
	kick := text{bold, L.pillFS, L.pillTrack, 0}
	show := text{semibold, L.showFS, 0, 0}
	meta := text{regular, L.metaFS, 0, 0}
	title := text{serif, L.titleFS, -0.02 * L.titleFS, L.titleLH}
	lines := title.wrap(r.c.Title, L.width, L.titleLines)
	textH := func() float64 {
		h := L.pillH + L.titleGap + float64(len(lines))*title.lineHeight()
		if r.c.Show != "" {
			h += L.showGap + show.lineHeight()
		}
		if r.c.Meta != "" {
			h += L.metaGap + meta.lineHeight()
		}
		return h
	}
	// Deviation: a three-line title would run into the wave, so it steps
	// down in size until the block fits above it (then, at worst, clamps).
	if hasWave {
		limit := L.waveY - 10
		for L.top+textH() > limit && title.size > L.titleFS*0.78 {
			title.size -= 2
			title.tracking = -0.02 * title.size
			lines = title.wrap(r.c.Title, L.width, L.titleLines)
		}
		for L.top+textH() > limit && len(lines) > 1 {
			lines = title.wrap(r.c.Title, L.width, len(lines)-1)
		}
	}

	x := func(w float64) float64 {
		if L.centre {
			return L.left + (L.width-w)/2
		}
		return L.left
	}
	// kicker pill: text centred in the pill, 2 px inset ring
	k := kick.ellipsize(r.kicker(), L.width-2*L.pillPad)
	pw := kick.width(k) + 2*L.pillPad
	px := x(pw)
	ring := path{roundRect(px, L.top, pw, L.pillH, L.pillH/2), reversed(roundRect(px+2, L.top+2, pw-4, L.pillH-4, L.pillH/2-2))}
	fill(r.dst, ring, t.pillRing)
	kick.draw(r.dst, k, px+L.pillPad, L.top+(L.pillH-kick.lineHeight())/2, t.pillFg)

	y := L.top + L.pillH + L.titleGap
	for _, ln := range lines {
		title.draw(r.dst, ln, x(title.width(ln)), y, t.ink)
		y += title.lineHeight()
	}
	if r.c.Show != "" {
		y += L.showGap
		s := show.ellipsize(r.c.Show, L.width)
		show.draw(r.dst, s, x(show.width(s)), y, t.ink)
		y += show.lineHeight()
	}
	if r.c.Meta != "" {
		y += L.metaGap
		s := meta.ellipsize(r.c.Meta, L.width)
		meta.draw(r.dst, s, x(meta.width(s)), y, t.sub)
	}

	if hasWave {
		wv := wave{x: L.left, y: L.waveY, w: L.width, h: L.waveH, gap: L.waveGap, sw: L.waveSW,
			from: 0, to: 1, played: t.played, rest: t.unplayed, ink: t.ink, head: t.acc}
		d := r.c.Duration
		switch r.c.Kind {
		case KindMoment:
			if d > 0 {
				wv.progress = math.Max(0, math.Min(1, r.c.Start/d))
			}
		case KindClip:
			wv.progress, wv.played = 1, t.clipPlayed
			if d > 0 && r.c.End > r.c.Start {
				wv.from, wv.to = math.Max(0, r.c.Start/d), math.Min(1, r.c.End/d)
			}
		}
		drawWave(r.dst, wv, peaks64(r.c.Peaks), d)
	}
}

func peaks64(p []float32) []float64 {
	if len(p) < 2 {
		return nil
	}
	out := make([]float64, len(p))
	for i, v := range p {
		out[i] = math.Max(0, math.Min(1, float64(v)))
	}
	return out
}

// layout of the quote card, per format.
type quoteLayout struct {
	markX, markY, markFS float64
	left, top, width     float64
	shortFS, longFS, lh  float64
	rowTop, rowWidth     float64
	artS, artR, gap      float64
	speakerFS, attribFS  float64
}

func (r *renderer) quoteLayout() quoteLayout {
	switch r.f {
	case Square:
		return quoteLayout{76, 40, 240, 88, 230, 904, 72, 66, 1.14, 820, 904, 84, 20, 20, 30, 26}
	case Story:
		return quoteLayout{96, 250, 300, 110, 520, 860, 92, 84, 1.14, 1290, 860, 120, 26, 24, 38, 32}
	}
	return quoteLayout{60, 30, 200, 72, 150, 1032, 64, 56, 1.16, 436, 828, 88, 20, 20, 30, 26}
}

func (r *renderer) quote() {
	L := r.quoteLayout()
	t := r.t
	mark := text{serif, L.markFS, 0, 1}
	mark.draw(r.dst, "“", L.markX, L.markY, alpha(t.acc, t.quoteOp))

	q := ClampQuote(r.c.Quote)
	fs := L.shortFS
	if utf8.RuneCountInString(q) > 70 {
		fs = L.longFS
	}
	body := text{serif, fs, -0.015 * fs, L.lh}
	lines := body.wrap(q, L.width, 0)
	// Deviation: the design has no clamp here; a long quote (up to 220
	// characters) steps down in size until it clears the attribution row.
	avail := L.rowTop - 24 - L.top
	for float64(len(lines))*body.lineHeight() > avail && body.size > fs*0.62 {
		body.size -= 2
		body.tracking = -0.015 * body.size
		lines = body.wrap(q, L.width, 0)
	}
	if n := int(avail / body.lineHeight()); len(lines) > n {
		lines = body.wrap(q, L.width, max(1, n))
	}
	y := L.top
	for _, ln := range lines {
		body.draw(r.dst, ln, L.left, y, t.ink)
		y += body.lineHeight()
	}

	// attribution row: small artwork, then speaker (optional) and attribution
	speaker := text{bold, L.speakerFS, 0, 0}
	attrib := text{regular, L.attribFS, 0, 0}
	th := attrib.lineHeight()
	if r.c.Speaker != "" {
		th += speaker.lineHeight()
	}
	rowH := math.Max(L.artS, th)
	r.artwork(L.left, L.rowTop+(rowH-L.artS)/2, L.artS, L.artR, false)
	tx := L.left + L.artS + L.gap
	tw := L.rowWidth - L.artS - L.gap
	ty := L.rowTop + (rowH-th)/2
	if r.c.Speaker != "" {
		speaker.draw(r.dst, speaker.ellipsize(r.c.Speaker, tw), tx, ty, t.ink)
		ty += speaker.lineHeight()
	}
	attrib.draw(r.dst, attrib.ellipsize(r.c.Attrib, tw), tx, ty, t.sub)
}

// wordmark: the ring glyph and "phon.fm", bottom-right (story: centred).
func (r *renderer) wordmark() {
	t := r.t
	var size, gap, right, bottom float64
	var word text
	switch r.f {
	case Square:
		size, gap, right, bottom, word = 44, 12, 88, 56, text{bold, 30, 0, 0}
	case Story:
		size, gap, bottom, word = 52, 14, 380, text{bold, 32, 0, 0}
	default:
		size, gap, right, bottom, word = 40, 12, 64, 44, text{bold, 27, -0.2, 0}
	}
	W, H := float64(r.dst.Bounds().Dx()), float64(r.dst.Bounds().Dy())
	ww := word.width("phon.fm") + word.tracking // CSS letter-spacing also follows the last letter
	total := size + gap + ww
	rowH := math.Max(size, word.lineHeight())
	x := W - right - total
	if r.f == Story {
		x = (W - total) / 2
	}
	top := H - bottom - rowH
	drawMark(r.dst, x, top+(rowH-size)/2, size, t.ink, t.acc)
	word.draw(r.dst, "phon.fm", x+size+gap, top+(rowH-word.lineHeight())/2, t.ink)
}
