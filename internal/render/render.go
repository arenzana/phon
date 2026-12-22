// SPDX-License-Identifier: AGPL-3.0-or-later

package render

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Renderer runs the audio pipeline. The zero value works when ffmpeg and
// ffprobe are on PATH. It holds no state and is safe for concurrent use, as
// long as no two calls write the same output path.
type Renderer struct {
	FFmpeg       string       // path to ffmpeg; empty = "ffmpeg" on PATH
	FFprobe      string       // path to ffprobe; empty = "ffprobe" on PATH
	RNNoiseModel string       // path to an .rnnn model, needed for Denoise "rnnoise"
	Log          *slog.Logger // nil = no logging
}

// Loudness is an EBU R128 measurement.
type Loudness struct {
	I        float64 `json:"integrated_lufs"`
	LRA      float64 `json:"range_lu"`
	TruePeak float64 `json:"true_peak_dbfs,omitempty"` // only from Measure: renders do not measure it
}

// CleanResult describes a finished stage 1.
type CleanResult struct {
	Loudness   Loudness  `json:"loudness"`           // of the cleaned audio; pass it to Edit
	HumNotched []int     `json:"hum_notched_hz"`     // frequencies that got a notch
	Analysis   *Analysis `json:"analysis,omitempty"` // of the input; only when Hum is "auto"
	Duration   float64   `json:"duration_s"`
	SampleRate int       `json:"sample_rate"`
	Channels   int       `json:"channels"`
	Bytes      int64     `json:"bytes"`
	Wall       float64   `json:"wall_s"`
}

// EditResult describes a finished stage 2.
type EditResult struct {
	Timeline       Timeline `json:"timeline"`          // kept source ranges; maps player positions to the source
	SourceDuration float64  `json:"source_duration_s"` // length of the cleaned audio
	Duration       float64  `json:"duration_s"`        // length of the output
	Trimmed        float64  `json:"trimmed_s"`         // silence removed, not counting skips
	Gain           float64  `json:"gain_db"`           // static gain applied to reach the loudness target
	Bytes          int64    `json:"bytes"`
	Wall           float64  `json:"wall_s"`
}

const (
	// partSuffix is appended to an output path while it is being written.
	partSuffix = ".part"
	// killGrace is how long Wait gives a killed ffmpeg to release its pipes.
	killGrace = 5 * time.Second
	// stderrKeep is how much of ffmpeg's log is kept; errorTail how much of
	// that goes into an error.
	stderrKeep = 16 << 10
	errorTail  = 800
	// silentLUFS is what ebur128 reports for audio too quiet to measure.
	silentLUFS = -69.5
	// maxGain bounds the loudness correction in either direction.
	maxGain = 30.0
	// levelLimit is the limiter ceiling: -1.5 dBFS.
	levelLimit = 0.841
)

func (r *Renderer) ffmpeg() string {
	if r.FFmpeg != "" {
		return r.FFmpeg
	}
	return "ffmpeg"
}

func (r *Renderer) ffprobe() string {
	if r.FFprobe != "" {
		return r.FFprobe
	}
	return "ffprobe"
}

func (r *Renderer) log() *slog.Logger {
	if r.Log != nil {
		return r.Log
	}
	return slog.New(slog.DiscardHandler)
}

// tailBuffer keeps the last stderrKeep bytes written to it.
type tailBuffer struct {
	mu sync.Mutex
	b  []byte
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.b = append(t.b, p...)
	if len(t.b) > 2*stderrKeep {
		t.b = append(t.b[:0], t.b[len(t.b)-stderrKeep:]...)
	}
	return len(p), nil
}

func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	b := t.b
	if len(b) > stderrKeep {
		b = b[len(b)-stderrKeep:]
	}
	return string(b)
}

