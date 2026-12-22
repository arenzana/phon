// SPDX-License-Identifier: AGPL-3.0-or-later

package render

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"testing/iotest"
)

// pipeW64 is a W64 file as ffmpeg writes it to a pipe: it cannot go back to
// patch the sizes, so the data chunk claims to run forever, and there is
// no fact chunk.
func pipeW64(t *testing.T, file string) []byte {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	// writeW64 puts the data chunk header at 80.
	binary.LittleEndian.PutUint64(b[96:], math.MaxInt64)
	return b
}

// The stream cut writes exactly what cut writes from a finished file, and
// reports exactly the spans keptSpans makes from the real length, whatever
// the cuts do near the end, which the stream only learns at the end.
func TestStreamCutMatchesFile(t *testing.T) {
	const rate = 48000
	for _, ch := range []int{1, 2} {
		frames := int64(rate*7 + 333) // 7 s and an odd sliver
		samples := make([]float32, frames*int64(ch))
		for i := range samples {
			samples[i] = float32(math.Sin(float64(i)*0.01)) * 0.5
		}
		path := filepath.Join(t.TempDir(), "x.w64")
		writeW64(t, path, rate, ch, samples)
		p, err := openPCM(path)
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		end := float64(frames) / rate
		cases := map[string][]Range{
			"none":                  nil,
			"middle":                {{1, 2}, {3.5, 3.6}},
			"past the end":          {{2, 3}, {end - 0.5, end + 10}},
			"ends near the end":     {{end - 0.3, end - 0.01}}, // leaves a sliver too short to keep
			"starts at the end":     {{end - 0.001, end + 1}},
			"within the tail":       {{end - 0.9, end - 0.6}},
			"just before the tail":  {{end - 1.2, end - 1.01}},
			"everything but a part": {{0, 3}, {3.5, 100}},
		}
		ducks := []Duck{{0.5, 0.9, DuckRestore}, {4, 4.3, DuckBleep}, {end - 0.2, end + 1, DuckRestore}, {5, 5.2, DuckWake}}
		for name, cuts := range cases {
			want := keptSpans(cuts, frames, rate)
			var fileOut bytes.Buffer
			n, err := cut(context.Background(), &fileOut, p, want, newDucker(ducks, rate, ch, -20, frames, p))
			if err != nil {
				t.Fatal(err)
			}
			// Small, odd reads: frames arrive split across reads. A short
			// keep makes the window slide often.
			rd := iotest.OneByteReader(bytes.NewReader(pipeW64(t, path)))
			if ch == 2 {
				rd = iotest.HalfReader(bytes.NewReader(pipeW64(t, path)))
			}
			src, err := newPCMStream(rd, rate/2)
			if err != nil {
				t.Fatal(err)
			}
			var streamOut bytes.Buffer
			sn, kept, err := streamCut(context.Background(), &streamOut, src, cuts, newDucker(ducks, rate, ch, -20, unboundedFrames, src))
			if err != nil {
				t.Fatalf("%d ch, %s: %v", ch, name, err)
			}
			if src.frames() != frames {
				t.Errorf("%d ch, %s: stream has %d frames, want %d", ch, name, src.frames(), frames)
			}
			if !reflect.DeepEqual(kept, want) {
				t.Errorf("%d ch, %s: spans %v, want %v", ch, name, kept, want)
			}
			if sn != n || !bytes.Equal(streamOut.Bytes(), fileOut.Bytes()) {
				t.Errorf("%d ch, %s: stream wrote %d frames, file %d; same bytes: %v", ch, name, sn, n, bytes.Equal(streamOut.Bytes(), fileOut.Bytes()))
			}
		}
	}
}

func TestStreamCutNothingLeft(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.w64")
	writeW64(t, path, 48000, 1, make([]float32, 48000))
	src, err := newPCMStream(bytes.NewReader(pipeW64(t, path)), 0)
	if err != nil {
		t.Fatal(err)
	}
	// A skip that ends after the audio, though not after unboundedFrames.
	if _, _, err := streamCut(context.Background(), io.Discard, src, []Range{{0, 5}}, nil); !errors.Is(err, ErrNothingLeft) {
		t.Errorf("err = %v, want ErrNothingLeft", err)
	}
}

