// SPDX-License-Identifier: AGPL-3.0-or-later

package render

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"strconv"
	"strings"
	"time"
)

// RenderResult describes a finished one-pass render.
type RenderResult struct {
	Timeline       Timeline `json:"timeline"`          // kept source ranges; maps player positions to the source
	SourceDuration float64  `json:"source_duration_s"` // length of the cleaned audio
	Duration       float64  `json:"duration_s"`        // length of the output
	Trimmed        float64  `json:"trimmed_s"`         // silence removed, not counting skips
	Gain           float64  `json:"gain_db"`           // static gain applied to reach the loudness target
	Loudness       Loudness `json:"loudness"`          // of the cleaned audio, measured during the render
	Predicted      float64  `json:"predicted_lufs"`    // the cleaned loudness the gain was chosen for; 0 without a target
	HumNotched     []int    `json:"hum_notched_hz"`
	Passes         int      `json:"passes"` // 2 when the prediction missed and the render ran again
	SampleRate     int      `json:"sample_rate"`
	Channels       int      `json:"channels"`
	Bytes          int64    `json:"bytes"`
	Wall           float64  `json:"wall_s"`
}

const (
	// unboundedFrames stands for the length of a stream that has not ended.
	unboundedFrames = int64(1) << 50
	// streamTail is how far ahead of what it writes the cutter reads the
	// stream, in seconds: until the stream ends, only the last few
	// milliseconds can depend on its length (a cut that runs past the end,
	// a sliver too short to keep, the missing fade-out at the very end).
	streamTail = 1.0
	// streamKeep is how much cleaned audio the stream holds behind the
	// cutter, beyond the longest restore span, in seconds.
	streamKeep = 2.0
	// redoGainDB: when the gain the measurement asks for is further than
	// this from the one predicted, the render runs again with it.
	redoGainDB = 1.0
)

// Render is Clean and EditWith in one pass, with no intermediate file: the
// cleaning ffmpeg streams float PCM through the cutter (skips, published
// silences, ducks) into the encoder, so both run at once. oa is the
// original's analysis (AnalyzeOriginal; nil analyses it first). It gives the
// hum "auto" notches, the silences to trim (Settings.Trim) and the
// original's loudness, from which the gain is predicted: plus what the chain
// does to the loudness, measured on excerpts (chainOffset). The cleaned
// audio is measured during the pass as well; should the gain it asks for be
// more than redoGainDB off, the render runs again with that gain.
//
// The Timeline is exactly the one EditWith makes from the same cleaned
// audio. The output is written as out + ".part" and renamed when complete;
// on failure or cancellation nothing is left behind. Render returns
// ErrNothingLeft when the skips cover the whole file.
func (r *Renderer) Render(ctx context.Context, in, out string, s Settings, skips []Range, oa *OriginalAnalysis, ducks ...Duck) (*RenderResult, error) {
	began := time.Now()
	if err := s.Validate(); err != nil {
		return nil, err
	}
	if err := r.checkModel(s); err != nil {
		return nil, err
	}
	if oa == nil {
		var err error
		if oa, err = r.AnalyzeOriginal(ctx, in); err != nil {
			return nil, err
		}
	}
	hum := humFor(s, oa.Hum)
	cuts := append([]Range(nil), skips...)
	if s.Trim {
		cuts = append(cuts, publishedCuts(oa.Silences, defaultTrim.keep)...)
	}

	speech, gain := oa.Loudness.I, 0.0
	predicted := 0.0
	if s.Loudness != 0 && oa.Loudness.I >= silentLUFS {
		off, err := r.chainOffset(ctx, in, oa.Duration, s, hum)
		if err != nil {
			return nil, err
		}
		predicted = math.Round((oa.Loudness.I+off)*100) / 100
		speech = predicted
		gain = levelGain(s.Loudness, Loudness{I: predicted})
	}

	part := partPath(out)
	done := false
	defer func() {
		if !done {
			os.Remove(part)
		}
	}()
	res, err := r.renderPass(ctx, in, part, s, hum, skips, cuts, gain, speech, ducks)
	if err != nil {
		return nil, err
	}
	res.Passes = 1
	if s.Loudness != 0 {
		if want := levelGain(s.Loudness, res.Loudness); math.Abs(want-gain) > redoGainDB {
			r.log().Warn("render: loudness prediction missed; rendering again", "in", in,
				"predicted_lufs", predicted, "measured_lufs", res.Loudness.I)
			if res, err = r.renderPass(ctx, in, part, s, hum, skips, cuts, want, res.Loudness.I, ducks); err != nil {
				return nil, err
			}
			res.Passes = 2
		}
	}
	if err := os.Rename(part, out); err != nil {
		return nil, err
	}
	done = true
	res.Predicted, res.HumNotched = predicted, hum
	res.Wall = time.Since(began).Seconds()
	r.log().Info("render: rendered", "out", out, "source_s", res.SourceDuration, "duration_s", res.Duration,
		"trimmed_s", res.Trimmed, "gain_db", res.Gain, "predicted_lufs", predicted, "measured_lufs", res.Loudness.I,
		"passes", res.Passes, "bytes", res.Bytes, "wall_s", res.Wall)
	return res, nil
}

