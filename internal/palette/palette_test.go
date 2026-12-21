// SPDX-License-Identifier: AGPL-3.0-or-later

package palette

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"hash/crc32"
	"image"
	"image/color"
	"image/draw"
	"image/gif"
	"image/jpeg"
	"image/png"
	"math"
	"math/rand/v2"
	"strings"
	"testing"
	"time"
)

func solid(w, h int, c color.Color) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(img, img.Bounds(), image.NewUniform(c), image.Point{}, draw.Src)
	return img
}

func fill(img draw.Image, r image.Rectangle, c color.Color) {
	draw.Draw(img, r, image.NewUniform(c), image.Point{}, draw.Src)
}

// check asserts the guarantees every palette must meet.
func check(t *testing.T, name string, p Palette) {
	t.Helper()
	for field, v := range map[string]string{"background": p.Background, "ink": p.Ink, "accent": p.Accent} {
		if _, ok := parseHex(v); !ok || v != strings.ToLower(v) {
			t.Errorf("%s: %s %q is not #rrggbb", name, field, v)
			return
		}
	}
	if c := Contrast(p.Ink, p.Background); c < MinInkContrast {
		t.Errorf("%s: ink %s on %s is %.2f:1, want >= 7", name, p.Ink, p.Background, c)
	}
	if c := Contrast(p.Accent, p.Background); c < MinAccentContrast {
		t.Errorf("%s: accent %s on %s is %.2f:1, want >= 3", name, p.Accent, p.Background, c)
	}
	bg, _ := parseHex(p.Background)
	ink, _ := parseHex(p.Ink)
	if lum := luminance(bg); p.Dark != (lum < 0.2) {
		t.Errorf("%s: Dark = %v but background %s has luminance %.3f", name, p.Dark, p.Background, lum)
	}
	if p.Dark != (luminance(ink) > luminance(bg)) {
		t.Errorf("%s: Dark = %v but ink %s on %s", name, p.Dark, p.Ink, p.Background)
	}
}

// spread is how far a colour is from grey: the gap between its channels.
func spread(hex string) int {
	c, _ := parseHex(hex)
	return int(max(c.R, c.G, c.B)) - int(min(c.R, c.G, c.B))
}

func TestContrast(t *testing.T) {
	if c := Contrast("#000000", "#ffffff"); math.Abs(c-21) > 1e-9 {
		t.Errorf("black on white = %v, want 21", c)
	}
	if c := Contrast("#FFFFFF", "#000000"); math.Abs(c-21) > 1e-9 {
		t.Errorf("order or case matters: %v", c)
	}
	// the well-known 4.5:1 boundary grey
	if c := Contrast("#767676", "#ffffff"); math.Abs(c-4.54) > 0.01 {
		t.Errorf("#767676 on white = %v, want 4.54", c)
	}
	if c := Contrast("#123456", "#123456"); c != 1 {
		t.Errorf("same colour = %v", c)
	}
	if Contrast("red", "#000000") != 0 || Contrast("#12345g", "#000000") != 0 {
		t.Error("accepted a malformed colour")
	}
}

func TestColourRoundTrip(t *testing.T) {
	for _, c := range []rgb{{0, 0, 0}, {255, 255, 255}, {255, 0, 0}, {0, 255, 0}, {0, 0, 255}, {18, 52, 86}, {200, 180, 20}} {
		if got := toLab(c.R, c.G, c.B).lch().rgb(); got != c {
			t.Errorf("%v came back as %v", c, got)
		}
	}
	if L := toLab(255, 255, 255).L; math.Abs(L-1) > 1e-3 {
		t.Errorf("white has L %v", L)
	}
	// out of gamut: keeps hue, gives up chroma, stays a valid colour
	vivid := lch{L: 0.9, C: 0.4, H: toLab(0, 0, 255).lch().H}.rgb()
	if vivid.B < vivid.R || vivid.B < vivid.G {
		t.Errorf("gamut mapping lost the hue: %v", vivid)
	}
}

