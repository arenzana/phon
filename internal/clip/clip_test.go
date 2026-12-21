// SPDX-License-Identifier: AGPL-3.0-or-later

package clip

import (
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The port gives what web/src/screens/player/palette.ts tones() gives.
func TestToneSetMatchesWeb(t *testing.T) {
	hex := func(c color.NRGBA) string { return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B) }
	for _, tc := range []struct {
		p               Palette
		bg2, sub, faint string
	}{
		{Palette{Background: "#12233F", Ink: "#FFFFFF", Accent: "#F2C98A", Dark: true}, "#213a65", "#c8d6ee", "#899cba"},
		{Palette{Background: "#FBEAD0", Ink: "#2B1B0A", Accent: "#A9500F"}, "#f4d29e", "#6f5337", "#9c7d5f"},
	} {
		tn := ToneSet(tc.p)
		if hex(tn.BG2) != tc.bg2 || hex(tn.Sub) != tc.sub || hex(tn.Faint) != tc.faint {
			t.Errorf("%s: %s %s %s", tc.p.Background, hex(tn.BG2), hex(tn.Sub), hex(tn.Faint))
		}
	}
	if ToneSet(Palette{}).BG != parseHex(neutral.Background) {
		t.Error("no palette should give the neutral tones")
	}
}

func TestClockAndFileName(t *testing.T) {
	if Clock(3458.9) != "57:38" || Clock(3845) != "64:05" || Clock(-1) != "0:00" {
		t.Fatal(Clock(3458.9), Clock(3845))
	}
	if got := FileName("154: Winter Ops / Svalbard", 3458, ".mp4"); got != "154∶ Winter Ops Svalbard, 57∶38.mp4" {
		t.Fatal(got)
	}
}

const segs = `[
 {"start":0,"end":4,"speaker_id":"s1","speaker":"Maria Okafor","text":"The first winter I flew there.","words":[
   {"word":"The","start":0.2,"end":0.4},{"word":"first","start":0.4,"end":0.8},{"word":"winter","start":0.8,"end":1.3},
   {"word":"I","start":1.3,"end":1.4},{"word":"flew","start":1.4,"end":1.8},{"word":"there.","start":1.8,"end":2.4}]},
 {"start":4,"end":7,"speaker_id":"s2","speaker":"Jon","text":"Lights came up where the chart said."},
 {"start":7,"end":9,"speaker_id":"s1","speaker":"Maria Okafor","text":"Exactly."}
]`

func TestWordsChunksAndCaption(t *testing.T) {
	words, breaks, speakers := Words(json.RawMessage(segs), 0.5, 8)
	if len(speakers) != 2 || speakers[0].Initials != "MO" || speakers[0].Color != dots[0] || speakers[1].Color != dots[1] {
		t.Fatalf("speakers %+v", speakers)
	}
	// "The" ends before 0.5 and is left out; the second segment's words are spread over 4–7 s.
	if words[0].Text != "first" || len(words) != 13 {
		t.Fatalf("words %d %+v", len(words), words[0])
	}
	if w := words[5]; w.Text != "Lights" || w.Start != 4 || w.Speaker != 1 {
		t.Fatalf("spread %+v", w)
	}
	cs := chunks(words, breaks, 70)
	if len(cs) != 3 || cs[1].speaker != 1 || cs[2].speaker != 0 {
		t.Fatalf("chunks %+v", cs)
	}
	// A long sentence is broken near the limit.
	if long := chunks(words, nil, 12); len(long) < 4 {
		t.Fatalf("long %+v", long)
	}
	if i, cur := captionAt(words, cs, 0.1); i != 0 || cur != -1 {
		t.Fatal("before the first word", i, cur)
	}
	if i, cur := captionAt(words, cs, 1.35); i != 0 || words[cur].Text != "I" {
		t.Fatal("current word", i, cur)
	}
	if i, _ := captionAt(words, cs, 3.5); i != 0 {
		t.Fatal("pause keeps the caption", i)
	}
	if i, _ := captionAt(words, cs, 7.2); i != 2 {
		t.Fatal("third", i)
	}
}

