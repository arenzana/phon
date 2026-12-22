// SPDX-License-Identifier: AGPL-3.0-or-later

// Package render is Phon's server-side audio processing: it turns a
// downloaded episode into the rendition one user asked for.
//
// A render does two things, which the code calls stages.
//
// Clean (stage 1) is everything that neither changes the timeline nor depends
// on the loudness target: resample to 48 kHz, optional mono, high-pass, hum
// notches, noise reduction, voice EQ, de-esser, compressor. The loudness of
// the result is measured in the same pass.
//
// Edit (stage 2) drops silences and any skipped ranges (chapters, ads,
// jingles) while recording which source ranges were kept (the Timeline),
// treats word spans, applies one static gain plus a limiter to reach the
// loudness target, and encodes.
//
// The server runs both in one pass (Render): the cleaning ffmpeg streams
// float PCM through the cutter into the encoder, with no intermediate file.
// The gain is chosen before the first frame is encoded, from the original's
// analysis plus what the chain does to the loudness of a few excerpts, and
// checked against the measurement at the end. Clean and Edit remain as
// separate calls, with a W64 file between them, for tests and tools.
//
// Two decisions from the Phase 0 spike are built in: loudness is measured with
// ebur128 and corrected with a static gain and alimiter (never loudnorm), and
// silences are cut by this package (never silenceremove, which cannot report
// what it removed).
package render

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// Versions of the two stages. Bump one when its filter parameters or
// algorithm change, so cached output made by older code is not reused.
const (
	cleanVersion = 1
	editVersion  = 2 // 2: trims the analysis's published silences (native app request 43)
)

// Settings is one user's audio processing choice for an episode.
type Settings struct {
	Hum      string  `json:"hum"`      // "off" | "auto" | "50" | "60"
	Rumble   int     `json:"rumble"`   // high-pass corner in Hz, 0 = off
	Denoise  string  `json:"denoise"`  // "off" | "afftdn" | "rnnoise"
	Clarity  bool    `json:"clarity"`  // two-band voice EQ
	DeEss    bool    `json:"deess"`    // de-esser
	Compress bool    `json:"compress"` // voice compressor
	Mono     bool    `json:"mono"`     // downmix to mono
	Trim     bool    `json:"trim"`     // shorten silences
	Loudness float64 `json:"loudness"` // target integrated loudness in LUFS, 0 = leave alone
	Codec    string  `json:"codec"`    // "aac" | "opus"
	Bitrate  string  `json:"bitrate"`  // such as "64k"; empty = the codec's default
	// design notes "Wake words and bleeping": both work on word spans from the
	// transcript and never change the timeline.
	Wake       bool     `json:"wake"`        // treat assistant wake words (default off; see WakeEnabled)
	WakeMode   string   `json:"wake_mode"`   // how: "restore" (default: chopped with pink noise) | "duck" (-30 dB)
	Bleep      string   `json:"bleep"`       // swearing: "off" | "mute" | "bleep"
	BleepWords []string `json:"bleep_words"` // the user's own words to treat as swearing
}

// WakeEnabled gates wake-word protection. Postponed:
// ducking is the only treatment that stops assistants but the word cannot be
// heard, and restoration leaves an artefact. The code, the spans and the
// wake/wake_mode settings stay; renders ignore Wake while this is false.
const WakeEnabled = false

// DefaultSettings is the preset for a new user. Compression is off: the spike
// found it raises the noise floor of clean recordings, so it is a per-show
// choice.
func DefaultSettings() Settings {
	return Settings{
		Hum:      "auto",
		Rumble:   80,
		Denoise:  "afftdn",
		Clarity:  true,
		DeEss:    true,
		Loudness: -16,
		Codec:    "aac",
		Bitrate:  "96k", // 64k (until 0.1.4) cut at 12 kHz and left audible holes above 4 kHz
		Wake:     false, // postponed: see WakeEnabled
		WakeMode: DuckRestore,
		Bleep:    "off",
	}
}

var reBitrate = regexp.MustCompile(`^[1-9][0-9]{0,3}k$`)

// Validate reports the first setting that Clean or Edit would reject.
func (s Settings) Validate() error {
	switch s.Hum {
	case "", "off", "auto", "50", "60":
	default:
		return fmt.Errorf("render: hum %q: want off, auto, 50 or 60", s.Hum)
	}
	if s.Rumble < 0 || s.Rumble > 400 {
		return fmt.Errorf("render: rumble %d Hz: want 0 to 400", s.Rumble)
	}
	switch s.Denoise {
	case "", "off", "afftdn", "rnnoise":
	default:
		return fmt.Errorf("render: denoise %q: want off, afftdn or rnnoise", s.Denoise)
	}
	if s.Loudness != 0 && (s.Loudness < -40 || s.Loudness > -5) {
		return fmt.Errorf("render: loudness %g LUFS: want 0 (off) or -40 to -5", s.Loudness)
	}
	switch s.Codec {
	case "", "aac", "opus":
	default:
		return fmt.Errorf("render: codec %q: want aac or opus", s.Codec)
	}
	if s.Bitrate != "" && !reBitrate.MatchString(s.Bitrate) {
		return fmt.Errorf("render: bitrate %q: want a value such as 64k", s.Bitrate)
	}
	switch s.WakeMode {
	case "", DuckRestore, DuckWake:
	default:
		return fmt.Errorf("render: wake_mode %q: want restore or duck", s.WakeMode)
	}
	switch s.Bleep {
	case "", "off", "mute", "bleep":
	default:
		return fmt.Errorf("render: bleep %q: want off, mute or bleep", s.Bleep)
	}
	if len(s.BleepWords) > 200 {
		return fmt.Errorf("render: bleep_words: at most 200")
	}
	for _, w := range s.BleepWords {
		if len(w) > 40 {
			return fmt.Errorf("render: bleep word %q: at most 40 characters", w)
		}
	}
	return nil
}

