// SPDX-License-Identifier: AGPL-3.0-or-later

package render

import (
	"context"
	"encoding/binary"
	"errors"
	"io/fs"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// needFFmpeg skips integration tests on machines without ffmpeg.
func needFFmpeg(t *testing.T) *Renderer {
	t.Helper()
	for _, bin := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(bin); err != nil {
			t.Skipf("%s is not on PATH", bin)
		}
	}
	return &Renderer{}
}

// lavfi renders a synthetic source to a WAV file.
func lavfi(t *testing.T, graph, out string) {
	t.Helper()
	cmd := exec.Command("ffmpeg", "-hide_banner", "-nostdin", "-v", "error", "-y", "-f", "lavfi", "-i", graph, out)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("generate %s: %v\n%s", graph, err, b)
	}
}

// Four 2 s bursts of a 440 Hz tone, each followed by 1 s of near silence
// (noise 60 dB under the tone): 12 s.
const burstsSrc = `aevalsrc=exprs='0.25*sin(2*PI*440*t)*lt(mod(t,3),2)+0.0005*(random(0)-0.5)':s=44100:d=12`

// Broadband noise with 50 Hz mains hum and two harmonics on top: 12 s.
const humSrc = `aevalsrc=exprs='0.08*sin(2*PI*50*t)+0.05*sin(2*PI*100*t)+0.03*sin(2*PI*150*t)+0.1*(random(0)-0.5)':s=44100:d=12`

// A 440 Hz tone that turns into 1 kHz between 4 s and 6 s: 10 s.
const markerSrc = `aevalsrc=exprs='0.2*sin(2*PI*if(between(t,4,6),1000,440)*t)':s=44100:d=10`

// listDir returns the names of everything under dir.
func listDir(t *testing.T, dir string) []string {
	t.Helper()
	var names []string
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			names = append(names, d.Name())
		}
		return nil
	})
	return names
}

// tonePower decodes a file and returns the power at freq relative to the
// total, in dB.
func tonePower(t *testing.T, file string, freq float64) float64 {
	t.Helper()
	const rate = 8000
	raw, err := exec.Command("ffmpeg", "-hide_banner", "-nostdin", "-v", "error", "-i", file,
		"-ac", "1", "-ar", "8000", "-f", "s16le", "-").Output()
	if err != nil {
		t.Fatalf("decode %s: %v", file, err)
	}
	var re, im, total float64
	n := len(raw) / 2
	for i := range n {
		v := float64(int16(binary.LittleEndian.Uint16(raw[i*2:]))) / 32768
		ph := 2 * math.Pi * freq * float64(i) / rate
		re += v * math.Cos(ph)
		im += v * math.Sin(ph)
		total += v * v
	}
	// a pure tone of amplitude A gives re²+im² = (A·n/2)² and total = A²·n/2
	return 10 * math.Log10((re*re+im*im)*2/float64(n)/(total+1e-12)+1e-12)
}