// command prepares an ffmpeg invocation that is killed when ctx ends, with
// its log captured. Wait never blocks on a stuck pipe for longer than
// killGrace after the kill.
func (r *Renderer) command(ctx context.Context, args ...string) (*exec.Cmd, *tailBuffer) {
	cmd := exec.CommandContext(ctx, r.ffmpeg(),
		append([]string{"-hide_banner", "-nostdin", "-nostats", "-y"}, args...)...)
	t := &tailBuffer{}
	cmd.Stderr = t
	cmd.WaitDelay = killGrace
	return cmd, t
}

// run runs ffmpeg to completion and returns its log.
func (r *Renderer) run(ctx context.Context, op string, args ...string) (string, error) {
	cmd, t := r.command(ctx, args...)
	if err := cmd.Run(); err != nil {
		return "", ffmpegError(ctx, op, err, t)
	}
	return t.String(), nil
}

// ffmpegError explains a failed ffmpeg. When the context ended, that is the
// cause and the error wraps it; otherwise the end of ffmpeg's log is included.
func ffmpegError(ctx context.Context, op string, err error, t *tailBuffer) error {
	if cerr := ctx.Err(); cerr != nil {
		return fmt.Errorf("render: %s: %w", op, cerr)
	}
	log := strings.TrimSpace(t.String())
	if len(log) > errorTail {
		log = "…" + log[len(log)-errorTail:]
	}
	if log == "" {
		return fmt.Errorf("render: %s: ffmpeg: %w", op, err)
	}
	return fmt.Errorf("render: %s: ffmpeg: %w\n%s", op, err, log)
}

// fileArg makes a path safe to pass to ffmpeg: it cannot be taken for an
// option or for a protocol.
func fileArg(path string) string { return "file:" + path }

// cleanChain builds the stage-1 filter chain. hum lists the frequencies to
// notch, already resolved from Settings.Hum.
func cleanChain(s Settings, hum []int, rnnModel string) string {
	p := []string{"aresample=48000"}
	if s.Mono {
		p = append(p, "aformat=channel_layouts=mono")
	}
	if s.Rumble > 0 {
		// two cascaded 12 dB/octave sections: 24 dB/octave
		hp := fmt.Sprintf("highpass=f=%d:p=2", s.Rumble)
		p = append(p, hp, hp)
	}
	for _, f := range hum {
		p = append(p, fmt.Sprintf("bandreject=f=%d:t=q:w=%d", f, max(12, f/4)))
	}
	switch s.Denoise {
	case "afftdn":
		p = append(p, "afftdn=nr=12:nf=-45:tn=1")
	case "rnnoise":
		p = append(p, "arnndn=m="+filterPath(rnnModel)+":mix=0.85")
	}
	if s.Clarity {
		p = append(p, "equalizer=f=220:t=q:w=0.8:g=-2.5", "equalizer=f=3200:t=q:w=1:g=3")
	}
	if s.DeEss {
		p = append(p, "deesser=i=0.4:m=0.5:f=0.5:s=o")
	}
	if s.Compress {
		p = append(p, "acompressor=threshold=-24dB:ratio=3:attack=8:release=160:knee=6dB:makeup=1.6")
	}
	return strings.Join(p, ",")
}