func TestSolidColours(t *testing.T) {
	// every corner and a lattice through the RGB cube
	steps := []uint8{0, 51, 102, 153, 204, 255}
	for _, r := range steps {
		for _, g := range steps {
			for _, b := range steps {
				c := color.RGBA{r, g, b, 255}
				p := FromImage(solid(8, 8, c))
				check(t, rgb{r, g, b}.hex(), p)
			}
		}
	}

	// a saturated colour keeps its hue in all three roles
	p := FromImage(solid(100, 100, color.RGBA{200, 20, 20, 255}))
	for field, v := range map[string]string{"background": p.Background, "accent": p.Accent} {
		c, _ := parseHex(v)
		if c.R <= c.G || c.R <= c.B {
			t.Errorf("red artwork: %s %s is not red", field, v)
		}
	}
	if !p.Dark {
		t.Errorf("red artwork should give a dark player: %+v", p)
	}
	if spread(p.Accent) < 60 {
		t.Errorf("red artwork: accent %s is washed out", p.Accent)
	}
	// the background is a tint, not the raw colour
	if spread(p.Background) > 90 {
		t.Errorf("red artwork: background %s is not muted", p.Background)
	}

	p = FromImage(solid(100, 100, color.RGBA{250, 220, 60, 255}))
	if p.Dark {
		t.Errorf("yellow artwork should give a light player: %+v", p)
	}
}

func TestGreyscale(t *testing.T) {
	cases := map[string]image.Image{
		"black": solid(50, 50, color.Black),
		"white": solid(50, 50, color.White),
		"grey":  solid(50, 50, color.Gray{128}),
	}
	grad := image.NewGray(image.Rect(0, 0, 256, 256))
	for y := range 256 {
		for x := range 256 {
			grad.SetGray(x, y, color.Gray{uint8((x + y) / 2)})
		}
	}
	cases["gradient"] = grad
	for name, img := range cases {
		p := FromImage(img)
		check(t, name, p)
		for field, v := range map[string]string{"background": p.Background, "ink": p.Ink, "accent": p.Accent} {
			if s := spread(v); s > 6 {
				t.Errorf("%s: %s %s is not neutral (channel spread %d)", name, field, v, s)
			}
		}
		// the neutral accent is its own colour, not a copy of the ink or the background
		if p.Accent == p.Ink || p.Accent == p.Background {
			t.Errorf("%s: accent %s duplicates another role: %+v", name, p.Accent, p)
		}
	}
	if p := FromImage(cases["black"]); !p.Dark {
		t.Errorf("black: %+v", p)
	}
	if p := FromImage(cases["white"]); p.Dark {
		t.Errorf("white: %+v", p)
	}
}

func TestAccentFromArtwork(t *testing.T) {
	// dark navy field, orange logo covering 9%
	img := solid(300, 300, color.RGBA{16, 24, 64, 255})
	fill(img, image.Rect(100, 100, 190, 190), color.RGBA{240, 130, 20, 255})
	p := FromImage(img)
	check(t, "navy+orange", p)
	bg, _ := parseHex(p.Background)
	ac, _ := parseHex(p.Accent)
	if !p.Dark || bg.B <= bg.R {
		t.Errorf("navy+orange: background %s should be a dark blue", p.Background)
	}
	if ac.R <= ac.B || ac.R < 200 {
		t.Errorf("navy+orange: accent %s should be orange", p.Accent)
	}

	// white field, blue logo
	img = solid(300, 300, color.White)
	fill(img, image.Rect(60, 60, 160, 160), color.RGBA{20, 70, 200, 255})
	p = FromImage(img)
	check(t, "white+blue", p)
	ac, _ = parseHex(p.Accent)
	if p.Dark || ac.B <= ac.R || ac.B <= ac.G {
		t.Errorf("white+blue: %+v, want a light player with a blue accent", p)
	}

	// a speck of colour (under 1% of the image) is not an accent
	img = solid(300, 300, color.Gray{30})
	fill(img, image.Rect(0, 0, 12, 12), color.RGBA{255, 0, 0, 255})
	p = FromImage(img)
	check(t, "speck", p)
	if spread(p.Accent) > 6 {
		t.Errorf("speck: accent %s took its colour from 0.2%% of the image", p.Accent)
	}

	// a pale accent on a pale background is darkened until it reads
	img = solid(300, 300, color.RGBA{250, 250, 245, 255})
	fill(img, image.Rect(0, 0, 150, 100), color.RGBA{255, 240, 120, 255})
	p = FromImage(img)
	check(t, "pale yellow on white", p)
}