func TestHumDetectedAndRemoved(t *testing.T) {
	r := needFFmpeg(t)
	ctx := context.Background()
	dir := t.TempDir()
	in := filepath.Join(dir, "hum.wav")
	lavfi(t, humSrc, in)

	before, err := r.Analyze(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	if before.HumBase != 50 {
		t.Fatalf("hum base = %d, want 50 (%v)", before.HumBase, before.Hum)
	}
	for _, f := range []int{50, 100, 150} {
		if !contains(before.HumToNotch, f) {
			t.Errorf("%d Hz not marked for notching: %v (%v)", f, before.HumToNotch, before.Hum)
		}
	}
	if math.Abs(before.Duration-12) > 0.05 {
		t.Errorf("duration = %v, want 12", before.Duration)
	}

	clean := filepath.Join(dir, "hum.w64")
	s := DefaultSettings() // hum: auto
	res, err := r.Clean(ctx, in, clean, s)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []int{50, 100, 150} {
		if !contains(res.HumNotched, f) {
			t.Errorf("%d Hz was not notched: %v", f, res.HumNotched)
		}
	}
	if res.Analysis == nil || res.Analysis.HumBase != 50 {
		t.Errorf("CleanResult.Analysis = %+v", res.Analysis)
	}
	if res.SampleRate != 48000 || res.Channels != 1 || math.Abs(res.Duration-12) > 0.05 {
		t.Errorf("cleaned file: %d Hz, %d ch, %v s", res.SampleRate, res.Channels, res.Duration)
	}
	if res.Loudness.I > -5 || res.Loudness.I < -60 || res.Wall <= 0 {
		t.Errorf("implausible result: %+v", res)
	}

	after, err := r.Analyze(ctx, clean)
	if err != nil {
		t.Fatal(err)
	}
	if after.HumBase != 0 || len(after.HumToNotch) != 0 {
		t.Errorf("hum still detected after Clean: base %d, notch %v (%v)", after.HumBase, after.HumToNotch, after.Hum)
	}
	for _, f := range []int{50, 100, 150} {
		if after.Hum[f] > before.Hum[f]-20 {
			t.Errorf("%d Hz: %.1f dB over neighbours before, %.1f after", f, before.Hum[f], after.Hum[f])
		}
	}
	if after.Rumble > before.Rumble-10 {
		t.Errorf("rumble share %.1f dB before, %.1f after", before.Rumble, after.Rumble)
	}

	// fixed 60 Hz notches are applied without analysis
	s.Hum = "60"
	res, err = r.Clean(ctx, in, filepath.Join(dir, "hum60.w64"), s)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.HumNotched) != 6 || res.HumNotched[0] != 60 || res.Analysis != nil {
		t.Errorf("hum 60: %+v", res)
	}
	if got := listDir(t, dir); len(got) != 3 {
		t.Errorf("files left: %v", got)
	}
}

func contains(xs []int, x int) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}

func TestTrimShortensAndMaps(t *testing.T) {
	r := needFFmpeg(t)
	ctx := context.Background()
	dir := t.TempDir()
	in := filepath.Join(dir, "bursts.wav")
	lavfi(t, burstsSrc, in)

	s := DefaultSettings()
	s.Trim = true
	clean := filepath.Join(dir, "bursts.w64")
	cres, err := r.Clean(ctx, in, clean, s)
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "bursts"+s.Ext())
	res, err := r.Edit(ctx, clean, out, s, nil, cres.Loudness)
	if err != nil {
		t.Fatal(err)
	}

	// Each 1 s silence loses all but 0.3 s: 4 x 0.7 s.
	want := Timeline{{0, 2.15}, {2.85, 5.15}, {5.85, 8.15}, {8.85, 11.15}, {11.85, 12}}
	if len(res.Timeline) != len(want) {
		t.Fatalf("timeline %v, want about %v", res.Timeline, want)
	}
	for i, k := range res.Timeline {
		if math.Abs(k.Start-want[i].Start) > 0.08 || math.Abs(k.End-want[i].End) > 0.08 {
			t.Errorf("timeline[%d] = %v, want about %v", i, k, want[i])
		}
	}
	if math.Abs(res.Trimmed-2.8) > 0.2 {
		t.Errorf("trimmed %v s, want about 2.8", res.Trimmed)
	}
	if math.Abs(res.SourceDuration-12) > 0.01 {
		t.Errorf("source duration %v", res.SourceDuration)
	}
	if math.Abs(res.Duration-res.Timeline.Duration()) > 0.001 {
		t.Errorf("Duration %v, timeline says %v", res.Duration, res.Timeline.Duration())
	}
	got, err := r.Duration(ctx, out)
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(got-res.Duration) > 0.05 {
		t.Errorf("file is %v s long, result says %v", got, res.Duration)
	}
	if math.Abs(got-(12-2.8)) > 0.25 {
		t.Errorf("file is %v s long, want about 9.2", got)
	}
	// the third burst starts at 6 s in the source and 1.4 s earlier in the output
	if p := res.Timeline.FromSource(6.5); math.Abs(p-5.1) > 0.1 {
		t.Errorf("FromSource(6.5) = %v, want about 5.1", p)
	}
	if p := res.Timeline.ToSource(5.1); math.Abs(p-6.5) > 0.1 {
		t.Errorf("ToSource(5.1) = %v, want about 6.5", p)
	}

	loud, err := r.Measure(ctx, out)
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(loud.I-s.Loudness) > 1 {
		t.Errorf("loudness %v LUFS, want %v within 1 LU (gain %v dB)", loud.I, s.Loudness, res.Gain)
	}
	if loud.TruePeak > -0.5 {
		t.Errorf("true peak %v dBFS", loud.TruePeak)
	}
	st, _ := os.Stat(out)
	if st == nil || st.Size() != res.Bytes || res.Bytes == 0 {
		t.Errorf("Bytes = %d", res.Bytes)
	}
	if got := listDir(t, dir); len(got) != 3 {
		t.Errorf("files left: %v", got)
	}
}