// A short clip renders with the right duration, a video stream of the
// format's size and the caption's current word in the accent.
func TestRender(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("no ffmpeg")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "ep.m4a")
	if out, err := exec.Command("ffmpeg", "-loglevel", "error", "-f", "lavfi", "-i", "sine=frequency=220:duration=12",
		"-af", "volume='0.2+0.8*abs(sin(t*2))':eval=frame", "-c:a", "aac", src).CombinedOutput(); err != nil {
		t.Fatal(string(out))
	}
	words, breaks, speakers := Words(json.RawMessage(segs), 1, 7)
	art := image.NewRGBA(image.Rect(0, 0, 64, 64))
	tones := ToneSet(Palette{Background: "#12233F", Ink: "#FFFFFF", Accent: "#F2C98A", Dark: true})
	for _, format := range []string{Square, Story} {
		c := &Card{Format: format, Show: "Approach Control", Title: "154: Winter Ops at Svalbard, a long title that wraps over lines",
			Art: art, Tones: tones, Start: 1, End: 7, Chapter: "Chapter 5, Polar night", Captions: true,
			Words: words, Breaks: breaks, Speakers: speakers}
		out := filepath.Join(dir, format+".mp4")
		start := time.Now()
		if err := Render(context.Background(), "", c, src, "", out); err != nil {
			t.Fatal(err)
		}
		t.Logf("%s: %v", format, time.Since(start))
		probe(t, out, 6, format)
		// The frame 0.4 s in: clip time 1.4 is "flew", lit in the accent.
		png1 := filepath.Join(dir, format+".png")
		if b, err := exec.Command("ffmpeg", "-loglevel", "error", "-ss", "0.45", "-i", out, "-frames:v", "1", png1).CombinedOutput(); err != nil {
			t.Fatal(string(b))
		}
		if keep := os.Getenv("CLIP_SHOTS"); keep != "" { // to look at the frames
			b, _ := os.ReadFile(png1)
			os.WriteFile(filepath.Join(keep, format+".png"), b, 0o644)
		}
		f, _ := os.Open(png1)
		img, err := png.Decode(f)
		f.Close()
		if err != nil {
			t.Fatal(err)
		}
		if n := accentPixels(img, c.middle, tones.Accent.R, tones.Accent.G, tones.Accent.B); n < 300 {
			t.Fatalf("%s: no lit word in the caption area (%d accent pixels)", format, n)
		}
	}
	// Audio only: an .m4a of the right length.
	out := filepath.Join(dir, "a.m4a")
	if err := Render(context.Background(), "", &Card{Format: Audio, Title: "T", Show: "S", Start: 2, End: 7}, src, "", out); err != nil {
		t.Fatal(err)
	}
	probe(t, out, 5, Audio)
	// Cancelled: stops with the context's error.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := Render(ctx, "", &Card{Format: Square, Start: 0, End: 6, Tones: tones}, src, "", filepath.Join(dir, "x.mp4")); err == nil {
		t.Fatal("cancelled render succeeded")
	}
}

func probe(t *testing.T, path string, want float64, format string) {
	t.Helper()
	b, err := exec.Command("ffprobe", "-v", "error", "-show_entries", "format=duration:stream=codec_type,width,height", "-of", "default=nw=1", path).Output()
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	var dur float64
	for _, l := range strings.Split(s, "\n") {
		if v, ok := strings.CutPrefix(l, "duration="); ok {
			dur, _ = strconv.ParseFloat(v, 64)
		}
	}
	if dur < want-0.15 || dur > want+0.15 {
		t.Fatalf("%s: duration %.2f, want %.0f\n%s", format, dur, want, s)
	}
	size := map[string]string{Square: "width=1080\nheight=1080", Story: "width=1080\nheight=1920"}[format]
	if !strings.Contains(s, "codec_type=audio") || (size != "" && !strings.Contains(s, size)) {
		t.Fatalf("%s: streams\n%s", format, s)
	}
}

func accentPixels(img image.Image, r image.Rectangle, ar, ag, ab uint8) int {
	n := 0
	for y := r.Min.Y; y < r.Max.Y; y += 2 {
		for x := r.Min.X; x < r.Max.X; x += 2 {
			cr, cg, cb, _ := img.At(x, y).RGBA()
			if d(cr>>8, ar) < 24 && d(cg>>8, ag) < 24 && d(cb>>8, ab) < 24 {
				n++
			}
		}
	}
	return n
}

func d(a uint32, b uint8) int {
	if v := int(a) - int(b); v >= 0 {
		return v
	} else {
		return -v
	}
}