// filterPath quotes a path for use as a filter option value: backslashes and
// colons are escaped for the option parser, and the single quotes protect the
// rest from the filter-graph parser. Paths containing a single quote are
// rejected earlier.
func filterPath(path string) string {
	path = strings.ReplaceAll(path, `\`, `\\`)
	path = strings.ReplaceAll(path, `:`, `\:`)
	return "'" + path + "'"
}

// measureFilter measures a finished file, with its true peak. cleanMeasure
// is what the cleaning pass measures: the integrated loudness the gain comes
// from and the range. The true peak is left out: it needs 4x oversampling,
// which cost more than the rest of the measurement, and nothing used it.
const (
	measureFilter = "ebur128=framelog=quiet:peak=true"
	cleanMeasure  = "ebur128=framelog=quiet"
)

var (
	reI    = regexp.MustCompile(`(?m)^\s+I:\s+(-?[\d.]+) LUFS`)
	reLRA  = regexp.MustCompile(`(?m)^\s+LRA:\s+(-?[\d.]+) LU`)
	rePeak = regexp.MustCompile(`(?m)^\s+Peak:\s+(-?[\d.]+|-inf) dBFS`)
)

// parseEBUR128 reads the summary ebur128 prints when the stream ends.
func parseEBUR128(log string) (Loudness, error) {
	i := strings.LastIndex(log, "Integrated loudness:")
	if i < 0 {
		return Loudness{}, errors.New("render: no ebur128 summary in ffmpeg output")
	}
	sum := log[i:]
	var l Loudness
	m := reI.FindStringSubmatch(sum)
	if m == nil {
		return Loudness{}, errors.New("render: no integrated loudness in ebur128 summary")
	}
	l.I, _ = strconv.ParseFloat(m[1], 64)
	if m := reLRA.FindStringSubmatch(sum); m != nil {
		l.LRA, _ = strconv.ParseFloat(m[1], 64)
	}
	if m := rePeak.FindStringSubmatch(sum); m != nil {
		if m[1] == "-inf" {
			l.TruePeak = -120
		} else {
			l.TruePeak, _ = strconv.ParseFloat(m[1], 64)
		}
	}
	return l, nil
}

// Measure returns the EBU R128 loudness of any audio file.
func (r *Renderer) Measure(ctx context.Context, file string) (Loudness, error) {
	log, err := r.run(ctx, "measure", "-i", fileArg(file), "-vn", "-map", "0:a:0", "-af", measureFilter, "-f", "null", "-")
	if err != nil {
		return Loudness{}, err
	}
	return parseEBUR128(log)
}

// Duration returns the length in seconds of any media file, using ffprobe.
func (r *Renderer) Duration(ctx context.Context, file string) (float64, error) {
	cmd := exec.CommandContext(ctx, r.ffprobe(), "-v", "error", "-show_entries", "format=duration",
		"-of", "csv=p=0", fileArg(file))
	cmd.WaitDelay = killGrace
	t := &tailBuffer{}
	cmd.Stderr = t
	out, err := cmd.Output()
	if err != nil {
		if cerr := ctx.Err(); cerr != nil {
			return 0, fmt.Errorf("render: probe: %w", cerr)
		}
		return 0, fmt.Errorf("render: probe: ffprobe: %w\n%s", err, strings.TrimSpace(t.String()))
	}
	d, err := strconv.ParseFloat(strings.TrimSpace(string(out)), 64)
	if err != nil {
		return 0, fmt.Errorf("render: probe %s: no duration", file)
	}
	return d, nil
}

// Clean runs stage 1: it filters in according to the cleaning fields of s and
// writes 48 kHz float PCM to outW64, measuring the loudness of the result in
// the same pass. The file is written as outW64 + ".part" and renamed when
// complete; on failure or cancellation nothing is left behind.
func (r *Renderer) Clean(ctx context.Context, in, outW64 string, s Settings) (*CleanResult, error) {
	began := time.Now()
	if err := s.Validate(); err != nil {
		return nil, err
	}
	if err := r.checkModel(s); err != nil {
		return nil, err
	}
	res := &CleanResult{}
	if s.Hum == "auto" {
		a, err := r.Analyze(ctx, in)
		if err != nil {
			return nil, err
		}
		res.Analysis = a
	}
	if res.Analysis != nil {
		res.HumNotched = humFor(s, res.Analysis.HumToNotch)
	} else {
		res.HumNotched = humFor(s, nil)
	}

	part := partPath(outW64)
	done := false
	defer func() {
		if !done {
			os.Remove(part)
		}
	}()
	log, err := r.run(ctx, "clean", "-i", fileArg(in), "-vn", "-map", "0:a:0",
		"-af", cleanChain(s, res.HumNotched, r.RNNoiseModel)+","+cleanMeasure,
		"-c:a", "pcm_f32le", "-f", "w64", fileArg(part))
	if err != nil {
		return nil, err
	}
	if res.Loudness, err = parseEBUR128(log); err != nil {
		return nil, err
	}
	// Reading the header back checks that Edit will be able to, and gives
	// the exact length.
	p, err := openPCM(part)
	if err != nil {
		return nil, err
	}
	res.Duration, res.SampleRate, res.Channels = p.duration(), p.rate, p.channels
	res.Bytes = p.dataOff + p.frames*int64(p.frameSize())
	p.Close()
	if p.frames == 0 {
		return nil, fmt.Errorf("render: clean %s: no audio", in)
	}
	if err := os.Rename(part, outW64); err != nil {
		return nil, err
	}
	done = true
	res.Wall = time.Since(began).Seconds()
	r.log().Info("render: cleaned", "in", in, "duration_s", res.Duration, "wall_s", res.Wall,
		"lufs", res.Loudness.I, "hum_notched", res.HumNotched)
	return res, nil
}

// encoderArgs chooses codec, bitrate and container. AAC goes in an .m4a
// (the "ipod" muxer) with the index moved to the front so it can be played
// while downloading; Opus goes in Ogg.
func encoderArgs(s Settings) []string {
	if s.codec() == "opus" {
		return []string{"-c:a", "libopus", "-b:a", s.bitrate(), "-f", "opus"}
	}
	return []string{"-c:a", "aac", "-b:a", s.bitrate(), "-movflags", "+faststart", "-f", "ipod"}
}

// levelGain is the static gain in dB that brings measured audio to the
// target, or 0 when there is no target or nothing to measure.
func levelGain(target float64, loud Loudness) float64 {
	if target == 0 || loud.I < silentLUFS || math.IsNaN(loud.I) {
		return 0
	}
	g := math.Round((target-loud.I)*10) / 10
	return min(max(g, -maxGain), maxGain)
}

// levelFilter applies the gain and a look-ahead limiter 1.5 dB under full
// scale. This is what loudnorm's two-pass linear mode does at about a tenth
// of the CPU. latency=1 makes the limiter take its look-ahead back out, so
// the output stays aligned with the Timeline.
func levelFilter(gain float64) string {
	return fmt.Sprintf("volume=%.1fdB,alimiter=limit=%g:level=disabled:attack=5:release=50:latency=1", gain, levelLimit)
}

// Edit runs stage 2 on a file made by Clean: it removes skips (source ranges
// in seconds; any order, may overlap) and, when s.Trim is set, the silences
// it finds, brings the result to s.Loudness using loud (the measurement Clean
// returned), treats the word spans in ducks (wake words, swearing) in place,
// and encodes it to out. The returned Timeline lists the source ranges that
// were kept; ducks never change it.
//
// The output is written as out + ".part" and renamed when complete; on
// failure or cancellation nothing is left behind. Edit returns ErrNothingLeft
// when the skips cover the whole file.
func (r *Renderer) Edit(ctx context.Context, cleanW64, out string, s Settings, skips []Range, loud Loudness, ducks ...Duck) (*EditResult, error) {
	return r.EditWith(ctx, cleanW64, out, s, skips, loud, nil, ducks...)
}

// EditWith is Edit with the silences to trim given: the whole silences the
// original's analysis publishes (OriginalAnalysis.Silences), so the web
// render cuts exactly what the native app cuts from /analysis (native app request
// 43). Each keeps SilenceKeep split across both edges. nil measures the
// cleaned audio instead (tests, tools).
func (r *Renderer) EditWith(ctx context.Context, cleanW64, out string, s Settings, skips []Range, loud Loudness, silences []Range, ducks ...Duck) (*EditResult, error) {
	began := time.Now()
	if err := s.Validate(); err != nil {
		return nil, err
	}
	if s.Loudness != 0 && loud == (Loudness{}) {
		return nil, errors.New("render: edit: a loudness target needs the measurement from Clean")
	}
	src, err := openPCM(cleanW64)
	if err != nil {
		return nil, err
	}
	defer src.Close()

	res := &EditResult{SourceDuration: src.duration()}
	cuts := append([]Range(nil), skips...)
	afterSkips := spansToTimeline(keptSpans(cuts, src.frames, src.rate), src.rate).Duration()
	if s.Trim && silences != nil {
		cuts = append(cuts, publishedCuts(silences, defaultTrim.keep)...)
	} else if s.Trim {
		levels, err := scanLevels(ctx, src)
		if err != nil {
			return nil, fmt.Errorf("render: edit: %w", err)
		}
		cuts = append(cuts, silenceCuts(levels, levelWindow, defaultTrim)...)
	}
	kept := keptSpans(cuts, src.frames, src.rate)
	if len(kept) == 0 {
		return nil, ErrNothingLeft
	}
	res.Timeline = spansToTimeline(kept, src.rate)
	res.Trimmed = math.Round((afterSkips-res.Timeline.Duration())*1e6) / 1e6

	args := []string{"-f", "f32le", "-ar", strconv.Itoa(src.rate), "-ac", strconv.Itoa(src.channels), "-i", "pipe:0"}
	if s.Loudness != 0 {
		res.Gain = levelGain(s.Loudness, loud)
		args = append(args, "-af", levelFilter(res.Gain))
	}
	args = append(args, "-map_metadata", "-1")
	args = append(args, encoderArgs(s)...)
	part := partPath(out)
	args = append(args, fileArg(part))

	done := false
	defer func() {
		if !done {
			os.Remove(part)
		}
	}()

	// encCtx lets a failure on our side (reading the source) stop the encoder.
	encCtx, stop := context.WithCancel(ctx)
	defer stop()
	cmd, errTail := r.command(encCtx, args...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("render: start ffmpeg: %w", err)
	}
	frames, cutErr := cut(ctx, stdin, src, kept, newDucker(ducks, src.rate, src.channels, loud.I, src.frames, src))
	var sinkErr *sinkError
	if cutErr != nil && !errors.As(cutErr, &sinkErr) {
		stop() // the source failed or ctx ended: do not let the encoder finish a short file
	}
	closeErr := stdin.Close()
	waitErr := cmd.Wait()
	switch {
	case ctx.Err() != nil:
		return nil, fmt.Errorf("render: edit: %w", ctx.Err())
	case cutErr != nil && sinkErr == nil:
		return nil, fmt.Errorf("render: edit: %w", cutErr)
	case waitErr != nil:
		// Covers the encoder dying under us: the broken pipe we saw is a
		// symptom, ffmpeg's own log is the explanation.
		return nil, ffmpegError(ctx, "edit", waitErr, errTail)
	case cutErr != nil:
		return nil, fmt.Errorf("render: edit: %w", cutErr)
	case closeErr != nil:
		return nil, fmt.Errorf("render: edit: write to encoder: %w", closeErr)
	}

	st, err := os.Stat(part)
	if err != nil {
		return nil, fmt.Errorf("render: edit: %w", err)
	}
	if err := os.Rename(part, out); err != nil {
		return nil, err
	}
	done = true
	res.Bytes = st.Size()
	res.Duration = frameSeconds(frames, src.rate)
	res.Wall = time.Since(began).Seconds()
	r.log().Info("render: edited", "out", out, "source_s", res.SourceDuration, "duration_s", res.Duration,
		"trimmed_s", res.Trimmed, "gain_db", res.Gain, "bytes", res.Bytes, "wall_s", res.Wall)
	return res, nil
}

var _ io.Writer = (*tailBuffer)(nil)

// partPath is a unique name to write out under before the rename: two
// renders of the same output (a job queued twice across a settings or
// transcript change) must not write into one file.
func partPath(out string) string {
	b := make([]byte, 6)
	rand.Read(b)
	return out + "." + hex.EncodeToString(b) + partSuffix
}
