// SPDX-License-Identifier: AGPL-3.0-or-later

package render

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestTimeline(t *testing.T) {
	tl := Timeline{{0, 10}, {20, 30}, {45, 50}}
	if d := tl.Duration(); d != 25 {
		t.Errorf("Duration = %v, want 25", d)
	}
	// {12, 22}: mid-range. {10, 20} and {20, 45}: exactly on a join, which
	// maps to where the audio resumes.
	for _, c := range []struct{ out, src float64 }{{0, 0}, {5, 5}, {10, 20}, {12, 22}, {20, 45}, {24, 49}} {
		if got := tl.ToSource(c.out); math.Abs(got-c.src) > 1e-9 {
			t.Errorf("ToSource(%v) = %v, want %v", c.out, got, c.src)
		}
		if got := tl.FromSource(c.src); math.Abs(got-c.out) > 1e-9 {
			t.Errorf("FromSource(%v) = %v, want %v", c.src, got, c.out)
		}
	}
	for _, c := range []struct{ src, out float64 }{
		{15, 10},   // inside a removed range: where audio resumes
		{10, 10},   // the last instant before a cut
		{44.9, 20}, // inside the second removed range
		{99, 25},   // past the end
		{-3, 0},    // before the start
	} {
		if got := tl.FromSource(c.src); math.Abs(got-c.out) > 1e-9 {
			t.Errorf("FromSource(%v) = %v, want %v", c.src, got, c.out)
		}
	}
	if got := tl.ToSource(99); got != 50 {
		t.Errorf("ToSource(past end) = %v, want 50", got)
	}
	if got := tl.ToSource(-1); got != 0 {
		t.Errorf("ToSource(-1) = %v, want 0", got)
	}
	// a timeline that does not start at zero (skipped intro)
	intro := Timeline{{30, 60}}
	if got := intro.ToSource(0); got != 30 {
		t.Errorf("ToSource(0) with skipped intro = %v, want 30", got)
	}
	if got := intro.FromSource(12); got != 0 {
		t.Errorf("FromSource(12) with skipped intro = %v, want 0", got)
	}
	// empty: not edited
	var none Timeline
	if none.ToSource(7) != 7 || none.FromSource(7) != 7 || none.Duration() != 0 {
		t.Errorf("empty timeline is not the identity")
	}
}