func TestPCMStreamErrors(t *testing.T) {
	for name, b := range map[string][]byte{
		"empty":   nil,
		"not w64": bytes.Repeat([]byte("x"), 200),
	} {
		if _, err := newPCMStream(bytes.NewReader(b), 0); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	// A read before the window is an error, not wrong samples.
	path := filepath.Join(t.TempDir(), "x.w64")
	writeW64(t, path, 48000, 1, make([]float32, 480000))
	src, err := newPCMStream(bytes.NewReader(pipeW64(t, path)), 100)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 4*1000)
	if err := src.readFrames(buf, 400000); err != nil {
		t.Fatal(err)
	}
	if err := src.readFrames(buf, 0); !errors.Is(err, errTooFarBack) {
		t.Errorf("err = %v, want errTooFarBack", err)
	}
	// Reading past the end.
	if err := src.readFrames(buf, 479500); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("err = %v, want io.ErrUnexpectedEOF", err)
	}
}

func TestNamedEBUR128(t *testing.T) {
	log := `[ebur128@clean @ 0x1] Summary:

  Integrated loudness:
    I:         -18.9 LUFS
    Threshold: -29.0 LUFS
[ebur128@orig @ 0x2] Summary:

  Integrated loudness:
    I:         -21.9 LUFS
`
	o, err := namedEBUR128(log, "orig")
	if err != nil || o.I != -21.9 {
		t.Errorf("orig: %v %v", o, err)
	}
	c, err := namedEBUR128(log, "clean")
	if err != nil || c.I != -18.9 {
		t.Errorf("clean: %v %v", c, err)
	}
	if _, err := namedEBUR128(log, "other"); err == nil {
		t.Error("no error for a missing instance")
	}
}