func TestSkipRemovesExactRange(t *testing.T) {
	r := needFFmpeg(t)
	ctx := context.Background()
	dir := t.TempDir()
	in := filepath.Join(dir, "marker.wav")
	lavfi(t, markerSrc, in)

	s := DefaultSettings()
	clean := filepath.Join(dir, "marker.w64")
	cres, err := r.Clean(ctx, in, clean, s)
	if err != nil {
		t.Fatal(err)
	}
	if p := tonePower(t, clean, 1000); p < -16 { // 2 s of 10: -14 dB
		t.Fatalf("test source has no 1 kHz marker (%.1f dB)", p)
	}

	for _, codec := range []string{"aac", "opus"} {
		t.Run(codec, func(t *testing.T) {
			s := s
			s.Codec = codec
			if codec == "opus" {
				s.Bitrate = "40k"
			}
			out := filepath.Join(dir, "marker"+s.Ext())
			// written as two overlapping pieces, out of order
			res, err := r.Edit(ctx, clean, out, s, []Range{{5, 6}, {4, 5.2}}, cres.Loudness)
			if err != nil {
				t.Fatal(err)
			}
			if len(res.Timeline) != 2 || res.Timeline[0] != (Range{0, 4}) || res.Timeline[1] != (Range{6, 10}) {
				t.Errorf("timeline = %v, want [{0 4} {6 10}]", res.Timeline)
			}
			if res.Duration != 8 || res.Trimmed != 0 {
				t.Errorf("duration %v, trimmed %v", res.Duration, res.Trimmed)
			}
			got, err := r.Duration(ctx, out)
			if err != nil {
				t.Fatal(err)
			}
			if math.Abs(got-8) > 0.05 {
				t.Errorf("file is %v s long, want 8 within 50 ms", got)
			}
			// the marker is gone and what is left is the 440 Hz tone
			if p := tonePower(t, out, 1000); p > -25 {
				t.Errorf("1 kHz marker still present: %.1f dB", p)
			}
			if p := tonePower(t, out, 440); p < -3 {
				t.Errorf("440 Hz tone missing: %.1f dB", p)
			}
			loud, err := r.Measure(ctx, out)
			if err != nil {
				t.Fatal(err)
			}
			if math.Abs(loud.I-s.Loudness) > 1 {
				t.Errorf("loudness %v LUFS, want %v within 1 LU", loud.I, s.Loudness)
			}
			format, _ := exec.Command("ffprobe", "-v", "error", "-show_entries", "format=format_name:stream=codec_name",
				"-of", "csv=p=0", out).Output()
			wantFormat, wantCodec := "mp4", "aac"
			if codec == "opus" {
				wantFormat, wantCodec = "ogg", "opus"
			}
			if f := string(format); !strings.Contains(f, wantFormat) || !strings.Contains(f, wantCodec) {
				t.Errorf("container/codec = %q", f)
			}
			if codec == "aac" && !faststart(t, out) {
				t.Error("m4a does not have its index at the front")
			}
		})
	}

	t.Run("loudness off", func(t *testing.T) {
		s := s
		s.Loudness = 0
		out := filepath.Join(dir, "raw.m4a")
		res, err := r.Edit(ctx, clean, out, s, nil, Loudness{})
		if err != nil {
			t.Fatal(err)
		}
		if res.Gain != 0 || len(res.Timeline) != 1 || res.Timeline[0] != (Range{0, 10}) {
			t.Errorf("result %+v", res)
		}
		loud, err := r.Measure(ctx, out)
		if err != nil {
			t.Fatal(err)
		}
		if math.Abs(loud.I-cres.Loudness.I) > 1 {
			t.Errorf("loudness changed from %v to %v", cres.Loudness.I, loud.I)
		}
	})

	t.Run("failures leave nothing", func(t *testing.T) {
		before := listDir(t, dir)
		if _, err := r.Edit(ctx, clean, filepath.Join(dir, "none.m4a"), s, []Range{{0, 4}, {3, 11}}, cres.Loudness); !errors.Is(err, ErrNothingLeft) {
			t.Errorf("everything skipped: %v", err)
		}
		if _, err := r.Edit(ctx, clean, filepath.Join(dir, "x.m4a"), s, nil, Loudness{}); err == nil {
			t.Error("loudness target accepted without a measurement")
		}
		// the encoder cannot open its output: the error carries ffmpeg's reason
		_, err := r.Edit(ctx, clean, filepath.Join(dir, "no-such-dir", "x.m4a"), s, nil, cres.Loudness)
		if err == nil || !strings.Contains(err.Error(), "No such file") {
			t.Errorf("unwritable output: %v", err)
		}
		// not a W64 file
		if _, err := r.Edit(ctx, in, filepath.Join(dir, "y.m4a"), s, nil, cres.Loudness); err == nil {
			t.Error("accepted a WAV as the cleaned file")
		}
		// unreadable input
		_, err = r.Clean(ctx, filepath.Join(dir, "missing.mp3"), filepath.Join(dir, "z.w64"), s)
		if err == nil || !strings.Contains(err.Error(), "No such file") {
			t.Errorf("missing input: %v", err)
		}
		if after := listDir(t, dir); len(after) != len(before) {
			t.Errorf("files left behind: %v", after)
		}
	})
}