func TestKeptSpans(t *testing.T) {
	const rate = 48000
	sec := func(s float64) int64 { return int64(math.Round(s * rate)) }
	got := keptSpans([]Range{{30, 60}, {5, 6}, {55, 70}, {-1, 0.5}, {99, 200}}, sec(100), rate)
	want := []span{{sec(0.5), sec(5)}, {sec(6), sec(30)}, {sec(70), sec(99)}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
	if got := keptSpans(nil, sec(10), rate); !reflect.DeepEqual(got, []span{{0, sec(10)}}) {
		t.Fatalf("no cuts: %v", got)
	}
	if got := keptSpans([]Range{{0, 10}}, sec(10), rate); len(got) != 0 {
		t.Fatalf("everything cut: %v", got)
	}
	// 1.15 s * 48000 is 55199.999… in floating point: it must not lose a frame
	if got := keptSpans([]Range{{1.15, 1.85}}, sec(3), rate); got[0].end != 55200 || got[1].start != 88800 {
		t.Fatalf("rounding: %v", got)
	}
	// slivers shorter than 20 ms between cuts, or at either end, are dropped
	got = keptSpans([]Range{{0.01, 2}, {2.005, 3}, {3.5, 3.99}}, sec(4), rate)
	if want := []span{{sec(3), sec(3.5)}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("slivers: got %v want %v", got, want)
	}
	tl := spansToTimeline([]span{{sec(0.5), sec(5)}, {sec(6), sec(30)}}, rate)
	if !reflect.DeepEqual(tl, Timeline{{0.5, 5}, {6, 30}}) {
		t.Fatalf("timeline: %v", tl)
	}
}

func TestKeys(t *testing.T) {
	base := DefaultSettings()
	skips := []Range{{10, 20}}

	// fields stage 1 does not depend on
	editOnly := map[string]func(*Settings){
		"trim":     func(s *Settings) { s.Trim = !s.Trim },
		"loudness": func(s *Settings) { s.Loudness = -19 },
		"codec":    func(s *Settings) { s.Codec = "opus" },
		"bitrate":  func(s *Settings) { s.Bitrate = "128k" },
	}
	for name, change := range editOnly {
		s := base
		change(&s)
		if s.CleanKey() != base.CleanKey() {
			t.Errorf("CleanKey changed with %s", name)
		}
		if s.EditKey(skips) == base.EditKey(skips) {
			t.Errorf("EditKey did not change with %s", name)
		}
	}
	// fields only stage 1 depends on
	cleanOnly := map[string]func(*Settings){
		"hum":      func(s *Settings) { s.Hum = "60" },
		"rumble":   func(s *Settings) { s.Rumble = 100 },
		"denoise":  func(s *Settings) { s.Denoise = "rnnoise" },
		"clarity":  func(s *Settings) { s.Clarity = !s.Clarity },
		"deess":    func(s *Settings) { s.DeEss = !s.DeEss },
		"compress": func(s *Settings) { s.Compress = !s.Compress },
		"mono":     func(s *Settings) { s.Mono = !s.Mono },
	}
	for name, change := range cleanOnly {
		s := base
		change(&s)
		if s.CleanKey() == base.CleanKey() {
			t.Errorf("CleanKey did not change with %s", name)
		}
		if s.EditKey(skips) != base.EditKey(skips) {
			t.Errorf("EditKey changed with %s", name)
		}
	}

	if base.EditKey(nil) == base.EditKey(skips) {
		t.Error("EditKey ignores skips")
	}
	if base.EditKey(skips) == base.EditKey([]Range{{10, 21}}) {
		t.Error("EditKey ignores a changed skip")
	}
	// order and overlap of skips do not matter
	a := base.EditKey([]Range{{50, 60}, {10, 20}, {15, 25}})
	b := base.EditKey([]Range{{10, 25}, {50, 60}})
	if a != b {
		t.Error("EditKey depends on how skips are written")
	}
	// equivalent spellings share a key
	s := base
	s.Bitrate = ""
	if s.EditKey(nil) != base.EditKey(nil) {
		t.Error("EditKey: empty bitrate differs from the default 64k")
	}
	s = base
	s.Denoise, s.Hum = "off", "off"
	s2 := s
	s2.Denoise, s2.Hum = "", ""
	if s.CleanKey() != s2.CleanKey() {
		t.Error(`CleanKey: "" differs from "off"`)
	}
	if k := base.CleanKey(); len(k) != 24 {
		t.Errorf("CleanKey %q: want 24 hex characters", k)
	}
	if base.CleanKey() == base.EditKey(nil) {
		t.Error("CleanKey equals EditKey")
	}
}

func TestDefaultSettings(t *testing.T) {
	s := DefaultSettings()
	want := Settings{Hum: "auto", Rumble: 80, Denoise: "off", Clarity: true, DeEss: true,
		Loudness: -16, Codec: "aac", Bitrate: "96k", Wake: false, WakeMode: "restore", Bleep: "off"}
	if !reflect.DeepEqual(s, want) {
		t.Fatalf("got %+v", s)
	}
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
	if s.Ext() != ".m4a" || s.ContentType() != "audio/mp4" {
		t.Errorf("aac: %s %s", s.Ext(), s.ContentType())
	}
	s.Codec = "opus"
	if s.Ext() != ".opus" {
		t.Errorf("opus: %s", s.Ext())
	}
	for _, bad := range []Settings{
		{Hum: "55"}, {Denoise: "magic"}, {Codec: "mp3"}, {Bitrate: "64k -f null"}, {Bitrate: "0k"},
		{Rumble: -1}, {Loudness: 5},
	} {
		if bad.Validate() == nil {
			t.Errorf("Validate accepted %+v", bad)
		}
	}
}

func TestSilenceCuts(t *testing.T) {
	// 1 s speech, 1 s silence, 1 s speech, 0.2 s silence (too short), 1 s speech
	var db []float64
	add := func(sec, level float64) {
		for range int(sec/levelWindow + 0.5) {
			db = append(db, level)
		}
	}
	add(1, -20)
	add(1, -70)
	add(1, -20)
	add(0.2, -70)
	add(1, -20)
	cuts := silenceCuts(db, levelWindow, defaultTrim)
	if len(cuts) != 1 {
		t.Fatalf("cuts = %v", cuts)
	}
	if math.Abs(cuts[0].Start-1.15) > 0.01 || math.Abs(cuts[0].End-1.85) > 0.01 {
		t.Fatalf("cut = %v, want about [1.15 1.85]", cuts[0])
	}

	// the threshold follows the recording: the same shape 30 dB quieter
	quiet := make([]float64, len(db))
	for i, v := range db {
		quiet[i] = v - 30
	}
	if got := silenceCuts(quiet, levelWindow, defaultTrim); !reflect.DeepEqual(got, cuts) {
		t.Errorf("quiet recording: %v, want %v", got, cuts)
	}

	// a pause only 20 dB under speech is not silence
	db = nil
	add(1, -20)
	add(1, -40)
	add(1, -20)
	if got := silenceCuts(db, levelWindow, defaultTrim); len(got) != 0 {
		t.Errorf("room tone cut: %v", got)
	}

	// silence at the very start and end is trimmed too
	db = nil
	add(2, -90)
	add(8, -20)
	add(1, -90)
	got := silenceCuts(db, levelWindow, defaultTrim)
	if len(got) != 2 || math.Abs(got[0].Start-0.15) > 0.01 || math.Abs(got[0].End-1.85) > 0.01 ||
		math.Abs(got[1].Start-10.15) > 0.01 || math.Abs(got[1].End-10.85) > 0.01 {
		t.Errorf("leading and trailing: %v", got)
	}

	if got := silenceCuts(nil, levelWindow, defaultTrim); len(got) != 0 {
		t.Errorf("empty: %v", got)
	}
	// keeping more than the minimum silence must not produce inverted cuts
	if got := silenceCuts(db, levelWindow, trimParams{belowSpeech: 32, minSilence: 0.2, keep: 0.5}); len(got) != 0 {
		t.Errorf("keep > minSilence: %v", got)
	}
}

// writeW64 writes float samples (interleaved) as a Wave64 file.
func writeW64(t *testing.T, path string, rate, channels int, samples []float32) {
	t.Helper()
	guid := func(id string) []byte {
		return append([]byte(id), 0xF3, 0xAC, 0xD3, 0x11, 0x8C, 0xD1, 0x00, 0xC0, 0x4F, 0x8E, 0xDB, 0x8A)
	}
	var b bytes.Buffer
	le := func(v any) { binary.Write(&b, binary.LittleEndian, v) }
	data := len(samples) * 4
	b.Write(append([]byte("riff"), 0x2E, 0x91, 0xCF, 0x11, 0xA5, 0xD6, 0x28, 0xDB, 0x04, 0xC1, 0x00, 0x00))
	le(uint64(40 + 40 + 24 + data))
	b.Write(guid("wave"))
	b.Write(guid("fmt "))
	le(uint64(24 + 16))
	le(uint16(3)) // IEEE float
	le(uint16(channels))
	le(uint32(rate))
	le(uint32(rate * channels * 4))
	le(uint16(channels * 4))
	le(uint16(32))
	b.Write(guid("data"))
	le(uint64(24 + data))
	le(samples)
	if err := os.WriteFile(path, b.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func floats(b []byte) []float32 {
	out := make([]float32, len(b)/4)
	for i := range out {
		out[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[i*4:]))
	}
	return out
}

func TestCut(t *testing.T) {
	const rate, ch = 48000, 2
	const frames = rate * 2
	samples := make([]float32, frames*ch)
	for i := range frames {
		samples[i*ch] = 1                     // left: constant, so fades are visible
		samples[i*ch+1] = float32(i) / frames // right: a ramp, so position is visible
	}
	path := filepath.Join(t.TempDir(), "x.w64")
	writeW64(t, path, rate, ch, samples)
	p, err := openPCM(path)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if p.frames != frames || p.rate != rate || p.channels != ch {
		t.Fatalf("parsed %d frames, %d Hz, %d ch", p.frames, p.rate, p.channels)
	}

	// Kept: [0, 0.5 s) and [1 s, end). The last span runs past the end of the
	// file (a map longer than the source) and must be clamped, not fail.
	kept := []span{{0, rate / 2}, {rate, frames + 5000}}
	var out bytes.Buffer
	n, err := cut(context.Background(), &out, p, kept, nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := int64(rate/2 + rate); n != want || out.Len() != int(want)*ch*4 {
		t.Fatalf("wrote %d frames, %d bytes; want %d frames", n, out.Len(), want)
	}
	got := floats(out.Bytes())
	left := func(f int) float32 { return got[f*ch] }
	right := func(f int) float32 { return got[f*ch+1] }
	const fade = rate * fadeMillis / 1000 // 384 frames
	join := rate / 2

	if left(0) != 1 {
		t.Errorf("start of file was faded: %v", left(0))
	}
	if left(join-fade-1) != 1 {
		t.Errorf("fade-out starts early: %v", left(join-fade-1))
	}
	if v := left(join - fade/2); math.Abs(float64(v)-0.5) > 0.01 {
		t.Errorf("middle of fade-out = %v, want 0.5", v)
	}
	if v := left(join - 1); v > 0.01 {
		t.Errorf("end of fade-out = %v, want about 0", v)
	}
	if v := left(join); v != 0 {
		t.Errorf("start of fade-in = %v, want 0", v)
	}
	if v := left(join + fade/2); math.Abs(float64(v)-0.5) > 0.01 {
		t.Errorf("middle of fade-in = %v, want 0.5", v)
	}
	if left(join+fade) != 1 {
		t.Errorf("fade-in runs long: %v", left(join+fade))
	}
	if left(len(got)/ch-1) != 1 {
		t.Errorf("end of file was faded: %v", left(len(got)/ch-1))
	}
	// the frame after the join comes from source second 1.0 (+ fade so gain is 1)
	if v, want := right(join+fade), float32(rate+fade)/frames; v != want {
		t.Errorf("after join: source position %v, want %v", v, want)
	}
	if v, want := right(100), float32(100)/frames; v != want {
		t.Errorf("before join: source position %v, want %v", v, want)
	}

	// A span shorter than two fades gets both, and never a gain above 1.
	out.Reset()
	if _, err := cut(context.Background(), &out, p, []span{{1000, 1400}}, nil); err != nil {
		t.Fatal(err)
	}
	got = floats(out.Bytes())
	peak := float32(0)
	for f := range len(got) / ch {
		peak = max(peak, got[f*ch])
	}
	if got[0] != 0 || peak > 0.53 || peak < 0.5 {
		t.Errorf("short span: first %v, peak %v", got[0], peak)
	}

	// A failing sink is reported as such; a cancelled context stops the copy.
	if _, err := cut(context.Background(), failWriter{}, p, kept, nil); !errors.As(err, new(*sinkError)) {
		t.Errorf("write error: got %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := cut(ctx, &out, p, kept, nil); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: got %v", err)
	}
}

type failWriter struct{}

func (failWriter) Write([]byte) (int, error) { return 0, errors.New("pipe closed") }

func TestScanLevels(t *testing.T) {
	const rate = 48000
	// 1 s at amplitude 0.1 (-20 dBFS for a constant), 1 s of digital silence, mono
	samples := make([]float32, 2*rate)
	for i := range rate {
		samples[i] = 0.1
	}
	path := filepath.Join(t.TempDir(), "x.w64")
	writeW64(t, path, rate, 1, samples)
	p, err := openPCM(path)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	db, err := scanLevels(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	if len(db) != 100 {
		t.Fatalf("%d windows, want 100", len(db))
	}
	if math.Abs(db[10]+20) > 0.01 || db[60] > -100 {
		t.Errorf("levels: %v and %v, want -20 and below -100", db[10], db[60])
	}
}

func TestOpenPCMRejects(t *testing.T) {
	dir := t.TempDir()
	bad := filepath.Join(dir, "bad.w64")
	os.WriteFile(bad, bytes.Repeat([]byte("nope"), 100), 0o644)
	if _, err := openPCM(bad); err == nil {
		t.Error("accepted a file that is not W64")
	}
	if _, err := openPCM(filepath.Join(dir, "missing.w64")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("missing file: %v", err)
	}
	// a file cut short after the header: the frame count follows the file
	good := filepath.Join(dir, "good.w64")
	writeW64(t, good, 48000, 1, make([]float32, 48000))
	b, _ := os.ReadFile(good)
	os.WriteFile(good, b[:len(b)-4000], 0o644)
	p, err := openPCM(good)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if p.frames != 47000 {
		t.Errorf("truncated file: %d frames, want 47000", p.frames)
	}
}

func TestParseEBUR128(t *testing.T) {
	log := `[Parsed_ebur128_1 @ 0x600] Summary:

  Integrated loudness:
    I:         -23.4 LUFS
    Threshold: -33.9 LUFS

  Loudness range:
    LRA:         5.2 LU
    Threshold: -43.9 LUFS
    LRA low:   -27.1 LUFS
    LRA high:  -21.9 LUFS

  True peak:
    Peak:       -3.1 dBFS
`
	l, err := parseEBUR128(log)
	if err != nil {
		t.Fatal(err)
	}
	if l != (Loudness{I: -23.4, LRA: 5.2, TruePeak: -3.1}) {
		t.Errorf("got %+v", l)
	}
	if _, err := parseEBUR128("nothing here"); err == nil {
		t.Error("accepted a log without a summary")
	}
	if g := levelGain(-16, l); g != 7.4 {
		t.Errorf("gain = %v, want 7.4", g)
	}
	if g := levelGain(0, l); g != 0 {
		t.Errorf("gain with no target = %v", g)
	}
	if g := levelGain(-16, Loudness{I: -70}); g != 0 {
		t.Errorf("gain for silence = %v", g)
	}
	if g := levelGain(-16, Loudness{I: -60}); g != maxGain {
		t.Errorf("gain is not bounded: %v", g)
	}
}

func TestDucker(t *testing.T) {
	const rate, ch = 1000, 2
	buf := make([]byte, rate*ch*4)
	for i := 0; i < rate*ch; i++ {
		binary.LittleEndian.PutUint32(buf[i*4:], math.Float32bits(0.5))
	}
	at := func(f int) float32 { return math.Float32frombits(binary.LittleEndian.Uint32(buf[f*ch*4:])) }
	// A wake span 0.2-0.3 s, a mute span overlapping it (joined, mute wins),
	// a bleep at 0.7-0.8 s; 10 ms fades are 10 frames here.
	d := newDucker([]Duck{{0.2, 0.3, DuckWake}, {0.25, 0.35, DuckMute}, {0.7, 0.8, DuckBleep}}, rate, ch, -20, rate, nil)
	if len(d.ducks) != 2 || d.ducks[0].mode != DuckMute || d.ducks[0].end != 350 {
		t.Fatalf("merged: %+v", d.ducks)
	}
	d.apply(buf, 0, rate)
	if at(100) != 0.5 || at(195) <= 0 || at(195) >= 0.5 || at(250) != 0 || at(500) != 0.5 {
		t.Fatalf("mute: %v %v %v %v", at(100), at(195), at(250), at(500))
	}
	if v := at(750); v == 0 || v == 0.5 {
		t.Fatalf("bleep: %v", v)
	}
	// Wake alone: about -30 dB inside.
	for i := 0; i < rate*ch; i++ {
		binary.LittleEndian.PutUint32(buf[i*4:], math.Float32bits(0.5))
	}
	newDucker([]Duck{{0.2, 0.3, DuckWake}}, rate, ch, -20, rate, nil).apply(buf, 0, rate)
	if v := at(250); math.Abs(float64(v)-0.5*duckGain) > 1e-6 {
		t.Fatalf("wake: %v", v)
	}
}

func TestPublishedCuts(t *testing.T) {
	got := publishedCuts([]Range{{1, 2}, {3, 3.2}, {5, 5.55}}, 0.3)
	want := []Range{{1.15, 1.85}, {5.15, 5.4}}
	if len(got) != 2 || math.Abs(got[0].Start-want[0].Start) > 1e-9 || math.Abs(got[1].End-want[1].End) > 1e-9 {
		t.Fatalf("%v", got)
	}
}

func TestPartPathUnique(t *testing.T) {
	a, b := partPath("/x/ep-k.m4a"), partPath("/x/ep-k.m4a")
	if a == b || !strings.HasSuffix(a, partSuffix) || !strings.HasPrefix(a, "/x/ep-k.m4a.") {
		t.Fatalf("%q %q", a, b)
	}
}

func TestUnprocessed(t *testing.T) {
	off := Settings{Hum: "off", Denoise: "off", Bleep: "off", Codec: "aac", Bitrate: "64k"}
	if !off.Unprocessed() || !(Settings{}).Unprocessed() {
		t.Fatal("all off should be unprocessed")
	}
	if DefaultSettings().Unprocessed() {
		t.Fatal("the defaults process")
	}
	for name, f := range map[string]func(*Settings){
		"hum": func(s *Settings) { s.Hum = "auto" }, "rumble": func(s *Settings) { s.Rumble = 80 },
		"clarity": func(s *Settings) { s.Clarity = true },
		"deess":   func(s *Settings) { s.DeEss = true }, "compress": func(s *Settings) { s.Compress = true },
		"mono": func(s *Settings) { s.Mono = true }, "trim": func(s *Settings) { s.Trim = true },
		"loudness": func(s *Settings) { s.Loudness = -16 }, "bleep": func(s *Settings) { s.Bleep = "mute" },
	} {
		s := off
		f(&s)
		if s.Unprocessed() {
			t.Errorf("%s on still counts as unprocessed", name)
		}
	}
	if d := off; true {
		d.Denoise = "afftdn" // never applied (0.1.9), so it is not processing
		if !d.Unprocessed() {
			t.Error("denoise alone should not force a render")
		}
	}
	w := off
	w.Wake = true // postponed: renders ignore it
	if !w.Unprocessed() {
		t.Error("wake alone (postponed) should not force a render")
	}
}

// No de-noise for anyone (0.1.9): whatever a stored setting says, no chain
// applies afftdn or arnndn, and rnnoise needs no model file any more.
func TestNoDenoise(t *testing.T) {
	for _, d := range []string{"", "off", "afftdn", "rnnoise"} {
		s := DefaultSettings()
		s.Denoise = d
		for _, chain := range []string{cleanChain(s, []int{50, 100}), cleanChain(Standard(), nil)} {
			if strings.Contains(chain, "afftdn") || strings.Contains(chain, "arnndn") {
				t.Errorf("denoise %q: chain has a de-noiser: %s", d, chain)
			}
		}
		if err := s.Validate(); err != nil {
			t.Errorf("denoise %q no longer accepted: %v", d, err)
		}
	}
	if d := DefaultSettings().Denoise; d != "off" {
		t.Errorf("default denoise %q", d)
	}
	s := DefaultSettings()
	s.Denoise = "rnnoise"
	if _, err := (&Renderer{}).Clean(context.Background(), filepath.Join(t.TempDir(), "missing.mp3"), filepath.Join(t.TempDir(), "o.w64"), s); err != nil && strings.Contains(err.Error(), "rnnoise") {
		t.Errorf("rnnoise still needs a model: %v", err)
	}
}