// Unprocessed reports whether s asks for no processing at all: every filter,
// silence trimming, the loudness target and bleeping are off. Such a user
// gets the original file: no render runs and nothing is re-encoded (codec
// and bitrate do not matter then). Wake is ignored while WakeEnabled is
// false, as renders ignore it.
func (s Settings) Unprocessed() bool {
	return orOff(s.Hum) == "off" && s.Rumble == 0 && orOff(s.Denoise) == "off" &&
		!s.Clarity && !s.DeEss && !s.Compress && !s.Mono && !s.Trim && s.Loudness == 0 &&
		orOff(s.Bleep) == "off" && !(s.Wake && WakeEnabled)
}

func (s Settings) codec() string {
	if s.Codec == "opus" {
		return "opus"
	}
	return "aac"
}

func (s Settings) bitrate() string {
	if s.Bitrate != "" {
		return s.Bitrate
	}
	if s.codec() == "opus" {
		return "40k"
	}
	return "96k"
}

func orOff(v string) string {
	if v == "" {
		return "off"
	}
	return v
}

// Ext is the file extension of the encoded output: ".m4a" for AAC, ".opus"
// for Opus.
func (s Settings) Ext() string {
	if s.codec() == "opus" {
		return ".opus"
	}
	return ".m4a"
}

// ContentType is the MIME type of the encoded output.
func (s Settings) ContentType() string {
	if s.codec() == "opus" {
		return "audio/ogg; codecs=opus"
	}
	return "audio/mp4"
}

// CleanKey identifies the stage-1 output. It covers only the fields Clean
// depends on, so users who differ in trim, loudness, codec, bitrate or skips
// share one cleaned file. It does not identify the episode: combine it with
// the episode's own key.
func (s Settings) CleanKey() string {
	return hashKey(fmt.Sprintf("clean/%d hum=%s rumble=%d denoise=%s clarity=%t deess=%t compress=%t mono=%t",
		cleanVersion, orOff(s.Hum), s.Rumble, orOff(s.Denoise), s.Clarity, s.DeEss, s.Compress, s.Mono))
}

// EditKey identifies what stage 2 does to a cleaned file: trim, loudness
// target, codec, bitrate and the skipped ranges. The order of skips and
// overlaps between them do not matter. A rendition is identified by episode,
// CleanKey and EditKey together.
func (s Settings) EditKey(skips []Range) string {
	var b strings.Builder
	fmt.Fprintf(&b, "edit/%d trim=%t loudness=%.2f codec=%s bitrate=%s skips=",
		editVersion, s.Trim, s.Loudness, s.codec(), s.bitrate())
	for _, r := range mergeRanges(skips) {
		fmt.Fprintf(&b, "%d-%d,", toMillis(r.Start), toMillis(r.End))
	}
	return hashKey(b.String())
}

// EditKeyWith is EditKey for a render that also treats word spans. Without
// spans it is EditKey, so a rendition made before the transcript existed
// (or of an episode with nothing to treat) keeps its key.
func (s Settings) EditKeyWith(skips []Range, ducks []Duck) string {
	if len(ducks) == 0 {
		return s.EditKey(skips)
	}
	var b strings.Builder
	b.WriteString(s.EditKey(skips))
	fmt.Fprintf(&b, " ducks/%d=", duckVersion)
	for _, d := range ducks {
		fmt.Fprintf(&b, "%s:%d-%d,", d.Mode, toMillis(d.Start), toMillis(d.End))
	}
	return hashKey(b.String())
}

func hashKey(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:12])
}

// mergeRanges sorts ranges, drops empty ones and joins those that touch or
// overlap. Negative starts are clamped to zero.
func mergeRanges(in []Range) []Range {
	rs := make([]Range, 0, len(in))
	for _, r := range in {
		if r.Start < 0 {
			r.Start = 0
		}
		if r.End > r.Start { // also false for NaN
			rs = append(rs, r)
		}
	}
	sort.Slice(rs, func(i, j int) bool {
		if rs[i].Start != rs[j].Start {
			return rs[i].Start < rs[j].Start
		}
		return rs[i].End < rs[j].End
	})
	out := rs[:0]
	for _, r := range rs {
		if n := len(out); n > 0 && r.Start <= out[n-1].End {
			if r.End > out[n-1].End {
				out[n-1].End = r.End
			}
			continue
		}
		out = append(out, r)
	}
	return out
}

// ErrRNNoiseModel is returned by Clean when Settings.Denoise is "rnnoise" and
// the Renderer has no usable model file.
var ErrRNNoiseModel = errors.New("render: rnnoise denoising needs Renderer.RNNoiseModel to name an existing model file")

// ErrNothingLeft is returned by Edit when the skips cover the whole episode.
var ErrNothingLeft = errors.New("render: nothing left to encode after skips")

// WakeTreatment is the duck mode for wake words: restore unless duck is chosen.
func (s Settings) WakeTreatment() string {
	if s.WakeMode == DuckWake {
		return DuckWake
	}
	return DuckRestore
}