func TestTransparency(t *testing.T) {
	// fully transparent: nothing to go on
	empty := image.NewNRGBA(image.Rect(0, 0, 40, 40))
	if p := FromImage(empty); p != Neutral() {
		t.Errorf("transparent image: %+v, want the neutral palette", p)
	}
	check(t, "neutral", Neutral())
	if p := FromImage(image.NewRGBA(image.Rectangle{})); p != Neutral() {
		t.Errorf("empty image: %+v", p)
	}
	if p := FromImage(nil); p != Neutral() {
		t.Errorf("nil image: %+v", p)
	}
	// a green logo on a transparent canvas: the hidden black pixels do not count
	logo := image.NewNRGBA(image.Rect(0, 0, 100, 100))
	fill(logo, image.Rect(30, 30, 70, 70), color.NRGBA{30, 160, 60, 255})
	p := FromImage(logo)
	check(t, "logo", p)
	bg, _ := parseHex(p.Background)
	if bg.G <= bg.R || bg.G <= bg.B {
		t.Errorf("logo: background %s should be tinted green", p.Background)
	}
	// an image whose bounds do not start at the origin
	sub := solid(200, 200, color.RGBA{16, 24, 64, 255}).SubImage(image.Rect(50, 50, 150, 150))
	if got, want := FromImage(sub), FromImage(solid(100, 100, color.RGBA{16, 24, 64, 255})); got != want {
		t.Errorf("sub-image: %+v, want %+v", got, want)
	}
	// narrower than the sampling grid
	check(t, "1x1", FromImage(solid(1, 1, color.RGBA{90, 10, 120, 255})))
	check(t, "3x500", FromImage(solid(3, 500, color.RGBA{90, 10, 120, 255})))
}

// noise returns a reproducible image of random blocks.
func noise(seed uint64, w, h int) *image.RGBA {
	rng := rand.New(rand.NewPCG(seed, 99))
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for range 40 {
		x, y := rng.IntN(w), rng.IntN(h)
		c := color.RGBA{uint8(rng.IntN(256)), uint8(rng.IntN(256)), uint8(rng.IntN(256)), 255}
		fill(img, image.Rect(x, y, x+rng.IntN(w/2)+1, y+rng.IntN(h/2)+1), c)
	}
	return img
}

func TestRandomArtworkAndDeterminism(t *testing.T) {
	for seed := range uint64(300) {
		img := noise(seed, 240, 240)
		p := FromImage(img)
		check(t, "noise", p)
		if again := FromImage(img); again != p {
			t.Fatalf("seed %d: %+v then %+v", seed, p, again)
		}
		// an identical copy held in a different image type gives the same answer
		if seed < 20 {
			nrgba := image.NewNRGBA(img.Bounds())
			draw.Draw(nrgba, nrgba.Bounds(), img, image.Point{}, draw.Src)
			if other := FromImage(nrgba); other != p {
				t.Fatalf("seed %d: RGBA %+v, NRGBA %+v", seed, p, other)
			}
		}
	}
}