// humFor resolves Settings.Hum to the frequencies to notch; auto is what
// the original's analysis found.
func humFor(s Settings, auto []int) []int {
	switch s.Hum {
	case "auto":
		return append([]int{}, auto...)
	case "50", "60":
		base, _ := strconv.Atoi(s.Hum)
		var hz []int
		for k := 1; k <= humHarmonics; k++ {
			hz = append(hz, base*k)
		}
		return hz
	}
	return nil
}

// checkModel checks the RNNoise model when the settings need it.
func (r *Renderer) checkModel(s Settings) error {
	if s.Denoise != "rnnoise" {
		return nil
	}
	if r.RNNoiseModel == "" {
		return ErrRNNoiseModel
	}
	if st, err := os.Stat(r.RNNoiseModel); err != nil || st.IsDir() {
		return fmt.Errorf("%w: %q not found", ErrRNNoiseModel, r.RNNoiseModel)
	}
	if strings.ContainsAny(r.RNNoiseModel, "'") {
		return fmt.Errorf("%w: path %q contains a quote", ErrRNNoiseModel, r.RNNoiseModel)
	}
	return nil
}

// renderPass runs the two ffmpegs once and writes part. skips alone give
// Trimmed its reference; cuts are skips plus trimmed silences.
func (r *Renderer) renderPass(ctx context.Context, in, part string, s Settings, hum []int, skips, cuts []Range,
	gain, speech float64, ducks []Duck) (*RenderResult, error) {
	// One failure anywhere stops both ffmpegs.
	parent := ctx
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	killed := false
	kill := func() { killed = true; stop() }

	clean, cleanLog := r.command(ctx, "-i", fileArg(in), "-vn", "-map", "0:a:0",
		"-af", cleanChain(s, hum, r.RNNoiseModel)+","+cleanMeasure,
		"-c:a", "pcm_f32le", "-f", "w64", "pipe:1")
	stdout, err := clean.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := clean.Start(); err != nil {
		return nil, fmt.Errorf("render: start ffmpeg: %w", err)
	}
	// cleanErr stops the clean ffmpeg before the encoder has started. An
	// unreadable stream is explained by ffmpeg's log when it failed first.
	cleanErr := func(err error) error {
		if parent.Err() != nil {
			stop()
			clean.Wait()
			return fmt.Errorf("render: %w", parent.Err())
		}
		if errors.Is(err, ErrNothingLeft) {
			stop()
			clean.Wait()
			return err
		}
		stdout.Close() // a writer stuck on a full pipe gets EPIPE
		if werr := clean.Wait(); werr != nil {
			return ffmpegError(ctx, "clean", werr, cleanLog)
		}
		return err
	}
	var restoreLen float64
	for _, d := range ducks {
		restoreLen = max(restoreLen, d.End-d.Start)
	}
	src, err := newPCMStream(stdout, 0)
	if err != nil {
		return nil, cleanErr(fmt.Errorf("render: clean %s: %w", in, err))
	}
	rate, ch := src.rate, src.channels
	src.keep = int64((streamKeep + restoreLen) * float64(rate))

	if len(keptSpans(cuts, unboundedFrames, rate)) == 0 {
		return nil, cleanErr(ErrNothingLeft)
	}

	args := []string{"-f", "f32le", "-ar", strconv.Itoa(rate), "-ac", strconv.Itoa(ch), "-i", "pipe:0"}
	if s.Loudness != 0 {
		args = append(args, "-af", levelFilter(gain))
	}
	args = append(args, "-map_metadata", "-1")
	args = append(args, encoderArgs(s)...)
	args = append(args, fileArg(part))
	enc, encLog := r.command(ctx, args...)
	stdin, err := enc.StdinPipe()
	if err != nil {
		return nil, cleanErr(err)
	}
	if err := enc.Start(); err != nil {
		return nil, cleanErr(fmt.Errorf("render: start ffmpeg: %w", err))
	}

	written, kept, cutErr := streamCut(ctx, stdin, src, cuts, newDucker(ducks, rate, ch, speech, unboundedFrames, src))
	frames := src.frames()
	var sinkErr *sinkError
	if cutErr != nil && !errors.As(cutErr, &sinkErr) {
		kill() // the source failed or ctx ended: do not let the encoder finish a short file
	}
	closeErr := stdin.Close()
	encErr := enc.Wait()
	if cutErr != nil || encErr != nil || closeErr != nil {
		kill() // the clean ffmpeg may still be writing
	}
	cleanWait := clean.Wait()
	switch {
	case parent.Err() != nil:
		return nil, fmt.Errorf("render: %w", parent.Err())
	case cleanWait != nil && !killed:
		// It died on its own: the stream just ended early, its log says why.
		return nil, ffmpegError(ctx, "clean", cleanWait, cleanLog)
	case errors.Is(cutErr, ErrNothingLeft):
		return nil, ErrNothingLeft
	case cutErr != nil && sinkErr == nil:
		return nil, fmt.Errorf("render: %w", cutErr)
	case encErr != nil:
		// Covers the encoder dying under us: the broken pipe we saw is a
		// symptom, ffmpeg's own log is the explanation.
		return nil, ffmpegError(ctx, "encode", encErr, encLog)
	case cutErr != nil:
		return nil, fmt.Errorf("render: %w", cutErr)
	case closeErr != nil:
		return nil, fmt.Errorf("render: write to encoder: %w", closeErr)
	}
	loud, err := parseEBUR128(cleanLog.String())
	if err != nil {
		return nil, err
	}
	st, err := os.Stat(part)
	if err != nil {
		return nil, fmt.Errorf("render: %w", err)
	}
	res := &RenderResult{Timeline: spansToTimeline(kept, rate), SourceDuration: frameSeconds(frames, rate),
		Duration: frameSeconds(written, rate), Loudness: loud, SampleRate: rate, Channels: ch, Bytes: st.Size()}
	afterSkips := spansToTimeline(keptSpans(skips, frames, rate), rate).Duration()
	res.Trimmed = math.Round((afterSkips-res.Timeline.Duration())*1e6) / 1e6
	if s.Loudness != 0 {
		res.Gain = gain
	}
	return res, nil
}

