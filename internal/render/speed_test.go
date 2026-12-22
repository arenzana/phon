// SPDX-License-Identifier: AGPL-3.0-or-later

package render

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// TestSpeed reports how fast the one-pass render and the two separate
// stages run on a real episode. It only runs when PHON_RENDER_SAMPLE names
// an audio file:
//
//	PHON_RENDER_SAMPLE=episode.mp3 go test ./internal/render -run TestSpeed -v
func TestSpeed(t *testing.T) {
	sample := os.Getenv("PHON_RENDER_SAMPLE")
	if sample == "" {
		t.Skip("PHON_RENDER_SAMPLE is not set")
	}
	r := needFFmpeg(t)
	r.RNNoiseModel = os.Getenv("PHON_RNNOISE_MODEL")
	ctx := context.Background()
	dir := t.TempDir()
	oa, err := r.AnalyzeOriginal(ctx, sample)
	if err != nil {
		t.Fatal(err)
	}
	for _, denoise := range []string{"afftdn", "rnnoise"} {
		if denoise == "rnnoise" && r.RNNoiseModel == "" {
			continue
		}
		s := DefaultSettings()
		s.Denoise = denoise
		s.Trim = true
		res, err := r.Render(ctx, sample, filepath.Join(dir, "one"+s.Ext()), s, nil, oa)
		if err != nil {
			t.Fatal(err)
		}
		loud, err := r.Measure(ctx, filepath.Join(dir, "one"+s.Ext()))
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("render %-7s %6.1f s of audio in %5.2f s: %4.0fx real time (predicted %.1f LUFS, measured %.1f, %d pass(es), result %.1f LUFS)",
			denoise, res.SourceDuration, res.Wall, res.SourceDuration/res.Wall, res.Predicted, res.Loudness.I, res.Passes, loud.I)
		clean := filepath.Join(dir, denoise+".w64")
		c, err := r.Clean(ctx, sample, clean, s)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("clean %-7s %6.1f s of audio in %5.2f s: %4.0fx real time (%d ch, %.1f LUFS, notched %v)",
			denoise, c.Duration, c.Wall, c.Duration/c.Wall, c.Channels, c.Loudness.I, c.HumNotched)
		for _, codec := range []string{"aac", "opus"} {
			s.Codec, s.Bitrate = codec, ""
			out := filepath.Join(dir, denoise+s.Ext())
			e, err := r.Edit(ctx, clean, out, s, nil, c.Loudness)
			if err != nil {
				t.Fatal(err)
			}
			loud, err := r.Measure(ctx, out)
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("edit  %-7s to %-4s in %5.2f s: %4.0fx real time (trimmed %.1f s in %d cuts, gain %+.1f dB, %d kB, result %.1f LUFS, peak %.1f dBFS)",
				denoise, codec, e.Wall, e.SourceDuration/e.Wall, e.Trimmed, len(e.Timeline)-1, e.Gain, e.Bytes/1000, loud.I, loud.TruePeak)
		}
	}
}
