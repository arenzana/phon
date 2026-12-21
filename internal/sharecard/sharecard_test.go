// SPDX-License-Identifier: AGPL-3.0-or-later

package sharecard

import (
	"bytes"
	"image"
	"image/jpeg"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func art(t testing.TB, name string) image.Image {
	t.Helper()
	f, err := os.Open(filepath.Join("..", "..", "docs", "design", "assets", "real", name))
	if err != nil {
		t.Skipf("artwork: %v", err)
	}
	defer f.Close()
	img, err := jpeg.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	return img
}

// The board's six cards (design canvas ShareCard KINDS).
func boardCards(t testing.TB) map[string]Card {
	changelog, p20, ra := art(t, "the-changelog.jpg"), art(t, "podcasting-2-0.jpg"), art(t, "radio-ambulante.jpg")
	const ep, t0, t1 = 5494, 377, 385
	return map[string]Card{
		"episode": {Kind: KindEpisode, Art: changelog, Title: "Cooking for other cooks (Interview)", Show: "The Changelog", Meta: "1 h 44 m", Duration: 6240},
		"moment": {Kind: KindMoment, Art: p20, Title: `Episode 280: "Cridle Tickle"`, Show: "Podcasting 2.0",
			Meta: "In chapter: The Clip Economy, Explained · 1 h 31 m", Duration: ep, Start: t0},
		"show": {Kind: KindShow, Art: ra, Title: "Radio Ambulante", Show: "Weekly · in Spanish", Meta: "Latest: Hasta el sol de hoy"},
		"clip": {Kind: KindClip, Art: p20, Title: `Episode 280: "Cridle Tickle"`, Show: "Podcasting 2.0",
			Meta: "6:17 to 6:25 · The Clip Economy, Explained", Duration: ep, Start: t0, End: t1},
		"quote": {Kind: KindQuote, Art: p20, Quote: "I didn’t understand this clip economy that Sam was talking about.",
			Attrib: "Podcasting 2.0 · Episode 280 · 6:17", Duration: ep, Start: t0, End: t1},
		"quote2": {Kind: KindQuote, Quote: "Mi abuela decía que el río sabía guardar secretos mejor que nadie.",
			Speaker: "Marta Ruiz", Attrib: "Example show · The night market · 12:09"},
	}
}

// Long inputs: three-line titles, long show names and meta, a 300-char quote.
func stressCards(t testing.TB) map[string]Card {
	dd := art(t, "darknet-diaries.jpg")
	long := "The surprisingly long and winding history of how a small team rebuilt the entire release pipeline from scratch in one weekend"
	return map[string]Card{
		"long-episode": {Kind: KindEpisode, Art: dd, Title: long, Show: "Darknet Diaries with an absurdly long show name that will not fit",
			Meta: "2 h 3 m · Dec 4 · and a very long meta line that keeps going", Duration: 7380},
		"long-show": {Kind: KindShow, Title: long, Show: "Weekly · in English", Meta: "Latest: " + long},
		"long-quote": {Kind: KindQuote, Art: dd, Speaker: "Jack Rhysider",
			Quote:  strings.Repeat("They never thought anyone would look at the logs that closely, but we did, line by line, night after night. ", 3),
			Attrib: "Darknet Diaries · Episode 150: An extremely long episode title · 1:02:09"},
		"nil-peaks-clip": {Kind: KindClip, Title: "No artwork, no peaks", Show: "Some show", Meta: "0:10 to 0:40", Start: 10, End: 40},
	}
}

func TestRenderEveryKindAndFormat(t *testing.T) {
	cards := boardCards(t)
	for name, c := range stressCards(t) {
		cards[name] = c
	}
	keep := os.Getenv("SHARECARD_SHOTS") // a directory, to look at the cards
	if keep != "" {
		if err := os.MkdirAll(keep, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	var worst time.Duration
	for name, c := range cards {
		for _, f := range []Format{OG, Square, Story} {
			for _, dark := range []bool{false, true} {
				t0 := time.Now()
				b, err := Render(c, f, dark)
				el := time.Since(t0)
				worst = max(worst, el)
				if err != nil {
					t.Fatalf("%s %v: %v", name, f, err)
				}
				img, err := png.Decode(bytes.NewReader(b))
				if err != nil {
					t.Fatal(err)
				}
				w, h := f.Size()
				if img.Bounds().Dx() != w || img.Bounds().Dy() != h {
					t.Errorf("%s %v: %v, want %dx%d", name, f, img.Bounds(), w, h)
				}
				if keep != "" {
					theme := "light"
					if dark {
						theme = "dark"
					}
					if err := os.WriteFile(filepath.Join(keep, name+"-"+f.String()+"-"+theme+".png"), b, 0o644); err != nil {
						t.Fatal(err)
					}
				}
			}
		}
	}
	t.Logf("slowest render: %v", worst)
}

func TestTitleClamp(t *testing.T) {
	title := text{serif, 62, -0.02 * 62, 1.06}
	long := strings.Repeat("word ", 80)
	for _, n := range []int{2, 3} {
		lines := title.wrap(long, 652, n)
		if len(lines) != n {
			t.Fatalf("clamp %d: %d lines", n, len(lines))
		}
		if !strings.HasSuffix(lines[n-1], "…") {
			t.Errorf("clamp %d: last line %q has no ellipsis", n, lines[n-1])
		}
		for _, l := range lines {
			if title.width(l) > 652 {
				t.Errorf("line %q is %.0f px wide", l, title.width(l))
			}
		}
	}
	if lines := title.wrap("Short", 652, 3); len(lines) != 1 || lines[0] != "Short" {
		t.Errorf("short title: %q", lines)
	}
	// one unbreakable word wider than the line breaks by characters
	for _, l := range title.wrap(strings.Repeat("x", 80), 652, 3) {
		if title.width(l) > 652 {
			t.Errorf("long word line %.0f px", title.width(l))
		}
	}
}

func TestEllipsize(t *testing.T) {
	s := text{semibold, 33, 0, 0}
	got := s.ellipsize(strings.Repeat("Long show name ", 20), 652)
	if !strings.HasSuffix(got, "…") || s.width(got) > 652 {
		t.Errorf("%q (%.0f px)", got, s.width(got))
	}
	if s.ellipsize("Short", 652) != "Short" {
		t.Error("short text changed")
	}
}

func TestClampQuote(t *testing.T) {
	q := ClampQuote(strings.Repeat("abc defg ", 60))
	if n := utf8.RuneCountInString(q); n > MaxQuote || !strings.HasSuffix(q, "…") {
		t.Errorf("%d chars: %q", n, q)
	}
	if ClampQuote("  a   short\nquote ") != "a short quote" {
		t.Error("short quote should only have its spaces tidied")
	}
}

func TestNilArtAndPeaks(t *testing.T) {
	for _, k := range []string{KindEpisode, KindMoment, KindShow, KindClip, KindQuote, ""} {
		for _, f := range []Format{OG, Square, Story} {
			img, err := Image(Card{Kind: k, Title: "T", Show: "S", Quote: "Q", Attrib: "A"}, f, false)
			if err != nil {
				t.Fatalf("%q %v: %v", k, f, err)
			}
			if img == nil {
				t.Fatal("no image")
			}
		}
	}
	if _, err := Image(Card{Kind: "nope"}, OG, false); err == nil {
		t.Error("unknown kind should fail")
	}
	if _, err := Image(Card{}, Format(9), false); err == nil {
		t.Error("unknown format should fail")
	}
}

// The missing-artwork tile is Night with paper lines, in both themes.
func TestGlyphTile(t *testing.T) {
	img, _ := Image(Card{Kind: KindEpisode, Title: "T"}, OG, false)
	c := img.RGBAAt(64+20, 120+180) // inside the tile, left of the glyph
	if c.R != night.R || c.G != night.G || c.B != night.B {
		t.Errorf("tile colour %v", c)
	}
}

func TestClock(t *testing.T) {
	for in, want := range map[float64]string{0: "0:00", 377: "6:17", 3729: "1:02:09", -3: "0:00"} {
		if got := Clock(in); got != want {
			t.Errorf("Clock(%v) = %s, want %s", in, got, want)
		}
	}
}

func TestKickers(t *testing.T) {
	for _, tc := range []struct {
		c    Card
		want string
	}{
		{Card{Kind: KindEpisode}, "Episode"},
		{Card{Kind: KindMoment, Start: 377}, "Listen from 6:17"},
		{Card{Kind: KindShow}, "Show"},
		{Card{Kind: KindClip, Start: 377, End: 385}, "Clip · 0:08"},
		{Card{Kind: KindClip, Kicker: "Custom"}, "Custom"},
	} {
		if got := (&renderer{c: tc.c}).kicker(); got != tc.want {
			t.Errorf("%+v: %q", tc.c, got)
		}
	}
}

// The ports of the design's hashes give what the JS gives.
func TestPortedNoise(t *testing.T) {
	// reference values from the design's JS (node)
	r := wfRand(154)
	if a, b := r(), r(); math.Abs(a-0.5237281147856265) > 1e-12 || math.Abs(b-0.9271002360619605) > 1e-12 {
		t.Errorf("mulberry32(154) = %v, %v", a, b)
	}
	for _, tc := range []struct {
		x    float64
		seed int32
		want float64
	}{{3.7, 154, 0.5434272}, {-2.3, 11, 0.12896959999999996}, {791.7, 155, 0.1413935999999897}} {
		if got := wfNoise(tc.x, tc.seed); math.Abs(got-tc.want) > 1e-9 {
			t.Errorf("wfNoise(%v, %d) = %v, want %v", tc.x, tc.seed, got, tc.want)
		}
	}
	p := neutralPeaks(154, 480)
	if len(p) != 480 {
		t.Fatal(len(p))
	}
	for _, v := range p {
		if v < 0.04 || v > 1 {
			t.Fatalf("peak %v out of range", v)
		}
	}
}

func BenchmarkRenderOG(b *testing.B) {
	c := boardCards(b)["moment"]
	for b.Loop() {
		if _, err := Render(c, OG, false); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkRenderStory(b *testing.B) {
	c := boardCards(b)["episode"]
	for b.Loop() {
		if _, err := Render(c, Story, true); err != nil {
			b.Fatal(err)
		}
	}
}