// streamCut is cut for a stream whose length is known only once it ends,
// and it reads the stream to its end. It returns the frames written and
// the kept spans, which are exactly keptSpans(cuts, length): the output is
// the same, sample for sample, as cut on a file of the same audio.
func streamCut(ctx context.Context, w io.Writer, src *pcmStream, cuts []Range, dk *ducker) (int64, []span, error) {
	rate := src.rate
	tail := int64(streamTail * float64(rate))
	c := cutter{src: src, frames: unboundedFrames, rate: rate, ch: src.channels, dk: dk,
		guard: func(at, n int64) (bool, error) {
			if err := src.fill(at, at+n+tail); err != nil {
				return false, err
			}
			return !src.done() || src.end() >= at+n+tail, nil
		}}
	// Until the stream ends, the cut runs on spans worked out as if it
	// never would; within streamTail of the end, they are worked out again
	// from the real length. That changes nothing before the point reached.
	written, at, err := c.cut(ctx, w, keptSpans(cuts, unboundedFrames, rate), 0)
	if errors.Is(err, errStopped) {
		c.frames, c.guard = src.frames(), nil
		var more int64
		more, _, err = c.cut(ctx, w, keptSpans(cuts, src.frames(), rate), at)
		written += more
	}
	if err == nil {
		err = src.drain()
	}
	if err != nil {
		return written, nil, err
	}
	kept := keptSpans(cuts, src.frames(), rate)
	if len(kept) == 0 || written == 0 {
		return written, nil, ErrNothingLeft
	}
	if want := spansFrames(kept); written != want {
		return written, nil, fmt.Errorf("render: wrote %d frames, the timeline has %d", written, want)
	}
	return written, kept, nil
}

func spansFrames(kept []span) int64 {
	var n int64
	for _, k := range kept {
		n += k.end - k.start
	}
	return n
}