// Render cuts what the two stages cut from the same audio, on the same
// timeline, and reaches the loudness target.
func TestRenderMatchesTwoStages(t *testing.T) {
	r := needFFmpeg(t)
	ctx := context.Background()
	dir := t.TempDir()
	in := filepath.Join(dir, "bursts.wav")
	lavfi(t, burstsSrc, in)
	oa, err := r.AnalyzeOriginal(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	s := DefaultSettings()
	s.Trim = true
	skips := []Range{{5, 6}, {4, 5.2}}
	ducks := []Duck{{1, 1.3, DuckBleep}, {9.1, 9.4, DuckRestore}}

	out := filepath.Join(dir, "one.m4a")
	res, err := r.Render(ctx, in, out, s, skips, oa, ducks...)
	if err != nil {
		t.Fatal(err)
	}
	clean := filepath.Join(dir, "two.w64")
	cres, err := r.Clean(ctx, in, clean, s)
	if err != nil {
		t.Fatal(err)
	}
	two, err := r.EditWith(ctx, clean, filepath.Join(dir, "two.m4a"), s, skips, cres.Loudness, oa.Silences, ducks...)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(res.Timeline, two.Timeline) || res.Duration != two.Duration || res.Trimmed != two.Trimmed ||
		math.Abs(res.SourceDuration-two.SourceDuration) > 1e-6 {
		t.Errorf("one pass: %v (%v s of %v, trimmed %v)\ntwo stages: %v (%v s of %v, trimmed %v)",
			res.Timeline, res.Duration, res.SourceDuration, res.Trimmed, two.Timeline, two.Duration, two.SourceDuration, two.Trimmed)
	}
	if len(res.Timeline) < 4 || res.Trimmed < 1 {
		t.Errorf("nothing trimmed: %v", res.Timeline)
	}
	if res.Passes != 1 || math.Abs(res.Loudness.I-cres.Loudness.I) > 0.05 {
		t.Errorf("passes %d, measured %v LUFS, Clean measured %v", res.Passes, res.Loudness.I, cres.Loudness.I)
	}
	if math.Abs(res.Predicted-cres.Loudness.I) > redoGainDB {
		t.Errorf("predicted %v LUFS, measured %v", res.Predicted, cres.Loudness.I)
	}
	loud, err := r.Measure(ctx, out)
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(loud.I-s.Loudness) > 1 {
		t.Errorf("loudness %v LUFS, want %v within 1 LU (gain %v dB)", loud.I, s.Loudness, res.Gain)
	}
	if got, _ := r.Duration(ctx, out); math.Abs(got-res.Duration) > 0.05 {
		t.Errorf("file is %v s long, result says %v", got, res.Duration)
	}
	if st, _ := os.Stat(out); st == nil || st.Size() != res.Bytes || !faststart(t, out) {
		t.Errorf("Bytes = %d, faststart %v", res.Bytes, faststart(t, out))
	}
	if got := listDir(t, dir); len(got) != 4 { // bursts.wav, one.m4a, two.w64, two.m4a
		t.Errorf("files left: %v", got)
	}
}

func TestRenderOutcomes(t *testing.T) {
	r := needFFmpeg(t)
	ctx := context.Background()
	dir := t.TempDir()
	in := filepath.Join(dir, "bursts.wav")
	lavfi(t, burstsSrc, in)
	oa, err := r.AnalyzeOriginal(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	s := DefaultSettings()

	t.Run("prediction missed", func(t *testing.T) {
		wrong := *oa
		wrong.Loudness.I += 6
		out := filepath.Join(dir, "redo.m4a")
		res, err := r.Render(ctx, in, out, s, nil, &wrong)
		if err != nil {
			t.Fatal(err)
		}
		if res.Passes != 2 || res.Gain != levelGain(s.Loudness, res.Loudness) {
			t.Errorf("passes %d, gain %v, measured %v LUFS", res.Passes, res.Gain, res.Loudness.I)
		}
		if loud, _ := r.Measure(ctx, out); math.Abs(loud.I-s.Loudness) > 1 {
			t.Errorf("loudness %v LUFS", loud.I)
		}
		os.Remove(out)
	})
	t.Run("no target, opus, no analysis given", func(t *testing.T) {
		s := s
		s.Loudness, s.Codec, s.Bitrate = 0, "opus", ""
		out := filepath.Join(dir, "plain.opus")
		res, err := r.Render(ctx, in, out, s, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		if res.Gain != 0 || res.Predicted != 0 || res.Passes != 1 || len(res.Timeline) != 1 || res.Loudness.I > -5 {
			t.Errorf("%+v", res)
		}
		os.Remove(out)
	})
	t.Run("nothing left", func(t *testing.T) {
		if _, err := r.Render(ctx, in, filepath.Join(dir, "none.m4a"), s, []Range{{0, 4}, {3, 11}, {10.99, 30}}, oa); !errors.Is(err, ErrNothingLeft) {
			t.Errorf("err = %v", err)
		}
		if _, err := r.Render(ctx, in, filepath.Join(dir, "none.m4a"), s, []Range{{0, 1e6}}, oa); !errors.Is(err, ErrNothingLeft) {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("bad input", func(t *testing.T) {
		bad := filepath.Join(dir, "bad.mp3")
		os.WriteFile(bad, []byte("not audio at all"), 0o644)
		_, err := r.Render(ctx, bad, filepath.Join(dir, "bad.m4a"), s, nil, oa)
		if err == nil || !bytes.Contains([]byte(err.Error()), []byte("ffmpeg")) {
			t.Errorf("err = %v", err)
		}
		os.Remove(bad)
	})
	t.Run("unwritable output", func(t *testing.T) {
		if _, err := r.Render(ctx, in, filepath.Join(dir, "no-such-dir", "x.m4a"), s, nil, oa); err == nil {
			t.Error("no error")
		}
	})
	if got := listDir(t, dir); len(got) != 1 {
		t.Errorf("files left: %v", got)
	}
}