// faststart reports whether the moov box comes before the audio data.
func faststart(t *testing.T, file string) bool {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	moov, mdat := strings.Index(string(b), "moov"), strings.Index(string(b), "mdat")
	return moov >= 0 && mdat >= 0 && moov < mdat
}

func TestCancelLeavesNothing(t *testing.T) {
	r := needFFmpeg(t)
	dir := t.TempDir()
	in := filepath.Join(dir, "long.wav")
	lavfi(t, "anoisesrc=d=900:c=pink:r=48000:a=0.3", in) // 15 minutes, mono

	// a cleaned file for the Edit half, made with the cheapest settings
	clean := filepath.Join(dir, "long.w64")
	cres, err := r.Clean(context.Background(), in, clean, Settings{})
	if err != nil {
		t.Fatal(err)
	}
	goroutines := runtime.NumGoroutine()

	cancelAfter := func(d time.Duration, f func(context.Context) error) {
		t.Helper()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		timer := time.AfterFunc(d, cancel)
		defer timer.Stop()
		start := time.Now()
		err := f(ctx)
		took := time.Since(start)
		if err == nil {
			t.Fatalf("finished in %v before it could be cancelled", took)
		}
		if !errors.Is(err, context.Canceled) {
			t.Errorf("error is not context.Canceled: %v", err)
		}
		if took > d+2*time.Second {
			t.Errorf("took %v to return after a cancel at %v", took, d)
		}
	}

	s := DefaultSettings()
	s.Trim = true
	t.Run("clean", func(t *testing.T) {
		cancelAfter(150*time.Millisecond, func(ctx context.Context) error {
			_, err := r.Clean(ctx, in, filepath.Join(dir, "c.w64"), s)
			return err
		})
	})
	t.Run("clean during analysis", func(t *testing.T) {
		cancelAfter(5*time.Millisecond, func(ctx context.Context) error {
			_, err := r.Clean(ctx, in, filepath.Join(dir, "c2.w64"), s)
			return err
		})
	})
	t.Run("edit", func(t *testing.T) {
		cancelAfter(400*time.Millisecond, func(ctx context.Context) error {
			_, err := r.Edit(ctx, clean, filepath.Join(dir, "e.m4a"), s, []Range{{60, 120}}, cres.Loudness)
			return err
		})
	})
	oa := &OriginalAnalysis{Duration: 900, Loudness: OriginalLoudness{I: -20}, Silences: []Range{{30, 31}}}
	t.Run("render", func(t *testing.T) {
		s := s
		s.Loudness = 0 // straight into the pass
		cancelAfter(400*time.Millisecond, func(ctx context.Context) error {
			_, err := r.Render(ctx, in, filepath.Join(dir, "r.m4a"), s, []Range{{60, 120}}, oa)
			return err
		})
	})
	t.Run("render during prediction", func(t *testing.T) {
		cancelAfter(30*time.Millisecond, func(ctx context.Context) error {
			_, err := r.Render(ctx, in, filepath.Join(dir, "r2.m4a"), s, nil, oa)
			return err
		})
	})
	t.Run("already cancelled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := r.Edit(ctx, clean, filepath.Join(dir, "e2.opus"), s, nil, cres.Loudness); !errors.Is(err, context.Canceled) {
			t.Errorf("edit: %v", err)
		}
		if _, err := r.Analyze(ctx, in); !errors.Is(err, context.Canceled) {
			t.Errorf("analyze: %v", err)
		}
	})

	if got := listDir(t, dir); len(got) != 2 {
		t.Errorf("files left after cancel: %v", got)
	}
	// every goroutine that served a child process is gone
	deadline := time.Now().Add(2 * time.Second)
	for runtime.NumGoroutine() > goroutines && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if n := runtime.NumGoroutine(); n > goroutines {
		t.Errorf("%d goroutines before, %d after", goroutines, n)
	}
	// and so is every ffmpeg we started
	if out, _ := exec.Command("pgrep", "-f", dir).Output(); len(strings.TrimSpace(string(out))) != 0 {
		t.Errorf("ffmpeg still running: pids %s", out)
	}
}

// The RNNoise path needs a model file, which is not in the repository:
// PHON_RNNOISE_MODEL names one (an .rnnn file from the rnnoise-models set).
func TestRNNoise(t *testing.T) {
	r := needFFmpeg(t)
	model, err := os.ReadFile(os.Getenv("PHON_RNNOISE_MODEL"))
	if err != nil {
		t.Skip("no RNNoise model available")
	}
	dir := t.TempDir()
	// a path that needs quoting in a filter graph
	r.RNNoiseModel = filepath.Join(dir, "my models: v1, final", "sh.rnnn")
	if err := os.MkdirAll(filepath.Dir(r.RNNoiseModel), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(r.RNNoiseModel, model, 0o644); err != nil {
		t.Fatal(err)
	}
	in := filepath.Join(dir, "hum.wav")
	lavfi(t, humSrc, in)
	s := DefaultSettings()
	s.Denoise = "rnnoise"
	res, err := r.Clean(context.Background(), in, filepath.Join(dir, "out.w64"), s)
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(res.Duration-12) > 0.05 {
		t.Errorf("duration %v", res.Duration)
	}
}
