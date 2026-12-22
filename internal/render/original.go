// SPDX-License-Identifier: AGPL-3.0-or-later

package render

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"regexp"
	"strconv"
	"strings"
)

// OriginalVersion numbers the analysis of an original; bump it when the
// measurements change so stored analyses are made again. 3 added peaks.
const OriginalVersion = 3

// OriginalUsable is the oldest analysis version whose measurements are
// still right (older ones lack only peaks): it is kept, and refreshed
// only while the server still has the original, never downloaded again
// just for that.
const OriginalUsable = 2

// Silence detection on the original (docs/ARCHITECTURE.md): the rule the
// server's renders trim by, reported as whole silences so a client that
// keeps the same 0.30 s of each cuts the same places.
const (
	SilenceBelowSpeech = 32.0 // dB under the speech level
	SilenceMin         = 0.55 // seconds
	SilenceKeep        = 0.30 // what the server's renders keep of each, seconds
)

// OriginalAnalysis is what a client needs to apply audio settings itself
// on the original (native app request 35), in seconds of the original's own
// timeline.
type OriginalAnalysis struct {
	Version       int              `json:"version"`
	Duration      float64          `json:"duration"`
	SampleRate    int              `json:"sample_rate"`
	Channels      int              `json:"channels"`
	Loudness      OriginalLoudness `json:"loudness"`
	SpeechLevelDB float64          `json:"speech_level_db"` // 90th percentile 20 ms window, dBFS (the trim rule's reference)
	NoiseFloorDB  float64          `json:"noise_floor_db"`  // 10th percentile 50 ms window, dBFS
	Hum           []int            `json:"hum"`             // what hum "auto" notches: harmonics in Hz, [] for none
	ThresholdDB   float64          `json:"threshold_db"`    // a 20 ms window under this is silent
	MinSilence    float64          `json:"min_silence"`     // silences shorter than this are not listed
	Keep          float64          `json:"keep"`            // what the server's renders keep of each silence
	Silences      []Range          `json:"silences"`        // whole silences, in order
	SilenceTotal  float64          `json:"silence_total"`   // seconds
	Peaks         []float64        `json:"peaks"`           // the waveform: PeakPoints RMS levels, 0..1, evenly over the duration
}

// OriginalLoudness is EBU R128 loudness with the sample peak. It is not a
// true peak: that needs 4x oversampling, which made the pass five times
// slower.
type OriginalLoudness struct {
	I    float64 `json:"integrated_lufs"`
	LRA  float64 `json:"range_lu"`
	Peak float64 `json:"sample_peak_dbfs"`
}

var reStream = regexp.MustCompile(`Stream #0:\d+[^:]*: Audio: [^,]+, (\d+) Hz, ([^,\n]+)`)

// channelCount reads ffmpeg's channel layout name.
func channelCount(layout string) int {
	layout = strings.TrimSpace(layout)
	switch layout {
	case "mono":
		return 1
	case "stereo":
		return 2
	}
	if n, ok := strings.CutSuffix(layout, " channels"); ok {
		c, _ := strconv.Atoi(n)
		return c
	}
	if a, b, ok := strings.Cut(strings.SplitN(layout, "(", 2)[0], "."); ok { // 5.1, 7.1
		x, _ := strconv.Atoi(a)
		y, _ := strconv.Atoi(b)
		return x + y
	}
	return 0
}

// AnalyzeOriginal decodes the file once: the EBU R128 loudness of the
// original at its own rate, and 8 kHz mono for the 20 ms level envelope
// (speech level, silences) and the hum and noise floor measurements the
// renders choose filters by. An hour takes a few seconds.
func (r *Renderer) AnalyzeOriginal(ctx context.Context, in string) (*OriginalAnalysis, error) {
	return r.analyzeOriginal(ctx, fileArg(in), nil)
}

// AnalyzeOriginalStream is AnalyzeOriginal reading the audio from src as it
// arrives (a copy still being fetched), so the analysis ends with the
// download. Formats that need to seek (an MP4 with its index at the end)
// fail; the caller then analyses the finished file.
func (r *Renderer) AnalyzeOriginalStream(ctx context.Context, src io.Reader) (*OriginalAnalysis, error) {
	return r.analyzeOriginal(ctx, "pipe:0", src)
}

func (r *Renderer) analyzeOriginal(ctx context.Context, input string, stdin io.Reader) (*OriginalAnalysis, error) {
	cmd, tail := r.command(ctx, "-i", input, "-vn", "-map", "0:a:0",
		"-af", "ebur128=framelog=quiet:peak=sample,aresample="+strconv.Itoa(anaRate)+",aformat=sample_fmts=s16:channel_layouts=mono",
		"-f", "s16le", "pipe:1")
	cmd.Stdin = stdin
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("render: start ffmpeg: %w", err)
	}
	win := int(anaRate * levelWindow) // 160 samples; a one-second block holds 50
	var db []float64
	ana := analyzePCM(stdout, func(block []float64) {
		for i := 0; i < len(block); i += win {
			w := block[i:min(i+win, len(block))]
			var sum float64
			for _, v := range w {
				sum += v * v
			}
			db = append(db, 10*math.Log10(sum/float64(len(w))+1e-12))
		}
	})
	if err := cmd.Wait(); err != nil {
		return nil, ffmpegError(ctx, "analyze", err, tail)
	}
	if ana == nil {
		return nil, errors.New("render: analyze: no audio")
	}
	log := tail.String()
	loud, err := parseEBUR128(log)
	if err != nil {
		return nil, err
	}
	a := &OriginalAnalysis{Version: OriginalVersion, Duration: round3(ana.Duration),
		Loudness: OriginalLoudness{loud.I, loud.LRA, loud.TruePeak}, SpeechLevelDB: round1(speechLevel(db)),
		NoiseFloorDB: ana.NoiseFloor, Hum: append([]int{}, ana.HumToNotch...), MinSilence: SilenceMin, Keep: SilenceKeep,
		Silences: []Range{}}
	if m := reStream.FindStringSubmatch(log); m != nil {
		a.SampleRate, _ = strconv.Atoi(m[1])
		a.Channels = channelCount(m[2])
	}
	a.ThresholdDB = round1(speechLevel(db) - SilenceBelowSpeech)
	for _, c := range silenceCuts(db, levelWindow, trimParams{belowSpeech: SilenceBelowSpeech, minSilence: SilenceMin, keep: 0}) {
		a.Silences = append(a.Silences, Range{round3(c.Start), round3(c.End)})
		a.SilenceTotal += c.End - c.Start
	}
	a.SilenceTotal = round1(a.SilenceTotal)
	a.Peaks = peaksFrom(db)
	return a, nil
}

func round3(v float64) float64 { return math.Round(v*1000) / 1000 }