func TestJSON(t *testing.T) {
	b, err := json.Marshal(Palette{Background: "#101820", Ink: "#f4f6f8", Accent: "#ff9a3d", Dark: true})
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"background":"#101820","ink":"#f4f6f8","accent":"#ff9a3d","dark":true}`; string(b) != want {
		t.Errorf("got %s", b)
	}
}

func TestDecode(t *testing.T) {
	img := solid(120, 120, color.RGBA{16, 24, 64, 255})
	fill(img, image.Rect(30, 30, 80, 80), color.RGBA{240, 130, 20, 255})
	want := FromImage(img)

	var pngBuf, jpgBuf, gifBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatal(err)
	}
	if err := jpeg.Encode(&jpgBuf, img, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	// GIF with the image's own two colours as its colour table
	pal := image.NewPaletted(img.Bounds(), color.Palette{color.RGBA{16, 24, 64, 255}, color.RGBA{240, 130, 20, 255}})
	draw.Draw(pal, pal.Bounds(), img, image.Point{}, draw.Src)
	if err := gif.Encode(&gifBuf, pal, nil); err != nil {
		t.Fatal(err)
	}
	got, err := Decode(&pngBuf)
	if err != nil || got != want {
		t.Errorf("png: %+v, %v; want %+v", got, err, want)
	}
	// JPEG is lossy and GIF goes through a colour table: same character, colours within a few steps
	for name, buf := range map[string]*bytes.Buffer{"jpeg": &jpgBuf, "gif": &gifBuf} {
		got, err := Decode(buf)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		check(t, name, got)
		if got.Dark != want.Dark || !near(got.Background, want.Background, 12) || !near(got.Accent, want.Accent, 40) {
			t.Errorf("%s: %+v, want about %+v", name, got, want)
		}
	}

	// WebP, lossless and lossy: 32 x 32 of #1e50c8, made with cwebp
	blue := FromImage(solid(32, 32, color.RGBA{0x1e, 0x50, 0xc8, 255}))
	for name, b64 := range map[string]string{
		"webp lossless": "UklGRh4AAABXRUJQVlA4TBEAAAAvH8AHAAdQqHoUuf+BiOh/AAA=",
		"webp lossy":    "UklGRkwAAABXRUJQVlA4IEAAAABwAwCdASogACAAPm00lkekIyIhKAgAgA2JZQB2APwAAIRYpAAA/vBTH//9QZ8gz5Bn6qX//wq3DELKaCXqAAAA",
	} {
		data, _ := base64.StdEncoding.DecodeString(b64)
		got, err := Decode(bytes.NewReader(data))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		check(t, name, got)
		if !near(got.Background, blue.Background, 8) || !near(got.Accent, blue.Accent, 16) {
			t.Errorf("%s: %+v, want about %+v", name, got, blue)
		}
	}

	if _, err := Decode(strings.NewReader("this is not an image")); err == nil {
		t.Error("decoded garbage")
	}
	if _, err := Decode(bytes.NewReader(nil)); err == nil {
		t.Error("decoded nothing")
	}
	// truncated file
	var again bytes.Buffer
	png.Encode(&again, noise(1, 200, 200))
	if _, err := Decode(bytes.NewReader(again.Bytes()[:again.Len()/2])); err == nil {
		t.Error("decoded half a PNG")
	}
}

// A PNG that claims to be 60000 x 60000 is refused from its header, before
// any pixel memory is allocated.
func TestDecodeRefusesHugeImage(t *testing.T) {
	var buf bytes.Buffer
	png.Encode(&buf, solid(4, 4, color.White))
	b := buf.Bytes()
	// IHDR data starts at byte 16: width, height (big-endian), then its CRC at 29
	binary.BigEndian.PutUint32(b[16:], 60000)
	binary.BigEndian.PutUint32(b[20:], 60000)
	binary.BigEndian.PutUint32(b[29:], crc32.ChecksumIEEE(b[12:29]))
	start := time.Now()
	_, err := Decode(bytes.NewReader(b))
	if err == nil || !strings.Contains(err.Error(), "too large") {
		t.Errorf("got %v", err)
	}
	if d := time.Since(start); d > 200*time.Millisecond {
		t.Errorf("took %v to refuse", d)
	}
}

func near(a, b string, tol int) bool {
	ca, _ := parseHex(a)
	cb, _ := parseHex(b)
	d := func(x, y uint8) int { return int(math.Abs(float64(x) - float64(y))) }
	return d(ca.R, cb.R) <= tol && d(ca.G, cb.G) <= tol && d(ca.B, cb.B) <= tol
}

// artwork3000 is what the JPEG decoder returns for typical podcast artwork:
// 3000 x 3000, YCbCr 4:2:0.
func artwork3000() *image.YCbCr {
	img := image.NewYCbCr(image.Rect(0, 0, 3000, 3000), image.YCbCrSubsampleRatio420)
	rng := rand.New(rand.NewPCG(7, 7))
	for i := range img.Y {
		img.Y[i] = uint8(40 + (i/3000)*150/3000 + rng.IntN(20))
	}
	for i := range img.Cb {
		img.Cb[i] = uint8(100 + (i%1500)/30)
		img.Cr[i] = uint8(160 - (i/1500)/40)
	}
	return img
}

func TestSpeed(t *testing.T) {
	img := artwork3000()
	best := time.Hour
	var p Palette
	for range 5 {
		start := time.Now()
		p = FromImage(img)
		best = min(best, time.Since(start))
	}
	check(t, "3000x3000", p)
	t.Logf("3000 x 3000 YCbCr: %v", best)
	if best > 20*time.Millisecond {
		t.Errorf("FromImage took %v on a 3000 x 3000 image, want under 20 ms", best)
	}
}

func BenchmarkFromImage3000(b *testing.B) {
	img := artwork3000()
	b.ResetTimer()
	for b.Loop() {
		FromImage(img)
	}
}
